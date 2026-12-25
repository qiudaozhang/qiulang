package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"text/scanner"
)

// A function index references the existing instruction record in a module
// object. Changing the dependency rules or replay format requires a new tag.
const functionIndexVersion = "qiu-function-2"

type CacheStats struct {
	Exact           bool
	Reused, Checked []string
}

type incrementalCheck struct {
	dir     string
	entries map[*decl]*functionEntry
	indexes map[string]*functionIndex
	budget  int64
	stats   CacheStats
}

type functionEntry struct {
	key                  keyDigest
	module, offset, size int
	actions              []bodyAction
}

// Empty template denotes an explicit type request. A specialization also
// validates its type arguments and may append new functions to the queue.
type bodyAction struct {
	at       token
	template string
	args     []string
}

// Compute dependencies before checking the body. Look up possible calls
// and type names that can change how statements are parsed.
// Follow field types transitively, but never include a callee's body.
func functionInput(p *parser, d *decl, input *Snapshot) keyDigest {
	var e canonicalEncoder
	e.str(functionIndexVersion)
	e.str(CheckedProgramFormatVersion)
	e.digest(input.contextDigest)
	// Collection sugar can call private helpers absent from the source tokens.
	runtime, ok := input.ModuleKey("runtime.collections")
	e.boolean(ok)
	if ok {
		e.digest(keyDigest(runtime))
	}
	deps := map[string]*decl{}
	var visit func(string)
	visit = func(name string) {
		base, args := splitType(name)
		for _, a := range args {
			visit(a)
		}
		if _, seen := deps[base]; seen {
			return
		}
		target := p.classes[base]
		if target == nil {
			target = p.funcs[base]
		}
		if target == nil {
			return
		}
		deps[base] = target
		visit(target.ret.text)
		for _, b := range target.fields {
			visit(b.typ.text)
		}
	}
	visit(d.name.text)
	encodeCheckedToken(&e, d.name)
	e.count(len(d.fields))
	for _, b := range d.fields {
		encodeCheckedToken(&e, b.name)
	}
	e.count(len(d.params))
	for _, k := range d.params {
		e.str(k)
		e.str(d.env[k])
		visit(d.env[k])
	}
	// collect already checked balanced braces. Preserve exact locations because
	// diagnostics, emitted IR and collection line arguments depend on them.
	end := d.start
	for depth := 1; depth > 0; end++ {
		t := p.ts[end]
		switch t.text {
		case "{":
			depth++
		case "}":
			depth--
		}
		if t.kind == scanner.Ident {
			// A local such as "extra < 0" does not depend on an unrelated
			// non-generic function called extra. Mirror isCall conservatively
			// without requiring a local scope or an expression parse.
			next := p.ts[end+1].text
			fn := p.funcs[t.text]
			if p.classes[t.text] != nil || next == "(" || next == "<" && fn != nil && len(fn.params) != 0 {
				visit(t.text)
			}
		}
	}
	e.count(end - d.start)
	for _, t := range p.ts[d.start:end] {
		encodeCheckedToken(&e, t)
	}
	names := sortedDeclNames(deps)
	e.count(len(names))
	for _, name := range names {
		target := deps[name]
		e.str(p.modules.ModuleOf(target).ID)
		e.str(name)
		e.str(string(target.category))
		e.str(target.ret.text)
		e.count(len(target.params))
		for _, k := range target.params {
			e.str(k)
		}
		e.count(len(target.fields))
		for _, b := range target.fields {
			e.str(b.name.text)
			e.str(b.typ.text)
			e.boolean(b.mut)
		}
	}
	return sha256.Sum256(e.buf)
}

// Keep the latest optional index per entry path, target and module. The
// function keys, not the index filename, authorize individual body reuse.
func functionIndexKey(modules *moduleSet, input *Snapshot, id string) keyDigest {
	var e canonicalEncoder
	e.str(functionIndexVersion)
	e.digest(input.contextDigest)
	e.str(modules.Module("main").Path)
	e.str(id)
	return sha256.Sum256(e.buf)
}

func (ref *functionEntry) encode() []byte {
	var e canonicalEncoder
	e.count(ref.offset)
	e.count(ref.size)
	e.count(len(ref.actions))
	for _, a := range ref.actions {
		encodeCheckedToken(&e, a.at)
		e.str(a.template)
		e.count(len(a.args))
		for _, arg := range a.args {
			e.str(arg)
		}
	}
	return e.buf
}

func (inc *incrementalCheck) publishIndexes(dir string, p *CheckedProgram, input *Snapshot, digests []keyDigest) error {
	groups := make([][]*functionEntry, len(digests))
	for _, f := range p.irList {
		ref := inc.entries[f.decl]
		groups[ref.module] = append(groups[ref.module], ref)
	}
	for i, id := range input.OrderedModuleIDs() {
		if len(groups[i]) == 0 {
			continue
		}
		key := functionIndexKey(p.modules, input, id)
		e := canonicalEncoder{buf: cachePrefix(functionIndexVersion, key[:])}
		e.digest(digests[i])
		e.count(len(groups[i]))
		// The IR list has stable order. Bind all offsets to one object and
		// publish one checksum and one atomic replacement for this module.
		for _, ref := range groups[i] {
			e.digest(ref.key)
			e.rawBytes(ref.encode())
		}
		e.digest(sha256.Sum256(e.buf))
		if err := publishCacheFile(dir, key.String()+".functions", e.buf); err != nil {
			return err
		}
	}
	return nil
}

type functionIndex struct {
	records map[keyDigest][]byte
	object  []byte
}

func (inc *incrementalCheck) loadIndex(key keyDigest) *functionIndex {
	data, err := readCacheFile(filepath.Join(inc.dir, key.String()+".functions"), &inc.budget)
	prefix := cachePrefix(functionIndexVersion, key[:])
	if err != nil || !bytes.HasPrefix(data, prefix) || len(data) < len(prefix)+2*sha256.Size {
		return nil
	}
	end := len(data) - sha256.Size
	sum := sha256.Sum256(data[:end])
	if !bytes.Equal(sum[:], data[end:]) {
		return nil
	}
	r := checkedReader{buf: data[len(prefix):end]}
	raw, _ := r.fixed(sha256.Size)
	digest := keyDigest(raw)
	count, err := r.count()
	if err != nil || count == 0 || count > r.remaining()/(sha256.Size+8+24) {
		return nil
	}
	records := make(map[keyDigest][]byte)
	for i := 0; i < count; i++ {
		k, err := r.fixed(sha256.Size)
		if err != nil || records[keyDigest(k)] != nil {
			return nil
		}
		n, err := r.intValue()
		if err != nil || n < 24 {
			return nil
		}
		record, err := r.fixed(n)
		if err != nil {
			return nil
		}
		records[keyDigest(k)] = record
	}
	if r.remaining() != 0 {
		return nil
	}
	obj, err := readCacheFile(filepath.Join(inc.dir, digest.String()+".module"), &inc.budget)
	if err != nil || sha256.Sum256(obj) != digest {
		return nil
	}
	return &functionIndex{records: records, object: obj}
}

func (inc *incrementalCheck) read(p *parser, input *Snapshot, d *decl, key keyDigest) ([]instruction, []bodyAction, bool) {
	id := p.modules.ModuleOf(d).ID
	index, seen := inc.indexes[id]
	if !seen {
		index = inc.loadIndex(functionIndexKey(p.modules, input, id))
		inc.indexes[id] = index
	}
	if index == nil || index.records[key] == nil {
		return nil, nil, false
	}
	r := checkedReader{buf: index.records[key]}
	offset, err := r.intValue()
	if err != nil {
		return nil, nil, false
	}
	size, err := r.intValue()
	if err != nil {
		return nil, nil, false
	}
	count, err := r.count()
	if err != nil || count > r.remaining()/64 {
		return nil, nil, false
	}
	actions := make([]bodyAction, count)
	for i := range actions {
		a := &actions[i]
		if a.at, err = r.token(); err != nil {
			return nil, nil, false
		}
		if a.template, err = r.str(); err != nil {
			return nil, nil, false
		}
		n, err := r.count()
		if err != nil {
			return nil, nil, false
		}
		if a.template != "" {
			d := templateDecl(p, a.template)
			if d == nil || n == 0 || len(d.params) != n {
				return nil, nil, false
			}
		} else if n != 0 {
			return nil, nil, false
		}
		for j := 0; j < n; j++ {
			arg, err := r.str()
			if err != nil {
				return nil, nil, false
			}
			a.args = append(a.args, arg)
		}
	}
	if r.remaining() != 0 {
		return nil, nil, false
	}
	obj := index.object
	if offset > len(obj) || size > len(obj)-offset {
		return nil, nil, false
	}
	body := checkedReader{buf: obj[offset : offset+size]}
	code, err := decodeInstructions(&body)
	return code, actions, err == nil && body.remaining() == 0
}

func templateDecl(p *parser, name string) *decl {
	if d := p.funcs[name]; d != nil {
		return d
	}
	return p.classes[name]
}

func (inc *incrementalCheck) restore(p *parser, f *functionIR, input *Snapshot) bool {
	d := f.decl
	ref := &functionEntry{key: functionInput(p, d, input)}
	inc.entries[d] = ref
	if inc.dir != "" {
		if code, actions, ok := inc.read(p, input, d, ref.key); ok {
			inc.stats.Reused = append(inc.stats.Reused, d.name.text)
			for _, a := range actions {
				if a.template == "" {
					p.valid(a.at)
					continue
				}
				target := templateDecl(p, a.template)
				env := map[string]string{}
				for i, k := range target.params {
					env[k] = a.args[i]
				}
				p.specialize(a.at, target, env)
			}
			f.code = code
			ref.actions = actions
			return true
		}
	}
	inc.stats.Checked = append(inc.stats.Checked, d.name.text)
	p.recording = ref
	return false
}

// Check tries a complete hit first. On a miss, collect current declarations
// and reuse matching bodies. Cache errors never suppress source diagnostics.
func (c ModuleCache) Check(path, src string, ctx BuildContext, r GlobalResources) (*CheckedProgram, CacheStats, error) {
	if program, hit, err := c.Load(path, src, ctx, r); err == nil && hit {
		return program, CacheStats{Exact: true}, nil
	}
	dir, _ := c.directory(false)
	return c.build(path, src, ctx, r, dir)
}

func (c ModuleCache) build(path, src string, ctx BuildContext, r GlobalResources, dir string) (*CheckedProgram, CacheStats, error) {
	inc := &incrementalCheck{dir: dir, entries: map[*decl]*functionEntry{}, indexes: map[string]*functionIndex{}, budget: maxCacheBytes}
	p, input, _, err := runFrontendIncremental(path, src, ctx, r, nil, false, inc)
	if err != nil {
		// Replay can mutate the type and specialization queues. Retry from a
		// fresh parser on any failure after reuse, never from partial state.
		if len(inc.stats.Reused) > 0 {
			return c.build(path, src, ctx, r, "")
		}
		return nil, inc.stats, err
	}
	program, err := captureCheckedProgram(p, input.CheckKey())
	if err != nil {
		return nil, inc.stats, err
	}
	if err := c.store(program, ctx, r, inc); err != nil {
		return program, inc.stats, fmt.Errorf("写入检查缓存: %w", err)
	}
	return program, inc.stats, nil
}
