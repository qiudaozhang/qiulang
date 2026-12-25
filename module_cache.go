package main

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
)

// A module object contains canonical records without global declaration IDs.
// Only a manifest for the complete current CheckKey can assemble a program.
const moduleCacheVersion = "qiu-modules-1"
const maxCacheBytes = 128 << 20 // aggregate manifest + referenced objects

type ModuleCache struct{ Dir string }

func (c ModuleCache) directory(create bool) (string, error) {
	if c.Dir == "" {
		return "", fmt.Errorf("需要指定缓存目录")
	}
	dir := filepath.Join(c.Dir, moduleCacheVersion)
	if create {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return "", err
		}
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("无效缓存目录 %s", dir)
	}
	return dir, nil
}

func cachePrefix(id string, key []byte) []byte {
	var e canonicalEncoder
	e.str(moduleCacheVersion)
	e.str(CheckedProgramFormatVersion)
	e.str(id)
	e.rawBytes(key)
	return e.buf
}

func readCacheFile(path string, budget *int64) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > *budget {
		return nil, fmt.Errorf("缓存文件类型无效或超过大小限制 %s", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, *budget+1))
	if err != nil {
		return nil, err
	}
	*budget -= int64(len(data))
	if *budget < 0 {
		return nil, fmt.Errorf("缓存超过大小限制")
	}
	return data, nil
}

// Publish each complete file by same-directory rename. Never truncate a
// previously published object, including when repairing a corrupt entry.
func publishCacheFile(dir, name string, data []byte) error {
	path := filepath.Join(dir, name)
	budget := int64(len(data))
	if old, err := readCacheFile(path, &budget); err == nil && bytes.Equal(old, data) {
		return nil
	}
	f, err := os.CreateTemp(dir, ".pending-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

type cacheSpan struct {
	module     string
	start, end int
	body       *functionIR
}

// Store publishes the manifest last. Unchanged objects can be shared by
// distinct checks even if their global declaration indexes differ.
func (c ModuleCache) Store(p *CheckedProgram, ctx BuildContext, resources GlobalResources) error {
	return c.store(p, ctx, resources, nil)
}

func (c ModuleCache) store(p *CheckedProgram, ctx BuildContext, resources GlobalResources, inc *incrementalCheck) error {
	if p == nil || p.modules == nil {
		return fmt.Errorf("缺少待缓存的检查结果")
	}
	input, err := BuildSnapshot(p.modules, ctx, resources)
	if err != nil {
		return err
	}
	if input.CheckKey() != p.checkKey {
		return fmt.Errorf("缓存输入与检查结果不匹配")
	}
	var spans []cacheSpan
	payload, err := encodeCheckedParts(p, func(id string, start, end int, body *functionIR) {
		spans = append(spans, cacheSpan{id, start, end, body})
	})
	if err != nil {
		return err
	}
	if len(payload) > maxCacheBytes {
		return fmt.Errorf("缓存超过大小限制")
	}
	ids := input.OrderedModuleIDs()
	index := make(map[string]int, len(ids))
	objects := make([][]byte, len(ids))
	for i, id := range ids {
		index[id] = i
		key, _ := input.ModuleKey(id)
		objects[i] = cachePrefix(id, key[:])
	}
	// Store global bytes between records inline, interleaved with references
	// consuming the next n bytes from one module stream.
	var recipe canonicalEncoder
	recipe.count(len(spans))
	last := 0
	for _, s := range spans {
		i, ok := index[s.module]
		if !ok {
			return fmt.Errorf("未知缓存模块 %s", s.module)
		}
		recipe.rawBytes(payload[last:s.start])
		recipe.count(i)
		recipe.count(s.end - s.start)
		if inc != nil && s.body != nil {
			ref := inc.entries[s.body.decl]
			ref.module = i
			ref.offset = len(objects[i])
			ref.size = s.end - s.start
		}
		objects[i] = append(objects[i], payload[s.start:s.end]...)
		last = s.end
	}
	recipe.rawBytes(payload[last:])

	manifest := canonicalEncoder{buf: cachePrefix("manifest", p.checkKey[:])}
	manifest.digest(sha256.Sum256(payload))
	digests := make([]keyDigest, len(ids))
	size := 0
	for i, obj := range objects {
		sum := keyDigest(sha256.Sum256(obj))
		manifest.digest(sum)
		digests[i] = sum
		size += len(obj)
	}
	manifest.buf = append(manifest.buf, recipe.buf...)
	manifest.digest(sha256.Sum256(manifest.buf))
	if size+len(manifest.buf) > maxCacheBytes {
		return fmt.Errorf("缓存超过大小限制")
	}
	dir, err := c.directory(true)
	if err != nil {
		return err
	}
	for i, obj := range objects {
		if err := publishCacheFile(dir, digests[i].String()+".module", obj); err != nil {
			return err
		}
	}
	if inc != nil {
		for _, f := range p.irList {
			ref := inc.entries[f.decl]
			if err := ref.publish(dir, digests[ref.module]); err != nil {
				return err
			}
		}
	}
	return publishCacheFile(dir, p.checkKey.String()+".manifest", manifest.buf)
}

func assembleCachePayload(r *checkedReader, objects [][]byte) ([]byte, error) {
	n, err := r.count()
	if err != nil || n > r.remaining()/24 {
		return nil, fmt.Errorf("缓存记录数量无效")
	}
	var payload []byte
	for i := 0; i <= n; i++ {
		gap, err := r.str()
		if err != nil {
			return nil, err
		}
		payload = append(payload, gap...)
		if i == n {
			break
		}
		idx, err := r.intValue()
		if err != nil || idx >= len(objects) {
			return nil, fmt.Errorf("缓存模块引用无效")
		}
		size, err := r.intValue()
		if err != nil || size == 0 || size > len(objects[idx]) {
			return nil, fmt.Errorf("缓存模块记录长度无效")
		}
		payload = append(payload, objects[idx][:size]...)
		objects[idx] = objects[idx][size:]
	}
	if r.remaining() != 0 {
		return nil, fmt.Errorf("缓存清单存在尾随内容")
	}
	for _, obj := range objects {
		if len(obj) != 0 {
			return nil, fmt.Errorf("缓存模块存在未引用内容")
		}
	}
	return payload, nil
}

// Load reports a missing manifest as a miss. Missing referenced objects are
// errors, not partial hits. No fallback to the frontend is performed.
func (c ModuleCache) Load(path, src string, ctx BuildContext, resources GlobalResources) (*CheckedProgram, bool, error) {
	env, err := loadCheckedEnvironment(path, src)
	if err != nil {
		return nil, false, err
	}
	input, err := BuildSnapshot(env.modules, ctx, resources)
	if err != nil {
		return nil, false, err
	}
	key := input.CheckKey()
	dir, err := c.directory(false)
	var data []byte
	budget := int64(maxCacheBytes)
	if err == nil {
		data, err = readCacheFile(filepath.Join(dir, key.String()+".manifest"), &budget)
	}
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	prefix := cachePrefix("manifest", key[:])
	if !bytes.HasPrefix(data, prefix) || len(data) < len(prefix)+2*sha256.Size {
		return nil, false, fmt.Errorf("缓存清单版本、检查键或长度无效")
	}
	end := len(data) - sha256.Size
	sum := sha256.Sum256(data[:end])
	if !bytes.Equal(data[end:], sum[:]) {
		return nil, false, fmt.Errorf("缓存清单校验失败")
	}
	r := &checkedReader{buf: data[len(prefix):end]}
	expected, _ := r.fixed(sha256.Size)
	var objects [][]byte
	for _, id := range input.OrderedModuleIDs() {
		raw, err := r.fixed(sha256.Size)
		if err != nil {
			return nil, false, err
		}
		digest := keyDigest(raw)
		obj, err := readCacheFile(filepath.Join(dir, digest.String()+".module"), &budget)
		if err != nil {
			return nil, false, fmt.Errorf("读取模块 %s: %w", id, err)
		}
		mk, _ := input.ModuleKey(id)
		header := cachePrefix(id, mk[:])
		if sha256.Sum256(obj) != digest || !bytes.HasPrefix(obj, header) {
			return nil, false, fmt.Errorf("缓存模块 %s 校验失败", id)
		}
		objects = append(objects, obj[len(header):])
	}
	payload, err := assembleCachePayload(r, objects)
	if err != nil {
		return nil, false, err
	}
	sum = sha256.Sum256(payload)
	if !bytes.Equal(sum[:], expected) {
		return nil, false, fmt.Errorf("缓存载荷校验失败")
	}
	p, err := decodeCheckedPayload(payload, env)
	if err != nil {
		return nil, false, err
	}
	p.checkKey = key
	return p, true, nil
}

var cacheFileName = regexp.MustCompile(`^([a-f0-9]{64}\.(manifest|module|function)|\.pending-[0-9]+)$`)

// Clean is offline and scoped to this version's own regular files.
func (c ModuleCache) Clean() error {
	dir, err := c.directory(false)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !cacheFileName.MatchString(entry.Name()) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.Mode().IsRegular() {
			if err := os.Remove(filepath.Join(dir, entry.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}
