package main

import (
	"fmt"
	"strings"
	"text/scanner"
)

type token struct {
	text string
	kind rune
	pos  scanner.Position
}
type diagnostic string

func (e diagnostic) Error() string { return string(e) }
func (t token) fail(msg string, args ...any) {
	panic(diagnostic(t.pos.String() + ": " + fmt.Sprintf(msg, args...)))
}
func lex(path, src string) []token {
	var s scanner.Scanner
	s.Init(strings.NewReader(src))
	s.Filename = path
	s.Mode = scanner.ScanIdents | scanner.ScanStrings | scanner.ScanComments | scanner.SkipComments
	s.Error = func(s *scanner.Scanner, msg string) {
		p := s.Position
		if !p.IsValid() {
			p = s.Pos()
		}
		panic(diagnostic(p.String() + ": " + msg))
	}
	var ts []token
	for {
		k := s.Scan()
		t := token{s.TokenText(), k, s.Position}
		if k >= '0' && k <= '9' {
			for s.Peek() >= '0' && s.Peek() <= '9' {
				s.Next()
			}
			t.text = src[t.pos.Offset:s.Pos().Offset]
			t.kind = scanner.Int
		} else if k > 0 {
			switch t.text + string(s.Peek()) {
			case "==", "!=", "<=", ">=", "&&", "||":
				t.text += string(s.Next())
			}
		}
		ts = append(ts, t)
		if k == scanner.EOF {
			return ts
		}
	}
}

type binding struct {
	typ, name token
	mut       bool
}

// start is zero for classes, nativeBody for embedded C, or the first body token.
const nativeBody = -1

// declCategory explicitly records the backend-visible declaration kind. It is
// separate from start, which is a source token position used only while
// parsing and checking source functions.
type declCategory string

const (
	declCategoryClass    declCategory = "class"
	declCategoryFunction declCategory = "function"
	declCategoryNative   declCategory = "native"
)

type decl struct {
	name, ret token
	fields    []binding
	start     int
	params    []string
	env       map[string]string
	category  declCategory
}
type parser struct {
	recording                  *functionEntry
	ir                         *functionIR
	modules                    *moduleSet
	declared                   []*decl
	irs                        map[string]*functionIR
	irList                     []*functionIR
	ts                         []token
	i, id                      int
	classes, funcs             map[string]*decl
	order                      []*decl
	scopes                     []map[string]value
	ret                        string
	loans                      []loan
	drops                      []int
	pending, depth             int
	header                     strings.Builder
	defined, defining, managed map[string]bool
	definedOrder               []string
	queue                      []*decl
	instances                  map[string]*decl
	subst                      map[string]string
	strings.Builder
}

func (p *parser) peek() token { return p.ts[p.i] }
func (p *parser) next() token {
	t := p.peek()
	if t.kind == scanner.EOF {
		t.fail("意外到达文件末尾")
	}
	p.i++
	return t
}
func (p *parser) eat(s string) bool {
	if p.peek().text != s {
		return false
	}
	p.next()
	return true
}
func (p *parser) need(s string) {
	if !p.eat(s) {
		p.peek().fail("需要 %q，得到 %q", s, p.peek().text)
	}
}
func (p *parser) name() token {
	t := p.next()
	if t.kind != scanner.Ident {
		t.fail("需要标识符，得到 %q", t.text)
	}
	switch t.text {
	case "if", "else", "while", "return", "true", "false", "class", "byte", "int", "String", "bool", "void", "println", "mut", "shared", "new", "import", "List", "Map":
		t.fail("保留字 %s 不能用作名称", t.text)
	}
	return t
}
func (p *parser) emit(f string, a ...any) {
	if p.ir != nil {
		p.peek().fail("内部错误：IR 中出现 C 输出")
	}
	fmt.Fprintf(&p.Builder, f+"\n", a...)
}
func primitive(s string) bool { return s == "int" || s == "bool" || s == "String" }

func (p *parser) readBinding(class bool, seen map[string]bool) binding {
	mut := !class && p.eat("mut")
	typ := p.readType()
	if !class && (typ.text == "byte" || typ.text == "int") && p.eat("[") {
		p.need("]")
		typ.text += "[]"
	}
	b := binding{typ, p.name(), mut}
	if seen[b.name.text] {
		b.name.fail("重复名称 %s", b.name.text)
	}
	seen[b.name.text] = true
	return b
}

func (p *parser) readParameters(seen map[string]bool) []binding {
	p.need("(")
	var fields []binding
	if !p.eat(")") {
		for {
			fields = append(fields, p.readBinding(false, seen))
			if p.eat(")") {
				break
			}
			p.need(",")
		}
	}
	return fields
}

func (p *parser) collect() {
	p.ensureMainModule()
	for p.i < len(p.ts)-1 {
		if p.peek().kind == scanner.EOF {
			p.i++
			continue
		}
		owner := p.modules.moduleAt(p.i)
		if owner == nil {
			p.peek().fail("内部错误：声明不属于任何模块")
		}
		d := new(decl)
		class := p.eat("class")
		if class {
			d.category = declCategoryClass
		} else {
			d.category = declCategoryFunction
			d.ret = p.readType()
		}
		d.name = p.name()
		n := d.name.text
		if n == "main" && owner.ID != "main" {
			d.name.fail("入口 main 只能定义在入口文件中")
		}
		if p.classes[n] != nil || p.funcs[n] != nil {
			d.name.fail("重复定义 %s", n)
		}
		seen := map[string]bool{}
		if p.eat("<") {
			for {
				param := p.name()
				if seen[param.text] {
					param.fail("重复类型参数 %s", param.text)
				}
				seen[param.text] = true
				d.params = append(d.params, param.text)
				if p.eat(">") {
					break
				}
				p.need(",")
			}
		}
		if class {
			p.need("{")
			for !p.eat("}") {
				d.fields = append(d.fields, p.readBinding(true, seen))
				p.need(";")
			}
			if len(d.fields) == 0 {
				d.name.fail("class 至少需要一个字段")
			}
			p.classes[n] = d
			p.modules.recordDecl(d, owner)
		} else {
			d.fields = p.readParameters(seen)
			if owner.Kind == moduleStandard && p.eat(";") {
				d.start = nativeBody
				d.category = declCategoryNative
				p.funcs[n] = d
				p.modules.recordDecl(d, owner)
				p.order = append(p.order, d)
				continue
			}
			p.need("{")
			d.start = p.i
			for depth := 1; depth > 0; {
				switch p.next().text {
				case "{":
					depth++
				case "}":
					depth--
				}
			}
			p.funcs[n] = d
			p.modules.recordDecl(d, owner)
		}
		p.order = append(p.order, d)
	}
}
func (d *decl) signature() string {
	var args []string
	for _, b := range d.fields {
		typ := ctype(b.typ.text)
		if !arrayType(b.typ.text) && !primitive(b.typ.text) {
			typ += " *"
			if !b.mut {
				typ = "const " + typ
			}
		}
		args = append(args, typ+" v_"+b.name.text)
	}
	if d.start == nativeBody {
		args = append(args, "int line")
	}
	if len(args) == 0 {
		args = []string{"void"}
	}
	return "static " + ctype(d.ret.text) + " " + functionName(d.name.text) + "(" + strings.Join(args, ", ") + ")"
}

type outputMode int

const (
	outputC outputMode = iota
	outputIR
	legacyC // Differential tests only.
)

func compile(path, src string) (string, error) { return translate(path, src, outputC) }
func translate(path, src string, mode outputMode) (string, error) {
	out, _, err := translateWithModules(path, src, mode)
	return out, err
}

func translateWithModules(path, src string, mode outputMode) (out string, modules *moduleSet, err error) {
	return translateWithFrontendHook(path, src, mode, nil)
}

// translateWithFrontendHook shares the real frontend loading path. The
// optional hook runs after p.imports and before p.collect, so callers can
// observe the loaded module table without parsing again or computing unused
// digests during ordinary compilation.
func translateWithFrontendHook(path, src string, mode outputMode, afterImports func(*moduleSet) error) (out string, modules *moduleSet, err error) {
	out, modules, _, err = translateWithContext(path, src, mode, DefaultBuildContext(), DefaultGlobalResources(), afterImports)
	return out, modules, err
}

// translateWithContext is the shared production translation path with explicit
// key inputs. It performs the complete frontend check, then requests output
// from the checked program boundary. Ordinary compilation never encodes or
// decodes the program.
func translateWithContext(path, src string, mode outputMode, context BuildContext, resources GlobalResources, afterImports func(*moduleSet) error) (out string, modules *moduleSet, snapshot *Snapshot, err error) {
	p, snapshot, modules, err := runFrontend(path, src, context, resources, afterImports, mode == legacyC)
	if err != nil {
		return "", modules, snapshot, err
	}
	if mode == legacyC {
		// The old generator keeps every declared function for differential tests.
		for _, d := range p.declared {
			fmt.Fprintln(&p.header, d.signature()+";")
		}
		p.emit("int main(void){ fn_main(); verify_empty(); return 0; }")
		native, err := p.nativeCode(nil)
		if err != nil {
			return "", modules, snapshot, err
		}
		return runtimeC + stringsC + p.header.String() + native + p.String(), modules, snapshot, nil
	}
	program, err := captureCheckedProgram(p, snapshot.CheckKey())
	if err != nil {
		return "", modules, snapshot, err
	}
	switch mode {
	case outputIR:
		out, err = program.IR()
	case outputC:
		out, err = program.C()
	}
	if err != nil {
		return "", modules, snapshot, err
	}
	return out, modules, snapshot, nil
}

// runFrontend performs source loading, declaration collection, type checking,
// generic instantiation and (unless legacy) verification of every IR function.
// It does not generate IR/C text.
func runFrontend(path, src string, context BuildContext, resources GlobalResources, afterImports func(*moduleSet) error, legacy bool) (p *parser, snapshot *Snapshot, modules *moduleSet, err error) {
	return runFrontendIncremental(path, src, context, resources, afterImports, legacy, nil)
}

func runFrontendIncremental(path, src string, context BuildContext, resources GlobalResources, afterImports func(*moduleSet) error, legacy bool, inc *incrementalCheck) (p *parser, snapshot *Snapshot, modules *moduleSet, err error) {
	defer func() {
		if x := recover(); x != nil {
			if e, ok := x.(diagnostic); ok {
				err = e
			} else {
				panic(x)
			}
		}
	}()
	p = &parser{ts: lex(path, src), classes: map[string]*decl{}, funcs: map[string]*decl{}}
	p.startModules(path, src)
	modules = p.modules
	p.imports()
	if afterImports != nil {
		if e := afterImports(modules); e != nil {
			return nil, nil, modules, e
		}
	}
	snapshot, err = BuildSnapshot(modules, context, resources)
	if err != nil {
		return nil, nil, modules, err
	}
	p.collect()
	main := p.funcs["main"]
	if main == nil || main.ret.text != "void" || len(main.fields) != 0 {
		p.peek().fail("入口应为 void main()")
	}
	if len(main.params) > 0 {
		main.name.fail("入口不能是泛型函数")
	}
	p.defined = map[string]bool{}
	p.defining = map[string]bool{}
	p.managed = map[string]bool{"String": true}
	p.instances = map[string]*decl{}
	for _, d := range p.order {
		if d.start != 0 && d.ret.text != "void" {
			p.validatePattern(d.ret, d)
		}
		for _, b := range d.fields {
			p.validatePattern(b.typ, d)
		}
		if len(d.params) > 0 {
			continue
		}
		if d.start == 0 {
			p.valid(d.name)
		} else {
			p.declare(d)
		}
	}
	p.irs = map[string]*functionIR{}
	for i := 0; i < len(p.queue); i++ {
		d := p.queue[i]
		p.id = 0
		if !legacy {
			f := &functionIR{decl: d, classes: p.classes, managed: p.managed}
			reused := inc != nil && inc.restore(p, f, snapshot)
			if !reused {
				p.ir = f
				p.function(d)
				p.ir = nil
				p.recording = nil
			}
			if e := f.verify(p.funcs); e != nil {
				return nil, snapshot, modules, e
			}
			p.irs[d.name.text] = f
			p.irList = append(p.irList, f)
		} else {
			p.function(d)
		}
	}
	return p, snapshot, modules, nil
}

// CheckProgram runs one complete successful frontend check and returns its
// structured, serializable result. It does not encode or decode unless the
// caller invokes Encode or RestoreCheckedProgram.
func CheckProgram(path, src string, context BuildContext, resources GlobalResources) (*CheckedProgram, error) {
	p, snapshot, _, err := runFrontend(path, src, context, resources, nil, false)
	if err != nil {
		return nil, err
	}
	return captureCheckedProgram(p, snapshot.CheckKey())
}
