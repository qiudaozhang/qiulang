package main

import (
	"fmt"
	"strconv"
	"strings"
)

// irOutput is the parser-independent C emitter state shared by normal checked
// programs and restored checked programs.
type irOutput struct {
	out     *strings.Builder
	funcs   map[string]*decl
	managed map[string]bool
}

func (o *irOutput) emit(format string, args ...any) {
	fmt.Fprintf(o.out, format+"\n", args...)
}

func (o *irOutput) keep(typ, code string) string {
	if o.managed[typ] {
		return "keep_" + ctype(typ) + "(" + code + ")"
	}
	return code
}

// All operands have already been evaluated, even for calls with side effects.
func (f *functionIR) emitC(o *irOutput) {
	o.emit("%s {", f.decl.signature())
	types := map[string]string{}
	places := map[string]string{}
	boxes := map[string]string{} // shared slot -> owning box variable
	for _, b := range f.decl.fields {
		name := "v_" + b.name.text
		types[name] = b.typ.text
		if f.aggregate(b.typ.text) {
			places[name] = "(*" + name + ")"
		}
	}
	guard := func(name string) {
		o.emit("rt_guard g_%s; protect(&g_%s,&%s,drop_%s);", name, name, name, ctype(types[name]))
	}
	for _, x := range f.code {
		a := x.args
		// Field slots denote storage, including nested fields of borrowed parameters.
		copied := false
		for i, n := range x.args {
			if place := places[n]; place != "" {
				if !copied {
					a = append([]string(nil), x.args...)
					copied = true
				}
				a[i] = place
			}
		}
		// A new binding can reuse a slot name from a closed scope.
		if x.dst != "" {
			delete(places, x.dst)
			delete(boxes, x.dst)
		}
		var expr string
		switch x.op {
		case "collection.empty":
			expr = "NULL"
		case "collection.size", "collection.isEmpty":
			expr = "size_" + ctype(types[x.args[0]]) + "(" + a[0] + ")"
			if x.op == "collection.isEmpty" {
				expr = "!" + expr
			}
		case "class.field":
			places[x.dst] = a[0] + ".f_" + x.field
			types[x.dst] = x.typ
			continue
		case "class.new":
			expr = o.keep(x.typ, "("+ctype(x.typ)+"){"+strings.Join(a, ",")+"}")
		case "class.local", "class.copy", "class.return":
			expr = o.keep(x.typ, a[0])
		case "class.replace":
			typ := types[x.args[0]]
			if f.managed[typ] {
				o.emit("{%s replacement=%s; drop_%s(&%s); %s=replacement;}", ctype(typ), o.keep(typ, a[1]), ctype(typ), a[0], a[0])
			} else {
				o.emit("%s = %s;", a[0], a[1])
			}
		case "shared.new":
			c, box := ctype(x.typ), "rc_"+x.dst
			o.emit("box_%s *%s = allocate(1,sizeof(box_%s),%d);", c, box, c, x.pos.Line)
			o.emit("%s->refs=1; %s->item=%s;", box, box, o.keep(x.typ, a[0]))
			boxes[x.dst], types[x.dst], places[x.dst] = box, x.typ, box+"->item"
			continue
		case "shared.alias":
			c, box, src := ctype(x.typ), "rc_"+x.dst, boxes[x.args[0]]
			if src == "" {
				panic("unknown shared source " + x.args[0])
			}
			o.emit("box_%s *%s = %s;", c, box, src)
			o.emit("retain(&%s->refs,%d);", box, x.pos.Line)
			boxes[x.dst], types[x.dst], places[x.dst] = box, x.typ, box+"->item"
			continue
		case "shared.guard":
			slot := x.args[0]
			box := boxes[slot]
			if box == "" {
				panic("unknown shared guard " + slot)
			}
			o.emit("rt_guard g_%s; push_guard(&g_%s,%s,&%s->refs);", slot, slot, box, box)
			o.emit("g_%s.drop=release_%s;", slot, ctype(types[slot]))
			continue
		case "array.alloc.guarded":
			// Register the binding before any subsequent operation can fail.
			if x.typ == "byte[]" {
				o.emit("rt_bytes %s = make_bytes(%s,%d);", x.dst, a[0], x.pos.Line)
				o.emit("rt_guard g_%s; protect(&g_%s,&%s,drop_bytes);", x.dst, x.dst, x.dst)
			} else {
				o.emit("rt_slice %s = make_slice(%s,%d);", x.dst, a[0], x.pos.Line)
				o.emit("rt_guard g_%s; push_guard(&g_%s,%s.data,NULL);", x.dst, x.dst, x.dst)
			}
			continue
		case "array.literal":
			storage := "q_int"
			if x.typ == "byte[]" {
				storage = "unsigned char"
			}
			o.emit("%s data_%s[] = {%s};", storage, x.dst, strings.Join(a, ", "))
			o.emit("%s %s = {data_%s,%d};", ctype(x.typ), x.dst, x.dst, len(a))
			continue
		case "string.literal":
			raw, _ := strconv.Unquote(a[0])
			expr = stringLiteral(raw)
		case "string.param.retain":
			o.emit("keep_q_String(%s);", a[0])
			guard(a[0])
		case "string.guard", "class.guard":
			guard(a[0])
		case "string.retain", "string.local.retain", "string.return.retain":
			expr = "keep_q_String(" + a[0] + ")"
		case "string.replace":
			o.emit("{q_String replacement=keep_q_String(%s); drop_q_String(&%s); %s=replacement;}", a[1], a[0], a[0])
		case "string.bytes.copy", "string.bytes.take":
			expr = fmt.Sprintf("string_bytes(%s,%t,%d)", a[0], x.op == "string.bytes.take", x.pos.Line)
		case "string.int", "string.bool", "string.appendInt", "string.concat", "string.byteAt", "string.substring", "string.byteSlice":
			fn := map[string]string{"string.int": "string_int", "string.bool": "string_bool", "string.appendInt": "append_int", "string.concat": "concat", "string.byteAt": "string_byte", "string.substring": "string_sub", "string.byteSlice": "string_byte_slice"}[x.op]
			expr = fmt.Sprintf("%s(%s,%d)", fn, strings.Join(a, ","), x.pos.Line)
		case "string.length":
			expr = "string_length(" + a[0] + ")"
		case "string.byteLength":
			expr = a[0] + ".len"
		case "string.isEmpty":
			expr = a[0] + ".len==0"
		case "string.contains":
			expr = "string_contains(" + a[0] + "," + a[1] + ")"
		case "guard.drop", "temp.drop":
			o.emit("pop_guard();")
		case "array.resize":
			o.emit("resize_bytes(&%s,%s,%d);", a[0], a[1], x.pos.Line)
		case "array.length":
			expr = a[0] + ".len"
		case "checked.index":
			o.emit("q_int %s = checked_index(%s,%s.len,%d);", x.dst, a[1], a[0], x.pos.Line)
			continue
		case "checked.byte":
			o.emit("unsigned char %s = checked_byte(%s,%d);", x.dst, a[0], x.pos.Line)
			continue
		case "array.load":
			expr = a[0] + ".data[" + a[1] + "]"
		case "array.store":
			o.emit("%s.data[%s] = %s;", a[0], a[1], a[2])
		case "const":
			expr = a[0]
			if x.typ == "int" {
				if expr == "-9223372036854775808" {
					expr = "INT64_MIN"
				} else {
					expr = "INT64_C(" + expr + ")"
				}
			}
		case "local", "load":
			expr = a[0]
		case "not":
			expr = "!" + a[0]
		case "checked.neg":
			expr = fmt.Sprintf("sub(0,%s,%d)", a[0], x.pos.Line)
		case "checked.add", "checked.sub", "checked.mul", "checked.divide", "checked.rem":
			expr = fmt.Sprintf("%s(%s,%s,%d)", strings.TrimPrefix(x.op, "checked."), a[0], a[1], x.pos.Line)
		case "==", "!=", "<", "<=", ">", ">=":
			if types[x.args[0]] == "String" {
				expr = "same(" + a[0] + "," + a[1] + ")"
				if x.op == "!=" {
					expr = "!" + expr
				}
			} else {
				expr = a[0] + " " + x.op + " " + a[1]
			}
		case "call":
			callee := o.funcs[x.callee]
			args := append([]string(nil), a...)
			for i, b := range callee.fields {
				if f.aggregate(b.typ.text) {
					args[i] = "&(" + args[i] + ")"
				}
			}
			if callee.start == nativeBody {
				args = append(args, strconv.Itoa(x.pos.Line))
			}
			expr = functionName(x.callee) + "(" + strings.Join(args, ", ") + ")"
		case "print":
			o.emit("print_%s(%s);", types[x.args[0]], a[0])
		case "store":
			o.emit("%s = %s;", a[0], a[1])
		case "return":
			o.emit("return %s;", strings.Join(a, ""))
		case "loop":
			o.emit("for (;;) {")
		case "while":
			o.emit("if (!%s) break;", a[0])
		case "if":
			o.emit("if (%s) {", a[0])
		case "unless":
			o.emit("if (!%s) {", a[0])
		case "else":
			o.emit("} else {")
		case "end":
			o.emit("}")
		default:
			op, ok := strings.CutPrefix(x.op, "collection.")
			if !ok {
				panic("unhandled IR operation " + x.op)
			}
			typ := types[x.args[0]]
			_, mut, _ := storageSignature(typ, op)
			args := append([]string(nil), a...)
			if mut {
				args[0] = "&(" + args[0] + ")"
			}
			expr = o.keep(x.typ, fmt.Sprintf("%s_%s(%s,%d)", op, ctype(typ), strings.Join(args, ","), x.pos.Line))
		}
		if x.dst != "" {
			types[x.dst] = x.typ
			o.emit("%s %s = %s;", ctype(x.typ), x.dst, expr)
			if f.temporary(x.op, x.typ) {
				guard(x.dst)
			}
		} else if expr != "" {
			o.emit("%s;", expr)
		}
	}
	o.emit("}")
}
