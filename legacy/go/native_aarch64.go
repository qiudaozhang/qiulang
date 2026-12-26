package main

import (
	"fmt"
)

// AArch64 register and condition constants used by the native backend.
// Register 31 denotes XZR or SP depending on the instruction form.
const (
	regXZR = 31
	regSP  = 31

	condEQ = 0
	condNE = 1
	condHS = 2
	condLO = 3
	condVS = 6
	condVC = 7
	condHI = 8
	condLS = 9
	condGE = 10
	condLT = 11
	condGT = 12
	condLE = 13
)

const (
	fixBranch = iota
	fixBranchLink
	fixCond
	fixCBZ
	fixCBNZ
	fixADRPage
	fixADRLow
)

type arm64Fixup struct {
	word, target int
	kind         int
}

// arm64DataReloc records the ADRP/ADD pair used to materialize the address of
// a symbol in the object string table. Both instructions are patched by the
// linker through ARM64_RELOC_PAGE21 and ARM64_RELOC_PAGEOFF12.
type arm64DataReloc struct {
	adrp, add int
	symbol    string
}

// arm64Asm accumulates one __text section. Every branch is emitted as a
// placeholder and resolved after all functions and helper blocks are placed.
type arm64Asm struct {
	linux         bool
	words         []uint32
	labels        map[int]int
	nextLabel     int
	fixups        []arm64Fixup
	dataRelocs    []arm64DataReloc
	stringIDs     map[string]int
	stringNames   []string
	stringOffsets []int
	cstring       []byte
}

func newArm64Asm() *arm64Asm {
	return &arm64Asm{labels: map[int]int{}, stringIDs: map[string]int{}}
}

func (a *arm64Asm) emit(word uint32) int {
	at := len(a.words)
	a.words = append(a.words, word)
	return at
}

func (a *arm64Asm) newLabel() int {
	id := a.nextLabel
	a.nextLabel++
	return id
}

func (a *arm64Asm) bind(label int) {
	a.labels[label] = len(a.words)
}

func (a *arm64Asm) b(label int) {
	at := a.emit(0x14000000)
	a.fixups = append(a.fixups, arm64Fixup{word: at, target: label, kind: fixBranch})
}

func (a *arm64Asm) bl(label int) {
	at := a.emit(0x94000000)
	a.fixups = append(a.fixups, arm64Fixup{word: at, target: label, kind: fixBranchLink})
}

func (a *arm64Asm) bCond(cond uint32, label int) {
	at := a.emit(0x54000000 | cond)
	a.fixups = append(a.fixups, arm64Fixup{word: at, target: label, kind: fixCond})
}

func (a *arm64Asm) cbz(rt uint32, label int) {
	at := a.emit(0xB4000000 | rt)
	a.fixups = append(a.fixups, arm64Fixup{word: at, target: label, kind: fixCBZ})
}

func (a *arm64Asm) cbnz(rt uint32, label int) {
	at := a.emit(0xB5000000 | rt)
	a.fixups = append(a.fixups, arm64Fixup{word: at, target: label, kind: fixCBNZ})
}

func (a *arm64Asm) movz(rd uint32, imm uint16, shift uint) {
	hw := uint32(shift / 16)
	a.emit(0xD2800000 | hw<<21 | uint32(imm)<<5 | rd)
}

func (a *arm64Asm) movk(rd uint32, imm uint16, shift uint) {
	hw := uint32(shift / 16)
	a.emit(0xF2800000 | hw<<21 | uint32(imm)<<5 | rd)
}

// movImm loads any 64-bit value with one MOVZ and up to three MOVK forms.
func (a *arm64Asm) movImm(rd uint32, value uint64) {
	a.movz(rd, uint16(value), 0)
	for shift := uint(16); shift < 64; shift += 16 {
		if part := uint16(value >> shift); part != 0 {
			a.movk(rd, part, shift)
		}
	}
}

func (a *arm64Asm) addImm(rd, rn, imm uint32) { a.emit(0x91000000 | imm<<10 | rn<<5 | rd) }

// ADD immediate accepts a 12-bit value optionally shifted by 12.
func (a *arm64Asm) addImmWide(rd, rn, imm uint32) {
	for imm >= 4096 {
		hi := min(imm>>12, 4095)
		a.emit(0x91400000 | hi<<10 | rn<<5 | rd)
		rn = rd
		imm -= hi << 12
	}
	if imm != 0 || rd != rn {
		a.addImm(rd, rn, imm)
	}
}
func (a *arm64Asm) addsImm(rd, rn, imm uint32) {
	a.emit(0xB1000000 | imm<<10 | rn<<5 | rd)
}
func (a *arm64Asm) subImm(rd, rn, imm uint32) { a.emit(0xD1000000 | imm<<10 | rn<<5 | rd) }
func (a *arm64Asm) subsImm(rd, rn, imm uint32) {
	a.emit(0xF1000000 | imm<<10 | rn<<5 | rd)
}

func (a *arm64Asm) addReg(rd, rn, rm uint32)  { a.emit(0x8B000000 | rm<<16 | rn<<5 | rd) }
func (a *arm64Asm) addsReg(rd, rn, rm uint32) { a.emit(0xAB000000 | rm<<16 | rn<<5 | rd) }
func (a *arm64Asm) subReg(rd, rn, rm uint32)  { a.emit(0xCB000000 | rm<<16 | rn<<5 | rd) }
func (a *arm64Asm) subsReg(rd, rn, rm uint32) { a.emit(0xEB000000 | rm<<16 | rn<<5 | rd) }
func (a *arm64Asm) negReg(rd, rm uint32)      { a.emit(0xCB0003E0 | rm<<16 | rd) }
func (a *arm64Asm) negsReg(rd, rm uint32)     { a.emit(0xEB0003E0 | rm<<16 | rd) }
func (a *arm64Asm) mulReg(rd, rn, rm uint32)  { a.emit(0x9B007C00 | rm<<16 | rn<<5 | rd) }
func (a *arm64Asm) smulh(rd, rn, rm uint32)   { a.emit(0x9B407C00 | rm<<16 | rn<<5 | rd) }
func (a *arm64Asm) sdiv(rd, rn, rm uint32)    { a.emit(0x9AC00C00 | rm<<16 | rn<<5 | rd) }
func (a *arm64Asm) udiv(rd, rn, rm uint32)    { a.emit(0x9AC00800 | rm<<16 | rn<<5 | rd) }
func (a *arm64Asm) msub(rd, rn, rm, ra uint32) {
	a.emit(0x9B008000 | rm<<16 | ra<<10 | rn<<5 | rd)
}
func (a *arm64Asm) asrImm(rd, rn uint32, shift uint) {
	a.emit(0x93400000 | uint32(shift&63)<<16 | uint32(63)<<10 | rn<<5 | rd)
}

func (a *arm64Asm) movReg(rd, rm uint32) { a.emit(0xAA0003E0 | rm<<16 | rd) }
func (a *arm64Asm) cmpReg(rn, rm uint32) { a.emit(0xEB00001F | rm<<16 | rn<<5) }
func (a *arm64Asm) cmpImm(rn, imm uint32) {
	a.emit(0xF100001F | imm<<10 | rn<<5)
}
func (a *arm64Asm) cset(rd, cond uint32) {
	a.emit(0x9A9F07E0 | (cond^1)<<12 | rd)
}

// X13 is scratch for wide displacements in generated function bodies.
// The fixed-size runtime uses only short displacements.
func (a *arm64Asm) memOffset(base, offset, scale uint32) (uint32, uint32) {
	if offset%scale == 0 && offset/scale <= 4095 {
		return base, offset / scale
	}
	const scratch = 13
	a.addImmWide(scratch, base, offset)
	return scratch, 0
}

func (a *arm64Asm) ldrImm(rt, rn, offset uint32) {
	rn, disp := a.memOffset(rn, offset, 8)
	a.emit(0xF9400000 | disp<<10 | rn<<5 | rt)
}
func (a *arm64Asm) strImm(rt, rn, offset uint32) {
	rn, disp := a.memOffset(rn, offset, 8)
	a.emit(0xF9000000 | disp<<10 | rn<<5 | rt)
}
func (a *arm64Asm) strbImm(rt, rn, offset uint32) {
	rn, disp := a.memOffset(rn, offset, 1)
	a.emit(0x39000000 | disp<<10 | rn<<5 | rt)
}
func (a *arm64Asm) ldrbImm(rt, rn, offset uint32) {
	rn, disp := a.memOffset(rn, offset, 1)
	a.emit(0x39400000 | disp<<10 | rn<<5 | rt)
}
func (a *arm64Asm) lslImm(rd, rn uint32, shift uint) {
	if shift == 0 {
		a.movReg(rd, rn)
		return
	}
	a.emit(0xD3400000 | uint32((64-shift)&63)<<16 | uint32(63-shift)<<10 | rn<<5 | rd)
}
func (a *arm64Asm) lsrImm(rd, rn uint32, shift uint) {
	a.emit(0xD3400000 | uint32(shift&63)<<16 | uint32(63)<<10 | rn<<5 | rd)
}
func (a *arm64Asm) orrReg(rd, rn, rm uint32) { a.emit(0xAA000000 | rm<<16 | rn<<5 | rd) }
func (a *arm64Asm) andReg(rd, rn, rm uint32) { a.emit(0x8A000000 | rm<<16 | rn<<5 | rd) }
func (a *arm64Asm) eorReg(rd, rn, rm uint32) { a.emit(0xCA000000 | rm<<16 | rn<<5 | rd) }
func (a *arm64Asm) csel(rd, rn, rm, cond uint32) {
	a.emit(0x9A800000 | rm<<16 | cond<<12 | rn<<5 | rd)
}
func (a *arm64Asm) br(rn uint32)  { a.emit(0xD61F0000 | rn<<5) }
func (a *arm64Asm) blr(rn uint32) { a.emit(0xD63F0000 | rn<<5) }

// leaLabel loads the address of an internal text label with an ADRP/ADD pair.
// ADR only reaches ±1 MiB, which is too small for the self-hosted compiler's
// combined text section; the page-relative pair reaches ±4 GiB while staying
// entirely within the text section.
func (a *arm64Asm) leaLabel(rd uint32, label int) {
	page := a.emit(0x90000000 | rd)
	a.fixups = append(a.fixups, arm64Fixup{word: page, target: label, kind: fixADRPage})
	low := a.emit(0x91000000 | rd<<5 | rd)
	a.fixups = append(a.fixups, arm64Fixup{word: low, target: label, kind: fixADRLow})
}

func (a *arm64Asm) platform() int {
	if a.linux {
		return 1
	}
	return 0
}

func (a *arm64Asm) syscall(number uint64) {
	if a.linux {
		a.linuxSyscall(number)
		return
	}
	a.movImm(16, number)
	a.emit(0xD4000001 | 0x80<<5)
}
func (a *arm64Asm) ret() { a.emit(0xD65F03C0) }

// internString adds a NUL-terminated string to __const and returns its
// local symbol name. Identical strings share one symbol and offset.
func (a *arm64Asm) internString(s string) string {
	if id, ok := a.stringIDs[s]; ok {
		return a.stringNames[id]
	}
	id := len(a.stringNames)
	name := fmt.Sprintf("l_str_%d", id)
	a.stringIDs[s] = id
	a.stringNames = append(a.stringNames, name)
	a.stringOffsets = append(a.stringOffsets, len(a.cstring))
	a.cstring = append(a.cstring, s...)
	a.cstring = append(a.cstring, 0)
	return name
}

// leaString materializes the address of s in rd with a link-time ADRP/ADD pair.
func (a *arm64Asm) leaString(rd uint32, s string) string {
	symbol := a.internString(s)
	adrp := a.emit(0x90000000 | rd)
	add := a.emit(0x91000000 | rd<<5 | rd)
	a.dataRelocs = append(a.dataRelocs, arm64DataReloc{adrp: adrp, add: add, symbol: symbol})
	return symbol
}

func (a *arm64Asm) resolve() error {
	for _, f := range a.fixups {
		target, ok := a.labels[f.target]
		if !ok {
			return fmt.Errorf("native 分支引用了未绑定标签 %d", f.target)
		}
		delta := target - f.word
		switch f.kind {
		case fixBranch, fixBranchLink:
			if delta < -(1<<25) || delta >= 1<<25 {
				return fmt.Errorf("native 分支超出范围")
			}
			a.words[f.word] |= uint32(delta) & 0x03FFFFFF
		case fixCond, fixCBZ, fixCBNZ:
			if delta < -(1<<18) || delta >= 1<<18 {
				return fmt.Errorf("native 条件分支超出范围")
			}
			a.words[f.word] |= (uint32(delta) & 0x7FFFF) << 5
		case fixADRPage:
			pages := (target >> 10) - (f.word >> 10)
			if pages < -(1<<20) || pages >= 1<<20 {
				return fmt.Errorf("native 地址超出 ADRP 范围")
			}
			imm := uint32(pages) & 0x1fffff
			a.words[f.word] = 0x90000000 | (imm&3)<<29 | (imm>>2)<<5 | a.words[f.word]&31
		case fixADRLow:
			low := uint32(target*4) & 0xfff
			a.words[f.word] = a.words[f.word]&^uint32(0xfff<<10) | low<<10
		default:
			return fmt.Errorf("native 未知分支类型 %d", f.kind)
		}
	}
	return nil
}

// ADRP always uses 4 KiB pages, independent of the kernel page size.
func patchADRP(word uint32, pc, target uint64) (uint32, error) {
	delta := int64(target>>12) - int64(pc>>12)
	if delta < -(1<<20) || delta >= 1<<20 {
		return 0, fmt.Errorf("native 字符串地址超出 ADRP 范围")
	}
	imm := uint32(delta) & 0x1fffff
	return 0x90000000 | (imm&3)<<29 | (imm>>2)<<5 | word&31, nil
}
func patchPageOffset(word uint32, target uint64) uint32 {
	return (word &^ (0xfff << 10)) | uint32(target&0xfff)<<10
}
