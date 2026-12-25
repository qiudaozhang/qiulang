package main

import (
	"fmt"
	"strconv"
)

// amd64Runtime holds internal helper labels for the minimal Linux x86-64
// runtime. Every helper uses Linux syscalls directly; no libc or dynamic
// loader is involved.
type amd64Runtime struct {
	writeAll, exitSys, formatUint    int
	printInt, printBool, printString int
	fail                             int
}

type amd64Image struct {
	asm       *amd64Asm
	funcs     []*functionIR
	labels    map[string]int
	mainLabel int
}

func (p *CheckedProgram) amd64Image() (*amd64Image, error) {
	funcs, nativeDecls, err := p.reachableNativeFunctions()
	if err != nil {
		return nil, err
	}
	if len(nativeDecls) > 0 {
		return nil, nativeUnsupportedf("linux/amd64 原生后端暂不支持原生函数 %s", nativeDecls[0].name.text)
	}
	a := newAMD64Asm()
	rt := emitAMD64Runtime(a)
	labels := make(map[string]int, len(funcs))
	for _, f := range funcs {
		labels[f.decl.name.text] = a.newLabel()
	}
	for _, f := range funcs {
		if err := lowerAMD64Function(a, p, f, labels, rt); err != nil {
			return nil, err
		}
	}
	mainFn, ok := labels["main"]
	if !ok {
		return nil, fmt.Errorf("linux/amd64 原生镜像缺少入口函数 main")
	}
	mainLabel := a.newLabel()
	a.bind(mainLabel)
	// Linux enters _start with the initial stack at RSP. The Qiu ABI passes
	// an argument block pointer in RDI; main has no parameters here.
	a.movRegImm(RDI, 0)
	a.call(mainFn)
	a.movRegImm(RDI, 0)
	a.call(rt.exitSys)
	a.ud2()
	if err := a.resolve(); err != nil {
		return nil, err
	}
	return &amd64Image{asm: a, funcs: funcs, labels: labels, mainLabel: mainLabel}, nil
}

func (n *amd64Image) object() ([]byte, error) {
	if n == nil || n.asm == nil {
		return nil, fmt.Errorf("amd64 目标文件缺少代码镜像")
	}
	entry, ok := n.asm.labels[n.mainLabel]
	if !ok {
		return nil, fmt.Errorf("amd64 目标文件缺少入口标签")
	}
	return encodeELFObject(n.asm, entry)
}

func (n *amd64Image) executable() ([]byte, error) {
	if n == nil || n.asm == nil {
		return nil, fmt.Errorf("amd64 可执行文件缺少代码镜像")
	}
	entry, ok := n.asm.labels[n.mainLabel]
	if !ok {
		return nil, fmt.Errorf("amd64 可执行文件缺少入口标签")
	}
	return encodeELFExecutable(n.asm, entry)
}

// emitAMD64Runtime writes syscall helpers, output formatting and diagnostics.
// The helpers use only the stack, caller-saved registers and raw Linux
// syscalls (write and exit_group).
func emitAMD64Runtime(a *amd64Asm) amd64Runtime {
	var rt amd64Runtime
	rt.writeAll, rt.exitSys, rt.formatUint = a.newLabel(), a.newLabel(), a.newLabel()
	rt.printInt, rt.printBool, rt.printString = a.newLabel(), a.newLabel(), a.newLabel()
	rt.fail = a.newLabel()

	// writeAll(RDI=fd, RSI=buf, RDX=len): loop over partial writes.
	a.bind(rt.writeAll)
	{
		done := a.newLabel()
		loop := a.newLabel()
		a.testReg(RDX, RDX)
		a.jcc(ccEqual, done)
		a.bind(loop)
		a.movRegImm(RAX, 1) // SYS_write
		a.syscall()
		a.testReg(RAX, RAX)
		a.jcc(ccLessEq, done)
		a.addReg(RSI, RAX)
		a.subReg(RDX, RAX)
		a.testReg(RDX, RDX)
		a.jcc(ccNotEqual, loop)
		a.bind(done)
		a.ret()
	}

	// exitSys(RDI=status): SYS_exit_group never returns.
	a.bind(rt.exitSys)
	a.movRegImm(RAX, 231)
	a.syscall()
	a.ud2()

	// formatUint(RDI=value, RSI=end) -> RAX=start, RDX=length.
	a.bind(rt.formatUint)
	{
		loop := a.newLabel()
		a.movReg(RAX, RDI)
		a.movReg(R8, RSI)
		a.movReg(R9, RSI)
		a.movRegImm(RCX, 10)
		a.bind(loop)
		a.xorReg(RDX, RDX)
		a.divReg(RCX)
		a.addImm(RDX, '0')
		a.subImm(R9, 1)
		a.store8(RDX, R9, 0)
		a.testReg(RAX, RAX)
		a.jcc(ccNotEqual, loop)
		a.movReg(RAX, R9)
		a.movReg(RDX, R8)
		a.subReg(RDX, R9)
		a.ret()
	}

	// printInt(RDI=signed int64): decimal value and newline on stdout.
	a.bind(rt.printInt)
	{
		positive := a.newLabel()
		loop := a.newLabel()
		noSign := a.newLabel()
		a.subRSP(48)
		a.movReg(RAX, RDI)
		a.movRegImm(R10, 0)
		a.testReg(RAX, RAX)
		a.jcc(ccNotSign, positive)
		a.movRegImm(R10, 1)
		a.negReg(RAX)
		a.bind(positive)
		a.leaReg(R8, RSP, 32)
		a.movReg(R9, R8)
		a.movRegImm(RCX, 10)
		a.bind(loop)
		a.xorReg(RDX, RDX)
		a.divReg(RCX)
		a.addImm(RDX, '0')
		a.subImm(R9, 1)
		a.store8(RDX, R9, 0)
		a.testReg(RAX, RAX)
		a.jcc(ccNotEqual, loop)
		a.testReg(R10, R10)
		a.jcc(ccEqual, noSign)
		a.subImm(R9, 1)
		a.store8Imm(R9, 0, '-')
		a.bind(noSign)
		a.movReg(RSI, R9)
		a.movReg(RDX, R8)
		a.subReg(RDX, R9)
		a.movRegImm(RDI, 1)
		a.call(rt.writeAll)
		a.leaString(RSI, "\n")
		a.movRegImm(RDX, 1)
		a.movRegImm(RDI, 1)
		a.call(rt.writeAll)
		a.addRSP(48)
		a.ret()
	}

	// printBool(RDI=bool): "true\n" or "false\n" on stdout.
	a.bind(rt.printBool)
	{
		falseLabel := a.newLabel()
		writeLabel := a.newLabel()
		a.testReg(RDI, RDI)
		a.jcc(ccEqual, falseLabel)
		a.leaString(RSI, "true\n")
		a.movRegImm(RDX, 5)
		a.jmp(writeLabel)
		a.bind(falseLabel)
		a.leaString(RSI, "false\n")
		a.movRegImm(RDX, 6)
		a.bind(writeLabel)
		a.movRegImm(RDI, 1)
		a.jmp(rt.writeAll)
	}

	// printString(RDI=address of 24-byte String value): bytes and newline.
	a.bind(rt.printString)
	a.load64(RSI, RDI, 0)
	a.load64(RDX, RDI, 8)
	a.movRegImm(RDI, 1)
	a.call(rt.writeAll)
	a.leaString(RSI, "\n")
	a.movRegImm(RDX, 1)
	a.movRegImm(RDI, 1)
	a.jmp(rt.writeAll)

	// fail(RDI=line, RSI=message, RDX=length): report "line N: msg" on stderr
	// and terminate with status 1.
	a.bind(rt.fail)
	{
		a.subRSP(64)
		a.store64(RDI, RSP, 0)
		a.store64(RSI, RSP, 8)
		a.store64(RDX, RSP, 16)
		a.movRegImm(RDI, 2)
		a.leaString(RSI, "line ")
		a.movRegImm(RDX, 5)
		a.call(rt.writeAll)
		a.load64(RDI, RSP, 0)
		a.leaReg(RSI, RSP, 56)
		a.call(rt.formatUint)
		a.movReg(RSI, RAX)
		a.movRegImm(RDI, 2)
		a.call(rt.writeAll)
		a.movRegImm(RDI, 2)
		a.leaString(RSI, ": ")
		a.movRegImm(RDX, 2)
		a.call(rt.writeAll)
		a.movRegImm(RDI, 2)
		a.load64(RSI, RSP, 8)
		a.load64(RDX, RSP, 16)
		a.call(rt.writeAll)
		a.movRegImm(RDI, 2)
		a.leaString(RSI, "\n")
		a.movRegImm(RDX, 1)
		a.call(rt.writeAll)
		a.movRegImm(RDI, 1)
		a.call(rt.exitSys)
		a.ud2()
	}
	return rt
}

// --- scalar lowering for the minimal Linux x86-64 target ---

type amd64Slot struct {
	typ  string
	off  int // positive distance below RBP; the slot base is RBP-off
	size int
}

type amd64PlannedInstr struct {
	x    instruction
	args []*amd64Slot
	dst  *amd64Slot
}

type amd64Param struct {
	typ    string
	slot   *amd64Slot
	argOff int
}

type amd64Plan struct {
	instrs  []amd64PlannedInstr
	params  []amd64Param
	frame   int
	outDisp int
	outSize int
}

func amd64Scalar(typ string) bool { return typ == "int" || typ == "bool" }

func amd64OpAllowed(op string) bool {
	switch op {
	case "const", "local", "load", "store",
		"checked.neg", "checked.add", "checked.sub", "checked.mul", "checked.divide", "checked.rem",
		"not", "<", "<=", ">", ">=", "==", "!=",
		"call", "print", "return", "if", "unless", "else", "end", "loop", "while",
		"string.literal":
		return true
	}
	return false
}

func planAMD64Function(p *CheckedProgram, f *functionIR) (*amd64Plan, error) {
	d := f.decl
	if d.ret.text != "void" && !amd64Scalar(d.ret.text) {
		return nil, nativeUnsupportedf("linux/amd64 原生后端暂不支持返回类型 %s（函数 %s）", d.ret.text, d.name.text)
	}
	maxArgs := 0
	for _, x := range f.code {
		if x.op != "call" {
			continue
		}
		callee := p.funcs[x.callee]
		if callee == nil {
			return nil, fmt.Errorf("native 调用目标 %s 缺少声明", x.callee)
		}
		if callee.start == nativeBody {
			return nil, nativeUnsupportedf("linux/amd64 原生后端暂不支持原生函数 %s", x.callee)
		}
		if callee.ret.text != "void" && !amd64Scalar(callee.ret.text) {
			return nil, nativeUnsupportedf("linux/amd64 原生后端暂不支持返回类型 %s（函数 %s）", callee.ret.text, callee.name.text)
		}
		for _, b := range callee.fields {
			if !amd64Scalar(b.typ.text) {
				return nil, nativeUnsupportedf("linux/amd64 原生后端暂不支持参数类型 %s（函数 %s）", b.typ.text, callee.name.text)
			}
		}
		if n := len(callee.fields) * 8; n > maxArgs {
			maxArgs = n
		}
	}
	plan := &amd64Plan{outSize: alignNative16(maxArgs), outDisp: alignNative16(maxArgs)}
	next := plan.outSize
	alloc := func(size int) (int, error) {
		if size < 0 {
			return 0, fmt.Errorf("native 负大小")
		}
		next = (next + 7) &^ 7
		next += size
		if next > 1<<24 {
			return 0, nativeUnsupportedf("linux/amd64 原生后端栈帧过大（函数 %s）", d.name.text)
		}
		return next, nil
	}
	slots := map[string]*amd64Slot{}
	argOff := 0
	for _, b := range d.fields {
		typ := b.typ.text
		if !amd64Scalar(typ) {
			return nil, nativeUnsupportedf("linux/amd64 原生后端暂不支持参数类型 %s（函数 %s）", typ, d.name.text)
		}
		off, err := alloc(8)
		if err != nil {
			return nil, err
		}
		sl := &amd64Slot{typ: typ, off: off, size: 8}
		slots["v_"+b.name.text] = sl
		plan.params = append(plan.params, amd64Param{typ: typ, slot: sl, argOff: argOff})
		argOff += 8
	}
	for _, x := range f.code {
		if !amd64OpAllowed(x.op) {
			return nil, nativeUnsupportedf("linux/amd64 原生后端暂不支持指令 %s（函数 %s）", x.op, d.name.text)
		}
		pi := amd64PlannedInstr{x: x}
		if x.op != "const" && x.op != "string.literal" {
			for _, name := range x.args {
				sl := slots[name]
				if sl == nil {
					return nil, fmt.Errorf("native 未定义槽 %s（函数 %s）", name, d.name.text)
				}
				pi.args = append(pi.args, sl)
			}
		} else if x.op == "string.literal" {
			if x.typ != "String" {
				return nil, nativeUnsupportedf("linux/amd64 原生后端暂不支持字符串类型 %s（函数 %s）", x.typ, d.name.text)
			}
			if _, err := strconv.Unquote(x.args[0]); err != nil {
				return nil, fmt.Errorf("native 字符串字面量无效")
			}
		}
		if x.dst != "" {
			size := 8
			switch {
			case x.typ == "String":
				if x.op != "string.literal" {
					return nil, nativeUnsupportedf("linux/amd64 原生后端暂不支持字符串指令 %s（函数 %s）", x.op, d.name.text)
				}
				size = 24
			case amd64Scalar(x.typ):
			default:
				return nil, nativeUnsupportedf("linux/amd64 原生后端暂不支持类型 %s（函数 %s）", x.typ, d.name.text)
			}
			off, err := alloc(size)
			if err != nil {
				return nil, err
			}
			sl := &amd64Slot{typ: x.typ, off: off, size: size}
			pi.dst = sl
			slots[x.dst] = sl
		}
		plan.instrs = append(plan.instrs, pi)
	}
	plan.frame = alignNative16(next)
	return plan, nil
}

type amd64Lowerer struct {
	a        *amd64Asm
	p        *CheckedProgram
	f        *functionIR
	rt       amd64Runtime
	labels   map[string]int
	plan     *amd64Plan
	epilogue int

	stubs     map[nativeFailure]int
	stubOrder []nativeFailure
}

func (l *amd64Lowerer) stub(line int, msg string) int {
	key := nativeFailure{line: line, msg: msg}
	if label, ok := l.stubs[key]; ok {
		return label
	}
	label := l.a.newLabel()
	l.stubs[key] = label
	l.stubOrder = append(l.stubOrder, key)
	return label
}

func (l *amd64Lowerer) loadSlot(sl *amd64Slot, reg uint32) {
	l.a.load64(reg, RBP, int32(-sl.off))
}

func (l *amd64Lowerer) storeSlot(sl *amd64Slot, reg uint32) {
	l.a.store64(reg, RBP, int32(-sl.off))
}

func (l *amd64Lowerer) slotAddr(sl *amd64Slot, reg uint32) {
	l.a.leaReg(reg, RBP, int32(-sl.off))
}

func (l *amd64Lowerer) lineOf(x instruction) int {
	if x.pos.Line > 0 {
		return x.pos.Line
	}
	return 1
}

func lowerAMD64Function(a *amd64Asm, p *CheckedProgram, f *functionIR, labels map[string]int, rt amd64Runtime) error {
	d := f.decl
	if err := validateNativeSignature(d); err != nil {
		return err
	}
	plan, err := planAMD64Function(p, f)
	if err != nil {
		return err
	}
	l := &amd64Lowerer{
		a: a, p: p, f: f, rt: rt, labels: labels, plan: plan,
		epilogue: a.newLabel(), stubs: map[nativeFailure]int{},
	}
	a.bind(labels[d.name.text])
	a.pushRBP()
	a.movReg(RBP, RSP)
	if plan.frame > 0 {
		a.subRSP(int32(plan.frame))
	}
	for _, prm := range plan.params {
		a.load64(RAX, RDI, int32(prm.argOff))
		a.store64(RAX, RBP, int32(-prm.slot.off))
	}
	var flow []nativeFlow
	for i := range plan.instrs {
		if err := l.lower(&plan.instrs[i], &flow); err != nil {
			return err
		}
	}
	if len(flow) != 0 {
		return fmt.Errorf("amd64 控制流未闭合（函数 %s）", d.name.text)
	}
	a.bind(l.epilogue)
	a.movReg(RSP, RBP)
	a.popRBP()
	a.ret()
	for _, key := range l.stubOrder {
		a.bind(l.stubs[key])
		a.movRegImm(RDI, uint64(key.line))
		a.leaString(RSI, key.msg)
		a.movRegImm(RDX, uint64(len(key.msg)))
		a.jmp(rt.fail)
	}
	return nil
}

func (l *amd64Lowerer) lower(pi *amd64PlannedInstr, flow *[]nativeFlow) error {
	a := l.a
	x := pi.x
	d := l.f.decl
	arg := func(i int) *amd64Slot {
		if i >= len(pi.args) {
			return nil
		}
		return pi.args[i]
	}
	line := l.lineOf(x)
	unsupported := func(what string) error {
		return nativeUnsupportedf("linux/amd64 原生后端暂不支持 %s（函数 %s）", what, d.name.text)
	}
	switch x.op {
	case "const":
		if x.typ == "int" {
			n, err := strconv.ParseInt(x.args[0], 10, 64)
			if err != nil {
				return fmt.Errorf("native 常量无效 %s", x.args[0])
			}
			a.movRegImm(RAX, uint64(n))
		} else if x.typ == "bool" {
			if x.args[0] != "true" && x.args[0] != "false" {
				return fmt.Errorf("native bool 常量无效 %s", x.args[0])
			}
			var v uint64
			if x.args[0] == "true" {
				v = 1
			}
			a.movRegImm(RAX, v)
		} else {
			return unsupported("常量类型 " + x.typ)
		}
		l.storeSlot(pi.dst, RAX)
	case "string.literal":
		raw, err := strconv.Unquote(x.args[0])
		if err != nil {
			return fmt.Errorf("native 字符串字面量无效")
		}
		a.leaString(RAX, raw)
		a.store64(RAX, RBP, int32(-pi.dst.off))
		a.movRegImm(RCX, uint64(len(raw)))
		a.store64(RCX, RBP, int32(-pi.dst.off+8))
		a.movRegImm(RCX, 0)
		a.store64(RCX, RBP, int32(-pi.dst.off+16))
	case "local", "load":
		if arg(0) == nil || !amd64Scalar(arg(0).typ) || !amd64Scalar(pi.dst.typ) {
			return unsupported("非标量赋值")
		}
		l.loadSlot(arg(0), RAX)
		l.storeSlot(pi.dst, RAX)
	case "store":
		if len(pi.args) != 2 || !amd64Scalar(arg(0).typ) || !amd64Scalar(arg(1).typ) {
			return unsupported("非标量 store")
		}
		l.loadSlot(arg(1), RAX)
		l.storeSlot(arg(0), RAX)
	case "checked.neg":
		l.loadSlot(arg(0), RAX)
		a.negReg(RAX)
		a.jcc(ccOverflow, l.stub(line, nativeOverflow))
		l.storeSlot(pi.dst, RAX)
	case "checked.add", "checked.sub", "checked.mul", "checked.divide", "checked.rem":
		l.loadSlot(arg(0), RAX)
		l.loadSlot(arg(1), RCX)
		switch x.op {
		case "checked.add":
			a.addReg(RAX, RCX)
			a.jcc(ccOverflow, l.stub(line, nativeOverflow))
		case "checked.sub":
			a.subReg(RAX, RCX)
			a.jcc(ccOverflow, l.stub(line, nativeOverflow))
		case "checked.mul":
			a.imulReg(RAX, RCX)
			a.jcc(ccOverflow, l.stub(line, nativeOverflow))
		case "checked.divide":
			a.testReg(RCX, RCX)
			a.jcc(ccEqual, l.stub(line, nativeDivideZero))
			ok := a.newLabel()
			a.movRegImm(R8, uint64(1)<<63)
			a.cmpReg(RAX, R8)
			a.jcc(ccNotEqual, ok)
			a.movRegImm(R8, ^uint64(0))
			a.cmpReg(RCX, R8)
			a.jcc(ccEqual, l.stub(line, nativeOverflow))
			a.bind(ok)
			a.cqo()
			a.idivReg(RCX)
		case "checked.rem":
			a.testReg(RCX, RCX)
			a.jcc(ccEqual, l.stub(line, nativeDivideZero))
			doRem := a.newLabel()
			doneRem := a.newLabel()
			a.movRegImm(R8, ^uint64(0))
			a.cmpReg(RCX, R8)
			a.jcc(ccNotEqual, doRem)
			a.movRegImm(RAX, 0)
			a.jmp(doneRem)
			a.bind(doRem)
			a.cqo()
			a.idivReg(RCX)
			a.movReg(RAX, RDX)
			a.bind(doneRem)
		}
		l.storeSlot(pi.dst, RAX)
	case "not":
		l.loadSlot(arg(0), RAX)
		a.xorImm(RAX, 1)
		l.storeSlot(pi.dst, RAX)
	case "<", "<=", ">", ">=", "==", "!=":
		if len(pi.args) != 2 {
			return unsupported("比较参数数量")
		}
		typ := arg(0).typ
		if arg(1).typ != typ {
			return unsupported("混合比较类型")
		}
		if typ == "String" {
			return unsupported("String 比较")
		}
		if typ != "int" && typ != "bool" {
			return unsupported("比较类型 " + typ)
		}
		if typ == "bool" && x.op != "==" && x.op != "!=" {
			return unsupported("bool 排序比较")
		}
		l.loadSlot(arg(0), RAX)
		l.loadSlot(arg(1), RCX)
		a.cmpReg(RAX, RCX)
		cc := map[string]byte{"<": ccLess, "<=": ccLessEq, ">": ccGreater, ">=": ccGreaterEq, "==": ccEqual, "!=": ccNotEqual}[x.op]
		a.setcc(cc)
		l.storeSlot(pi.dst, RAX)
	case "call":
		callee := l.p.funcs[x.callee]
		if callee == nil {
			return fmt.Errorf("native 调用目标 %s 缺少声明", x.callee)
		}
		label, ok := l.labels[x.callee]
		if !ok {
			return fmt.Errorf("native 调用目标 %s 不在可达函数中", x.callee)
		}
		if len(pi.args) != len(callee.fields) {
			return fmt.Errorf("native 调用参数数量不一致（%s）", x.callee)
		}
		for i, sl := range pi.args {
			if !amd64Scalar(sl.typ) {
				return unsupported("非标量调用参数 " + sl.typ)
			}
			l.loadSlot(sl, RAX)
			a.store64(RAX, RBP, int32(-l.plan.outDisp+i*8))
		}
		if l.plan.outSize > 0 {
			a.leaReg(RDI, RBP, int32(-l.plan.outDisp))
		} else {
			a.movReg(RDI, RBP)
		}
		a.call(label)
		if x.dst != "" {
			if pi.dst == nil || !amd64Scalar(pi.dst.typ) {
				return unsupported("非标量返回值 " + x.typ)
			}
			l.storeSlot(pi.dst, RAX)
		}
	case "print":
		if len(pi.args) != 1 {
			return unsupported("print 参数")
		}
		switch arg(0).typ {
		case "int":
			l.loadSlot(arg(0), RDI)
			a.call(l.rt.printInt)
		case "bool":
			l.loadSlot(arg(0), RDI)
			a.call(l.rt.printBool)
		case "String":
			l.slotAddr(arg(0), RDI)
			a.call(l.rt.printString)
		default:
			return unsupported("println(" + arg(0).typ + ")")
		}
	case "return":
		if d.ret.text == "void" {
			a.jmp(l.epilogue)
			break
		}
		if !amd64Scalar(d.ret.text) {
			return unsupported("返回类型 " + d.ret.text)
		}
		if len(pi.args) != 1 {
			return unsupported("返回值数量")
		}
		l.loadSlot(arg(0), RAX)
		a.jmp(l.epilogue)
	case "if", "unless":
		elseLabel := a.newLabel()
		endLabel := a.newLabel()
		l.loadSlot(arg(0), RAX)
		a.testReg(RAX, RAX)
		if x.op == "if" {
			a.jcc(ccEqual, elseLabel)
		} else {
			a.jcc(ccNotEqual, elseLabel)
		}
		*flow = append(*flow, nativeFlow{kind: "if", elseLabel: elseLabel, endLabel: endLabel})
	case "else":
		if len(*flow) == 0 || (*flow)[len(*flow)-1].kind != "if" {
			return fmt.Errorf("amd64 else 结构无效（函数 %s）", d.name.text)
		}
		fr := &(*flow)[len(*flow)-1]
		a.jmp(fr.endLabel)
		a.bind(fr.elseLabel)
		fr.kind = "else"
		fr.hasElse = true
	case "end":
		if len(*flow) == 0 {
			return fmt.Errorf("amd64 end 结构无效（函数 %s）", d.name.text)
		}
		fr := (*flow)[len(*flow)-1]
		switch fr.kind {
		case "if":
			a.bind(fr.elseLabel)
			a.bind(fr.endLabel)
		case "else":
			a.bind(fr.endLabel)
		case "loop":
			a.jmp(fr.headLabel)
			a.bind(fr.endLabel)
		default:
			return fmt.Errorf("amd64 控制流状态无效（函数 %s）", d.name.text)
		}
		*flow = (*flow)[:len(*flow)-1]
	case "loop":
		head := a.newLabel()
		end := a.newLabel()
		a.bind(head)
		*flow = append(*flow, nativeFlow{kind: "loop", headLabel: head, endLabel: end})
	case "while":
		if len(*flow) == 0 || (*flow)[len(*flow)-1].kind != "loop" {
			return fmt.Errorf("amd64 while 结构无效（函数 %s）", d.name.text)
		}
		l.loadSlot(arg(0), RAX)
		a.testReg(RAX, RAX)
		a.jcc(ccEqual, (*flow)[len(*flow)-1].endLabel)
	default:
		return nativeUnsupportedf("linux/amd64 原生后端暂不支持指令 %s（函数 %s）", x.op, d.name.text)
	}
	return nil
}
