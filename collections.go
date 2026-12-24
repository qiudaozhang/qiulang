package main

import (
	"fmt"
	"strings"
	"text/scanner"
)

func (p *parser) localDeclaration() bool {
	s := p.peek().text
	if s == "byte" || primitive(s) || s == "List" || s == "Map" || p.subst[s] != "" {
		return true
	}
	if p.classes[s] == nil {
		return false
	}
	if p.ts[p.i+1].kind == scanner.Ident {
		return true
	}
	if p.ts[p.i+1].text != "<" {
		return false
	}
	saved := p.i
	p.readType()
	decl := p.peek().kind == scanner.Ident
	p.i = saved
	return decl
}
func (p *parser) isCall(t token) bool {
	if p.peek().text == "(" {
		return true
	}
	if p.peek().text != "<" || p.lookup(t).typ != "" {
		return false
	}
	d := p.funcs[t.text]
	if d == nil {
		d = p.classes[t.text]
	}
	return d != nil && len(d.params) > 0
}
func (p *parser) collectionArgs(v value) []string {
	base, args := splitType(v.typ)
	if base == "List" {
		return []string{"int", args[0]}
	}
	return args
}
func (p *parser) expected(typ string) value {
	t := p.peek()
	t.text = typ
	return p.initializer(t)
}
func (p *parser) initializer(t token) value {
	if !container(t.text) {
		return p.expr(1)
	}
	base, _ := splitType(t.text)
	if p.peek().text == base && p.ts[p.i+1].text == "(" {
		p.next()
		p.need("(")
		p.need(")")
		if p.ir != nil {
			return p.result(t, "collection.empty", t.text)
		}
		return value{typ: t.text, code: "NULL"}
	}
	open, close, op := "[", "]", "add"
	if base == "Map" {
		open, close, op = "{", "}", "put"
	}
	if !p.eat(open) {
		return p.expr(1)
	}
	var v value
	if p.ir != nil {
		v = p.result(t, "collection.empty", t.text)
	} else {
		v = p.owned(t.text, "NULL")
	}
	args := p.collectionArgs(v)
	if !p.eat(close) {
		for {
			mark := p.pending
			var actual []string
			if base == "Map" {
				k := p.expr(1)
				k.check(t, args[0])
				p.need(":")
				actual = append(actual, k.code)
			}
			item := p.expected(args[1])
			item.check(t, args[1])
			p.collectionInvoke(t, v, op, append(actual, item.code)...)
			p.flush(mark)
			if p.eat(close) {
				break
			}
			p.need(",")
		}
	}
	return v
}
func (p *parser) method(v value, n token) value {
	op := n.text
	if op == "isEmpty" {
		p.need("(")
		p.need(")")
		if v.typ == "String" {
			if p.ir != nil {
				return p.result(n, "string.isEmpty", "bool", v.code)
			}
			return p.temp("bool", "("+v.code+").len==0")
		}
		if p.ir != nil {
			return p.result(n, "collection.isEmpty", "bool", v.code)
		}
		return p.temp("bool", "!size_"+ctype(v.typ)+"("+v.code+")")
	}
	if op == "length" || op == "size" {
		if p.eat("(") {
			p.need(")")
		}
		if v.typ == "String" {
			if p.ir != nil {
				return p.result(n, "string.length", "int", v.code)
			}
			return p.temp("int", "string_length("+v.code+")")
		}
		if p.ir != nil {
			return p.result(n, "collection.size", "int", v.code)
		}
		return p.temp("int", "size_"+ctype(v.typ)+"("+v.code+")")
	}
	if v.typ == "String" {
		if op == "byteLength" {
			if p.ir != nil {
				return p.result(n, "string.byteLength", "int", v.code)
			}
			return p.temp("int", "("+v.code+").len")
		}
		// Keep a snapshot if evaluating arguments mutates the source field.
		if v.root != "" {
			if p.ir != nil {
				v = p.result(n, "string.retain", "String", v.code)
			} else {
				v = p.temp(v.typ, v.code)
			}
		}
		p.need("(")
		switch op {
		case "contains":
			x := p.expr(1)
			x.check(n, "String")
			p.need(")")
			if p.ir != nil {
				return p.result(n, "string.contains", "bool", v.code, x.code)
			}
			return p.temp("bool", "string_contains("+v.code+","+x.code+")")
		case "byteAt":
			x := p.expr(1)
			x.check(n, "int")
			p.need(")")
			if p.ir != nil {
				return p.result(n, "string.byteAt", "int", v.code, x.code)
			}
			return p.temp("int", fmt.Sprintf("string_byte(%s,%s,%d)", v.code, x.code, n.pos.Line))
		case "substring", "byteSlice":
			start := p.expr(1)
			start.check(n, "int")
			p.need(",")
			end := p.expr(1)
			end.check(n, "int")
			p.need(")")
			if p.ir != nil {
				return p.result(n, "string."+op, "String", v.code, start.code, end.code)
			}
			fn := "string_sub"
			if op == "byteSlice" {
				fn = "string_byte_slice"
			}
			return p.owned("String", fmt.Sprintf(fn+"(%s,%s,%s,%d)", v.code, start.code, end.code, n.pos.Line))
		default:
			n.fail("String 没有方法 %s", op)
		}
	}
	list := strings.HasPrefix(v.typ, "List<")
	args := p.collectionArgs(v)
	k, item := args[0], args[1]
	if !list && (op == "keys" || op == "values") {
		p.need("(")
		p.need(")")
		return p.collectionInvoke(n, v, op)
	}
	if list && (op == "contains" || op == "indexOf") && primitive(item) {
		p.need("(")
		x := p.expr(1)
		x.check(n, item)
		p.need(")")
		index := p.collectionInvoke(n, v, "indexOf", x.code)
		if op == "contains" {
			if p.ir != nil {
				zero := p.result(n, "const", "int", "0")
				return p.result(n, ">=", "bool", index.code, zero.code)
			}
			return p.temp("bool", index.code+">=0")
		}
		return index
	}
	ret := "void"
	mut := false
	var params []string
	switch {
	case strings.HasPrefix(op, "@runtime_"):
		op = strings.TrimPrefix(op, "@runtime_")
		ret, mut, params = storageSignature(v.typ, op)
		if ret == "" || op == "get" || op == "clear" || op == "size" || op == "isEmpty" {
			n.fail("未知存储操作 %s", op)
		}
	case op == "get":
		params = []string{k}
		ret = item
	case op == "getOrDefault" && !list:
		params = []string{k, item}
		ret = item
	case (op == "containsKey" || op == "contains") && !list:
		op = "contains"
		params = []string{k}
		ret = "bool"
	case op == "add" && list:
		mut = true
		params = []string{item}
	case op == "set" && list || op == "put" && !list:
		mut = true
		params = []string{k, item}
	case op == "clear":
		mut = true
	case op == "remove":
		mut = true
		params = []string{k}
		if !list {
			ret = "bool"
		}
	default:
		n.fail("%s 没有方法 %s", v.typ, op)
	}
	receiver := v.code
	if mut {
		if v.root == "" || v.readonly {
			n.fail("不能修改只读容器或临时值")
		}
		p.checkAccess(n, v, true)
		if p.ir == nil {
			receiver = "&(" + receiver + ")"
		}
	}
	p.need("(")
	actual := []string{receiver}
	for i, typ := range params {
		if i > 0 {
			p.need(",")
		}
		t := p.peek()
		a := p.expected(typ)
		a.check(t, typ)
		if a.root != "" && !primitive(a.typ) && p.ir != nil {
			a = p.result(t, "class.copy", a.typ, a.code)
		} else if a.root != "" && p.managed[a.typ] {
			a = p.temp(a.typ, a.code)
		}
		actual = append(actual, a.code)
	}
	p.need(")")
	if !strings.HasPrefix(n.text, "@runtime_") && op != "clear" && !(op == "get" && list) {
		return p.collectionInvoke(n, v, op, actual[1:]...)
	}
	if p.ir != nil {
		return p.result(n, "collection."+op, ret, actual...)
	}
	expr := fmt.Sprintf("%s_%s(%s,%d)", op, ctype(v.typ), strings.Join(actual, ","), n.pos.Line)
	if ret == "void" {
		p.emit("%s;", expr)
		return value{typ: "void"}
	}
	return p.temp(ret, expr)
}

// Specialize only operations actually used. Public methods, literals and
// subscript assignments all call the same embedded Qiu implementations.
func (p *parser) collectionInvoke(t token, receiver value, name string, args ...string) value {
	base, types := splitType(receiver.typ)
	if name == "remove" {
		name += base
	}
	d := p.funcs["@runtime_"+name]
	if d == nil || len(d.params) != len(types) {
		t.fail("集合运行时缺少 %s", name)
	}
	env := map[string]string{}
	for i, k := range d.params {
		env[k] = types[i]
	}
	d = p.specialize(t, d, env)
	if p.ir != nil {
		actual := append([]string{receiver.code}, args...)
		if d.fields[len(d.fields)-1].name.text == "line" {
			actual = append(actual, p.result(t, "const", "int", fmt.Sprint(t.pos.Line)).code)
		}
		v := p.result(t, "call", d.ret.text, actual...)
		p.ir.code[len(p.ir.code)-1].callee = d.name.text
		return v
	}
	actual := []string{"&(" + receiver.code + ")"}
	for i, arg := range args {
		typ := d.fields[i+1].typ.text
		if !primitive(typ) {
			// Materialize non-addressable initializers such as List().
			if arg == "NULL" {
				arg = p.rawTemp(typ, arg).code
			}
			arg = "&(" + arg + ")"
		}
		actual = append(actual, arg)
	}
	if d.fields[len(d.fields)-1].name.text == "line" {
		actual = append(actual, fmt.Sprint(t.pos.Line))
	}
	call := functionName(d.name.text) + "(" + strings.Join(actual, ",") + ")"
	if d.ret.text == "void" {
		p.emit("%s;", call)
		return value{typ: "void"}
	}
	return p.owned(d.ret.text, call)
}

// Shared by source checking, IR verification and lowering of storage primitives.
func storageSignature(typ, op string) (ret string, mut bool, params []string) {
	base, args := splitType(typ)
	list := base == "List"
	k, item := args[0], args[len(args)-1]
	ret = "void"
	switch {
	case op == "size":
		ret = "int"
	case op == "isEmpty":
		ret = "bool"
	case op == "clear":
		mut = true
	case list && op == "get":
		ret, params = item, []string{"int"}
	case op == "capacity", op == "used" && !list:
		ret = "int"
	case op == "unique":
		ret = "bool"
	case op == "allocate":
		mut, params = true, []string{"int", "int"}
	case op == "erase":
		mut, params = true, []string{"int"}
	case list && op == "append":
		mut, params = true, []string{item}
	case list && op == "replace":
		mut, params = true, []string{"int", item}
	case !list && op == "require":
		ret, params = "int", []string{"int", "int"}
	case list && op == "check":
		params = []string{"int", "int"}
	case !list && op == "bucket":
		ret, params = "int", []string{k}
	case !list && op == "state":
		ret, params = "int", []string{"int"}
	case !list && op == "key":
		ret, params = k, []string{"int"}
	case !list && op == "value":
		ret, params = item, []string{"int"}
	case !list && op == "store":
		mut, params = true, []string{"int", k, item}
	default:
		return "", false, nil
	}

	return
}
