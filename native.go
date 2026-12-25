package main

import (
	"fmt"
	"strconv"
)

const (
	nativeOverflow   = "integer overflow"
	nativeDivideZero = "division by zero"
)

type nativeRuntime struct {
	sysWrite, sysExit, formatUint, printInt, printBool, fail int
}

// emitNativeRuntime writes the small self-contained platform layer. It uses
// Darwin arm64 system calls directly for output and exit, so the resulting
// object has no undefined symbols and does not depend on the C runtime.
func emitNativeRuntime(a *arm64Asm) nativeRuntime {
	var rt nativeRuntime
	rt.sysWrite = a.newLabel()
	rt.sysExit = a.newLabel()
	rt.formatUint = a.newLabel()
	rt.printInt = a.newLabel()
	rt.printBool = a.newLabel()
	rt.fail = a.newLabel()

	// x0=fd, x1=buffer, x2=len
	a.bind(rt.sysWrite)
	a.movImm(16, 4) // SYS_write
	a.svc(0x80)
	a.ret()

	// x0=exit status
	a.bind(rt.sysExit)
	a.movImm(16, 1) // SYS_exit
	a.svc(0x80)
	a.ret()

	// x0=unsigned value, x1=end of buffer -> x0=start, x1=length
	a.bind(rt.formatUint)
	loop := a.newLabel()
	a.movReg(2, 1)
	a.movImm(3, 10)
	a.bind(loop)
	a.udiv(4, 0, 3)
	a.msub(5, 4, 3, 0)
	a.addImm(5, 5, '0')
	a.subImm(2, 2, 1)
	a.strbImm(5, 2, 0)
	a.movReg(0, 4)
	a.cbnz(0, loop)
	a.movReg(0, 2)
	a.subReg(1, 1, 2)
	a.ret()

	// x0=signed int: decimal followed by newline on stdout.
	a.bind(rt.printInt)
	positive := a.newLabel()
	noSign := a.newLabel()
	a.subImm(regSP, regSP, 64)
	a.strImm(30, regSP, 56)
	a.movImm(9, 0) // negative flag
	a.movReg(10, 0)
	a.cmpImm(0, 0)
	a.bCond(condGE, positive)
	a.movImm(9, 1)
	a.negReg(10, 0)
	a.bind(positive)
	a.movReg(0, 10)
	a.addImm(1, regSP, 48)
	a.bl(rt.formatUint)
	a.cbz(9, noSign)
	a.subImm(0, 0, 1)
	a.movImm(5, '-')
	a.strbImm(5, 0, 0)
	a.addImm(1, 1, 1)
	a.bind(noSign)
	a.movReg(2, 1)
	a.movReg(1, 0)
	a.movImm(0, 1)
	a.bl(rt.sysWrite)
	a.movImm(5, '\n')
	a.strbImm(5, regSP, 48)
	a.movImm(0, 1)
	a.addImm(1, regSP, 48)
	a.movImm(2, 1)
	a.bl(rt.sysWrite)
	a.ldrImm(30, regSP, 56)
	a.addImm(regSP, regSP, 64)
	a.ret()

	// x0=bool: "true\n" or "false\n" on stdout.
	a.bind(rt.printBool)
	falseLabel := a.newLabel()
	writeLabel := a.newLabel()
	a.cbz(0, falseLabel)
	a.leaString(1, "true\n")
	a.movImm(2, uint64(len("true\n")))
	a.b(writeLabel)
	a.bind(falseLabel)
	a.leaString(1, "false\n")
	a.movImm(2, uint64(len("false\n")))
	a.bind(writeLabel)
	a.movImm(0, 1)
	a.b(rt.sysWrite)

	// x0=line, x1=message pointer, x2=message length: report to stderr and exit 1.
	a.bind(rt.fail)
	a.subImm(regSP, regSP, 80)
	a.strImm(0, regSP, 64)
	a.strImm(1, regSP, 48)
	a.strImm(2, regSP, 56)
	a.leaString(1, "line ")
	a.movImm(2, uint64(len("line ")))
	a.movImm(0, 2)
	a.bl(rt.sysWrite)
	a.ldrImm(0, regSP, 64)
	a.addImm(1, regSP, 48)
	a.bl(rt.formatUint)
	a.movReg(2, 1)
	a.movReg(1, 0)
	a.movImm(0, 2)
	a.bl(rt.sysWrite)
	a.leaString(1, ": ")
	a.movImm(2, uint64(len(": ")))
	a.movImm(0, 2)
	a.bl(rt.sysWrite)
	a.ldrImm(1, regSP, 48)
	a.ldrImm(2, regSP, 56)
	a.movImm(0, 2)
	a.bl(rt.sysWrite)
	a.leaString(1, "\n")
	a.movImm(2, uint64(len("\n")))
	a.movImm(0, 2)
	a.bl(rt.sysWrite)
	a.movImm(0, 1)
	a.b(rt.sysExit)
	return rt
}

// Object emits a macOS arm64 Mach-O object for the reachable part of the
// checked program. The current lowering covers scalar int/bool functions,
// scalar calls and control flow. Aggregate and managed types are rejected
// with an explicit error until their runtime lowering is implemented.
func (p *CheckedProgram) Object() ([]byte, error) {
	if p == nil || p.modules == nil {
		return nil, fmt.Errorf("检查结果缺少模块环境")
	}
	reachable, err := reachableIR("main", p.funcs, p.irs, nativeCallbacks)
	if err != nil {
		return nil, err
	}
	for name := range reachable {
		d := p.funcs[name]
		if d == nil {
			return nil, fmt.Errorf("native 可达函数 %s 缺少声明", name)
		}
		if d.start == nativeBody {
			return nil, fmt.Errorf("native 后端暂不支持原生函数 %s", name)
		}
		if p.irs[name] == nil {
			return nil, fmt.Errorf("native 可达函数 %s 缺少 IR 函数体", name)
		}
	}
	var funcs []*functionIR
	for _, f := range p.irList {
		if f != nil && f.decl != nil && reachable[f.decl.name.text] {
			funcs = append(funcs, f)
		}
	}

	a := newArm64Asm()
	rt := emitNativeRuntime(a)
	labels := make(map[string]int, len(funcs))
	for _, f := range funcs {
		labels[f.decl.name.text] = a.newLabel()
	}
	for _, f := range funcs {
		a.bind(labels[f.decl.name.text])
		if err := lowerNativeFunction(a, p, f, labels, rt); err != nil {
			return nil, err
		}
	}

	mainLabel := a.newLabel()
	a.bind(mainLabel)
	a.subImm(regSP, regSP, 16)
	a.strImm(30, regSP, 8)
	a.bl(labels["main"])
	a.movImm(0, 0)
	a.ldrImm(30, regSP, 8)
	a.addImm(regSP, regSP, 16)
	a.ret()

	if err := a.resolve(); err != nil {
		return nil, err
	}

	text := make([]byte, 4*len(a.words))
	for i, w := range a.words {
		text[i*4] = byte(w)
		text[i*4+1] = byte(w >> 8)
		text[i*4+2] = byte(w >> 16)
		text[i*4+3] = byte(w >> 24)
	}

	var symbols []machoSymbol
	symbolIndex := map[string]uint32{}
	addLocal := func(name string, section uint8, value uint64) uint32 {
		if idx, ok := symbolIndex[name]; ok {
			return idx
		}
		idx := uint32(len(symbols))
		symbolIndex[name] = idx
		symbols = append(symbols, machoSymbol{name: name, local: true, section: section, value: value})
		return idx
	}
	addExternal := func(name string, value uint64) uint32 {
		idx := uint32(len(symbols))
		symbolIndex[name] = idx
		symbols = append(symbols, machoSymbol{name: name, section: 1, value: value})
		return idx
	}
	for _, r := range a.dataRelocs {
		id := -1
		for i, name := range a.stringNames {
			if name == r.symbol {
				id = i
				break
			}
		}
		if id < 0 {
			return nil, fmt.Errorf("native 字符串符号 %s 缺失", r.symbol)
		}
		addLocal(r.symbol, 2, uint64(len(text))+uint64(a.stringOffsets[id]))
	}
	for _, f := range funcs {
		name := "_" + functionName(f.decl.name.text)
		addExternal(name, uint64(a.labels[labels[f.decl.name.text]]*4))
	}
	addExternal("_main", uint64(a.labels[mainLabel]*4))

	// String symbols must precede external symbols; record their final indexes
	// after all locals are inserted, then attach the address relocations.
	var relocs []machoReloc
	for _, r := range a.dataRelocs {
		idx := symbolIndex[r.symbol]
		relocs = append(relocs,
			machoReloc{offset: uint32(r.adrp * 4), symbol: idx, pcrel: true, extern: true, typ: machoArm64RelocPage21},
			machoReloc{offset: uint32(r.add * 4), symbol: idx, pcrel: false, extern: true, typ: machoArm64RelocPageOff12},
		)
	}
	return encodeMachOObject(text, a.cstring, symbols, relocs)
}

func nativeScalarType(typ string) bool {
	return typ == "int" || typ == "bool" || typ == "void"
}

func validateNativeSignature(d *decl) error {
	if d == nil || d.name.text == "" {
		return fmt.Errorf("native 函数缺少声明")
	}
	if d.start == nativeBody {
		return fmt.Errorf("native 后端暂不支持原生函数 %s", d.name.text)
	}
	if !nativeScalarType(d.ret.text) {
		return fmt.Errorf("native 后端暂不支持返回类型 %s（函数 %s）", d.ret.text, d.name.text)
	}
	for _, b := range d.fields {
		if !nativeScalarType(b.typ.text) || b.typ.text == "void" {
			return fmt.Errorf("native 后端暂不支持参数类型 %s（函数 %s）", b.typ.text, d.name.text)
		}
		if b.mut {
			return fmt.Errorf("native 后端暂不支持 mut 参数（函数 %s）", d.name.text)
		}
	}
	return nil
}

func alignNative16(n int) int { return (n + 15) &^ 15 }

func adjustNativeSP(a *arm64Asm, bytes int, subtract bool) {
	const chunk = 4080 // largest 16-byte multiple expressible as an ADD/SUB immediate.
	for bytes > 0 {
		part := bytes
		if part > chunk {
			part = chunk
		}
		if subtract {
			a.subImm(regSP, regSP, uint32(part))
		} else {
			a.addImm(regSP, regSP, uint32(part))
		}
		bytes -= part
	}
}

type nativeFailure struct {
	line int
	msg  string
}

type nativeFlow struct {
	kind                string
	elseLabel, endLabel int
	headLabel           int
	hasElse             bool
}

func lowerNativeFunction(a *arm64Asm, p *CheckedProgram, f *functionIR, funcLabels map[string]int, rt nativeRuntime) error {
	d := f.decl
	if err := validateNativeSignature(d); err != nil {
		return err
	}
	types := make(map[string]string, len(d.fields))
	slotOffsets := map[string]int{}
	maxOut := 0
	for _, x := range f.code {
		if x.op == "call" && len(x.args) > maxOut {
			maxOut = len(x.args)
		}
	}
	outBytes := 0
	if maxOut > 8 {
		outBytes = alignNative16((maxOut - 8) * 8)
	}
	next := outBytes + 8 // outgoing argument area followed by the saved link register
	addSlot := func(name string) {
		if name == "" {
			return
		}
		if _, ok := slotOffsets[name]; !ok {
			slotOffsets[name] = next
			next += 8
		}
	}
	for _, b := range d.fields {
		name := "v_" + b.name.text
		addSlot(name)
		types[name] = b.typ.text
	}
	for _, x := range f.code {
		addSlot(x.dst)
		for _, arg := range x.args {
			addSlot(arg)
		}
	}
	saveLR := outBytes
	frame := alignNative16(next)
	for name, off := range slotOffsets {
		if off > 32760 {
			return fmt.Errorf("native 栈槽 %s 超出寻址范围", name)
		}
	}
	if frame > 0xFFFF {
		return fmt.Errorf("native 函数 %s 栈帧过大", d.name.text)
	}

	load := func(name string, reg uint32) {
		a.ldrImm(reg, regSP, uint32(slotOffsets[name]))
	}
	store := func(name string, reg uint32) {
		a.strImm(reg, regSP, uint32(slotOffsets[name]))
	}

	adjustNativeSP(a, frame, true)
	a.strImm(30, regSP, uint32(saveLR))
	for i, b := range d.fields {
		off := slotOffsets["v_"+b.name.text]
		if i < 8 {
			a.strImm(uint32(i), regSP, uint32(off))
		} else {
			incoming := frame + (i-8)*8
			if incoming > 32760 {
				return fmt.Errorf("native 入栈参数偏移过大（函数 %s）", d.name.text)
			}
			a.ldrImm(16, regSP, uint32(incoming))
			a.strImm(16, regSP, uint32(off))
		}
	}

	epilogue := a.newLabel()
	var flow []nativeFlow
	stubLabels := map[nativeFailure]int{}
	var stubOrder []nativeFailure
	stub := func(line int, msg string) int {
		key := nativeFailure{line: line, msg: msg}
		if label, ok := stubLabels[key]; ok {
			return label
		}
		label := a.newLabel()
		stubLabels[key] = label
		stubOrder = append(stubOrder, key)
		return label
	}
	failLine := func(x instruction) int {
		if x.pos.Line > 0 {
			return x.pos.Line
		}
		return 1
	}

	for _, x := range f.code {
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
			store(x.dst, 0)
		case "local", "load":
			if !nativeScalarType(x.typ) || x.typ == "void" {
				return fmt.Errorf("native 后端暂不支持类型 %s（函数 %s）", x.typ, d.name.text)
			}
			load(x.args[0], 0)
			store(x.dst, 0)
		case "store":
			load(x.args[1], 0)
			store(x.args[0], 0)
		case "checked.neg":
			load(x.args[0], 1)
			a.negsReg(0, 1)
			a.bCond(condVS, stub(failLine(x), nativeOverflow))
			store(x.dst, 0)
		case "checked.add":
			load(x.args[0], 1)
			load(x.args[1], 2)
			a.addsReg(0, 1, 2)
			a.bCond(condVS, stub(failLine(x), nativeOverflow))
			store(x.dst, 0)
		case "checked.sub":
			load(x.args[0], 1)
			load(x.args[1], 2)
			a.subsReg(0, 1, 2)
			a.bCond(condVS, stub(failLine(x), nativeOverflow))
			store(x.dst, 0)
		case "checked.mul":
			load(x.args[0], 1)
			load(x.args[1], 2)
			a.mulReg(0, 1, 2)
			a.smulh(16, 1, 2)
			a.asrImm(17, 0, 63)
			a.cmpReg(16, 17)
			a.bCond(condNE, stub(failLine(x), nativeOverflow))
			store(x.dst, 0)
		case "checked.divide":
			load(x.args[0], 1)
			load(x.args[1], 2)
			divOK := a.newLabel()
			a.cbz(2, stub(failLine(x), nativeDivideZero))
			a.movImm(16, uint64(1)<<63)
			a.cmpReg(1, 16)
			a.bCond(condNE, divOK)
			a.movImm(17, ^uint64(0))
			a.cmpReg(2, 17)
			a.bCond(condEQ, stub(failLine(x), nativeOverflow))
			a.bind(divOK)
			a.sdiv(0, 1, 2)
			store(x.dst, 0)
		case "checked.rem":
			load(x.args[0], 1)
			load(x.args[1], 2)
			remDone := a.newLabel()
			remBody := a.newLabel()
			a.cbz(2, stub(failLine(x), nativeDivideZero))
			a.movImm(17, ^uint64(0))
			a.cmpReg(2, 17)
			a.bCond(condNE, remBody)
			a.movImm(0, 0)
			a.b(remDone)
			a.bind(remBody)
			a.sdiv(16, 1, 2)
			a.msub(0, 16, 2, 1)
			a.bind(remDone)
			store(x.dst, 0)
		case "not":
			load(x.args[0], 1)
			a.cmpImm(1, 0)
			a.cset(0, condEQ)
			store(x.dst, 0)
		case "<", "<=", ">", ">=", "==", "!=":
			typ := types[x.args[0]]
			if typ != "int" && typ != "bool" {
				return fmt.Errorf("native 后端暂不支持比较类型 %s（函数 %s）", typ, d.name.text)
			}
			if (x.op == "<" || x.op == "<=" || x.op == ">" || x.op == ">=") && typ != "int" {
				return fmt.Errorf("native 后端不支持 bool 排序比较（函数 %s）", d.name.text)
			}
			load(x.args[0], 1)
			load(x.args[1], 2)
			a.cmpReg(1, 2)
			cond := map[string]uint32{"<": condLT, "<=": condLE, ">": condGT, ">=": condGE, "==": condEQ, "!=": condNE}[x.op]
			a.cset(0, cond)
			store(x.dst, 0)
		case "call":
			callee := p.funcs[x.callee]
			if callee == nil {
				return fmt.Errorf("native 调用目标 %s 缺少声明", x.callee)
			}
			if err := validateNativeSignature(callee); err != nil {
				return err
			}
			label, ok := funcLabels[x.callee]
			if !ok {
				return fmt.Errorf("native 调用目标 %s 不在可达函数中", x.callee)
			}
			if len(x.args) > maxOut {
				return fmt.Errorf("native 调用参数计数无效")
			}
			for i, arg := range x.args {
				if i < 8 {
					load(arg, uint32(i))
				} else {
					load(arg, 16)
					a.strImm(16, regSP, uint32((i-8)*8))
				}
			}
			a.bl(label)
			if x.typ != "" && x.typ != "void" {
				store(x.dst, 0)
			}
		case "print":
			typ := types[x.args[0]]
			load(x.args[0], 0)
			switch typ {
			case "int":
				a.bl(rt.printInt)
			case "bool":
				a.bl(rt.printBool)
			default:
				return fmt.Errorf("native 后端暂不支持 println(%s)（函数 %s）", typ, d.name.text)
			}
		case "return":
			if d.ret.text != "void" {
				load(x.args[0], 0)
			}
			a.b(epilogue)
		case "if", "unless":
			elseLabel := a.newLabel()
			endLabel := a.newLabel()
			load(x.args[0], 0)
			if x.op == "if" {
				a.cbz(0, elseLabel)
			} else {
				a.cbnz(0, elseLabel)
			}
			flow = append(flow, nativeFlow{kind: "if", elseLabel: elseLabel, endLabel: endLabel})
		case "else":
			if len(flow) == 0 || flow[len(flow)-1].kind != "if" {
				return fmt.Errorf("native else 结构无效（函数 %s）", d.name.text)
			}
			frame := &flow[len(flow)-1]
			a.b(frame.endLabel)
			a.bind(frame.elseLabel)
			frame.kind = "else"
			frame.hasElse = true
		case "end":
			if len(flow) == 0 {
				return fmt.Errorf("native end 结构无效（函数 %s）", d.name.text)
			}
			frame := flow[len(flow)-1]
			switch frame.kind {
			case "if":
				a.bind(frame.elseLabel)
				a.bind(frame.endLabel)
			case "else":
				a.bind(frame.endLabel)
			case "loop":
				a.b(frame.headLabel)
				a.bind(frame.endLabel)
			default:
				return fmt.Errorf("native 控制流状态无效（函数 %s）", d.name.text)
			}
			flow = flow[:len(flow)-1]
		case "loop":
			headLabel := a.newLabel()
			endLabel := a.newLabel()
			a.bind(headLabel)
			flow = append(flow, nativeFlow{kind: "loop", headLabel: headLabel, endLabel: endLabel})
		case "while":
			if len(flow) == 0 || flow[len(flow)-1].kind != "loop" {
				return fmt.Errorf("native while 结构无效（函数 %s）", d.name.text)
			}
			load(x.args[0], 0)
			a.cbz(0, flow[len(flow)-1].endLabel)
		default:
			return fmt.Errorf("native 后端暂不支持指令 %s（%d:%d，函数 %s）", x.op, x.pos.Line, x.pos.Column, d.name.text)
		}
		if x.dst != "" {
			types[x.dst] = x.typ
		}
	}
	if len(flow) != 0 {
		return fmt.Errorf("native 控制流未闭合（函数 %s）", d.name.text)
	}

	a.bind(epilogue)
	a.ldrImm(30, regSP, uint32(saveLR))
	adjustNativeSP(a, frame, false)
	a.ret()

	for _, key := range stubOrder {
		a.bind(stubLabels[key])
		a.movImm(0, uint64(key.line))
		a.leaString(1, key.msg)
		a.movImm(2, uint64(len(key.msg)))
		a.b(rt.fail)
	}
	return nil
}
