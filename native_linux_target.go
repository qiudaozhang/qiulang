package main

import "fmt"

type amd64Image struct {
	asm   *amd64Asm
	entry int
}

func (p *CheckedProgram) amd64Image() (*amd64Image, error) {
	funcs, nativeDecls, err := p.reachableNativeFunctions()
	if err != nil {
		return nil, err
	}
	e := newX86EmuAsm()
	a := e.a
	rt := emitNativeRuntime(e)
	types := newNativeTypes(e, rt, funcs)
	types.prepare()
	labels := make(map[string]int, len(funcs)+len(nativeDecls))
	for _, f := range funcs {
		labels[f.decl.name.text] = e.newLabel()
	}
	if err := types.emit(); err != nil {
		return nil, err
	}
	if err := emitNativeDeclarations(e, rt, nativeDecls, labels); err != nil {
		return nil, err
	}
	for _, f := range funcs {
		e.bind(labels[f.decl.name.text])
		if err := lowerNativeFunction(e, p, f, labels, rt, types); err != nil {
			return nil, err
		}
	}
	mainLabel, ok := labels["main"]
	if !ok {
		return nil, fmt.Errorf("linux/amd64 原生镜像缺少入口函数 main")
	}

	// Entry mirrors the shared native image entry: reserve the runtime state
	// frame, initialize state slots, run env parsing, main and cleanup checks.
	entryVirtual := e.newLabel()
	e.bind(entryVirtual)
	e.subImm(regSP, regSP, 96)
	e.strImm(28, regSP, 80)
	e.strImm(30, regSP, 88)
	e.addImm(28, regSP, 0)
	for off := 0; off < 64; off += 8 {
		e.strImm(31, 28, uint32(off))
	}
	e.movImm(0, ^uint64(0))
	e.strImm(0, 28, nativeStateLimit)
	e.movReg(0, 2)
	e.bl(rt.initRuntime)
	e.bl(mainLabel)
	e.bl(rt.finishRuntime)
	e.movImm(0, 0)
	e.ldrImm(28, regSP, 80)
	e.ldrImm(30, regSP, 88)
	e.addImm(regSP, regSP, 96)
	e.ret()

	// Physical Linux _start: derive envp from the initial stack, establish
	// the virtual register file in RBX, call the translated entry and
	// terminate via exit_group when it returns successfully.
	startLabel := a.newLabel()
	a.bind(startLabel)
	emitLinuxPhysicalStart(a, entryVirtual)

	if err := e.resolve(); err != nil {
		return nil, err
	}
	entry, ok := a.labels[startLabel]
	if !ok {
		return nil, fmt.Errorf("linux/amd64 原生镜像缺少入口标签")
	}
	return &amd64Image{asm: a, entry: entry}, nil
}

func emitLinuxPhysicalStart(a *amd64Asm, entryVirtual int) {
	// envp = RSP + 16 + 8 * argc; the initial stack is untouched otherwise.
	a.load64(RAX, RSP, 0)
	a.addReg(RAX, RAX)
	a.addReg(RAX, RAX)
	a.addReg(RAX, RAX)
	a.leaRegIndex(RAX, RSP, RAX, 16)
	a.movReg(R8, RAX)
	// Register file: 32 virtual 64-bit registers in [RBX, RBX+255].
	a.subRSP(256)
	a.movReg(RBX, RSP)
	a.movRegImm(RAX, 0)
	for off := 0; off < 256; off += 8 {
		a.store64(RAX, RBX, int32(off))
	}
	// Virtual x2 carries envp; the translated entry copies it to x0.
	a.store64(R8, RBX, 2*8)
	a.call(entryVirtual)
	// exit_group(0)
	a.movRegImm(RDI, 0)
	a.movRegImm(RAX, 231)
	a.syscall()
	a.ud2()
}

func (n *amd64Image) object() ([]byte, error) {
	if n == nil || n.asm == nil {
		return nil, fmt.Errorf("amd64 目标文件缺少代码镜像")
	}
	return encodeELFObject(n.asm, n.entry)
}

func (n *amd64Image) executable() ([]byte, error) {
	if n == nil || n.asm == nil {
		return nil, fmt.Errorf("amd64 可执行文件缺少代码镜像")
	}
	return encodeELFExecutable(n.asm, n.entry)
}
