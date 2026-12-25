package main

import (
	"cmp"
	"crypto/sha256"
	"fmt"
	"slices"
)

// SymbolID uses the full internal name, including specialization arguments.
// Concrete collection layouts are synthetic symbols of runtime.collections.
type SymbolID struct{ Module, Name string }

func compareSymbol(a, b SymbolID) int {
	if c := cmp.Compare(a.Module, b.Module); c != 0 {
		return c
	}
	return cmp.Compare(a.Name, b.Name)
}

type SymbolDependencyKind string

const (
	symbolLayout   SymbolDependencyKind = "layout" // part of the signature or layout
	symbolTemplate SymbolDependencyKind = "template"
	symbolValue    SymbolDependencyKind = "value" // type used inside a body
	symbolCall     SymbolDependencyKind = "call"
	symbolCallback SymbolDependencyKind = "callback"
)

type SymbolDependency struct {
	From, To SymbolID
	Kind     SymbolDependencyKind
}

func (d SymbolDependency) inSignature() bool {
	return d.Kind == symbolLayout || d.Kind == symbolTemplate
}

type symbolDigests struct{ signature, body keyDigest }

// SymbolSnapshot describes checked semantics, not source positions or output
// ordering. Only the complete CheckKey can authorize restoring a program.
type SymbolSnapshot struct {
	symbols   map[SymbolID]symbolDigests
	edges     []SymbolDependency
	resources map[string]keyDigest
}

func (s *SymbolSnapshot) Dependencies() []SymbolDependency {
	return slices.Clone(s.edges)
}

// BuildSymbolSnapshot runs on demand, equally for fresh and restored results.
func BuildSymbolSnapshot(p *CheckedProgram, context BuildContext, resources GlobalResources) (*SymbolSnapshot, error) {
	if p == nil || p.modules == nil {
		return nil, fmt.Errorf("符号分析缺少检查结果")
	}
	input, err := BuildSnapshot(p.modules, context, resources)
	if err != nil {
		return nil, err
	}
	if input.CheckKey() != p.checkKey {
		return nil, fmt.Errorf("符号分析输入与检查结果不匹配")
	}
	reachable, err := reachableIR("main", p.funcs, p.irs, resources.Callbacks)
	if err != nil {
		return nil, err
	}
	native, err := neededNativeModules(p.modules, p.declared, reachable)
	if err != nil {
		return nil, err
	}

	s := &SymbolSnapshot{symbols: make(map[SymbolID]symbolDigests), resources: make(map[string]keyDigest)}
	for id := range native {
		s.resources["header:"+id] = moduleHeaderDigest(p.modules.Module(id))
	}
	// Type helpers are emitted even for containers used only in dead functions.
	used := map[string]bool{"runtimeC": true, "stringsC": true}
	ids := make(map[string]SymbolID)
	for _, m := range p.modules.OrderedModules() {
		for _, d := range m.Decls {
			ids[d.name.text] = SymbolID{m.ID, d.name.text}
		}
	}
	for _, name := range p.definedOrder {
		if !container(name) {
			continue
		}
		ids[name] = SymbolID{"runtime.collections", name}
		base, _ := splitType(name)
		if base == "List" {
			used["listC"] = true
		} else {
			used["mapC"] = true
		}
	}
	for name := range used {
		var group GlobalResources
		for _, r := range resources.Runtime {
			if r.Name == name {
				group.Runtime = append(group.Runtime, r)
			}
		}
		s.resources[name] = canonicalizeResources(group).digest
	}

	nodes := make([]SymbolID, 0, len(ids))
	for _, id := range ids {
		nodes = append(nodes, id)
	}
	slices.SortFunc(nodes, compareSymbol)
	for _, id := range nodes {
		d := p.classes[id.Name]
		if d == nil {
			d = p.funcs[id.Name]
		}
		var callbacks []string
		if reachable[id.Name] {
			callbacks = resources.Callbacks[id.Name]
		}
		s.recordSymbol(id, d, p, ids, input.contextDigest, callbacks)
	}
	return s, nil
}

func (s *SymbolSnapshot) recordSymbol(id SymbolID, d *decl, p *CheckedProgram, ids map[string]SymbolID, context keyDigest, callbacks []string) {
	var sig, body canonicalEncoder
	sig.str("qiu.symbol.signature.v1")
	sig.digest(context)
	sig.boolean(p.managed[id.Name])
	body.str("qiu.symbol.body.v1")
	refs := make(map[SymbolDependency]bool)
	add := func(name string, kind SymbolDependencyKind) {
		refs[SymbolDependency{id, ids[name], kind}] = true
	}
	// An open pattern such as Result<T> refers to the template, never
	// to an unrelated specialization whose argument happens to be named T.
	open := d != nil && len(d.params) > 0 && len(d.env) == 0
	var useType func(string, SymbolDependencyKind)
	useType = func(name string, kind SymbolDependencyKind) {
		if open {
			if slices.Contains(d.params, name) {
				return
			}
			base, args := splitType(name)
			if p.classes[base] != nil {
				add(base, kind)
			}
			for _, arg := range args {
				useType(arg, kind)
			}
		} else if p.classes[name] != nil || container(name) {
			add(name, kind)
		}
	}

	if container(id.Name) {
		base, args := splitType(id.Name)
		sig.str(base)
		sig.count(len(args))
		for _, arg := range args {
			sig.str(arg)
			useType(arg, symbolLayout)
		}
	} else {
		sig.str(string(d.category))
		sig.str(d.ret.text)
		useType(d.ret.text, symbolLayout)
		if len(d.env) > 0 {
			base, _ := splitType(id.Name)
			add(base, symbolTemplate)
		}
		sig.count(len(d.params))
		for _, param := range d.params {
			sig.str(param)
			sig.str(d.env[param])
			useType(d.env[param], symbolLayout)
		}
		sig.count(len(d.fields))
		for _, b := range d.fields {
			sig.str(b.name.text)
			sig.str(b.typ.text)
			sig.boolean(b.mut)
			useType(b.typ.text, symbolLayout)
		}
	}
	f := p.irs[id.Name]
	body.boolean(f != nil)
	if f != nil {
		body.count(len(f.code))
		for _, x := range f.code {
			body.str(x.op)
			body.str(x.dst)
			body.str(x.typ)
			body.str(x.callee)
			body.str(x.field)
			body.count(len(x.args))
			for _, a := range x.args {
				body.str(a)
			}
			// checked.index produces an internal slot, even if a user
			// class happens to be named "index".
			if x.op != "checked.index" && x.op != "checked.byte" {
				useType(x.typ, symbolValue)
			}
			if x.op == "call" {
				add(x.callee, symbolCall)
			}
		}
	}
	for _, name := range callbacks {
		add(name, symbolCallback)
	}
	start := len(s.edges)
	for edge := range refs {
		s.edges = append(s.edges, edge)
	}
	edges := s.edges[start:]
	slices.SortFunc(edges, func(a, b SymbolDependency) int {
		if c := compareSymbol(a.To, b.To); c != 0 {
			return c
		}
		return cmp.Compare(a.Kind, b.Kind)
	})
	// Include binding identity: a name can move to another module.
	for _, edge := range edges {
		e := &body
		if edge.inSignature() {
			e = &sig
		}
		e.str(string(edge.Kind))
		e.str(edge.To.Module)
		e.str(edge.To.Name)
	}
	s.symbols[id] = symbolDigests{sha256.Sum256(sig.buf), sha256.Sum256(body.buf)}
}

type SymbolPlan struct {
	Added, Removed, Changed []SymbolID
	Affected                []SymbolID // includes direct changes and dependent symbols
	Modules                 []string   // owners of affected symbols
	ChangedResources        []string   // independent C inputs
}

// DiffSymbols follows signature changes through layouts and specializations.
// A call or local use affects the consumer's body only. There is no inlining.
// Use both graphs so removed references and symbols participate as well.
func DiffSymbols(previous, current *SymbolSnapshot) SymbolPlan {
	if previous == nil {
		previous = &SymbolSnapshot{}
	}
	if current == nil {
		current = &SymbolSnapshot{}
	}
	var plan SymbolPlan
	var queue []SymbolID
	affected := map[SymbolID]bool{}
	signature := map[SymbolID]bool{}
	mark := func(id SymbolID, propagate bool) {
		affected[id] = true
		if propagate && !signature[id] {
			signature[id] = true
			queue = append(queue, id)
		}
	}
	for id, before := range previous.symbols {
		after, ok := current.symbols[id]
		if !ok {
			plan.Removed = append(plan.Removed, id)
			mark(id, true)
		} else if before != after {
			plan.Changed = append(plan.Changed, id)
			mark(id, before.signature != after.signature)
		}
	}
	for id := range current.symbols {
		if _, ok := previous.symbols[id]; !ok {
			plan.Added = append(plan.Added, id)
			mark(id, true)
		}
	}
	reverse := map[SymbolID][]SymbolDependency{}
	for _, s := range []*SymbolSnapshot{previous, current} {
		for _, e := range s.edges {
			reverse[e.To] = append(reverse[e.To], e)
		}
	}
	for i := 0; i < len(queue); i++ {
		for _, e := range reverse[queue[i]] {
			mark(e.From, e.inSignature())
		}
	}
	modules := map[string]bool{}
	for id := range affected {
		plan.Affected = append(plan.Affected, id)
		modules[id.Module] = true
	}
	for m := range modules {
		plan.Modules = append(plan.Modules, m)
	}
	for name, old := range previous.resources {
		if next, ok := current.resources[name]; !ok || next != old {
			plan.ChangedResources = append(plan.ChangedResources, name)
		}
	}
	for name := range current.resources {
		if _, ok := previous.resources[name]; !ok {
			plan.ChangedResources = append(plan.ChangedResources, name)
		}
	}
	for _, list := range [][]SymbolID{plan.Added, plan.Removed, plan.Changed, plan.Affected} {
		slices.SortFunc(list, compareSymbol)
	}
	slices.Sort(plan.Modules)
	slices.Sort(plan.ChangedResources)
	return plan
}
