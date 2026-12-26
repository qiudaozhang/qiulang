package main

import (
	"fmt"
	"strings"
	"text/scanner"
)

// @ cannot occur in a source identifier, including a class named index.
const irIndexType = "@index"

// IR uses named slots. Each operation executes in source order.
// Branches and loops delimit lexical scopes, including short-circuit operands.
type instruction struct {
	pos                         scanner.Position
	op, dst, typ, callee, field string
	args                        []string
}
type functionIR struct {
	decl    *decl
	classes map[string]*decl
	managed map[string]bool
	code    []instruction
}

func scalar(t string) bool { return t == "int" || t == "bool" }

// callable validates a function signature, accepting both IR bodies and
// native declarations. Classes have start == 0 and are not callable here.
func (f *functionIR) callable(d *decl) bool {
	if d == nil || (d.start <= 0 && d.start != nativeBody) || len(d.params) != len(d.env) {
		return false
	}
	valid := func(t string) bool { return primitive(t) || f.aggregate(t) }
	if d.ret.text != "void" && !valid(d.ret.text) {
		return false
	}
	for _, b := range d.fields {
		if !arrayType(b.typ.text) && (!valid(b.typ.text) || primitive(b.typ.text) && b.mut) {
			return false
		}
	}
	return true
}

// signature is for functions that own an IR body; native declarations are
// call targets only and must never be verified as ordinary IR functions.
func (f *functionIR) signature(d *decl) bool {
	return d != nil && d.start > 0 && f.callable(d)
}

func (f *functionIR) aggregate(t string) bool {
	return f.classes[t] != nil || container(t) && f.managed[t]
}

func (p *parser) record(t token, op, dst, typ string, args ...string) {
	p.ir.code = append(p.ir.code, instruction{pos: t.pos, op: op, dst: dst, typ: typ, args: args})
}
func (p *parser) result(t token, op, typ string, args ...string) value {
	dst := ""
	if typ != "void" {
		p.id++
		dst = fmt.Sprintf("t%d", p.id)
	}
	p.record(t, op, dst, typ, args...)
	if p.ir.temporary(op, typ) {
		p.pending++
	}
	return value{typ: typ, code: dst}
}

// Field projections borrow their root. Owned expression results live until temp.drop.
func (f *functionIR) temporary(op, typ string) bool {
	if op == "class.field" {
		return false
	}
	if f.managed[typ] && typ != "String" {
		return strings.HasPrefix(op, "collection.") || op == "class.new" || op == "class.copy" || op == "call"
	}
	return typ == "String" && op != "string.literal" && op != "string.local.retain" && op != "string.return.retain"
}

func (f *functionIR) dump(out *strings.Builder) {
	d := f.decl
	fmt.Fprintf(out, "func %s(", d.name.text)
	for i, b := range d.fields {
		if i > 0 {
			out.WriteString(", ")
		}
		if !primitive(b.typ.text) {
			if b.mut {
				out.WriteString("mut ")
			} else {
				out.WriteString("borrow ")
			}
		}
		fmt.Fprintf(out, "v_%s: %s", b.name.text, b.typ.text)
	}
	fmt.Fprintf(out, ") -> %s  @%s\n", d.ret.text, d.name.pos)
	depth := 1
	for _, x := range f.code {
		if x.op == "else" || x.op == "end" {
			depth--
		}
		out.WriteString(strings.Repeat("  ", depth))
		if x.dst != "" {
			fmt.Fprintf(out, "%s: %s = ", x.dst, x.typ)
		}
		out.WriteString(x.op)
		if x.callee != "" {
			out.WriteString(" " + x.callee)
		}
		if x.field != "" {
			out.WriteString(" ." + x.field)
		}
		for _, a := range x.args {
			out.WriteString(" " + a)
		}
		fmt.Fprintf(out, "  @%d:%d\n", x.pos.Line, x.pos.Column)
		switch x.op {
		case "if", "unless", "else", "loop":
			depth++
		}
	}
	out.WriteString("endfunc\n")
}
