package main

import "fmt"

// x86-64 register numbers used by the Linux native backend. Register 4 is
// RSP, register 5 is RBP. All generated code uses a simple fixed-frame ABI:
// the argument block pointer arrives in RDI and scalar results return in RAX.
const (
	RAX = iota
	RCX
	RDX
	RBX
	RSP
	RBP
	RSI
	RDI
	R8
	R9
	R10
	R11
	R12
	R13
	R14
	R15
)

// x86-64 condition codes shared by Jcc and SETcc.
const (
	ccOverflow    = 0x0
	ccNotOverflow = 0x1
	ccBelow       = 0x2
	ccAboveEq     = 0x3
	ccEqual       = 0x4
	ccNotEqual    = 0x5
	ccBelowEq     = 0x6
	ccAbove       = 0x7
	ccSign        = 0x8
	ccNotSign     = 0x9
	ccLess        = 0xc
	ccGreaterEq   = 0xd
	ccLessEq      = 0xe
	ccGreater     = 0xf
)

type amd64Fixup struct {
	at     int // offset of the disp32 field in code
	target int
}

type amd64StringFixup struct {
	at     int // offset of the RIP-relative disp32 field in code
	offset int // byte offset of the string in .rodata
}

// amd64Asm accumulates one flat .text byte buffer plus .rodata string data.
// Internal calls and branches are resolved after all labels are bound; string
// addresses are either patched directly into the executable or emitted as
// ELF PC-relative relocations in the object file.
type amd64Asm struct {
	code      []byte
	rodata    []byte
	labels    map[int]int
	nextLabel int
	fixups    []amd64Fixup
	strFixups []amd64StringFixup
	stringIDs map[string]int
}

func newAMD64Asm() *amd64Asm {
	return &amd64Asm{labels: map[int]int{}, stringIDs: map[string]int{}}
}

func (a *amd64Asm) emit8(b byte)    { a.code = append(a.code, b) }
func (a *amd64Asm) emit16(v uint16) { a.emit8(byte(v)); a.emit8(byte(v >> 8)) }
func (a *amd64Asm) emit32(v uint32) {
	a.emit8(byte(v))
	a.emit8(byte(v >> 8))
	a.emit8(byte(v >> 16))
	a.emit8(byte(v >> 24))
}
func (a *amd64Asm) emit64(v uint64) {
	a.emit32(uint32(v))
	a.emit32(uint32(v >> 32))
}

func (a *amd64Asm) newLabel() int {
	id := a.nextLabel
	a.nextLabel++
	return id
}

func (a *amd64Asm) bind(label int) { a.labels[label] = len(a.code) }

// rex emits a REX prefix when any extension, width, or forced low-byte bit is
// needed. r, x and b are full register numbers; only their high bits enter
// the prefix.
func (a *amd64Asm) rex(w bool, r, x, b uint32, force bool) {
	v := byte(0x40)
	if w {
		v |= 0x08
	}
	if r&8 != 0 {
		v |= 0x04
	}
	if x&8 != 0 {
		v |= 0x02
	}
	if b&8 != 0 {
		v |= 0x01
	}
	if v != 0x40 || force {
		a.emit8(v)
	}
}

// modrmMem emits ModRM/SIB/disp32 for [base+disp]. disp32 is always used so
// the encoder needs no short-displacement special cases.
func (a *amd64Asm) modrmMem(reg, base uint32, disp int32) {
	rm := base & 7
	if rm == 4 { // RSP/R12 need a SIB byte with no index.
		a.emit8(0x80 | byte((reg&7)<<3) | 4)
		a.emit8(0x24)
	} else {
		a.emit8(0x80 | byte((reg&7)<<3) | byte(rm))
	}
	a.emit32(uint32(disp))
}

func (a *amd64Asm) modrmReg(reg, rm uint32) {
	a.emit8(0xC0 | byte((reg&7)<<3) | byte(rm&7))
}

func (a *amd64Asm) rr(w bool, opcode byte, reg, rm uint32) {
	a.rex(w, reg, 0, rm, false)
	a.emit8(opcode)
	a.modrmReg(reg, rm)
}

func (a *amd64Asm) rm(w bool, opcode byte, reg, base uint32, disp int32) {
	a.rex(w, reg, 0, base, false)
	a.emit8(opcode)
	a.modrmMem(reg, base, disp)
}

func (a *amd64Asm) immOpReg(w bool, ext byte, reg uint32, imm int32) {
	a.rex(w, 0, 0, reg, false)
	a.emit8(0x81)
	a.emit8(0xC0 | ext<<3 | byte(reg&7))
	a.emit32(uint32(imm))
}

// --- data movement ---

func (a *amd64Asm) movRegImm(dst uint32, value uint64) {
	a.rex(true, 0, 0, dst, false)
	a.emit8(0xB8 + byte(dst&7))
	a.emit64(value)
}

func (a *amd64Asm) movReg(dst, src uint32) {
	// mov r64, r/m64 (8B /r) copies src (rm) to dst (reg).
	a.rr(true, 0x8B, dst, src)
}

func (a *amd64Asm) load64(dst, base uint32, disp int32) {
	a.rm(true, 0x8B, dst, base, disp)
}

func (a *amd64Asm) store64(src, base uint32, disp int32) {
	a.rm(true, 0x89, src, base, disp)
}

// load8 zero-extends one byte into dst (32-bit write clears the upper half).
func (a *amd64Asm) load8(dst, base uint32, disp int32) {
	a.rex(false, dst, 0, base, false)
	a.emit8(0x0F)
	a.emit8(0xB6)
	a.modrmMem(dst, base, disp)
}

func (a *amd64Asm) store8(src, base uint32, disp int32) {
	force := src >= 4 && src < 8
	a.rex(false, src, 0, base, force)
	a.emit8(0x88)
	a.modrmMem(src, base, disp)
}

func (a *amd64Asm) store8Imm(base uint32, disp int32, imm byte) {
	a.rex(false, 0, 0, base, false)
	a.emit8(0xC6)
	a.modrmMem(0, base, disp)
	a.emit8(imm)
}

func (a *amd64Asm) leaReg(dst, base uint32, disp int32) {
	a.rex(true, dst, 0, base, false)
	a.emit8(0x8D)
	a.modrmMem(dst, base, disp)
}

// leaRegIndex computes dst = base + index + disp without touching flags.
func (a *amd64Asm) leaRegIndex(dst, base, index uint32, disp int32) {
	a.rex(true, dst, index, base, false)
	a.emit8(0x8D)
	a.emit8(0x80 | byte((dst&7)<<3) | 4)
	a.emit8(byte((index&7)<<3) | byte(base&7))
	a.emit32(uint32(disp))
}

// leaRip loads the PC-relative address of an internal label.
func (a *amd64Asm) leaRip(dst uint32, label int) {
	a.rex(true, dst, 0, 0, false)
	a.emit8(0x8D)
	a.emit8(byte((dst&7)<<3) | 5)
	at := len(a.code)
	a.emit32(0)
	a.fixups = append(a.fixups, amd64Fixup{at: at, target: label})
}

// leaString emits a RIP-relative LEA and records its disp32 for final string
// layout patching (executable) or PC32 relocation (object).
func (a *amd64Asm) leaString(dst uint32, s string) int {
	off := a.internString(s)
	a.rex(true, dst, 0, 0, false)
	a.emit8(0x8D)
	a.emit8(byte(dst&7)<<3 | 5) // mod=00, rm=101 (RIP-relative)
	at := len(a.code)
	a.emit32(0)
	a.strFixups = append(a.strFixups, amd64StringFixup{at: at, offset: off})
	return off
}

func (a *amd64Asm) internString(s string) int {
	if off, ok := a.stringIDs[s]; ok {
		return off
	}
	off := len(a.rodata)
	a.rodata = append(a.rodata, s...)
	a.rodata = append(a.rodata, 0)
	a.stringIDs[s] = off
	return off
}

// --- arithmetic and logic ---

func (a *amd64Asm) addImm(dst uint32, imm int32) { a.immOpReg(true, 0, dst, imm) }
func (a *amd64Asm) subImm(dst uint32, imm int32) { a.immOpReg(true, 5, dst, imm) }
func (a *amd64Asm) cmpImm(dst uint32, imm int32) { a.immOpReg(true, 7, dst, imm) }
func (a *amd64Asm) andImm(dst uint32, imm int32) { a.immOpReg(true, 4, dst, imm) }
func (a *amd64Asm) xorImm(dst uint32, imm int32) { a.immOpReg(true, 6, dst, imm) }

func (a *amd64Asm) addReg(dst, src uint32)  { a.rr(true, 0x01, src, dst) }
func (a *amd64Asm) subReg(dst, src uint32)  { a.rr(true, 0x29, src, dst) }
func (a *amd64Asm) xorReg(dst, src uint32)  { a.rr(true, 0x31, src, dst) }
func (a *amd64Asm) andReg(dst, src uint32)  { a.rr(true, 0x21, src, dst) }
func (a *amd64Asm) orReg(dst, src uint32)   { a.rr(true, 0x09, src, dst) }
func (a *amd64Asm) testReg(lhs, rhs uint32) { a.rr(true, 0x85, rhs, lhs) }
func (a *amd64Asm) cmpReg(lhs, rhs uint32)  { a.rr(true, 0x39, rhs, lhs) }

func (a *amd64Asm) negReg(dst uint32) {
	a.rex(true, 0, 0, dst, false)
	a.emit8(0xF7)
	a.modrmReg(3, dst)
}

func (a *amd64Asm) imulReg(dst, src uint32) {
	a.rex(true, dst, 0, src, false)
	a.emit8(0x0F)
	a.emit8(0xAF)
	a.modrmReg(dst, src)
}

func (a *amd64Asm) divReg(src uint32) {
	a.rex(true, 0, 0, src, false)
	a.emit8(0xF7)
	a.modrmReg(6, src)
}

func (a *amd64Asm) idivReg(src uint32) {
	a.rex(true, 0, 0, src, false)
	a.emit8(0xF7)
	a.modrmReg(7, src)
}

func (a *amd64Asm) cqo() { a.emit8(0x48); a.emit8(0x99) }

func (a *amd64Asm) imulOneReg(src uint32) {
	a.rex(true, 0, 0, src, false)
	a.emit8(0xF7)
	a.modrmReg(5, src)
}

func (a *amd64Asm) notReg(src uint32) {
	a.rex(true, 0, 0, src, false)
	a.emit8(0xF7)
	a.modrmReg(2, src)
}

// shiftImm emits SHL/SHR/SAR r64, imm8 (ext 4/5/7).
func (a *amd64Asm) shiftImm(src uint32, ext byte, count uint8) {
	a.rex(true, 0, 0, src, false)
	a.emit8(0xC1)
	a.modrmReg(uint32(ext), src)
	a.emit8(count & 63)
}

func (a *amd64Asm) stc() { a.emit8(0xF9) }
func (a *amd64Asm) clc() { a.emit8(0xF8) }

func (a *amd64Asm) subRSP(n int32) {
	if n > 0 {
		a.subImm(RSP, n)
	}
}
func (a *amd64Asm) addRSP(n int32) {
	if n > 0 {
		a.addImm(RSP, n)
	}
}

// --- control flow and system instructions ---

func (a *amd64Asm) jmp(label int) {
	a.emit8(0xE9)
	at := len(a.code)
	a.emit32(0)
	a.fixups = append(a.fixups, amd64Fixup{at: at, target: label})
}

func (a *amd64Asm) call(label int) {
	a.emit8(0xE8)
	at := len(a.code)
	a.emit32(0)
	a.fixups = append(a.fixups, amd64Fixup{at: at, target: label})
}

func (a *amd64Asm) callReg(rn uint32) {
	a.rex(false, 0, 0, rn, false)
	a.emit8(0xFF)
	a.modrmReg(2, rn)
}

func (a *amd64Asm) jcc(cond byte, label int) {
	a.emit8(0x0F)
	a.emit8(0x80 + cond)
	at := len(a.code)
	a.emit32(0)
	a.fixups = append(a.fixups, amd64Fixup{at: at, target: label})
}

// setcc stores 0/1 for cond into RAX, zero-extending the result.
func (a *amd64Asm) setcc(cond byte) {
	a.emit8(0x0F)
	a.emit8(0x90 + cond)
	a.emit8(0xC0) // SETcc AL
	a.emit8(0x0F)
	a.emit8(0xB6)
	a.emit8(0xC0) // MOVZX EAX, AL
}

func (a *amd64Asm) pushRBP() { a.emit8(0x55) }
func (a *amd64Asm) popRBP()  { a.emit8(0x5D) }
func (a *amd64Asm) ret()     { a.emit8(0xC3) }
func (a *amd64Asm) syscall() { a.emit8(0x0F); a.emit8(0x05) }
func (a *amd64Asm) ud2()     { a.emit8(0x0F); a.emit8(0x0B) }

func (a *amd64Asm) resolve() error {
	for _, f := range a.fixups {
		target, ok := a.labels[f.target]
		if !ok {
			return fmt.Errorf("amd64 分支引用了未绑定标签 %d", f.target)
		}
		delta := int64(target) - int64(f.at+4)
		if delta < -(1<<31) || delta >= 1<<31 {
			return fmt.Errorf("amd64 分支超出范围")
		}
		v := uint32(int32(delta))
		a.code[f.at] = byte(v)
		a.code[f.at+1] = byte(v >> 8)
		a.code[f.at+2] = byte(v >> 16)
		a.code[f.at+3] = byte(v >> 24)
	}
	return nil
}

func (a *amd64Asm) cloneCode() []byte   { return append([]byte(nil), a.code...) }
func (a *amd64Asm) cloneROData() []byte { return append([]byte(nil), a.rodata...) }
