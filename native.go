package main

import (
	"fmt"
	"sort"
)

var nativePlatformDecls = map[string]bool{
	"now":             true,
	"@files_withFile": true,
	"@files_read":     true,
	"@files_write":    true,
}

const (
	nativeOverflow   = "integer overflow"
	nativeDivideZero = "division by zero"
)

type nativeImage struct {
	asm       *arm64Asm
	funcs     []*functionIR
	labels    map[string]int
	mainLabel int
}

// nativeImage lowers the reachable part of the checked program into one
// resolved AArch64 text and string-data image shared by Mach-O objects and
// directly written executables. It never emits C or invokes an external tool.
// reachableNativeFunctions computes the shared reachable function set and
// supported platform declarations used by every native target backend.
func (p *CheckedProgram) reachableNativeFunctions() ([]*functionIR, []*decl, error) {
	if p == nil || p.modules == nil {
		return nil, nil, fmt.Errorf("检查结果缺少模块环境")
	}
	reachable, err := reachableIR("main", p.funcs, p.irs, nativeCallbacks)
	if err != nil {
		return nil, nil, err
	}
	var nativeDecls []*decl
	for name := range reachable {
		d := p.funcs[name]
		if d == nil {
			return nil, nil, fmt.Errorf("native 可达函数 %s 缺少声明", name)
		}
		if d.start == nativeBody {
			if !nativePlatformDecls[name] {
				return nil, nil, fmt.Errorf("native 后端暂不支持原生函数 %s", name)
			}
			nativeDecls = append(nativeDecls, d)
			continue
		}
		if p.irs[name] == nil {
			return nil, nil, fmt.Errorf("native 可达函数 %s 缺少 IR 函数体", name)
		}
	}
	sort.Slice(nativeDecls, func(i, j int) bool { return nativeDecls[i].name.text < nativeDecls[j].name.text })
	var funcs []*functionIR
	for _, f := range p.irList {
		if f != nil && f.decl != nil && reachable[f.decl.name.text] {
			funcs = append(funcs, f)
		}
	}
	return funcs, nativeDecls, nil
}

func (p *CheckedProgram) nativeImage(target nativeTarget) (*nativeImage, error) {
	funcs, nativeDecls, err := p.reachableNativeFunctions()
	if err != nil {
		return nil, err
	}

	a := newArm64Asm()
	a.linux = target == targetLinuxARM64
	rt := emitNativeRuntime(a)
	types := newNativeTypes(a, rt, funcs)
	types.prepare()
	labels := make(map[string]int, len(funcs)+len(nativeDecls))
	for _, f := range funcs {
		labels[f.decl.name.text] = a.newLabel()
	}
	if err := types.emit(); err != nil {
		return nil, err
	}
	if err := emitNativeDeclarations(a, rt, nativeDecls, labels); err != nil {
		return nil, err
	}
	for _, f := range funcs {
		a.bind(labels[f.decl.name.text])
		if err := lowerNativeFunction(a, p, f, labels, rt, types); err != nil {
			return nil, err
		}
	}

	mainLabel := a.newLabel()
	a.bind(mainLabel)
	// dyld supplies envp in x2. Linux starts with argc, argv and a null
	// terminator on the initial stack, followed by the environment.
	if a.linux {
		a.ldrImm(2, regSP, 0)
		a.lslImm(2, 2, 3)
		a.addImm(1, regSP, 16)
		a.addReg(2, 1, 2)
	}
	// Keep the runtime state in
	// this frame and preserve the caller's x28/x30 around internal calls.
	a.subImm(regSP, regSP, 96)
	a.strImm(28, regSP, 80)
	a.strImm(30, regSP, 88)
	a.addImm(28, regSP, 0)
	for off := uint32(0); off < 64; off += 8 {
		a.strImm(31, 28, off)
	}
	a.movImm(0, ^uint64(0))
	a.strImm(0, 28, nativeStateLimit)
	a.movReg(0, 2)
	a.bl(rt.initRuntime)
	a.bl(labels["main"])
	a.bl(rt.finishRuntime)
	a.movImm(0, 0)
	a.ldrImm(28, regSP, 80)
	a.ldrImm(30, regSP, 88)
	a.addImm(regSP, regSP, 96)
	if a.linux {
		a.b(rt.sysExit)
	} else {
		a.ret()
	}

	if err := a.resolve(); err != nil {
		return nil, err
	}
	return &nativeImage{asm: a, funcs: funcs, labels: labels, mainLabel: mainLabel}, nil
}

// Object emits a macOS arm64 Mach-O object for the reachable part of the
// checked program. The native lowering covers scalar and aggregate values,
// managed cleanup and collection storage helpers without C code or a C
// runtime dependency.
func (p *CheckedProgram) Object() ([]byte, error) {
	image, err := p.nativeImage(targetDarwinArm64)
	if err != nil {
		return nil, err
	}
	return image.object()
}

// Executable emits a directly runnable, ad-hoc signed macOS arm64 Mach-O
// executable. String relocations are patched internally, the entry point is
// passed through LC_MAIN, and no assembler, linker or C compiler is invoked.
func (p *CheckedProgram) Executable() ([]byte, error) {
	image, err := p.nativeImage(targetDarwinArm64)
	if err != nil {
		return nil, err
	}
	return image.executable()
}

func (n *nativeImage) textBytes() []byte {
	text := make([]byte, 4*len(n.asm.words))
	for i, w := range n.asm.words {
		text[i*4] = byte(w)
		text[i*4+1] = byte(w >> 8)
		text[i*4+2] = byte(w >> 16)
		text[i*4+3] = byte(w >> 24)
	}
	return text
}

func (n *nativeImage) object() ([]byte, error) {
	a := n.asm
	text := n.textBytes()
	var symbols []machoSymbol
	addLocal := func(name string, section uint8, value uint64) uint32 {
		idx := uint32(len(symbols))
		symbols = append(symbols, machoSymbol{name: name, local: true, section: section, value: value})
		return idx
	}
	addExternal := func(name string, value uint64) uint32 {
		idx := uint32(len(symbols))
		symbols = append(symbols, machoSymbol{name: name, section: 1, value: value})
		return idx
	}
	stringIndex := map[string]int{}
	for _, r := range a.dataRelocs {
		id := -1
		for j, name := range a.stringNames {
			if name == r.symbol {
				id = j
				break
			}
		}
		if id < 0 {
			return nil, fmt.Errorf("native 字符串符号 %s 缺失", r.symbol)
		}
		if _, ok := stringIndex[r.symbol]; !ok {
			stringIndex[r.symbol] = int(addLocal(r.symbol, 2, uint64(len(text))+uint64(a.stringOffsets[id])))
		}
	}
	for _, f := range n.funcs {
		name := "_" + functionName(f.decl.name.text)
		addExternal(name, uint64(a.labels[n.labels[f.decl.name.text]]*4))
	}
	addExternal("_main", uint64(a.labels[n.mainLabel]*4))

	// String symbols must precede external symbols; attach the address
	// relocations using their final symbol indexes.
	var relocs []machoReloc
	for _, r := range a.dataRelocs {
		idx := uint32(stringIndex[r.symbol])
		relocs = append(relocs,
			machoReloc{offset: uint32(r.adrp * 4), symbol: idx, pcrel: true, extern: true, typ: machoArm64RelocPage21},
			machoReloc{offset: uint32(r.add * 4), symbol: idx, pcrel: false, extern: true, typ: machoArm64RelocPageOff12},
		)
	}
	return encodeMachOObject(text, a.cstring, symbols, relocs)
}

func validateNativeSignature(d *decl) error {
	if d == nil || d.name.text == "" {
		return fmt.Errorf("native 函数缺少声明")
	}
	if d.start == nativeBody {
		return fmt.Errorf("native 后端暂不支持原生函数 %s", d.name.text)
	}
	return nil
}

func alignNative16(n int) int { return (n + 15) &^ 15 }

func adjustNativeSP(a nativeAsm, bytes int, subtract bool) {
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
