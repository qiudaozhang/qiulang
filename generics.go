package main

import (
	_ "embed"
	"fmt"
	"strings"
)

//go:embed runtime/strings.h
var stringsC string

//go:embed runtime/list.h
var listC string

//go:embed runtime/map.h
var mapC string

// Types have a canonical spelling, independent of source whitespace.
func splitType(s string) (string, []string) {
	i := strings.IndexByte(s, '<')
	if i < 0 {
		return s, nil
	}
	depth, start := 0, i+1
	var parts []string
	for j := start; j < len(s); j++ {
		switch s[j] {
		case '<':
			depth++
		case '>':
			if depth == 0 {
				return s[:i], append(parts, s[start:j])
			}
			depth--
		case ',':
			if depth == 0 {
				parts = append(parts, s[start:j])
				start = j + 1
			}
		}
	}
	return s, nil
}
func joinType(name string, args []string) string {
	if len(args) == 0 {
		return name
	}
	return name + "<" + strings.Join(args, ",") + ">"
}
func arrayType(s string) bool { return s == "int[]" || s == "byte[]" }
func ctype(s string) string {
	if s == "byte[]" {
		return "rt_bytes"
	}
	if s == "int[]" {
		return "rt_slice"
	}
	if strings.ContainsAny(s, "<@") {
		return fmt.Sprintf("gen_%x", s)
	}
	return "q_" + s
}
func functionName(s string) string {
	if strings.HasPrefix(s, "@") && !strings.Contains(s, "<") {
		return "internal_" + s[1:]
	}
	if strings.Contains(s, "<") {
		return fmt.Sprintf("special_%x", s)
	}
	return "fn_" + s
}
func container(s string) bool { return strings.HasPrefix(s, "List<") || strings.HasPrefix(s, "Map<") }
func (p *parser) readType() token {
	t := p.next()
	if p.eat("<") {
		args := p.typeArgs()
		t.text = joinType(t.text, args)
	} else if concrete := p.subst[t.text]; concrete != "" {
		t.text = concrete
	}
	return t
}
func (p *parser) typeArgs() []string {
	var args []string
	for {
		args = append(args, p.readType().text)
		if p.eat(">") {
			return args
		}
		p.need(",")
	}
}
func substitute(s string, env map[string]string) string {
	if a := env[s]; a != "" {
		return a
	}
	base, args := splitType(s)
	for i, a := range args {
		args[i] = substitute(a, env)
	}
	return joinType(base, args)
}
func (d *decl) concrete(args []string) *decl {
	inst := *d
	inst.env = map[string]string{}
	for i, k := range d.params {
		inst.env[k] = args[i]
	}
	inst.name.text = joinType(d.name.text, args)
	inst.ret.text = substitute(d.ret.text, inst.env)
	inst.fields = append([]binding(nil), d.fields...)
	for i, b := range inst.fields {
		inst.fields[i].typ.text = substitute(b.typ.text, inst.env)
	}
	return &inst
}
func (p *parser) validatePattern(t token, d *decl) {
	base, args := splitType(t.text)
	for _, k := range d.params {
		if t.text == k {
			return
		}
	}
	arity := 0
	switch {
	case primitive(base), arrayType(base):
	case base == "List":
		arity = 1
	case base == "Map":
		arity = 2
	case p.classes[base] != nil:
		arity = len(p.classes[base].params)
	default:
		t.fail("未知类型 %s", t.text)
	}
	if arity != len(args) {
		t.fail("%s 需要 %d 个类型参数", base, arity)
	}
	for _, s := range args {
		child := t
		child.text = s
		p.validatePattern(child, d)
	}
}

// emitTypeDefinition is the single type-level C header generator shared by
// source checking and restored checked programs.
func emitTypeDefinition(h *strings.Builder, name string, d *decl, managed map[string]bool) error {
	c := ctype(name)
	if container(name) {
		base, args := splitType(name)
		if base == "List" && len(args) != 1 || base == "Map" && len(args) != 2 || base != "List" && base != "Map" {
			return fmt.Errorf("无效集合类型 %s", name)
		}
		key, body := "", listC
		if base == "Map" {
			if !primitive(args[0]) {
				return fmt.Errorf("Map 键必须是 int、bool 或 String")
			}
			key, body = ctype(args[0]), mapC
		}
		h.WriteString(strings.NewReplacer("@K", key, "@V", ctype(args[len(args)-1]), "@C", c).Replace(body))
		return nil
	}
	if d == nil {
		return fmt.Errorf("缺少类型 %s 的类声明", name)
	}
	fmt.Fprintln(h, "typedef struct {")
	for _, b := range d.fields {
		fmt.Fprintf(h, "%s f_%s;\n", ctype(b.typ.text), b.name.text)
	}
	fmt.Fprintf(h, "} %s;\ntypedef struct {size_t refs; %s item;} box_%s;\n", c, c, c)
	fmt.Fprintf(h, "static %s keep_%s(%s v){\n", c, c, c)
	for _, b := range d.fields {
		if managed[b.typ.text] {
			fmt.Fprintf(h, "keep_%s(v.f_%s);\n", ctype(b.typ.text), b.name.text)
		}
	}
	fmt.Fprintln(h, "return v;}")
	fmt.Fprintf(h, "static void drop_%s(void *ptr){\n", c)
	for _, b := range d.fields {
		if managed[b.typ.text] {
			fmt.Fprintf(h, "drop_%s(&((%s*)ptr)->f_%s);\n", ctype(b.typ.text), c, b.name.text)
		}
	}
	fmt.Fprintln(h, "}")
	fmt.Fprintf(h, "static void release_%s(void *ptr){drop_%s(&((box_%s*)ptr)->item);}\n", c, c, c)
	return nil
}

func (p *parser) valid(t token) {
	// Log requests even when a preceding function already defined this type.
	if p.recording != nil && p.depth == 0 && !primitive(t.text) && !arrayType(t.text) {
		p.recording.actions = append(p.recording.actions, bodyAction{at: t})
	}
	name := t.text
	if primitive(name) || arrayType(name) || p.defined[name] {
		return
	}
	if len(name) > 2048 || p.depth > 64 || len(p.defined) > 2048 {
		t.fail("类型展开过深或过多")
	}
	if p.defining[name] {
		t.fail("值类型 %s 循环嵌套", name)
	}
	p.validatePattern(t, &decl{})
	p.defining[name] = true
	p.depth++
	defer func() { delete(p.defining, name); p.depth-- }()
	base, args := splitType(name)
	for _, s := range args {
		a := t
		a.text = s
		p.valid(a)
	}
	if container(name) {
		if base == "Map" && !primitive(args[0]) {
			t.fail("Map 键必须是 int、bool 或 String")
		}
		p.definedOrder = append(p.definedOrder, name)
		if err := emitTypeDefinition(&p.header, name, nil, p.managed); err != nil {
			t.fail("%v", err)
		}
		p.managed[name] = true
	} else {
		template := p.classes[base]
		var d *decl
		if len(template.params) == 0 {
			d = template
		} else {
			d = template.concrete(args)
			p.modules.inherit(d, template)
		}
		for _, b := range d.fields {
			p.valid(b.typ)
			if p.managed[b.typ.text] {
				p.managed[name] = true
			}
		}
		p.classes[name] = d
		p.definedOrder = append(p.definedOrder, name)
		if err := emitTypeDefinition(&p.header, name, d, p.managed); err != nil {
			t.fail("%v", err)
		}
	}
	p.defined[name] = true
}
func (p *parser) declare(d *decl) {
	if d.ret.text != "void" {
		p.valid(d.ret)
	}
	for _, b := range d.fields {
		p.valid(b.typ)
		if b.mut && primitive(b.typ.text) {
			b.typ.fail("mut 仅用于类、容器和数组参数")
		}
	}
	p.declared = append(p.declared, d)
	if d.start != nativeBody {
		p.queue = append(p.queue, d)
	}
}
func infer(t token, pattern, actual string, env map[string]string) {
	if bound, ok := env[pattern]; ok {
		if arrayType(actual) {
			t.fail("泛型不能持有数组借用")
		}
		if bound != "" && bound != actual {
			t.fail("类型参数 %s 冲突，得到 %s 和 %s", pattern, bound, actual)
		}
		env[pattern] = actual
		return
	}
	a, x := splitType(pattern)
	b, y := splitType(actual)
	if a != b || len(x) != len(y) {
		t.fail("需要 %s，得到 %s", pattern, actual)
	}
	for i, k := range x {
		infer(t, k, y[i], env)
	}
}
func (p *parser) specialize(t token, d *decl, env map[string]string) *decl {
	if len(d.params) == 0 {
		return d
	}
	// specialize replays its own nested type requests.
	if entry := p.recording; entry != nil {
		action := bodyAction{at: t, template: d.name.text}
		for _, param := range d.params {
			action.args = append(action.args, env[param])
		}
		entry.actions = append(entry.actions, action)
		p.recording = nil
		defer func() { p.recording = entry }()
	}
	var args []string
	for _, k := range d.params {
		if env[k] == "" {
			t.fail("无法推断类型参数 %s", k)
		}
		arg := t
		arg.text = env[k]
		p.valid(arg)
		args = append(args, env[k])
	}
	name := joinType(d.name.text, args)
	if len(name) > 2048 || len(p.instances) > 1024 {
		t.fail("泛型实例展开过多")
	}
	if d.start == 0 {
		t.text = name
		p.valid(t)
		return p.classes[name]
	}
	if prev := p.instances[name]; prev != nil {
		return prev
	}
	inst := d.concrete(args)
	p.modules.inherit(inst, d)
	p.instances[name] = inst
	p.funcs[name] = inst // Resolve concrete IR calls by their full names.
	p.declare(inst)
	return inst
}
