package main

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

type irScope struct {
	kind                   string
	guards                 int
	names, temps           []string
	returned, thenReturned bool
}
type slot struct {
	typ        string
	root       string // storage shared by every projection of a class value
	writable   bool
	owned      bool
	shared     bool   // borrowed item of a shared box
	array      string // provenance of a checked index
	generation int
	depth      int // an index checked outside a loop cannot be reused in its body
}

func (f *functionIR) verify(funcs map[string]*decl) error {
	d := f.decl
	if !f.signature(d) {
		return fmt.Errorf("%s: invalid IR signature", d.name.pos)
	}
	slots := map[string]slot{}
	var params []string
	for _, b := range d.fields {
		if b.typ.text == "String" {
			params = append(params, "v_"+b.name.text)
		}
		slots["v_"+b.name.text] = slot{typ: b.typ.text, writable: b.mut || primitive(b.typ.text)}
	}
	stack := []irScope{{kind: "function"}}
	// A run of drops must immediately precede a scope exit or a return.
	// Returns unwind all scopes on that path, leaving the sibling branch intact.
	drops, temps := 0, 0
	// A retained local, shared box or return value must be secured before any
	// fallible instruction. A taken byte buffer cannot be touched again here.
	var local, sharedLocal, ret, taken string
	for _, x := range f.code {
		scope := &stack[len(stack)-1]
		bad := func() error { return fmt.Errorf("%s: invalid IR %s in %s", x.pos, x.op, d.name.text) }
		if (x.op == "class.field") != (x.field != "") || !x.pos.IsValid() || x.pos.Column < 1 || (scope.returned && x.op != "end" && x.op != "else") || (x.op != "call" && x.callee != "") {
			return bad()
		}
		a := x.args
		for _, name := range a {
			if root := slots[name].root; root != "" && slots[root].typ == "" {
				return bad()
			}
		}
		match := func(types ...string) bool {
			if len(a) != len(types) {
				return false
			}
			for i, t := range types {
				if t == "" || slots[a[i]].typ != t {
					return false
				}
			}
			return true
		}
		if drops > 0 && x.op != "guard.drop" && x.op != "end" && x.op != "else" && x.op != "return" {
			return bad()
		}
		if len(params) > 0 && x.op != "string.param.retain" ||
			local != "" && x.op != "temp.drop" && x.op != "string.guard" && x.op != "class.guard" ||
			sharedLocal != "" && x.op != "temp.drop" && x.op != "shared.guard" ||
			taken != "" && x.op != "string.return.retain" ||
			ret != "" && x.op != "temp.drop" && x.op != "guard.drop" && x.op != "return" {
			return bad()
		}
		if temps != 0 {
			switch x.op {
			case "guard.drop", "return", "array.alloc.guarded", "string.guard", "class.guard", "shared.guard", "loop", "while":
				return bad()
			}
		}
		var first slot
		if len(a) > 0 {
			first = slots[a[0]]
		}
		out := ""
		switch x.op {
		case "collection.empty":
			if !container(x.typ) || !f.managed[x.typ] || !match() {
				return bad()
			}
			out = x.typ
		case "class.new":
			c := f.classes[x.typ]
			if c == nil || len(c.fields) != len(a) {
				return bad()
			}
			for i, b := range c.fields {
				if slots[a[i]].typ != b.typ.text {
					return bad()
				}
			}
			out = x.typ
		case "class.field":
			c := f.classes[first.typ]
			if c == nil || len(a) != 1 {
				return bad()
			}
			for _, b := range c.fields {
				if b.name.text == x.field {
					out = b.typ.text
					break
				}
			}
			if out == "" {
				return bad()
			}
		case "class.local", "class.copy", "class.return":
			if !f.aggregate(x.typ) || !match(x.typ) {
				return bad()
			}
			if x.op == "class.local" && f.managed[x.typ] {
				local = x.dst
			}
			if x.op == "class.return" {
				ret = x.dst
			}
			out = x.typ
		case "class.replace":
			if !f.aggregate(first.typ) || !first.writable || !match(first.typ, first.typ) {
				return bad()
			}
		case "shared.new":
			// A fresh box copies a class value; only direct shared bindings alias.
			if f.classes[x.typ] == nil || !match(x.typ) || first.shared {
				return bad()
			}
			sharedLocal = x.dst
			out = x.typ
		case "shared.alias":
			if f.classes[x.typ] == nil || !match(x.typ) || !first.shared {
				return bad()
			}
			sharedLocal = x.dst
			out = x.typ
		case "shared.guard":
			if len(a) != 1 || first.typ == "" || !first.shared || f.classes[first.typ] == nil || sharedLocal == "" || a[0] != sharedLocal || scope.kind == "loop" {
				return bad()
			}
			sharedLocal = ""
			scope.guards++
		case "string.literal":
			if len(a) != 1 {
				return bad()
			}
			raw, err := strconv.Unquote(a[0])
			if err != nil || !utf8.ValidString(raw) || strconv.Quote(raw) != a[0] {
				return bad()
			}
			out = "String"
		case "string.param.retain":
			if !match("String") || len(params) == 0 || params[0] != a[0] {
				return bad()
			}
			params = params[1:]
			scope.guards++
		case "string.local.retain", "string.return.retain", "string.retain":
			if !match("String") {
				return bad()
			}
			if x.op == "string.local.retain" {
				local = x.dst
			}
			if x.op == "string.return.retain" {
				if taken != "" && taken != a[0] {
					return bad()
				}
				taken = ""
				ret = x.dst
			}
			out = "String"
		case "string.guard", "class.guard":
			if (x.op == "string.guard") != (first.typ == "String") || !match(first.typ) || local == "" || a[0] != local || scope.kind == "loop" {
				return bad()
			}
			local = ""
			scope.guards++
		case "string.replace":
			if !match("String", "String") || !first.writable {
				return bad()
			}
		case "string.bytes.copy", "string.bytes.take":
			if !match("byte[]") {
				return bad()
			}
			if x.op == "string.bytes.take" {
				if !first.owned {
					return bad()
				}
				taken = x.dst
			}
			out = "String"
		case "string.bool", "string.int":
			if !match(x.op[len("string."):]) {
				return bad()
			}
			out = "String"
		case "string.concat", "string.contains":
			if !match("String", "String") {
				return bad()
			}
			out = "String"
			if x.op == "string.contains" {
				out = "bool"
			}
		case "string.appendInt", "string.byteAt":
			if !match("String", "int") {
				return bad()
			}
			out = "String"
			if x.op == "string.byteAt" {
				out = "int"
			}
		case "string.substring", "string.byteSlice":
			if !match("String", "int", "int") {
				return bad()
			}
			out = "String"
		case "string.length", "string.byteLength", "string.isEmpty":
			if !match("String") {
				return bad()
			}
			out = "int"
			if x.op == "string.isEmpty" {
				out = "bool"
			}
		case "temp.drop":
			n := len(scope.temps)
			if !match() || n == 0 {
				return bad()
			}
			// Preserve the name to reject duplicate declarations, invalidate its type.
			slots[scope.temps[n-1]] = slot{}
			scope.temps = scope.temps[:n-1]
			temps--
		case "array.alloc.guarded":
			if !arrayType(x.typ) || !match("int") || scope.kind == "loop" {
				return bad()
			}
			scope.guards++
			out = x.typ
		case "array.literal":
			if !arrayType(x.typ) || len(a) == 0 {
				return bad()
			}
			elem := "int"
			if x.typ == "byte[]" {
				elem = "byte"
			}
			for _, v := range a {
				if slots[v].typ != elem {
					return bad()
				}
			}
			out = x.typ
		case "guard.drop":
			if !match() {
				return bad()
			}
			drops++
		case "array.resize":
			if !match("byte[]", "int") || !first.owned {
				return bad()
			}
			first.generation++
			slots[a[0]] = first
		case "array.length":
			if len(a) != 1 || !arrayType(first.typ) {
				return bad()
			}
			out = "int"
		case "checked.index":
			if !arrayType(first.typ) || !match(first.typ, "int") {
				return bad()
			}
			out = irIndexType
		case "checked.byte":
			if !match("int") {
				return bad()
			}
			out = "byte"
		case "array.load", "array.store":
			if len(a) < 2 || !arrayType(first.typ) {
				return bad()
			}
			idx := slots[a[1]]
			if idx.typ != irIndexType || idx.array != a[0] || idx.depth != len(stack) || idx.generation != first.generation {
				return bad()
			}
			if x.op == "array.load" {
				if len(a) != 2 {
					return bad()
				}
				out = "int"
			} else {
				elem := "int"
				if first.typ == "byte[]" {
					elem = "byte"
				}
				if !first.writable || !match(first.typ, irIndexType, elem) {
					return bad()
				}
			}
		case "const":
			if len(a) != 1 {
				return bad()
			}
			switch x.typ {
			case "int":
				n, err := strconv.ParseInt(a[0], 10, 64)
				if err != nil || strconv.FormatInt(n, 10) != a[0] {
					return bad()
				}
			case "bool":
				if a[0] != "true" && a[0] != "false" {
					return bad()
				}
			default:
				return bad()
			}
			out = x.typ
		case "local", "load":
			if !scalar(x.typ) || !match(x.typ) {
				return bad()
			}
			out = x.typ
		case "store":
			if len(a) != 2 || !scalar(first.typ) || !slots[a[0]].writable || slots[a[0]].typ != slots[a[1]].typ {
				return bad()
			}
		case "checked.neg":
			if !match("int") {
				return bad()
			}
			out = "int"
		case "checked.add", "checked.sub", "checked.mul", "checked.divide", "checked.rem":
			if !match("int", "int") {
				return bad()
			}
			out = "int"
		case "not":
			if !match("bool") {
				return bad()
			}
			out = "bool"
		case "<", "<=", ">", ">=":
			if !match("int", "int") {
				return bad()
			}
			out = "bool"
		case "==", "!=":
			if !match("int", "int") && !match("bool", "bool") && !match("String", "String") {
				return bad()
			}
			out = "bool"
		case "call":
			callee := funcs[x.callee]
			if !f.callable(callee) || len(a) != len(callee.fields) {
				return bad()
			}
			loans := map[string]bool{}
			for i, b := range callee.fields {
				if !primitive(b.typ.text) {
					root := slots[a[i]].root
					if root == "" {
						root = a[i]
					}
					mut, seen := loans[root]
					if b.mut && !slots[a[i]].writable || seen && (mut || b.mut) {
						return bad()
					}
					loans[root] = b.mut
				}
				if slots[a[i]].typ != b.typ.text {
					return bad()
				}
			}
			out = callee.ret.text
		case "print":
			if !match("int") && !match("bool") && !match("String") {
				return bad()
			}
		case "return":
			needsCopy := d.ret.text == "String" || f.aggregate(d.ret.text)
			if needsCopy && (len(a) != 1 || ret == "" || a[0] != ret) || !needsCopy && ret != "" || first.root != "" {
				return bad()
			}
			ret = ""
			if d.ret.text == "void" {
				if !match() {
					return bad()
				}
			} else if !match(d.ret.text) {
				return bad()
			}
			for _, frame := range stack {
				drops -= frame.guards
			}
			if drops != 0 {
				return bad()
			}
			scope.returned = true
		case "if", "unless":
			if !match("bool") {
				return bad()
			}
			stack = append(stack, irScope{kind: x.op})
		case "loop":
			if !match() {
				return bad()
			}
			stack = append(stack, irScope{kind: "loop"})
		case "while":
			if scope.kind != "loop" || !match("bool") {
				return bad()
			}
			scope.kind = "while"
		case "else", "end":
			if len(scope.temps) != 0 || !match() || len(stack) == 1 || scope.kind == "loop" {
				return bad()
			}
			if !scope.returned && drops != scope.guards {
				return bad()
			}
			drops = 0
			for _, n := range scope.names {
				delete(slots, n)
			}
			if x.op == "else" {
				if scope.kind != "if" {
					return bad()
				}
				*scope = irScope{kind: "else", thenReturned: scope.returned}
			} else {
				stack = stack[:len(stack)-1]
				stack[len(stack)-1].returned = scope.thenReturned && scope.returned
			}
		default:
			op, ok := strings.CutPrefix(x.op, "collection.")
			if !ok || !container(first.typ) || !f.managed[first.typ] {
				return bad()
			}
			result, mut, params := storageSignature(first.typ, op)
			if result == "" || mut && !first.writable || !match(append([]string{first.typ}, params...)...) {
				return bad()
			}
			if op != "size" && op != "isEmpty" && op != "clear" && op != "get" && !strings.HasPrefix(d.name.text, "@runtime_") {
				return bad()
			}
			out = result
		}
		if x.typ != out || (out != "" && out != "void") != (x.dst != "") {
			return bad()
		}
		if x.dst != "" {
			if _, ok := slots[x.dst]; ok {
				return bad()
			}
			if f.temporary(x.op, out) {
				scope.temps = append(scope.temps, x.dst)
				temps++
			}
			result := slot{typ: out, writable: x.op == "collection.empty" || x.op == "class.local" || x.op == "string.local.retain" || x.op == "local" || arrayType(out), owned: x.op == "array.alloc.guarded", shared: x.op == "shared.new" || x.op == "shared.alias"}
			if x.op == "class.field" {
				result.root = first.root
				if result.root == "" {
					result.root = a[0]
				}
				result.writable = first.writable
			}
			if out == irIndexType {
				result.depth = len(stack)
				result.array = a[0]
				result.generation = first.generation
			}
			slots[x.dst] = result
			scope.names = append(scope.names, x.dst)
		}
	}
	if len(params) != 0 || local != "" || sharedLocal != "" || ret != "" || taken != "" || temps != 0 || len(stack) != 1 || !stack[0].returned && drops != stack[0].guards || d.ret.text != "void" && !stack[0].returned {
		return fmt.Errorf("%s: invalid IR control flow", d.name.pos)
	}
	return nil
}
