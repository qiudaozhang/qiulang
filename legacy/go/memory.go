package main

// A loan lasts through the call, including evaluation of later arguments.
// Overlap is conservatively checked at the root, even for distinct fields.
type loan struct {
	root string
	mut  bool
	at   token
}

func (p *parser) checkAccess(t token, v value, write bool) {
	for _, l := range p.loans {
		if l.root == v.root && (write || l.mut) {
			t.failRelated(l.at, "此前的借用从这里开始", "%s 借用冲突", v.root)
		}
	}
}
func (p *parser) borrow(t token, v value, mut bool) {
	if mut && (v.readonly || v.root == "") {
		t.fail("mut 需要可写变量，不能传入只读对象或临时值")
	}
	if v.root != "" {
		p.checkAccess(t, v, mut)
		p.loans = append(p.loans, loan{root: v.root, mut: mut, at: t})
	}
}

// Each live heap binding contributes one stack-local cleanup record.
func (p *parser) guard(n token, ptr, refs string) {
	p.emit("rt_guard g_%s; push_guard(&g_%s,%s,%s);", n.text, n.text, ptr, refs)
	p.drops[len(p.drops)-1]++
}
func (p *parser) release(start int) {
	for _, count := range p.drops[start:] {
		for i := 0; i < count; i++ {
			if p.ir != nil {
				p.record(p.ts[p.i-1], "guard.drop", "", "")
			} else {
				p.emit("pop_guard();")
			}
		}
	}
}
func (p *parser) sharedLocal() {
	typ := p.readType()
	p.valid(typ)
	if p.classes[typ.text] == nil {
		typ.fail("shared 只支持类类型")
	}
	n := p.name()
	if p.lookup(n).typ != "" {
		n.fail("变量 %s 已定义", n.text)
	}
	p.need("=")
	src := p.expr(1)
	src.check(n, typ.text)
	p.need(";")
	if p.ir != nil {
		dst := value{typ: typ.text, code: "v_" + n.text, root: n.text, readonly: true, shared: true}
		op := "shared.new"
		if src.shared {
			op = "shared.alias"
		}
		p.record(n, op, dst.code, typ.text, src.code)
		// The box owns its item before source temporaries are released.
		p.flush(0)
		p.record(n, "shared.guard", "", "", dst.code)
		p.drops[len(p.drops)-1]++
		p.scopes[len(p.scopes)-1][n.text] = dst
		return
	}
	box := "rc_" + n.text
	c := ctype(typ.text)
	if src.shared {
		p.emit("box_%s *%s = rc_%s;", c, box, src.root)
		p.emit("retain(&%s->refs,%d);", box, n.pos.Line)
	} else {
		p.emit("box_%s *%s = allocate(1,sizeof(box_%s),%d);", c, box, c, n.pos.Line)
		p.emit("%s->refs=1; %s->item=%s;", box, box, p.keep(typ.text, src.code))
	}
	p.flush(0)
	p.guard(n, box, "&"+box+"->refs")
	p.emit("g_%s.drop=release_%s;", n.text, c)
	p.scopes[len(p.scopes)-1][n.text] = value{typ: typ.text, code: box + "->item", root: n.text, readonly: true, shared: true}
}

// Managed values in expression temporaries live to the end of their statement.
// Persistent bindings are registered after the expression has been cleaned up.
func (p *parser) keep(typ, code string) string {
	if p.managed[typ] {
		return "keep_" + ctype(typ) + "(" + code + ")"
	}
	return code
}
func (p *parser) protect(v value, temporary bool) {
	p.id++
	p.emit("rt_guard guard%d; protect(&guard%d,&%s,drop_%s);", p.id, p.id, v.code, ctype(v.typ))
	if temporary {
		p.pending++
	} else {
		p.drops[len(p.drops)-1]++
	}
}
func (p *parser) flush(mark int) {
	for p.pending > mark {
		if p.ir != nil {
			p.record(p.ts[p.i-1], "temp.drop", "", "")
		} else {
			p.emit("pop_guard();")
		}
		p.pending--
	}
}
