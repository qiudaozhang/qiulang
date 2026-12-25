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

// Object emits a macOS arm64 Mach-O object for the reachable part of the
// checked program. The native lowering covers scalar and aggregate values,
// managed cleanup and collection storage helpers without C code or a C
// runtime dependency.
func (p *CheckedProgram) Object() ([]byte, error) {
	if p == nil || p.modules == nil {
		return nil, fmt.Errorf("检查结果缺少模块环境")
	}
	reachable, err := reachableIR("main", p.funcs, p.irs, nativeCallbacks)
	if err != nil {
		return nil, err
	}
	var nativeDecls []*decl
	for name := range reachable {
		d := p.funcs[name]
		if d == nil {
			return nil, fmt.Errorf("native 可达函数 %s 缺少声明", name)
		}
		if d.start == nativeBody {
			if !nativePlatformDecls[name] {
				return nil, fmt.Errorf("native 后端暂不支持原生函数 %s", name)
			}
			nativeDecls = append(nativeDecls, d)
			continue
		}
		if p.irs[name] == nil {
			return nil, fmt.Errorf("native 可达函数 %s 缺少 IR 函数体", name)
		}
	}
	sort.Slice(nativeDecls, func(i, j int) bool { return nativeDecls[i].name.text < nativeDecls[j].name.text })
	var funcs []*functionIR
	for _, f := range p.irList {
		if f != nil && f.decl != nil && reachable[f.decl.name.text] {
			funcs = append(funcs, f)
		}
	}

	a := newArm64Asm()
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
	// _main receives envp in x2 from libSystem. Keep the runtime state in this
	// frame and preserve the caller's x28/x30 around internal calls.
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
