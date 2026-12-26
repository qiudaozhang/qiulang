package main

import (
	"fmt"
	"sort"
	"strings"
)

// CheckedProgram is the parser-independent result of one successful complete
// frontend check. It owns structured declarations, types, verified function IR
// and ordering indexes, but no source token stream, generated C header or
// output buffer. Ordinary compilation and restored programs share its output
// methods.
type CheckedProgram struct {
	checkKey     CheckKey
	modules      *moduleSet
	order        []*decl
	declared     []*decl
	irList       []*functionIR
	irs          map[string]*functionIR
	classes      map[string]*decl
	funcs        map[string]*decl
	instances    map[string]*decl
	managed      map[string]bool
	definedOrder []string
}

// CheckKey returns the complete-check input key bound to this result.
func (p *CheckedProgram) CheckKey() CheckKey {
	if p == nil {
		return CheckKey{}
	}
	return p.checkKey
}

func captureCheckedProgram(p *parser, checkKey CheckKey) (*CheckedProgram, error) {
	if p == nil || p.modules == nil {
		return nil, fmt.Errorf("检查结果缺少模块环境")
	}
	managed := make(map[string]bool, len(p.managed))
	for k, v := range p.managed {
		managed[k] = v
	}
	classes := make(map[string]*decl, len(p.classes))
	for k, v := range p.classes {
		classes[k] = v
	}
	funcs := make(map[string]*decl, len(p.funcs))
	for k, v := range p.funcs {
		funcs[k] = v
	}
	instances := make(map[string]*decl, len(p.instances))
	for k, v := range p.instances {
		instances[k] = v
	}
	irs := make(map[string]*functionIR, len(p.irs))
	for k, v := range p.irs {
		irs[k] = v
	}
	irList := append([]*functionIR(nil), p.irList...)
	for _, f := range irList {
		f.classes = classes
		f.managed = managed
	}
	return &CheckedProgram{
		checkKey:     checkKey,
		modules:      p.modules,
		order:        append([]*decl(nil), p.order...),
		declared:     append([]*decl(nil), p.declared...),
		irList:       irList,
		irs:          irs,
		classes:      classes,
		funcs:        funcs,
		instances:    instances,
		managed:      managed,
		definedOrder: append([]string(nil), p.definedOrder...),
	}, nil
}

// IR returns the deterministic IR dump for this checked program. Each call uses
// its own temporary buffer and does not mutate the program.
func (p *CheckedProgram) IR() (string, error) {
	if p == nil || p.modules == nil {
		return "", fmt.Errorf("检查结果缺少模块环境")
	}
	var dump strings.Builder
	for _, d := range p.order {
		if d != nil && d.category == declCategoryNative {
			fmt.Fprintf(&dump, "native %s  @%s\n", d.name.text, d.name.pos)
		}
	}
	for _, f := range p.irList {
		if f == nil || f.decl == nil {
			return "", fmt.Errorf("检查结果缺少 IR 函数声明")
		}
		f.dump(&dump)
	}
	return dump.String(), nil
}

// C returns the deterministic C source for this checked program. Reachability
// is recomputed from verified IR and the current native callback table; type
// definitions are regenerated from the structured type order. Each call uses
// independent temporary buffers.
func (p *CheckedProgram) C() (string, error) {
	if p == nil || p.modules == nil {
		return "", fmt.Errorf("检查结果缺少模块环境")
	}
	reachable, err := reachableIR("main", p.funcs, p.irs, nativeCallbacks)
	if err != nil {
		return "", err
	}
	var header strings.Builder
	for _, name := range p.definedOrder {
		if err := emitTypeDefinition(&header, name, p.classes[name], p.managed); err != nil {
			return "", err
		}
	}
	for _, d := range p.declared {
		if d != nil && d.category != declCategoryNative && reachable[d.name.text] {
			fmt.Fprintln(&header, d.signature()+";")
		}
	}
	native, err := emitNativeCode(p.modules, p.declared, reachable)
	if err != nil {
		return "", err
	}
	var body strings.Builder
	out := &irOutput{out: &body, funcs: p.funcs, managed: p.managed}
	for _, f := range p.irList {
		if f != nil && f.decl != nil && reachable[f.decl.name.text] {
			f.emitC(out)
		}
	}
	body.WriteString(cEntry(p.modules, reachable))
	return runtimeC + stringsC + header.String() + native + body.String(), nil
}

type checkedEnvironment struct {
	modules *moduleSet
	tokens  []token
}

// loadCheckedEnvironment loads only the current input and embedded module
// table through lex and imports, stopping before declaration collection.
func loadCheckedEnvironment(path, src string) (env *checkedEnvironment, err error) {
	var p *parser
	defer func() {
		if x := recover(); x != nil {
			if e, ok := x.(diagnostic); ok {
				if p != nil {
					e.attach(p.modules)
				}
				err = e
			} else {
				panic(x)
			}
		}
	}()
	p = &parser{ts: lex(path, src), classes: map[string]*decl{}, funcs: map[string]*decl{}}
	p.startModules(path, src)
	p.imports()
	return &checkedEnvironment{modules: p.modules, tokens: p.ts}, nil
}

func cloneModuleEnvironment(src *moduleSet) *moduleSet {
	dst := newModuleSet()
	if src == nil {
		return dst
	}
	for _, m := range src.OrderedModules() {
		if m == nil {
			continue
		}
		clone := *m
		clone.Decls = nil
		dst.add(&clone)
	}
	for _, dep := range src.AllDependencies() {
		dst.addDependency(dep.From, dep.To, dep.Kind)
	}
	return dst
}

func sortedDeclNames(m map[string]*decl) []string {
	names := make([]string, 0, len(m))
	for name := range m {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
