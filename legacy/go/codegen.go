package main

import (
	"fmt"
	"strconv"
	"strings"
	"text/scanner"
	"unicode/utf8"
)

type value struct {
	typ, code                     string
	root                          string // original local, retained through field selection
	readonly, shared, byteElement bool
	localBytes                    bool
	checkedIndex                  string // IR element destination, checked before the right operand
}

func (v value) check(t token, want string) {
	if v.typ != want {
		t.fail("需要 %s，得到 %s", want, v.typ)
	}
}
func (p *parser) rawTemp(typ, expr string) value {
	p.id++
	n := fmt.Sprintf("t%d", p.id)
	p.emit("%s %s = %s;", ctype(typ), n, expr)
	return value{typ: typ, code: n}
}
func (p *parser) temp(typ, expr string) value {
	return p.owned(typ, p.keep(typ, expr))
}
func (p *parser) owned(typ, expr string) value {
	v := p.rawTemp(typ, expr)
	if p.managed[typ] {
		p.protect(v, true)
	}
	return v
}
func (p *parser) lookup(t token) value {
	for i := len(p.scopes) - 1; i >= 0; i-- {
		if v, ok := p.scopes[i][t.text]; ok {
			return v
		}
	}
	return value{}
}
func (p *parser) function(d *decl) {
	p.i = d.start
	p.subst = d.env
	p.ret = d.ret.text
	scope := map[string]value{}
	for _, b := range d.fields {
		name := b.name.text
		v := value{typ: b.typ.text, code: "v_" + name, root: name}
		if !primitive(v.typ) {
			v.readonly = !b.mut
			if p.ir == nil && !arrayType(v.typ) {
				v.code = "(*" + v.code + ")"
			}
		}
		scope[name] = v
	}
	p.scopes = []map[string]value{scope}
	p.drops = []int{0}
	if p.ir == nil {
		p.emit("%s {", d.signature())
	}
	for _, b := range d.fields {
		if b.typ.text == "String" {
			v := scope[b.name.text]
			if p.ir != nil {
				p.record(b.name, "string.param.retain", "", "", v.code)
				p.drops[0]++
				continue
			}
			p.emit("keep_q_String(%s);", v.code)
			p.protect(v, false)
		}
	}
	if !p.body() && p.ret != "void" {
		d.name.fail("函数 %s 存在未返回值的路径", d.name.text)
	}
}
func (p *parser) body() bool {
	done := false
	for !p.eat("}") {
		if done {
			p.peek().fail("不可达语句")
		}
		done = p.statement()
		p.flush(0)
	}
	if !done {
		p.release(len(p.drops) - 1)
	}
	p.drops = p.drops[:len(p.drops)-1]
	if p.ir == nil {
		p.emit("}")
	}
	return done
}
func (p *parser) block() bool {
	p.need("{")
	if p.ir == nil {
		p.emit("{")
	}
	p.scopes = append(p.scopes, map[string]value{})
	p.drops = append(p.drops, 0)
	done := p.body()
	p.scopes = p.scopes[:len(p.scopes)-1]
	return done
}
func (p *parser) statement() bool {
	t := p.peek()
	switch {
	case p.eat("return"):
		if p.ret == "void" {
			p.need(";")
			p.release(0)
			if p.ir != nil {
				p.record(t, "return", "", "")
			} else {
				p.emit("return;")
			}
		} else {
			v := p.expected(p.ret)
			v.check(t, p.ret)
			p.need(";")
			if p.ir != nil {
				if v.typ == "String" {
					v = p.result(t, "string.return.retain", "String", v.code)
				} else if !primitive(v.typ) {
					v = p.result(t, "class.return", v.typ, v.code)
				}
				p.flush(0)
				p.release(0)
				p.record(t, "return", "", "", v.code)
				return true
			}
			v = p.rawTemp(v.typ, p.keep(v.typ, v.code))
			p.flush(0)
			p.release(0)
			p.emit("return %s;", v.code)
		}
		return true
	case p.eat("while"):
		if p.ir != nil {
			p.record(t, "loop", "", "")
		} else {
			p.emit("for (;;) {")
		}
		p.need("(")
		v := p.expr(1)
		v.check(t, "bool")
		p.need(")")
		p.flush(0)
		if p.ir != nil {
			p.record(t, "while", "", "", v.code)
		} else {
			p.emit("if (!%s) break;", v.code)
		}
		p.block()
		if p.ir != nil {
			p.record(t, "end", "", "")
		} else {
			p.emit("}")
		}
	case p.eat("if"):
		p.need("(")
		v := p.expr(1)
		v.check(t, "bool")
		p.need(")")
		p.flush(0)
		if p.ir != nil {
			p.record(t, "if", "", "", v.code)
		} else {
			p.emit("if (%s)", v.code)
		}
		yes := p.block()
		if p.eat("else") {
			if p.ir != nil {
				p.record(p.ts[p.i-1], "else", "", "")
			} else {
				p.emit("else")
			}
			no := p.block()
			if p.ir != nil {
				p.record(t, "end", "", "")
			}
			return yes && no
		}
		if p.ir != nil {
			p.record(t, "end", "", "")
		}
	case p.eat("println"):
		p.need("(")
		v := p.expr(1)
		p.need(")")
		p.need(";")
		if !primitive(v.typ) {
			t.fail("println 只接受基本类型")
		}
		if p.ir != nil {
			p.record(t, "print", "", "", v.code)
		} else {
			p.emit("print_%s(%s);", v.typ, v.code)
		}
	case p.eat("shared"):
		p.sharedLocal()
	case p.localDeclaration():
		t = p.readType()
		if t.text != "byte" {
			p.valid(t)
		}
		array := (t.text == "int" || t.text == "byte") && p.eat("[")
		if t.text == "byte" && !array {
			t.fail("byte 仅支持 byte[] 数组")
		}
		if array {
			p.need("]")
		}
		n := p.name()
		if p.lookup(n).typ != "" {
			n.fail("变量 %s 已定义", n.text)
		}
		p.need("=")
		if array {
			p.array(n, t.text)
			return false
		}
		v := p.initializer(t)
		v.check(n, t.text)
		p.need(";")
		dst := value{typ: t.text, code: "v_" + n.text, root: n.text}
		p.scopes[len(p.scopes)-1][n.text] = dst
		if p.ir != nil {
			if !scalar(t.text) {
				op := "class.local"
				if t.text == "String" {
					op = "string.local.retain"
				}
				p.record(n, op, dst.code, t.text, v.code)
				if !p.managed[t.text] {
					return false
				}
				p.flush(0)
				guard := "class.guard"
				if t.text == "String" {
					guard = "string.guard"
				}
				p.record(n, guard, "", "", dst.code)
				p.drops[len(p.drops)-1]++
			} else {
				p.record(n, "local", dst.code, t.text, v.code)
			}
			return false
		}
		p.emit("%s %s = %s;", ctype(t.text), dst.code, p.keep(v.typ, v.code))
		p.flush(0)
		if p.managed[t.text] {
			p.protect(dst, false)
		}
	default:
		n := p.name()
		if p.isCall(n) {
			p.call(n)
			p.need(";")
			return false
		}
		dst := p.variable(n, true)
		if dst.localBytes && p.eat(".") {
			p.need("resize")
			p.need("(")
			size := p.expr(1)
			size.check(n, "int")
			p.need(")")
			p.need(";")
			if p.ir != nil {
				p.record(n, "array.resize", "", "", dst.code, size.code)
				return false
			}
			p.emit("resize_bytes(&%s,%s,%d);", dst.code, size.code, n.pos.Line)
			return false
		}
		dst = p.fields(dst, true)
		if container(dst.typ) && p.eat(".") {
			p.method(dst, p.name())
			p.need(";")
			return false
		}
		if container(dst.typ) && p.eat("[") {
			args := p.collectionArgs(dst)
			key := p.expr(1)
			key.check(n, args[0])
			p.need("]")
			p.need("=")
			v := p.expected(args[1])
			v.check(n, args[1])
			p.need(";")
			op := "set"
			if strings.HasPrefix(dst.typ, "Map<") {
				op = "put"
			}
			if p.ir != nil && v.root != "" && !primitive(v.typ) && v.root == dst.root {
				v = p.result(n, "class.copy", v.typ, v.code)
			}
			p.collectionInvoke(n, dst, op, key.code, v.code)
			return false
		}
		if arrayType(dst.typ) {
			n.fail("数组不能整体赋值")
		}
		p.need("=")
		v := p.expected(dst.typ)
		v.check(n, dst.typ)
		p.need(";")
		if p.ir != nil && dst.typ == "String" {
			p.record(n, "string.replace", "", "", dst.code, v.code)
			return false
		}
		if p.ir != nil && !primitive(dst.typ) {
			p.record(n, "class.replace", "", "", dst.code, v.code)
			return false
		}
		if p.managed[dst.typ] {
			v = p.rawTemp(v.typ, p.keep(v.typ, v.code))
			p.emit("drop_%s(&(%s));", ctype(dst.typ), dst.code)
		}
		if dst.checkedIndex != "" {
			if dst.byteElement {
				v = p.result(n, "checked.byte", "byte", v.code)
			}
			p.record(n, "array.store", "", "", dst.code, dst.checkedIndex, v.code)
			return false
		}
		if dst.byteElement {
			v.code = fmt.Sprintf("checked_byte(%s,%d)", v.code, n.pos.Line)
		}
		if p.ir != nil {
			p.record(n, "store", "", "", dst.code, v.code)
		} else {
			p.emit("%s = %s;", dst.code, v.code)
		}
	}
	return false
}
func (p *parser) variable(n token, write bool) value {
	v := p.lookup(n)
	if v.typ == "" {
		n.fail("未定义变量 %s", n.text)
	}
	if write && v.readonly {
		n.fail("%s 是只读借用或共享对象", n.text)
	}
	p.checkAccess(n, v, write)
	if arrayType(v.typ) {
		if !write && p.eat(".") {
			p.need("length")
			if p.ir != nil {
				return p.result(n, "array.length", "int", v.code)
			}
			return value{typ: "int", code: v.code + ".len"}
		}
		if p.peek().text != "[" {
			return v
		}
		t := p.next()
		index := p.expr(1)
		index.check(t, "int")
		p.need("]")
		if p.ir != nil {
			idx := p.result(t, "checked.index", irIndexType, v.code, index.code)
			if write {
				return value{typ: "int", code: v.code, root: v.root, checkedIndex: idx.code, byteElement: v.typ == "byte[]"}
			}
			return p.result(t, "array.load", "int", v.code, idx.code)
		}
		checked := p.temp("int", fmt.Sprintf("checked_index(%s,%s.len,%d)", index.code, v.code, t.pos.Line))
		return value{typ: "int", code: v.code + ".data[" + checked.code + "]", root: v.root, byteElement: v.typ == "byte[]"}
	}
	return v
}
func (p *parser) array(n token, elem string) {
	storage, maker := "q_int", "make_slice"
	if elem == "byte" {
		storage, maker = "unsigned char", "make_bytes"
	}
	dst := value{typ: elem + "[]", code: "v_" + n.text, root: n.text}
	if p.eat("new") {
		p.need(elem)
		p.need("[")
		size := p.expr(1)
		size.check(n, "int")
		p.need("]")
		p.need(";")
		if p.ir != nil {
			// Size has been evaluated. Clear temporary guards before pushing the array.
			p.flush(0)
			dst.localBytes = elem == "byte"
			p.record(n, "array.alloc.guarded", dst.code, dst.typ, size.code)
			p.drops[len(p.drops)-1]++
			p.scopes[len(p.scopes)-1][n.text] = dst
			return
		}
		p.emit("%s %s = %s(%s,%d);", ctype(dst.typ), dst.code, maker, size.code, n.pos.Line)
		p.flush(0)
		if elem == "byte" {
			dst.localBytes = true
			p.emit("rt_guard g_%s; protect(&g_%s,&%s,drop_bytes);", n.text, n.text, dst.code)
			p.drops[len(p.drops)-1]++
		} else {
			p.guard(n, dst.code+".data", "NULL")
		}
		p.scopes[len(p.scopes)-1][n.text] = dst
		return
	}
	p.need("{")
	var elements []string
	for {
		t := p.peek()
		v := p.expr(1)
		v.check(t, "int")
		if elem == "byte" {
			if p.ir != nil {
				v = p.result(t, "checked.byte", "byte", v.code)
			} else {
				v = p.temp("int", fmt.Sprintf("checked_byte(%s,%d)", v.code, t.pos.Line))
			}
		}
		elements = append(elements, v.code)
		if p.eat("}") {
			break
		}
		p.need(",")
	}
	p.need(";")

	p.scopes[len(p.scopes)-1][n.text] = dst
	if p.ir != nil {
		p.record(n, "array.literal", dst.code, dst.typ, elements...)
		return
	}
	p.emit("%s data_%s[] = {%s};", storage, n.text, strings.Join(elements, ", "))
	p.emit("%s %s = {data_%s,%d};", ctype(dst.typ), dst.code, n.text, len(elements))
}
func (p *parser) fields(v value, write bool) value {
	for {
		if container(v.typ) || v.typ == "String" {
			if write {
				break
			}
			if container(v.typ) && p.eat("[") {
				key := p.expr(1)
				p.need("]")
				args := p.collectionArgs(v)
				key.check(p.ts[p.i-1], args[0])
				at := p.ts[p.i-1]
				if strings.HasPrefix(v.typ, "Map<") {
					v = p.collectionInvoke(at, v, "get", key.code)
				} else if p.ir != nil {
					v = p.result(at, "collection.get", args[1], v.code, key.code)
				} else {
					v = p.temp(args[1], fmt.Sprintf("get_%s(%s,%s,%d)", ctype(v.typ), v.code, key.code, at.pos.Line))
				}
				continue
			}
			if !p.eat(".") {
				break
			}
			v = p.method(v, p.name())
			continue
		}
		if !p.eat(".") {
			break
		}
		n := p.name()
		d := p.classes[v.typ]
		typ := ""
		if d != nil {
			for _, b := range d.fields {
				if b.name.text == n.text {
					typ = b.typ.text
					break
				}
			}
		}
		if typ == "" {
			n.fail("%s 没有字段 %s", v.typ, n.text)
		}
		v.typ = typ
		if p.ir != nil {
			v.code = p.result(n, "class.field", typ, v.code).code
			p.ir.code[len(p.ir.code)-1].field = n.text
			// A scalar result must survive cleanup of its temporary parent.
			if !write && v.root == "" && scalar(typ) {
				v = p.result(n, "load", typ, v.code)
			}
		} else {
			v.code += ".f_" + n.text
		}
		v.shared = false
	}
	return v
}
func (p *parser) call(n token) value {
	d := p.funcs[n.text]
	if d == nil {
		d = p.classes[n.text]
	}
	if d == nil {
		n.fail("未知函数或类 %s", n.text)
	}
	env := map[string]string{}
	for _, k := range d.params {
		env[k] = ""
	}
	if p.eat("<") {
		args := p.typeArgs()
		if len(args) != len(d.params) {
			n.fail("类型参数数量不匹配")
		}
		for i, a := range args {
			env[d.params[i]] = a
		}
	}
	p.need("(")
	saved := len(p.loans)
	defer func() { p.loans = p.loans[:saved] }()
	var args []string
	if !p.eat(")") {
		for {
			if len(args) >= len(d.fields) {
				p.peek().fail("%s 实参过多", n.text)
			}
			t := p.peek()
			v := p.expr(1)
			param := d.fields[len(args)]
			infer(t, param.typ.text, v.typ, env)
			if d.start != 0 && !primitive(v.typ) {
				p.borrow(t, v, param.mut)
				if p.ir == nil && !arrayType(v.typ) {
					v.code = "&(" + v.code + ")"
				}
			} else if d.start == 0 && v.root != "" {
				if p.ir != nil {
					v = p.result(t, "class.copy", v.typ, v.code)
				} else {
					v = p.temp(v.typ, v.code)
				}
			}
			args = append(args, v.code)
			if p.eat(")") {
				break
			}
			p.need(",")
		}
	}
	if len(args) != len(d.fields) {
		n.fail("%s 需要 %d 个实参", n.text, len(d.fields))
	}
	d = p.specialize(n, d, env)
	if p.ir != nil {
		if d.start == 0 {
			return p.result(n, "class.new", d.name.text, args...)
		}
		v := p.result(n, "call", d.ret.text, args...)
		p.ir.code[len(p.ir.code)-1].callee = d.name.text
		return v
	}
	if d.start == nativeBody {
		args = append(args, strconv.Itoa(n.pos.Line))
	}
	a := strings.Join(args, ", ")
	if d.start == 0 {
		return p.temp(d.name.text, "("+ctype(d.name.text)+"){"+a+"}")
	}
	code := functionName(d.name.text) + "(" + a + ")"
	if d.ret.text == "void" {
		p.emit("%s;", code)
		return value{typ: "void", code: ""}
	}
	return p.owned(d.ret.text, code)
}
func (p *parser) atom() value {
	t := p.next()
	var v value
	switch {
	case t.text == "(":
		v = p.expr(1)
		p.need(")")
	case t.text == "!":
		x := p.atom()
		x.check(t, "bool")
		if p.ir != nil {
			return p.result(t, "not", "bool", x.code)
		}
		return p.temp("bool", "!"+x.code)
	case t.text == "-":
		if p.eat("9223372036854775808") {
			if p.ir != nil {
				return p.result(t, "const", "int", "-9223372036854775808")
			}
			return value{typ: "int", code: "INT64_MIN"}
		}
		x := p.atom()
		x.check(t, "int")
		if p.ir != nil {
			return p.result(t, "checked.neg", "int", x.code)
		}
		return p.temp("int", fmt.Sprintf("sub(0,%s,%d)", x.code, t.pos.Line))
	case t.kind == scanner.Int:
		i, e := strconv.ParseInt(t.text, 10, 64)
		if e != nil {
			t.fail("整数超出 int64 范围")
		}
		if p.ir != nil {
			v = p.result(t, "const", "int", strconv.FormatInt(i, 10))
		} else {
			v = value{typ: "int", code: fmt.Sprintf("INT64_C(%d)", i)}
		}
	case t.kind == scanner.String:
		s, e := strconv.Unquote(t.text)
		if e != nil || !utf8.ValidString(s) {
			t.fail("无效 UTF-8 字符串")
		}
		if p.ir != nil {
			v = p.result(t, "string.literal", "String", strconv.Quote(s))
		} else {
			v = value{typ: "String", code: stringLiteral(s)}
		}
	case t.text == "true" || t.text == "false":
		if p.ir != nil {
			v = p.result(t, "const", "bool", t.text)
		} else {
			v = value{typ: "bool", code: t.text}
		}
	case t.text == "List" || t.text == "Map":
		p.i--
		typ := p.readType()
		p.valid(typ)
		p.need("(")
		p.need(")")
		if p.ir != nil {
			v = p.result(t, "collection.empty", typ.text)
		} else {
			v = p.temp(typ.text, "NULL")
		}
	case t.text == "String" && p.eat("("):
		// Only a direct return ends all possible writes to a local byte buffer.
		// Parameters, stack arrays and nested conversions always copy.
		directReturn := p.i >= 3 && p.ts[p.i-3].text == "return"
		x := p.expr(1)
		p.need(")")
		if x.typ == "byte[]" {
			take := x.localBytes && directReturn && p.peek().text == ";"
			if p.ir != nil {
				op := "string.bytes.copy"
				if take {
					op = "string.bytes.take"
				}
				v = p.result(t, op, "String", x.code)
			} else {
				v = p.owned("String", fmt.Sprintf("string_bytes(%s,%t,%d)", x.code, take, t.pos.Line))
			}
			break
		}
		if x.typ != "int" && x.typ != "bool" {
			t.fail("String() 需要 int、bool 或 byte[]")
		}
		v = p.convertString(t, x)
	case t.kind == scanner.Ident:
		if p.isCall(t) {
			v = p.call(t)
			if v.typ == "void" {
				t.fail("void 调用不能用作值")
			}
		} else {
			v = p.variable(t, false)
		}
	default:
		t.fail("需要表达式，得到 %q", t.text)
	}
	v = p.fields(v, false)
	if v.typ == "void" {
		t.fail("void 调用不能用作值")
	}
	// Snapshot scalar reads before a later subexpression can mutate the source.
	if primitive(v.typ) && v.root != "" {
		if p.ir != nil {
			if v.typ == "String" {
				return p.result(t, "string.retain", "String", v.code)
			}
			return p.result(t, "load", v.typ, v.code)
		}
		return p.temp(v.typ, v.code)
	}
	return v
}

var prec = map[string]int{"||": 1, "&&": 2, "==": 3, "!=": 3, "<": 4, ">": 4, "<=": 4, ">=": 4, "+": 5, "-": 5, "*": 6, "/": 6, "%": 6}
var ops = map[string]string{"+": "add", "-": "sub", "*": "mul", "/": "divide", "%": "rem"}

func (p *parser) expr(min int) value {
	a := p.atom()
	for prec[p.peek().text] >= min {
		t := p.next()
		op := t.text
		level := prec[op]
		// Keep the right operand's generated statements inside the short-circuit branch.
		if level <= 2 {
			a.check(t, "bool")
			if p.ir != nil {
				a = p.result(t, "local", "bool", a.code)
				branch := "if"
				if op == "||" {
					branch = "unless"
				}
				saved := p.pending
				p.record(t, branch, "", "", a.code)
				b := p.expr(level + 1)
				b.check(t, "bool")
				p.record(t, "store", "", "", a.code, b.code)
				p.flush(saved)
				p.record(t, "end", "", "")
				continue
			}
			a = p.temp("bool", a.code)
			cond := a.code
			if op == "||" {
				cond = "!" + cond
			}
			saved := p.pending
			p.emit("if (%s) {", cond)
			b := p.expr(level + 1)
			b.check(t, "bool")
			p.emit("%s = %s;", a.code, b.code)
			p.flush(saved)
			p.emit("}")
			continue
		}
		b := p.expr(level + 1)
		if op == "+" && a.typ == "String" && b.typ == "int" {
			if p.ir != nil {
				a = p.result(t, "string.appendInt", "String", a.code, b.code)
				continue
			}
			a = p.owned("String", fmt.Sprintf("append_int(%s,%s,%d)", a.code, b.code, t.pos.Line))
			continue
		}
		if op == "+" && a.typ == "String" && b.typ == "bool" {
			b = p.convertString(t, b)
		}
		b.check(t, a.typ)
		if op == "+" && a.typ == "String" {
			if p.ir != nil {
				a = p.result(t, "string.concat", "String", a.code, b.code)
				continue
			}
			a = p.owned("String", fmt.Sprintf("concat(%s,%s,%d)", a.code, b.code, t.pos.Line))
			continue
		}
		if level >= 4 {
			a.check(t, "int")
		} else if arrayType(a.typ) {
			t.fail("数组不支持比较")
		} else if !primitive(a.typ) {
			t.fail("class 不支持比较")
		}
		if p.ir != nil {
			if level >= 5 {
				a = p.result(t, "checked."+ops[op], "int", a.code, b.code)
			} else {
				a = p.result(t, op, "bool", a.code, b.code)
			}
			continue
		}
		if level >= 5 {
			a = p.temp("int", fmt.Sprintf("%s(%s,%s,%d)", ops[op], a.code, b.code, t.pos.Line))
		} else if a.typ == "String" {
			s := fmt.Sprintf("same(%s,%s)", a.code, b.code)
			if op == "!=" {
				s = "!" + s
			}
			a = p.temp("bool", s)
		} else {
			a = p.temp("bool", a.code+" "+op+" "+b.code)
		}
	}
	return a
}

func stringLiteral(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		fmt.Fprintf(&b, "\\%03o", s[i])
	}
	return fmt.Sprintf(`(q_String){"%s",%d}`, b.String(), len(s))
}

func (p *parser) convertString(t token, x value) value {
	if p.ir != nil {
		return p.result(t, "string."+x.typ, "String", x.code)
	}
	return p.owned("String", fmt.Sprintf("string_%s(%s,%d)", x.typ, x.code, t.pos.Line))
}
