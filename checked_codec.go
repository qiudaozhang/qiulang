package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"sort"
)

// CheckedProgramFormatVersion identifies the checked-program envelope and its
// binary payload schema. It is independent of CacheKeyFormatVersion and
// CompilerSemanticVersion. Increment it for any envelope or payload layout
// change; older versions are rejected rather than migrated in place.
const CheckedProgramFormatVersion = "qiu-checked-program-1"

func (e *canonicalEncoder) rawBytes(b []byte) {
	e.u64(uint64(len(b)))
	e.buf = append(e.buf, b...)
}

type checkedReader struct {
	buf []byte
	off int
}

func (r *checkedReader) remaining() int { return len(r.buf) - r.off }

func (r *checkedReader) fixed(n int) ([]byte, error) {
	if n < 0 || n > r.remaining() {
		return nil, fmt.Errorf("数据被截断")
	}
	b := r.buf[r.off : r.off+n]
	r.off += n
	return b, nil
}

func (r *checkedReader) u64() (uint64, error) {
	b, err := r.fixed(8)
	if err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint64(b), nil
}

func (r *checkedReader) count() (int, error) {
	v, err := r.u64()
	if err != nil {
		return 0, err
	}
	maxInt := uint64(^uint(0) >> 1)
	if v > maxInt || v > uint64(r.remaining()) {
		return 0, fmt.Errorf("无效计数 %d", v)
	}
	return int(v), nil
}

func (r *checkedReader) intValue() (int, error) {
	v, err := r.u64()
	if err != nil {
		return 0, err
	}
	maxInt := uint64(^uint(0) >> 1)
	if v > maxInt {
		return 0, fmt.Errorf("整数越界 %d", v)
	}
	return int(v), nil
}

func (r *checkedReader) str() (string, error) {
	n, err := r.u64()
	if err != nil {
		return "", err
	}
	if n > uint64(r.remaining()) {
		return "", fmt.Errorf("字符串被截断")
	}
	b, err := r.fixed(int(n))
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func (r *checkedReader) boolean() (bool, error) {
	b, err := r.fixed(1)
	if err != nil {
		return false, err
	}
	switch b[0] {
	case 0:
		return false, nil
	case 1:
		return true, nil
	default:
		return false, fmt.Errorf("无效布尔字节 %d", b[0])
	}
}

func (r *checkedReader) token() (token, error) {
	var t token
	var err error
	if t.text, err = r.str(); err != nil {
		return t, err
	}
	kind, err := r.u64()
	if err != nil {
		return t, err
	}
	t.kind = rune(int64(kind))
	if t.pos.Filename, err = r.str(); err != nil {
		return t, err
	}
	if t.pos.Offset, err = r.intValue(); err != nil {
		return t, err
	}
	if t.pos.Line, err = r.intValue(); err != nil {
		return t, err
	}
	if t.pos.Column, err = r.intValue(); err != nil {
		return t, err
	}
	return t, nil
}

func encodeCheckedToken(e *canonicalEncoder, t token) {
	e.str(t.text)
	e.u64(uint64(int64(t.kind)))
	e.str(t.pos.Filename)
	e.u64(uint64(t.pos.Offset))
	e.u64(uint64(t.pos.Line))
	e.u64(uint64(t.pos.Column))
}

type checkedDeclSet struct {
	list []*decl
	id   map[*decl]int
}

func collectCheckedDecls(p *CheckedProgram) (*checkedDeclSet, error) {
	if p == nil || p.modules == nil {
		return nil, fmt.Errorf("检查结果缺少模块环境")
	}
	set := &checkedDeclSet{id: map[*decl]int{}}
	add := func(d *decl) error {
		if d == nil {
			return fmt.Errorf("检查结果包含空声明")
		}
		if _, ok := set.id[d]; ok {
			return nil
		}
		set.id[d] = len(set.list)
		set.list = append(set.list, d)
		return nil
	}
	for _, d := range p.order {
		if err := add(d); err != nil {
			return nil, err
		}
	}
	for _, d := range p.declared {
		if err := add(d); err != nil {
			return nil, err
		}
	}
	for _, name := range sortedDeclNames(p.classes) {
		if err := add(p.classes[name]); err != nil {
			return nil, err
		}
	}
	for _, name := range sortedDeclNames(p.instances) {
		if err := add(p.instances[name]); err != nil {
			return nil, err
		}
	}
	for _, name := range sortedDeclNames(p.funcs) {
		if err := add(p.funcs[name]); err != nil {
			return nil, err
		}
	}
	for _, f := range p.irList {
		if f == nil {
			return nil, fmt.Errorf("检查结果包含空 IR 函数")
		}
		if err := add(f.decl); err != nil {
			return nil, err
		}
	}
	for _, m := range p.modules.OrderedModules() {
		if m == nil {
			return nil, fmt.Errorf("检查结果包含空模块")
		}
		seen := map[*decl]bool{}
		for _, d := range m.Decls {
			if seen[d] {
				return nil, fmt.Errorf("模块 %s 重复记录声明", m.ID)
			}
			seen[d] = true
			if err := add(d); err != nil {
				return nil, err
			}
		}
	}
	for _, d := range set.list {
		if m := p.modules.ModuleOf(d); m == nil {
			return nil, fmt.Errorf("声明 %s 缺少模块归属", d.name.text)
		}
	}
	return set, nil
}

func checkedDeclCategoryOf(d *decl) (declCategory, error) {
	switch d.category {
	case declCategoryClass, declCategoryFunction, declCategoryNative:
		return d.category, nil
	default:
		return "", fmt.Errorf("声明 %s 缺少有效类别 %q", d.name.text, d.category)
	}
}

func encodeSortedDeclMap(e *canonicalEncoder, entries map[string]*decl, ids map[*decl]int) error {
	names := sortedDeclNames(entries)
	e.count(len(names))
	for _, name := range names {
		d := entries[name]
		id, ok := ids[d]
		if !ok {
			return fmt.Errorf("映射 %s 引用了未编码声明", name)
		}
		e.str(name)
		e.u64(uint64(id))
	}
	return nil
}

func encodeCheckedPayload(p *CheckedProgram) ([]byte, error) {
	return encodeCheckedParts(p, nil)
}

// report identifies module-owned records in the canonical payload. Global
// declaration IDs and ordering indexes stay in the per-check manifest.
func encodeCheckedParts(p *CheckedProgram, report func(module string, start, end int, body *functionIR)) ([]byte, error) {
	decls, err := collectCheckedDecls(p)
	if err != nil {
		return nil, err
	}
	e := canonicalEncoder{}
	e.count(len(decls.list))
	for _, d := range decls.list {
		category, err := checkedDeclCategoryOf(d)
		if err != nil {
			return nil, err
		}
		m := p.modules.ModuleOf(d)
		if m == nil {
			return nil, fmt.Errorf("声明 %s 缺少模块归属", d.name.text)
		}
		start := len(e.buf)
		e.str(string(category))
		e.str(m.ID)
		encodeCheckedToken(&e, d.name)
		encodeCheckedToken(&e, d.ret)
		e.count(len(d.fields))
		for _, b := range d.fields {
			encodeCheckedToken(&e, b.typ)
			encodeCheckedToken(&e, b.name)
			e.boolean(b.mut)
		}
		e.count(len(d.params))
		for _, param := range d.params {
			e.str(param)
		}
		envKeys := make([]string, 0, len(d.env))
		for k := range d.env {
			envKeys = append(envKeys, k)
		}
		sort.Strings(envKeys)
		e.count(len(envKeys))
		for _, k := range envKeys {
			e.str(k)
			e.str(d.env[k])
		}
		if report != nil {
			report(m.ID, start, len(e.buf), nil)
		}
	}

	modules := p.modules.OrderedModules()
	e.count(len(modules))
	for _, m := range modules {
		e.str(m.ID)
		e.count(len(m.Decls))
		for _, d := range m.Decls {
			id, ok := decls.id[d]
			if !ok {
				return nil, fmt.Errorf("模块 %s 引用了未编码声明", m.ID)
			}
			e.u64(uint64(id))
		}
	}
	if err := encodeSortedDeclMap(&e, p.classes, decls.id); err != nil {
		return nil, err
	}

	reportLayout := func(name string, start int) {
		if report == nil || name == "String" {
			return
		}
		if container(name) {
			report("runtime.collections", start, len(e.buf), nil)
		} else if m := p.modules.ModuleOf(p.classes[name]); m != nil {
			report(m.ID, start, len(e.buf), nil)
		}
	}
	managedNames := make([]string, 0, len(p.managed))
	for name := range p.managed {
		managedNames = append(managedNames, name)
	}
	sort.Strings(managedNames)
	e.count(len(managedNames))
	for _, name := range managedNames {
		start := len(e.buf)
		e.str(name)
		e.boolean(p.managed[name])
		reportLayout(name, start)
	}

	e.count(len(p.definedOrder))
	for _, name := range p.definedOrder {
		start := len(e.buf)
		e.str(name)
		reportLayout(name, start)
	}
	if err := encodeSortedDeclMap(&e, p.funcs, decls.id); err != nil {
		return nil, err
	}
	if err := encodeSortedDeclMap(&e, p.instances, decls.id); err != nil {
		return nil, err
	}
	e.count(len(p.order))
	for _, d := range p.order {
		id, ok := decls.id[d]
		if !ok {
			return nil, fmt.Errorf("声明顺序引用了未编码声明")
		}
		e.u64(uint64(id))
	}
	e.count(len(p.declared))
	for _, d := range p.declared {
		id, ok := decls.id[d]
		if !ok {
			return nil, fmt.Errorf("原型顺序引用了未编码声明")
		}
		e.u64(uint64(id))
	}
	e.count(len(p.irList))
	for _, f := range p.irList {
		if f == nil || f.decl == nil {
			return nil, fmt.Errorf("检查结果缺少 IR 函数声明")
		}
		id, ok := decls.id[f.decl]
		if !ok {
			return nil, fmt.Errorf("IR 函数引用了未编码声明")
		}
		e.u64(uint64(id))
		start := len(e.buf)
		e.count(len(f.code))
		for _, x := range f.code {
			e.str(x.op)
			e.str(x.dst)
			e.str(x.typ)
			e.str(x.callee)
			e.str(x.field)
			e.count(len(x.args))
			for _, a := range x.args {
				e.str(a)
			}
			e.str(x.pos.Filename)
			e.u64(uint64(x.pos.Offset))
			e.u64(uint64(x.pos.Line))
			e.u64(uint64(x.pos.Column))
		}
		if report != nil {
			report(p.modules.ModuleOf(f.decl).ID, start, len(e.buf), f)
		}
	}
	return e.buf, nil
}

// Encode serializes the checked result into a deterministic byte slice bound
// to its original CheckKey. Strings, paths and source text bytes are stored
// verbatim with explicit lengths; no character set or path normalization is
// performed. Go maps are encoded in sorted key order.
func (p *CheckedProgram) Encode() ([]byte, error) {
	if p == nil {
		return nil, fmt.Errorf("没有可编码的检查结果")
	}
	payload, err := encodeCheckedPayload(p)
	if err != nil {
		return nil, err
	}
	e := canonicalEncoder{}
	e.str(CheckedProgramFormatVersion)
	e.buf = append(e.buf, p.checkKey[:]...)
	e.rawBytes(payload)
	sum := sha256.Sum256(e.buf)
	e.buf = append(e.buf, sum[:]...)
	return e.buf, nil
}

func decodeCheckedEnvelope(data []byte) (key CheckKey, payload []byte, err error) {
	r := &checkedReader{buf: data}
	format, err := r.str()
	if err != nil {
		return key, nil, fmt.Errorf("检查结果格式头被截断: %w", err)
	}
	if format != CheckedProgramFormatVersion {
		return key, nil, fmt.Errorf("不支持的检查结果格式版本 %q（需要 %q）", format, CheckedProgramFormatVersion)
	}
	kb, err := r.fixed(sha256.Size)
	if err != nil {
		return key, nil, fmt.Errorf("检查结果缺少检查键: %w", err)
	}
	copy(key[:], kb)
	payloadText, err := r.str()
	if err != nil {
		return key, nil, fmt.Errorf("检查结果载荷被截断: %w", err)
	}
	payload = []byte(payloadText)
	bodyEnd := r.off
	if r.remaining() < sha256.Size {
		return key, nil, fmt.Errorf("检查结果缺少内容校验")
	}
	if r.remaining() > sha256.Size {
		return key, nil, fmt.Errorf("检查结果存在尾随内容")
	}
	sum, err := r.fixed(sha256.Size)
	if err != nil {
		return key, nil, err
	}
	want := sha256.Sum256(data[:bodyEnd])
	if !bytes.Equal(sum, want[:]) {
		return key, nil, fmt.Errorf("检查结果内容校验失败")
	}
	return key, payload, nil
}

type checkedModuleRecord struct {
	id     string
	declID []int
}

type checkedIRRecord struct {
	declID int
	code   []instruction
}

type decodedCheckedPayload struct {
	decls        []*decl
	declModuleID []string
	modules      []checkedModuleRecord
	classes      map[string]*decl
	managed      map[string]bool
	definedOrder []string
	funcs        map[string]*decl
	instances    map[string]*decl
	order        []int
	declared     []int
	irs          []checkedIRRecord
}

func decodeSortedDeclMap(r *checkedReader, decls []*decl) (map[string]*decl, error) {
	n, err := r.count()
	if err != nil {
		return nil, err
	}
	out := make(map[string]*decl, n)
	prev := ""
	for i := 0; i < n; i++ {
		name, err := r.str()
		if err != nil {
			return nil, err
		}
		if name == "" || i > 0 && name <= prev {
			return nil, fmt.Errorf("声明索引名称未按严格序排列或重复: %q", name)
		}
		prev = name
		id, err := r.intValue()
		if err != nil {
			return nil, err
		}
		if id < 0 || id >= len(decls) {
			return nil, fmt.Errorf("声明索引 %s 引用未知声明 ID %d", name, id)
		}
		out[name] = decls[id]
	}
	return out, nil
}

func decodeInstructions(r *checkedReader) ([]instruction, error) {
	n, err := r.count()
	if err != nil {
		return nil, fmt.Errorf("IR 函数表损坏: %w", err)
	}
	code := make([]instruction, n)
	for j := range code {
		var x instruction
		if x.op, err = r.str(); err != nil {
			return nil, fmt.Errorf("IR 指令损坏: %w", err)
		}
		if x.dst, err = r.str(); err != nil {
			return nil, fmt.Errorf("IR 指令损坏: %w", err)
		}
		if x.typ, err = r.str(); err != nil {
			return nil, fmt.Errorf("IR 指令损坏: %w", err)
		}
		if x.callee, err = r.str(); err != nil {
			return nil, fmt.Errorf("IR 指令损坏: %w", err)
		}
		if x.field, err = r.str(); err != nil {
			return nil, fmt.Errorf("IR 指令损坏: %w", err)
		}
		argCount, err := r.count()
		if err != nil {
			return nil, fmt.Errorf("IR 指令损坏: %w", err)
		}
		if argCount > 0 {
			x.args = make([]string, argCount)
			for k := range x.args {
				if x.args[k], err = r.str(); err != nil {
					return nil, fmt.Errorf("IR 指令损坏: %w", err)
				}
			}
		}
		if x.pos.Filename, err = r.str(); err != nil {
			return nil, fmt.Errorf("IR 位置损坏: %w", err)
		}
		if x.pos.Offset, err = r.intValue(); err != nil {
			return nil, fmt.Errorf("IR 位置损坏: %w", err)
		}
		if x.pos.Line, err = r.intValue(); err != nil {
			return nil, fmt.Errorf("IR 位置损坏: %w", err)
		}
		if x.pos.Column, err = r.intValue(); err != nil {
			return nil, fmt.Errorf("IR 位置损坏: %w", err)
		}
		code[j] = x
	}
	return code, nil
}

func decodeCheckedPayload(payload []byte, env *checkedEnvironment) (*CheckedProgram, error) {
	if env == nil || env.modules == nil {
		return nil, fmt.Errorf("恢复缺少当前模块环境")
	}
	r := &checkedReader{buf: payload}
	declCount, err := r.count()
	if err != nil {
		return nil, fmt.Errorf("声明表损坏: %w", err)
	}
	decls := make([]*decl, declCount)
	declModuleID := make([]string, declCount)
	for i := 0; i < declCount; i++ {
		catText, err := r.str()
		if err != nil {
			return nil, fmt.Errorf("声明表损坏: %w", err)
		}
		cat := declCategory(catText)
		if cat != declCategoryClass && cat != declCategoryFunction && cat != declCategoryNative {
			return nil, fmt.Errorf("声明 %d 类别未知: %q", i, catText)
		}
		modID, err := r.str()
		if err != nil {
			return nil, fmt.Errorf("声明表损坏: %w", err)
		}
		name, err := r.token()
		if err != nil {
			return nil, fmt.Errorf("声明表损坏: %w", err)
		}
		ret, err := r.token()
		if err != nil {
			return nil, fmt.Errorf("声明表损坏: %w", err)
		}
		fieldCount, err := r.count()
		if err != nil {
			return nil, fmt.Errorf("声明表损坏: %w", err)
		}
		fields := make([]binding, fieldCount)
		for j := range fields {
			typ, err := r.token()
			if err != nil {
				return nil, fmt.Errorf("声明表损坏: %w", err)
			}
			fieldName, err := r.token()
			if err != nil {
				return nil, fmt.Errorf("声明表损坏: %w", err)
			}
			mut, err := r.boolean()
			if err != nil {
				return nil, fmt.Errorf("声明表损坏: %w", err)
			}
			fields[j] = binding{typ: typ, name: fieldName, mut: mut}
		}
		paramCount, err := r.count()
		if err != nil {
			return nil, fmt.Errorf("声明表损坏: %w", err)
		}
		params := make([]string, paramCount)
		for j := range params {
			if params[j], err = r.str(); err != nil {
				return nil, fmt.Errorf("声明表损坏: %w", err)
			}
		}
		envCount, err := r.count()
		if err != nil {
			return nil, fmt.Errorf("声明表损坏: %w", err)
		}
		var declEnv map[string]string
		if envCount > 0 {
			declEnv = make(map[string]string, envCount)
		}
		prevKey := ""
		for j := 0; j < envCount; j++ {
			key, err := r.str()
			if err != nil {
				return nil, fmt.Errorf("替换环境损坏: %w", err)
			}
			if key == "" || j > 0 && key <= prevKey {
				return nil, fmt.Errorf("替换环境键未按严格序排列或重复: %q", key)
			}
			prevKey = key
			val, err := r.str()
			if err != nil {
				return nil, fmt.Errorf("替换环境损坏: %w", err)
			}
			declEnv[key] = val
		}
		start := 0
		switch cat {
		case declCategoryFunction:
			start = 1
		case declCategoryNative:
			start = nativeBody
		}
		decls[i] = &decl{
			name: name, ret: ret, fields: fields, start: start,
			params: params, env: declEnv, category: cat,
		}
		declModuleID[i] = modID
	}

	modCount, err := r.count()
	if err != nil {
		return nil, fmt.Errorf("模块归属表损坏: %w", err)
	}
	modules := make([]checkedModuleRecord, modCount)
	for i := range modules {
		id, err := r.str()
		if err != nil {
			return nil, fmt.Errorf("模块归属表损坏: %w", err)
		}
		n, err := r.count()
		if err != nil {
			return nil, fmt.Errorf("模块归属表损坏: %w", err)
		}
		ids := make([]int, n)
		for j := range ids {
			v, err := r.intValue()
			if err != nil {
				return nil, fmt.Errorf("模块归属表损坏: %w", err)
			}
			if v < 0 || v >= len(decls) {
				return nil, fmt.Errorf("模块 %s 引用未知声明 ID %d", id, v)
			}
			ids[j] = v
		}
		modules[i] = checkedModuleRecord{id: id, declID: ids}
	}

	classes, err := decodeSortedDeclMap(r, decls)
	if err != nil {
		return nil, fmt.Errorf("类型索引损坏: %w", err)
	}
	managedCount, err := r.count()
	if err != nil {
		return nil, fmt.Errorf("托管属性损坏: %w", err)
	}
	managed := make(map[string]bool, managedCount)
	prevManaged := ""
	for i := 0; i < managedCount; i++ {
		name, err := r.str()
		if err != nil {
			return nil, fmt.Errorf("托管属性损坏: %w", err)
		}
		if name == "" || i > 0 && name <= prevManaged {
			return nil, fmt.Errorf("托管属性名称未按严格序排列或重复: %q", name)
		}
		prevManaged = name
		v, err := r.boolean()
		if err != nil {
			return nil, fmt.Errorf("托管属性损坏: %w", err)
		}
		managed[name] = v
	}
	definedCount, err := r.count()
	if err != nil {
		return nil, fmt.Errorf("类型定义顺序损坏: %w", err)
	}
	definedOrder := make([]string, definedCount)
	for i := range definedOrder {
		if definedOrder[i], err = r.str(); err != nil {
			return nil, fmt.Errorf("类型定义顺序损坏: %w", err)
		}
	}
	funcs, err := decodeSortedDeclMap(r, decls)
	if err != nil {
		return nil, fmt.Errorf("函数索引损坏: %w", err)
	}
	instances, err := decodeSortedDeclMap(r, decls)
	if err != nil {
		return nil, fmt.Errorf("实例索引损坏: %w", err)
	}
	orderCount, err := r.count()
	if err != nil {
		return nil, fmt.Errorf("声明顺序损坏: %w", err)
	}
	order := make([]int, orderCount)
	for i := range order {
		v, err := r.intValue()
		if err != nil {
			return nil, fmt.Errorf("声明顺序损坏: %w", err)
		}
		if v < 0 || v >= len(decls) {
			return nil, fmt.Errorf("声明顺序引用未知声明 ID %d", v)
		}
		order[i] = v
	}
	declaredCount, err := r.count()
	if err != nil {
		return nil, fmt.Errorf("原型顺序损坏: %w", err)
	}
	declared := make([]int, declaredCount)
	for i := range declared {
		v, err := r.intValue()
		if err != nil {
			return nil, fmt.Errorf("原型顺序损坏: %w", err)
		}
		if v < 0 || v >= len(decls) {
			return nil, fmt.Errorf("原型顺序引用未知声明 ID %d", v)
		}
		declared[i] = v
	}
	irCount, err := r.count()
	if err != nil {
		return nil, fmt.Errorf("IR 函数表损坏: %w", err)
	}
	irs := make([]checkedIRRecord, irCount)
	for i := range irs {
		id, err := r.intValue()
		if err != nil {
			return nil, fmt.Errorf("IR 函数表损坏: %w", err)
		}
		if id < 0 || id >= len(decls) {
			return nil, fmt.Errorf("IR 函数引用未知声明 ID %d", id)
		}
		code, err := decodeInstructions(r)
		if err != nil {
			return nil, err
		}
		irs[i] = checkedIRRecord{declID: id, code: code}
	}
	if r.remaining() != 0 {
		return nil, fmt.Errorf("检查结果载荷存在尾随内容")
	}
	raw := &decodedCheckedPayload{
		decls: decls, declModuleID: declModuleID, modules: modules,
		classes: classes, managed: managed, definedOrder: definedOrder,
		funcs: funcs, instances: instances, order: order, declared: declared, irs: irs,
	}
	return buildRestoredProgram(raw, env)
}

// RestoreCheckedProgram decodes a checked-program byte slice against the
// current input environment loaded only through lex and imports. It never
// collects declarations or re-checks source bodies.
func RestoreCheckedProgram(data []byte, path, src string, context BuildContext, resources GlobalResources) (*CheckedProgram, error) {
	env, err := loadCheckedEnvironment(path, src)
	if err != nil {
		return nil, err
	}
	return restoreCheckedProgramWithEnvironment(data, env, context, resources)
}

func restoreCheckedProgramWithEnvironment(data []byte, env *checkedEnvironment, context BuildContext, resources GlobalResources) (*CheckedProgram, error) {
	if env == nil || env.modules == nil {
		return nil, fmt.Errorf("恢复缺少当前模块环境")
	}
	key, payload, err := decodeCheckedEnvelope(data)
	if err != nil {
		return nil, err
	}
	snapshot, err := BuildSnapshot(env.modules, context, resources)
	if err != nil {
		return nil, err
	}
	expected := snapshot.CheckKey()
	if key != expected {
		return nil, fmt.Errorf("检查键不匹配: 结果=%s 当前=%s", key, expected)
	}
	program, err := decodeCheckedPayload(payload, env)
	if err != nil {
		return nil, err
	}
	program.checkKey = key
	return program, nil
}
