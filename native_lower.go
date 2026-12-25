package main

import (
	"fmt"
	"strconv"
)

type nativeSlotKind int

const (
	nativeValue nativeSlotKind = iota
	nativePlace
	nativeClassRef
	nativeSharedBox
)

type nativeSlot struct {
	typ  string
	kind nativeSlotKind
	off  int
	size int
}

type nativePlannedInstr struct {
	x          instruction
	args       []*nativeSlot
	dst        *nativeSlot
	guardOff   int
	tempGuard  bool
	scratchOff int
	literalOff int
}

type nativeParamPlan struct {
	name   string
	typ    string
	slot   *nativeSlot
	argOff int
}

type nativePlan struct {
	instrs     []nativePlannedInstr
	params     []nativeParamPlan
	frame      int
	outBytes   int
	saveLR     int
	saveRet    int
	funcReturn bool
}

func addrFromSP(a *arm64Asm, reg uint32, off int) {
	if off == 0 {
		a.addImm(reg, regSP, 0)
	} else if off <= 4095 {
		a.addImm(reg, regSP, uint32(off))
	} else {
		a.movImm(reg, uint64(off))
		a.addReg(reg, regSP, reg)
	}
}

func (t *nativeTypes) argBlockSize(d *decl, base int) (int, error) {
	n := 0
	for _, b := range d.fields {
		if t.passIndirect(b.typ.text) {
			n += 8
			continue
		}
		sz, err := t.layout(b.typ.text)
		if err != nil {
			return 0, err
		}
		n += sz
	}
	return n, nil
}

func nativeManualGuard(op string) bool {
	switch op {
	case "string.param.retain", "string.guard", "class.guard", "shared.guard", "array.alloc.guarded":
		return true
	}
	return false
}

func nativeGenericTail(op string) bool {
	switch op {
	case "class.field", "shared.new", "shared.alias", "shared.guard", "array.alloc.guarded":
		return false
	}
	return true
}

func planNativeFunction(p *CheckedProgram, f *functionIR, t *nativeTypes) (*nativePlan, error) {
	d := f.decl
	plan := &nativePlan{}
	maxArgs := 0
	for _, x := range f.code {
		if x.op != "call" {
			continue
		}
		callee := p.funcs[x.callee]
		if callee == nil {
			return nil, fmt.Errorf("native 调用目标 %s 缺少声明", x.callee)
		}
		n, err := t.argBlockSize(callee, x.pos.Line)
		if err != nil {
			return nil, err
		}
		if n > maxArgs {
			maxArgs = n
		}
	}
	plan.outBytes = 0
	if maxArgs > 0 {
		plan.outBytes = alignNative16(maxArgs)
	}
	plan.saveLR = plan.outBytes
	plan.saveRet = plan.outBytes + 8
	next := plan.outBytes + 16
	alloc := func(size int) (int, error) {
		if size < 0 {
			return 0, fmt.Errorf("native 负大小")
		}
		next = (next + 7) &^ 7
		off := next
		next += size
		if next > 32752 {
			return 0, fmt.Errorf("native 函数 %s 栈帧超出寻址范围", d.name.text)
		}
		return off, nil
	}
	slots := map[string]*nativeSlot{}
	argOff := 0
	for _, b := range d.fields {
		typ := b.typ.text
		sl := &nativeSlot{typ: typ}
		startArg := argOff
		if t.passIndirect(typ) {
			sl.kind = nativeClassRef
			sz, err := t.layout(typ)
			if err != nil {
				return nil, err
			}
			sl.size = sz
			off, err := alloc(8)
			if err != nil {
				return nil, err
			}
			sl.off = off
			argOff += 8
		} else {
			sl.kind = nativeValue
			sz, err := t.layout(typ)
			if err != nil {
				return nil, err
			}
			sl.size = sz
			off, err := alloc(sz)
			if err != nil {
				return nil, err
			}
			sl.off = off
			argOff += sz
		}
		name := "v_" + b.name.text
		slots[name] = sl
		plan.params = append(plan.params, nativeParamPlan{name: name, typ: typ, slot: sl, argOff: startArg})
	}
	for _, x := range f.code {
		pi := nativePlannedInstr{x: x, guardOff: -1}
		var argSlots []*nativeSlot
		if x.op != "const" && x.op != "string.literal" {
			for _, name := range x.args {
				sl := slots[name]
				if sl == nil {
					return nil, fmt.Errorf("native 未定义槽 %s（函数 %s）", name, d.name.text)
				}
				argSlots = append(argSlots, sl)
			}
		}
		pi.args = argSlots
		if nativeManualGuard(x.op) {
			off, err := alloc(32)
			if err != nil {
				return nil, err
			}
			pi.guardOff = off
		}
		if pi.guardOff < 0 && x.dst != "" && nativeGenericTail(x.op) && f.temporary(x.op, x.typ) {
			off, err := alloc(32)
			if err != nil {
				return nil, err
			}
			pi.guardOff = off
			pi.tempGuard = true
		}
		if x.op == "class.replace" && len(argSlots) == 2 {
			sz, err := t.layout(argSlots[0].typ)
			if err != nil {
				return nil, err
			}
			off, err := alloc(sz)
			if err != nil {
				return nil, err
			}
			pi.scratchOff = off
		}
		if x.op == "collection.replace" && len(argSlots) >= 1 {
			elem := nativeElementType(argSlots[0].typ)
			sz, err := t.layout(elem)
			if err != nil {
				return nil, err
			}
			off, err := alloc(sz)
			if err != nil {
				return nil, err
			}
			pi.scratchOff = off
		}
		if x.op == "collection.store" && len(argSlots) >= 1 {
			k, v := nativeMapTypes(argSlots[0].typ)
			ks, err := t.layout(k)
			if err != nil {
				return nil, err
			}
			vs, err := t.layout(v)
			if err != nil {
				return nil, err
			}
			off, err := alloc(ks + vs)
			if err != nil {
				return nil, err
			}
			pi.scratchOff = off
		}
		if x.op == "array.literal" {
			elemSize := 8
			if x.typ == "byte[]" {
				elemSize = 1
			}
			sz := len(x.args) * elemSize
			if sz > 0 {
				off, err := alloc(sz)
				if err != nil {
					return nil, err
				}
				pi.literalOff = off
			}
		}
		if x.dst != "" {
			sl := &nativeSlot{typ: x.typ}
			sz, err := t.layout(x.typ)
			if err != nil {
				return nil, err
			}
			sl.size = sz
			switch x.op {
			case "class.field":
				sl.kind = nativePlace
				off, err := alloc(8)
				if err != nil {
					return nil, err
				}
				sl.off = off
			case "shared.new", "shared.alias":
				sl.kind = nativeSharedBox
				off, err := alloc(8)
				if err != nil {
					return nil, err
				}
				sl.off = off
			default:
				sl.kind = nativeValue
				off, err := alloc(sz)
				if err != nil {
					return nil, err
				}
				sl.off = off
			}
			pi.dst = sl
			slots[x.dst] = sl
		}
		plan.instrs = append(plan.instrs, pi)
	}
	plan.frame = alignNative16(next)
	return plan, nil
}

type nativeLowerer struct {
	a        *arm64Asm
	p        *CheckedProgram
	f        *functionIR
	t        *nativeTypes
	rt       nativeRuntime
	labels   map[string]int
	plan     *nativePlan
	epilogue int

	stubLabels map[nativeFailure]int
	stubOrder  []nativeFailure
	dynStubs   []nativeDynStub
	dynIndex   map[nativeDynKey]int
}

type nativeDynKey struct {
	slot *nativeSlot
	msg  string
}

type nativeDynStub struct {
	slot  *nativeSlot
	msg   string
	label int
}

func (l *nativeLowerer) dynStub(slot *nativeSlot, msg string) int {
	key := nativeDynKey{slot: slot, msg: msg}
	if l.dynIndex == nil {
		l.dynIndex = map[nativeDynKey]int{}
	}
	if label, ok := l.dynIndex[key]; ok {
		return label
	}
	label := l.a.newLabel()
	l.dynIndex[key] = label
	l.dynStubs = append(l.dynStubs, nativeDynStub{slot: slot, msg: msg, label: label})
	return label
}

func (l *nativeLowerer) stub(line int, msg string) int {
	key := nativeFailure{line: line, msg: msg}
	if label, ok := l.stubLabels[key]; ok {
		return label
	}
	label := l.a.newLabel()
	l.stubLabels[key] = label
	l.stubOrder = append(l.stubOrder, key)
	return label
}

func (l *nativeLowerer) slotAddr(sl *nativeSlot, reg uint32) {
	if sl == nil {
		return
	}
	switch sl.kind {
	case nativeValue:
		addrFromSP(l.a, reg, sl.off)
	case nativePlace, nativeClassRef:
		l.a.ldrImm(reg, regSP, uint32(sl.off))
	case nativeSharedBox:
		l.a.ldrImm(reg, regSP, uint32(sl.off))
		l.a.addImm(reg, reg, 8)
	}
}

func (l *nativeLowerer) boxPtr(sl *nativeSlot, reg uint32) {
	l.a.ldrImm(reg, regSP, uint32(sl.off))
}

func (l *nativeLowerer) loadScalar(sl *nativeSlot, reg uint32) {
	if sl.kind == nativeValue {
		l.a.ldrImm(reg, regSP, uint32(sl.off))
		return
	}
	tmp := uint32(16)
	if reg == 16 {
		tmp = 17
	}
	l.slotAddr(sl, tmp)
	l.a.ldrImm(reg, tmp, 0)
}

func (l *nativeLowerer) storeScalar(sl *nativeSlot, reg uint32) {
	l.a.strImm(reg, regSP, uint32(sl.off))
}

func (l *nativeLowerer) pushGuard(guardOff int, setup func()) {
	if guardOff < 0 {
		return
	}
	addrFromSP(l.a, 0, guardOff)
	setup()
	l.a.bl(l.rt.pushGuard)
}

// keepTo copies/retains a value addressed by src into the address in x0.
// Callers set x0 first.
func (l *nativeLowerer) keepTo(src *nativeSlot, typ string) error {
	a := l.a
	switch {
	case !l.t.isAggregate(typ) || typ == "index" || typ == "byte":
		l.slotAddr(src, 1)
		a.ldrImm(14, 1, 0)
		a.strImm(14, 0, 0)
	case typ == "String":
		l.slotAddr(src, 1)
		a.bl(l.rt.keepString)
	case typ == "int[]" || typ == "byte[]":
		l.slotAddr(src, 1)
		sz, err := l.t.layout(typ)
		if err != nil {
			return err
		}
		a.copyWords(0, 1, sz)
	case container(typ):
		a.movReg(12, 0)
		l.slotAddr(src, 1)
		a.ldrImm(13, 1, 0)
		skip := a.newLabel()
		a.cbz(13, skip)
		a.movReg(0, 13)
		a.movImm(1, 0)
		a.bl(l.rt.retain)
		a.bind(skip)
		a.strImm(13, 12, 0)
	case l.t.isClass(typ):
		l.slotAddr(src, 1)
		a.bl(l.t.keepLabel[typ])
	default:
		return fmt.Errorf("native 无法保留类型 %s", typ)
	}
	return nil
}

func (l *nativeLowerer) dropAt(addrReg uint32, typ string) error {
	if !l.t.needsDrop(typ) {
		return nil
	}
	a := l.a
	a.movReg(0, addrReg)
	switch {
	case typ == "String":
		a.bl(l.rt.dropString)
	case container(typ):
		a.bl(l.t.dropLabel[typ])
	case l.t.isClass(typ):
		a.bl(l.t.dropLabel[typ])
	default:
		return fmt.Errorf("native 无法释放类型 %s", typ)
	}
	return nil
}

func (l *nativeLowerer) guardCallback(typ string) (int, error) {
	switch {
	case typ == "String":
		return l.rt.dropString, nil
	case container(typ):
		if l.t.dropLabel[typ] == 0 {
			return 0, fmt.Errorf("native 缺少 %s 清理助手", typ)
		}
		return l.t.dropLabel[typ], nil
	case l.t.isClass(typ) && l.t.managed[typ]:
		return l.t.dropLabel[typ], nil
	}
	return 0, fmt.Errorf("native 类型 %s 不需要清理", typ)
}

func (l *nativeLowerer) autoTempGuard(pi *nativePlannedInstr) error {
	if !pi.tempGuard || pi.guardOff < 0 || pi.dst == nil {
		return nil
	}
	cb, err := l.guardCallback(pi.x.typ)
	if err != nil {
		return err
	}
	l.pushGuard(pi.guardOff, func() {
		l.slotAddr(pi.dst, 1)
		l.a.movImm(2, 0)
		l.a.leaLabel(3, cb)
	})
	return nil
}

func (l *nativeLowerer) lineOf(x instruction) int {
	if x.pos.Line > 0 {
		return x.pos.Line
	}
	return 1
}

func lowerNativeFunction(a *arm64Asm, p *CheckedProgram, f *functionIR, labels map[string]int, rt nativeRuntime, t *nativeTypes) error {
	d := f.decl
	if err := validateNativeSignature(d); err != nil {
		return err
	}
	plan, err := planNativeFunction(p, f, t)
	if err != nil {
		return err
	}
	l := &nativeLowerer{
		a: a, p: p, f: f, t: t, rt: rt, labels: labels, plan: plan,
		epilogue:   a.newLabel(),
		stubLabels: map[nativeFailure]int{},
		dynIndex:   map[nativeDynKey]int{},
	}
	adjustNativeSP(a, plan.frame, true)
	a.strImm(30, regSP, uint32(plan.saveLR))
	a.strImm(8, regSP, uint32(plan.saveRet))
	for _, prm := range plan.params {
		if l.t.passIndirect(prm.typ) {
			a.ldrImm(16, 0, uint32(prm.argOff))
			a.strImm(16, regSP, uint32(prm.slot.off))
			continue
		}
		for off := 0; off < prm.slot.size; off += 8 {
			a.ldrImm(16, 0, uint32(prm.argOff+off))
			a.strImm(16, regSP, uint32(prm.slot.off+off))
		}
	}

	flow := []nativeFlow{}
	for i := range plan.instrs {
		pi := &plan.instrs[i]
		if err := l.lowerInstr(pi, &flow); err != nil {
			return err
		}
	}
	if len(flow) != 0 {
		return fmt.Errorf("native 控制流未闭合（函数 %s）", d.name.text)
	}
	a.bind(l.epilogue)
	a.ldrImm(30, regSP, uint32(plan.saveLR))
	adjustNativeSP(a, plan.frame, false)
	a.ret()
	for _, key := range l.stubOrder {
		a.bind(l.stubLabels[key])
		a.movImm(0, uint64(key.line))
		a.leaString(1, key.msg)
		a.movImm(2, uint64(len(key.msg)))
		a.b(rt.fail)
	}
	for _, ds := range l.dynStubs {
		a.bind(ds.label)
		l.loadScalar(ds.slot, 0)
		a.leaString(1, ds.msg)
		a.movImm(2, uint64(len(ds.msg)))
		a.b(rt.fail)
	}
	return nil
}

func (l *nativeLowerer) lowerInstr(pi *nativePlannedInstr, flow *[]nativeFlow) error {
	a := l.a
	x := pi.x
	d := l.f.decl
	types := func() string {
		if len(pi.args) > 0 {
			return pi.args[0].typ
		}
		return ""
	}
	arg := func(i int) *nativeSlot {
		if i >= len(pi.args) {
			return nil
		}
		return pi.args[i]
	}
	finishGeneric := func() error {
		return l.autoTempGuard(pi)
	}
	switch x.op {
	case "const":
		if x.typ == "int" {
			n, err := strconv.ParseInt(x.args[0], 10, 64)
			if err != nil {
				return fmt.Errorf("native 常量无效 %s", x.args[0])
			}
			a.movImm(0, uint64(n))
		} else if x.typ == "bool" {
			if x.args[0] != "true" && x.args[0] != "false" {
				return fmt.Errorf("native bool 常量无效 %s", x.args[0])
			}
			var v uint64
			if x.args[0] == "true" {
				v = 1
			}
			a.movImm(0, v)
		} else {
			return fmt.Errorf("native 后端暂不支持常量类型 %s（函数 %s）", x.typ, d.name.text)
		}
		l.storeScalar(pi.dst, 0)
	case "local", "load":
		l.loadScalar(arg(0), 0)
		l.storeScalar(pi.dst, 0)
	case "store":
		l.slotAddr(arg(0), 15)
		l.loadScalar(arg(1), 0)
		a.strImm(0, 15, 0)
	case "checked.neg":
		l.loadScalar(arg(0), 1)
		a.negsReg(0, 1)
		a.bCond(condVS, l.stub(l.lineOf(x), nativeOverflow))
		l.storeScalar(pi.dst, 0)
	case "checked.add", "checked.sub", "checked.mul", "checked.divide", "checked.rem":
		if x.op == "checked.mul" {
			l.loadScalar(arg(0), 1)
			l.loadScalar(arg(1), 2)
			a.mulReg(0, 1, 2)
			a.smulh(16, 1, 2)
			a.asrImm(17, 0, 63)
			a.cmpReg(16, 17)
			a.bCond(condNE, l.stub(l.lineOf(x), nativeOverflow))
			l.storeScalar(pi.dst, 0)
			break
		}
		l.loadScalar(arg(0), 1)
		l.loadScalar(arg(1), 2)
		switch x.op {
		case "checked.add":
			a.addsReg(0, 1, 2)
			a.bCond(condVS, l.stub(l.lineOf(x), nativeOverflow))
		case "checked.sub":
			a.subsReg(0, 1, 2)
			a.bCond(condVS, l.stub(l.lineOf(x), nativeOverflow))
		case "checked.divide":
			ok := a.newLabel()
			a.cbz(2, l.stub(l.lineOf(x), nativeDivideZero))
			a.movImm(16, uint64(1)<<63)
			a.cmpReg(1, 16)
			a.bCond(condNE, ok)
			a.movImm(17, ^uint64(0))
			a.cmpReg(2, 17)
			a.bCond(condEQ, l.stub(l.lineOf(x), nativeOverflow))
			a.bind(ok)
			a.sdiv(0, 1, 2)
		case "checked.rem":
			remDone := a.newLabel()
			remBody := a.newLabel()
			a.cbz(2, l.stub(l.lineOf(x), nativeDivideZero))
			a.movImm(17, ^uint64(0))
			a.cmpReg(2, 17)
			a.bCond(condNE, remBody)
			a.movImm(0, 0)
			a.b(remDone)
			a.bind(remBody)
			a.sdiv(16, 1, 2)
			a.msub(0, 16, 2, 1)
			a.bind(remDone)
		}
		l.storeScalar(pi.dst, 0)
	case "not":
		l.loadScalar(arg(0), 1)
		a.cmpImm(1, 0)
		a.cset(0, condEQ)
		l.storeScalar(pi.dst, 0)
	case "<", "<=", ">", ">=", "==", "!=":
		typ := types()
		if typ == "String" {
			if x.op != "==" && x.op != "!=" {
				return fmt.Errorf("native 不支持 String 排序比较（函数 %s）", d.name.text)
			}
			l.slotAddr(arg(0), 0)
			l.slotAddr(arg(1), 1)
			a.bl(l.rt.stringSame)
			if x.op == "!=" {
				a.cmpImm(0, 0)
				a.cset(0, condEQ)
			}
			l.storeScalar(pi.dst, 0)
			break
		}
		if typ != "int" && typ != "bool" {
			return fmt.Errorf("native 后端暂不支持比较类型 %s（函数 %s）", typ, d.name.text)
		}
		if (x.op == "<" || x.op == "<=" || x.op == ">" || x.op == ">=") && typ != "int" {
			return fmt.Errorf("native 后端不支持 bool 排序比较（函数 %s）", d.name.text)
		}
		l.loadScalar(arg(0), 1)
		l.loadScalar(arg(1), 2)
		a.cmpReg(1, 2)
		cond := map[string]uint32{"<": condLT, "<=": condLE, ">": condGT, ">=": condGE, "==": condEQ, "!=": condNE}[x.op]
		a.cset(0, cond)
		l.storeScalar(pi.dst, 0)
	case "call":
		callee := l.p.funcs[x.callee]
		if callee == nil {
			return fmt.Errorf("native 调用目标 %s 缺少声明", x.callee)
		}
		label, ok := l.labels[x.callee]
		if !ok {
			return fmt.Errorf("native 调用目标 %s 不在可达函数中", x.callee)
		}
		off := 0
		for i, b := range callee.fields {
			typ := b.typ.text
			if l.t.passIndirect(typ) {
				l.slotAddr(arg(i), 16)
				addrFromSP(a, 17, off)
				a.strImm(16, 17, 0)
				off += 8
				continue
			}
			sz, err := l.t.layout(typ)
			if err != nil {
				return err
			}
			l.slotAddr(arg(i), 16)
			addrFromSP(a, 17, off)
			a.copyWords(17, 16, sz)
			off += sz
		}
		isClassRet := l.t.isClass(callee.ret.text)
		if isClassRet {
			l.slotAddr(pi.dst, 8)
		}
		addrFromSP(a, 0, 0)
		if callee.start == nativeBody {
			a.movImm(1, uint64(l.lineOf(x)))
		}
		a.bl(label)
		if x.typ != "" && x.typ != "void" {
			if isClassRet {
				// Callee wrote through x8.
			} else {
				sz, err := l.t.layout(x.typ)
				if err != nil {
					return err
				}
				switch x.typ {
				case "int", "bool":
					a.strImm(0, regSP, uint32(pi.dst.off))
				case "String", "byte[]":
					a.strImm(0, regSP, uint32(pi.dst.off))
					a.strImm(1, regSP, uint32(pi.dst.off+8))
					a.strImm(2, regSP, uint32(pi.dst.off+16))
				case "int[]":
					a.strImm(0, regSP, uint32(pi.dst.off))
					a.strImm(1, regSP, uint32(pi.dst.off+8))
				default:
					if container(x.typ) {
						a.strImm(0, regSP, uint32(pi.dst.off))
					} else {
						for k := 0; k < sz; k += 8 {
							a.strImm(0, regSP, uint32(pi.dst.off+k))
						}
					}
				}
			}
		}
		return finishGeneric()
	case "print":
		typ := types()
		switch typ {
		case "int":
			l.loadScalar(arg(0), 0)
			a.bl(l.rt.printInt)
		case "bool":
			l.loadScalar(arg(0), 0)
			a.bl(l.rt.printBool)
		case "String":
			l.slotAddr(arg(0), 0)
			a.bl(l.rt.printStr)
		default:
			return fmt.Errorf("native 后端暂不支持 println(%s)（函数 %s）", typ, d.name.text)
		}
	case "return":
		if d.ret.text != "void" {
			sl := arg(0)
			switch d.ret.text {
			case "int", "bool":
				l.loadScalar(sl, 0)
			case "String":
				l.slotAddr(sl, 16)
				a.ldrImm(0, 16, 0)
				a.ldrImm(1, 16, 8)
				a.ldrImm(2, 16, 16)
			case "int[]":
				l.slotAddr(sl, 16)
				a.ldrImm(0, 16, 0)
				a.ldrImm(1, 16, 8)
			case "byte[]":
				l.slotAddr(sl, 16)
				a.ldrImm(0, 16, 0)
				a.ldrImm(1, 16, 8)
				a.ldrImm(2, 16, 16)
			default:
				if l.t.isClass(d.ret.text) {
					a.ldrImm(0, regSP, uint32(l.plan.saveRet))
					l.slotAddr(sl, 1)
					sz, err := l.t.layout(d.ret.text)
					if err != nil {
						return err
					}
					a.copyWords(0, 1, sz)
				} else if container(d.ret.text) {
					l.slotAddr(sl, 16)
					a.ldrImm(0, 16, 0)
				} else {
					return fmt.Errorf("native 后端暂不支持返回类型 %s（函数 %s）", d.ret.text, d.name.text)
				}
			}
		}
		a.b(l.epilogue)
	case "if", "unless":
		elseLabel := a.newLabel()
		endLabel := a.newLabel()
		l.loadScalar(arg(0), 0)
		if x.op == "if" {
			a.cbz(0, elseLabel)
		} else {
			a.cbnz(0, elseLabel)
		}
		*flow = append(*flow, nativeFlow{kind: "if", elseLabel: elseLabel, endLabel: endLabel})
	case "else":
		if len(*flow) == 0 || (*flow)[len(*flow)-1].kind != "if" {
			return fmt.Errorf("native else 结构无效（函数 %s）", d.name.text)
		}
		fr := &(*flow)[len(*flow)-1]
		a.b(fr.endLabel)
		a.bind(fr.elseLabel)
		fr.kind = "else"
		fr.hasElse = true
	case "end":
		if len(*flow) == 0 {
			return fmt.Errorf("native end 结构无效（函数 %s）", d.name.text)
		}
		fr := (*flow)[len(*flow)-1]
		switch fr.kind {
		case "if":
			a.bind(fr.elseLabel)
			a.bind(fr.endLabel)
		case "else":
			a.bind(fr.endLabel)
		case "loop":
			a.b(fr.headLabel)
			a.bind(fr.endLabel)
		default:
			return fmt.Errorf("native 控制流状态无效（函数 %s）", d.name.text)
		}
		*flow = (*flow)[:len(*flow)-1]
	case "loop":
		head := a.newLabel()
		end := a.newLabel()
		a.bind(head)
		*flow = append(*flow, nativeFlow{kind: "loop", headLabel: head, endLabel: end})
	case "while":
		if len(*flow) == 0 || (*flow)[len(*flow)-1].kind != "loop" {
			return fmt.Errorf("native while 结构无效（函数 %s）", d.name.text)
		}
		l.loadScalar(arg(0), 0)
		a.cbz(0, (*flow)[len(*flow)-1].endLabel)
	case "guard.drop", "temp.drop":
		a.bl(l.rt.popGuard)
	default:
		if err := l.lowerAggregate(pi, finishGeneric); err != nil {
			return err
		}
	}
	return nil
}

func (l *nativeLowerer) lowerAggregate(pi *nativePlannedInstr, finish func() error) error {
	a := l.a
	x := pi.x
	t := l.t
	arg := func(i int) *nativeSlot {
		if i >= len(pi.args) {
			return nil
		}
		return pi.args[i]
	}
	line := l.lineOf(x)
	switch x.op {
	case "string.literal":
		raw, err := strconv.Unquote(x.args[0])
		if err != nil {
			return fmt.Errorf("native 字符串字面量无效")
		}
		a.leaString(0, raw)
		a.strImm(0, regSP, uint32(pi.dst.off))
		a.movImm(1, uint64(len(raw)))
		a.strImm(1, regSP, uint32(pi.dst.off+8))
		a.strImm(31, regSP, uint32(pi.dst.off+16))
	case "string.param.retain":
		sl := arg(0)
		l.slotAddr(sl, 16)
		a.ldrImm(0, 16, 16)
		skip := a.newLabel()
		a.cbz(0, skip)
		a.movImm(1, 0)
		a.bl(l.rt.retain)
		a.bind(skip)
		l.pushGuard(pi.guardOff, func() {
			l.slotAddr(sl, 1)
			a.movImm(2, 0)
			a.leaLabel(3, l.rt.dropString)
		})
	case "string.guard", "class.guard":
		sl := arg(0)
		cb, err := l.guardCallback(sl.typ)
		if err != nil {
			return err
		}
		l.pushGuard(pi.guardOff, func() {
			l.slotAddr(sl, 1)
			a.movImm(2, 0)
			a.leaLabel(3, cb)
		})
	case "shared.new":
		sl := arg(0)
		sz, err := t.layout(x.typ)
		if err != nil {
			return err
		}
		a.movImm(0, 1)
		a.movImm(1, uint64(8+sz))
		a.movImm(2, uint64(line))
		a.bl(l.rt.alloc)
		a.strImm(0, regSP, uint32(pi.dst.off))
		a.movImm(1, 1)
		a.strImm(1, 0, 0)
		a.ldrImm(15, regSP, uint32(pi.dst.off))
		a.addImm(0, 15, 8)
		l.slotAddr(sl, 1)
		a.bl(t.keepLabel[x.typ])
	case "shared.alias":
		sl := arg(0)
		l.boxPtr(sl, 15)
		a.movReg(0, 15)
		a.movImm(1, uint64(line))
		a.bl(l.rt.retain)
		a.strImm(15, regSP, uint32(pi.dst.off))
	case "shared.guard":
		sl := arg(0)
		l.pushGuard(pi.guardOff, func() {
			l.boxPtr(sl, 1)
			a.movReg(2, 1)
			a.leaLabel(3, t.releaseLabel[sl.typ])
		})
	case "class.field":
		sl := arg(0)
		off, _, ok := t.field(sl.typ, x.field)
		if !ok {
			return fmt.Errorf("native 类 %s 缺少字段 %s", sl.typ, x.field)
		}
		l.slotAddr(sl, 0)
		if off > 0 {
			if off <= 4095 {
				a.addImm(0, 0, uint32(off))
			} else {
				a.movImm(16, uint64(off))
				a.addReg(0, 0, 16)
			}
		}
		a.strImm(0, regSP, uint32(pi.dst.off))
	case "class.new":
		d := t.classes[x.typ]
		if d == nil {
			return fmt.Errorf("native 缺少类 %s", x.typ)
		}
		off := 0
		for i, b := range d.fields {
			addrFromSP(a, 0, pi.dst.off+off)
			if err := l.keepTo(arg(i), b.typ.text); err != nil {
				return err
			}
			sz, err := t.layout(b.typ.text)
			if err != nil {
				return err
			}
			off += sz
		}
	case "class.local", "class.copy", "class.return":
		addrFromSP(a, 0, pi.dst.off)
		if err := l.keepTo(arg(0), x.typ); err != nil {
			return err
		}
	case "class.replace":
		typ := arg(0).typ
		addrFromSP(a, 0, pi.scratchOff)
		if err := l.keepTo(arg(1), typ); err != nil {
			return err
		}
		l.slotAddr(arg(0), 0)
		if err := l.dropAt(0, typ); err != nil {
			return err
		}
		l.slotAddr(arg(0), 0)
		addrFromSP(a, 1, pi.scratchOff)
		sz, err := t.layout(typ)
		if err != nil {
			return err
		}
		a.copyWords(0, 1, sz)
	case "string.bytes.copy", "string.bytes.take":
		addrFromSP(a, 0, pi.dst.off)
		l.slotAddr(arg(0), 1)
		if x.op == "string.bytes.take" {
			a.movImm(2, 1)
		} else {
			a.movImm(2, 0)
		}
		a.movImm(3, uint64(line))
		a.bl(l.rt.stringBytes)
	case "string.retain", "string.local.retain", "string.return.retain":
		addrFromSP(a, 0, pi.dst.off)
		l.slotAddr(arg(0), 1)
		a.bl(l.rt.keepString)
	case "string.replace":
		l.slotAddr(arg(0), 0)
		l.slotAddr(arg(1), 1)
		a.bl(l.rt.replaceString)
	case "string.concat":
		addrFromSP(a, 0, pi.dst.off)
		l.slotAddr(arg(0), 1)
		l.slotAddr(arg(1), 2)
		a.movImm(3, uint64(line))
		a.bl(l.rt.concat)
	case "string.appendInt":
		addrFromSP(a, 0, pi.dst.off)
		l.slotAddr(arg(0), 1)
		l.loadScalar(arg(1), 2)
		a.movImm(3, uint64(line))
		a.bl(l.rt.appendInt)
	case "string.int":
		addrFromSP(a, 0, pi.dst.off)
		l.loadScalar(arg(0), 1)
		a.movImm(2, uint64(line))
		a.bl(l.rt.stringInt)
	case "string.bool":
		addrFromSP(a, 0, pi.dst.off)
		l.loadScalar(arg(0), 1)
		a.bl(l.rt.stringBool)
	case "string.length":
		l.slotAddr(arg(0), 0)
		a.bl(l.rt.stringLength)
		l.storeScalar(pi.dst, 0)
	case "string.byteLength":
		l.slotAddr(arg(0), 16)
		a.ldrImm(0, 16, 8)
		l.storeScalar(pi.dst, 0)
	case "string.isEmpty":
		l.slotAddr(arg(0), 16)
		a.ldrImm(0, 16, 8)
		a.cmpImm(0, 0)
		a.cset(0, condEQ)
		l.storeScalar(pi.dst, 0)
	case "string.byteAt":
		l.slotAddr(arg(0), 0)
		l.loadScalar(arg(1), 1)
		a.movImm(2, uint64(line))
		a.bl(l.rt.stringByteAt)
		l.storeScalar(pi.dst, 0)
	case "string.contains":
		l.slotAddr(arg(0), 0)
		l.slotAddr(arg(1), 1)
		a.bl(l.rt.stringContains)
		l.storeScalar(pi.dst, 0)
	case "string.substring", "string.byteSlice":
		addrFromSP(a, 0, pi.dst.off)
		l.slotAddr(arg(0), 1)
		l.loadScalar(arg(1), 2)
		l.loadScalar(arg(2), 3)
		a.movImm(4, uint64(line))
		if x.op == "string.substring" {
			a.bl(l.rt.stringSub)
		} else {
			a.bl(l.rt.stringByteSlice)
		}
	case "array.alloc.guarded":
		l.loadScalar(arg(0), 0)
		a.movImm(1, uint64(line))
		if x.typ == "byte[]" {
			a.bl(l.rt.makeBytes)
			a.strImm(0, regSP, uint32(pi.dst.off))
			a.strImm(1, regSP, uint32(pi.dst.off+8))
			a.strImm(2, regSP, uint32(pi.dst.off+16))
			l.pushGuard(pi.guardOff, func() {
				addrFromSP(a, 1, pi.dst.off)
				a.movImm(2, 0)
				a.leaLabel(3, l.rt.dropString)
			})
		} else {
			a.bl(l.rt.makeSlice)
			a.strImm(0, regSP, uint32(pi.dst.off))
			a.strImm(1, regSP, uint32(pi.dst.off+8))
			l.pushGuard(pi.guardOff, func() {
				a.ldrImm(1, regSP, uint32(pi.dst.off))
				a.movImm(2, 0)
				a.movImm(3, 0)
			})
		}
	case "array.literal":
		if len(x.args) > 0 {
			addrFromSP(a, 15, pi.literalOff)
			for i, name := range pi.args {
				l.loadScalar(pi.args[i], 0)
				_ = name
				if x.typ == "byte[]" {
					if i > 4095 {
						return fmt.Errorf("native 字节数组字面量过大")
					}
					a.strbImm(0, 15, uint32(i))
				} else {
					if i*8 > 32760 {
						return fmt.Errorf("native 数组字面量过大")
					}
					a.strImm(0, 15, uint32(i*8))
				}
			}
			addrFromSP(a, 0, pi.literalOff)
		} else {
			a.movImm(0, 0)
		}
		a.strImm(0, regSP, uint32(pi.dst.off))
		a.movImm(1, uint64(len(x.args)))
		a.strImm(1, regSP, uint32(pi.dst.off+8))
		if x.typ == "byte[]" {
			a.strImm(31, regSP, uint32(pi.dst.off+16))
		}
	case "array.length":
		l.slotAddr(arg(0), 16)
		a.ldrImm(0, 16, 8)
		l.storeScalar(pi.dst, 0)
	case "checked.index":
		l.loadScalar(arg(1), 1)
		l.slotAddr(arg(0), 16)
		a.ldrImm(2, 16, 8)
		bad := l.stub(line, "array index out of bounds")
		a.cmpImm(1, 0)
		a.bCond(condLT, bad)
		a.cmpReg(1, 2)
		a.bCond(condGE, bad)
		l.storeScalar(pi.dst, 1)
	case "checked.byte":
		l.loadScalar(arg(0), 0)
		bad := l.stub(line, "byte out of range")
		a.cmpImm(0, 0)
		a.bCond(condLT, bad)
		a.cmpImm(0, 255)
		a.bCond(condGT, bad)
		l.storeScalar(pi.dst, 0)
	case "array.load":
		l.slotAddr(arg(0), 15)
		a.ldrImm(14, 15, 0)
		l.loadScalar(arg(1), 1)
		if arg(0).typ == "byte[]" {
			a.addReg(14, 14, 1)
			a.ldrbImm(0, 14, 0)
		} else {
			a.lslImm(1, 1, 3)
			a.addReg(14, 14, 1)
			a.ldrImm(0, 14, 0)
		}
		l.storeScalar(pi.dst, 0)
	case "array.store":
		l.slotAddr(arg(0), 15)
		a.ldrImm(14, 15, 0)
		l.loadScalar(arg(1), 1)
		l.loadScalar(arg(2), 2)
		if arg(0).typ == "byte[]" {
			a.addReg(14, 14, 1)
			a.strbImm(2, 14, 0)
		} else {
			a.lslImm(1, 1, 3)
			a.addReg(14, 14, 1)
			a.strImm(2, 14, 0)
		}
	case "array.resize":
		l.slotAddr(arg(0), 0)
		l.loadScalar(arg(1), 1)
		a.movImm(2, uint64(line))
		a.bl(l.rt.resizeBytes)
	case "collection.empty":
		a.strImm(31, regSP, uint32(pi.dst.off))
	default:
		if err := l.lowerCollection(pi); err != nil {
			return err
		}
	}
	return finish()
}
