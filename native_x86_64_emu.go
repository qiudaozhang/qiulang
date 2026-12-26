package main

import (
	"fmt"
	"math"
)

// x86EmuAsm implements the AArch64-shaped nativeAsm surface on x86-64 by
// keeping the 31 general registers in a memory register file (RBX) and
// translating each virtual instruction to a short x86-64 sequence. This lets
// the Linux target reuse the complete shared native lowering, type/cleanup
// helpers, allocator and platform runtime without a second lowering pass.
// Physical RSP carries virtual SP; RBX points at the register file and is
// reserved. Every other physical register is scratch within one translated
// instruction.
type x86EmuAsm struct {
	a             *amd64Asm
	bridgeLabel   int
	bridgeEmitted bool
}

func newX86EmuAsm() *x86EmuAsm {
	a := newAMD64Asm()
	return &x86EmuAsm{a: a, bridgeLabel: a.newLabel()}
}

func x86Cond(cond uint32) byte {
	switch cond {
	case condEQ:
		return ccEqual
	case condNE:
		return ccNotEqual
	case condHS:
		return ccAboveEq // unsigned >=: CF=0 on x86
	case condLO:
		return ccBelow // unsigned <: CF=1 on x86
	case condVS:
		return ccOverflow
	case condVC:
		return ccNotOverflow
	case condHI:
		return ccAbove
	case condLS:
		return ccBelowEq
	case condGE:
		return ccGreaterEq
	case condLT:
		return ccLess
	case condGT:
		return ccGreater
	case condLE:
		return ccLessEq
	default:
		panic(fmt.Sprintf("unsupported native condition %d", cond))
	}
}

// loadV loads virtual register r into physical register dst. Register 31 is
// XZR in register-operand contexts.
func (e *x86EmuAsm) loadV(r, dst uint32) {
	if r == 31 {
		e.a.movRegImm(dst, 0)
		return
	}
	e.a.load64(dst, RBX, int32(r*8))
}

func (e *x86EmuAsm) storeV(r, src uint32) {
	if r == 31 {
		return
	}
	e.a.store64(src, RBX, int32(r*8))
}

func (e *x86EmuAsm) newLabel() int  { return e.a.newLabel() }
func (e *x86EmuAsm) bind(label int) { e.a.bind(label) }
func (e *x86EmuAsm) b(label int)    { e.a.jmp(label) }
func (e *x86EmuAsm) bl(label int)   { e.a.call(label) }

func (e *x86EmuAsm) bCond(cond uint32, label int) {
	e.a.jcc(x86Cond(cond), label)
}

func (e *x86EmuAsm) cbz(rt uint32, label int) {
	e.loadV(rt, RAX)
	e.a.testReg(RAX, RAX)
	e.a.jcc(ccEqual, label)
}

func (e *x86EmuAsm) cbnz(rt uint32, label int) {
	e.loadV(rt, RAX)
	e.a.testReg(RAX, RAX)
	e.a.jcc(ccNotEqual, label)
}

func (e *x86EmuAsm) movImm(rd uint32, value uint64) {
	if rd == 31 {
		return
	}
	e.a.movRegImm(RAX, value)
	e.storeV(rd, RAX)
}

func (e *x86EmuAsm) movReg(rd, rm uint32) {
	if rd == 31 {
		return
	}
	e.loadV(rm, RAX)
	e.storeV(rd, RAX)
}

func (e *x86EmuAsm) addSubImm(rd, rn uint32, disp int32) {
	// 31 is the stack pointer in ADD/SUB immediate forms.
	if rd == 31 && rn == 31 {
		e.a.leaReg(RSP, RSP, disp)
		return
	}
	if rn == 31 {
		e.a.leaReg(RAX, RSP, disp)
		e.storeV(rd, RAX)
		return
	}
	e.loadV(rn, RAX)
	e.a.leaReg(RAX, RAX, disp)
	if rd == 31 {
		e.a.movReg(RSP, RAX)
	} else {
		e.storeV(rd, RAX)
	}
}

func (e *x86EmuAsm) addImm(rd, rn, imm uint32) { e.addSubImm(rd, rn, int32(imm)) }
func (e *x86EmuAsm) subImm(rd, rn, imm uint32) { e.addSubImm(rd, rn, -int32(imm)) }

func (e *x86EmuAsm) addImmWide(rd, rn, imm uint32) {
	e.addImm(rd, rn, imm)
}

func (e *x86EmuAsm) addReg(rd, rn, rm uint32) {
	if rd == 31 {
		return
	}
	e.loadV(rn, RAX)
	e.loadV(rm, RCX)
	e.a.leaRegIndex(RAX, RAX, RCX, 0)
	e.storeV(rd, RAX)
}

func (e *x86EmuAsm) addsReg(rd, rn, rm uint32) {
	e.loadV(rn, RAX)
	e.loadV(rm, RCX)
	e.a.addReg(RAX, RCX)
	e.storeV(rd, RAX)
}

func (e *x86EmuAsm) subReg(rd, rn, rm uint32) {
	if rd == 31 {
		return
	}
	e.loadV(rn, RAX)
	e.loadV(rm, RCX)
	// a - b = a + ~b + 1; NOT and LEA preserve flags.
	e.a.notReg(RCX)
	e.a.leaRegIndex(RAX, RAX, RCX, 1)
	e.storeV(rd, RAX)
}

func (e *x86EmuAsm) subsReg(rd, rn, rm uint32) {
	e.loadV(rn, RAX)
	e.loadV(rm, RCX)
	e.a.subReg(RAX, RCX)
	e.storeV(rd, RAX)
}

func (e *x86EmuAsm) negReg(rd, rm uint32) {
	if rd == 31 {
		return
	}
	e.loadV(rm, RAX)
	e.a.notReg(RAX)
	e.a.movRegImm(RCX, 1)
	e.a.leaRegIndex(RAX, RCX, RAX, 0)
	e.storeV(rd, RAX)
}

func (e *x86EmuAsm) negsReg(rd, rm uint32) {
	e.loadV(rm, RAX)
	e.a.negReg(RAX)
	e.storeV(rd, RAX)
}

func (e *x86EmuAsm) mulReg(rd, rn, rm uint32) {
	if rd == 31 {
		return
	}
	e.loadV(rn, RAX)
	e.loadV(rm, RCX)
	e.a.imulReg(RAX, RCX)
	e.storeV(rd, RAX)
}

func (e *x86EmuAsm) smulh(rd, rn, rm uint32) {
	if rd == 31 {
		return
	}
	e.loadV(rn, RAX)
	e.loadV(rm, RCX)
	e.a.imulOneReg(RCX)
	e.storeV(rd, RDX)
}

func (e *x86EmuAsm) sdiv(rd, rn, rm uint32) {
	if rd == 31 {
		return
	}
	e.loadV(rn, RAX)
	e.loadV(rm, RCX)
	e.a.cqo()
	e.a.idivReg(RCX)
	e.storeV(rd, RAX)
}

func (e *x86EmuAsm) udiv(rd, rn, rm uint32) {
	if rd == 31 {
		return
	}
	e.loadV(rn, RAX)
	e.loadV(rm, RCX)
	e.a.xorReg(RDX, RDX)
	e.a.divReg(RCX)
	e.storeV(rd, RAX)
}

func (e *x86EmuAsm) msub(rd, rn, rm, ra uint32) {
	if rd == 31 {
		return
	}
	e.loadV(rn, RAX)
	e.loadV(rm, RCX)
	e.a.imulReg(RAX, RCX)
	e.loadV(ra, RDX)
	e.a.subReg(RDX, RAX)
	e.storeV(rd, RDX)
}

func (e *x86EmuAsm) asrImm(rd, rn uint32, shift uint) {
	if rd == 31 {
		return
	}
	e.loadV(rn, RAX)
	if shift != 0 {
		e.a.shiftImm(RAX, 7, uint8(shift))
	}
	e.storeV(rd, RAX)
}

func (e *x86EmuAsm) lslImm(rd, rn uint32, shift uint) {
	if rd == 31 {
		return
	}
	e.loadV(rn, RAX)
	if shift != 0 {
		e.a.shiftImm(RAX, 4, uint8(shift))
	}
	e.storeV(rd, RAX)
}

func (e *x86EmuAsm) lsrImm(rd, rn uint32, shift uint) {
	if rd == 31 {
		return
	}
	e.loadV(rn, RAX)
	if shift != 0 {
		e.a.shiftImm(RAX, 5, uint8(shift))
	}
	e.storeV(rd, RAX)
}

func (e *x86EmuAsm) andReg(rd, rn, rm uint32) {
	if rd == 31 {
		return
	}
	e.loadV(rn, RAX)
	e.loadV(rm, RCX)
	e.a.andReg(RAX, RCX)
	e.storeV(rd, RAX)
}

func (e *x86EmuAsm) orrReg(rd, rn, rm uint32) {
	if rd == 31 {
		return
	}
	e.loadV(rn, RAX)
	e.loadV(rm, RCX)
	e.a.orReg(RAX, RCX)
	e.storeV(rd, RAX)
}

func (e *x86EmuAsm) eorReg(rd, rn, rm uint32) {
	if rd == 31 {
		return
	}
	e.loadV(rn, RAX)
	e.loadV(rm, RCX)
	e.a.xorReg(RAX, RCX)
	e.storeV(rd, RAX)
}

func (e *x86EmuAsm) cmpReg(rn, rm uint32) {
	e.loadV(rn, RAX)
	e.loadV(rm, RCX)
	e.a.cmpReg(RAX, RCX)
}

func (e *x86EmuAsm) cmpImm(rn, imm uint32) {
	e.loadV(rn, RAX)
	if imm <= math.MaxInt32 {
		e.a.cmpImm(RAX, int32(imm))
		return
	}
	e.a.movRegImm(RCX, uint64(imm))
	e.a.cmpReg(RAX, RCX)
}

func (e *x86EmuAsm) cset(rd uint32, cond uint32) {
	if rd == 31 {
		return
	}
	e.a.setcc(x86Cond(cond))
	e.storeV(rd, RAX)
}

func (e *x86EmuAsm) ldrImm(rt, rn, offset uint32) {
	if rn == 31 {
		e.a.load64(RAX, RSP, int32(offset))
	} else {
		e.loadV(rn, RCX)
		e.a.load64(RAX, RCX, int32(offset))
	}
	if rt != 31 {
		e.storeV(rt, RAX)
	}
}

func (e *x86EmuAsm) strImm(rt, rn, offset uint32) {
	if rt == 31 {
		e.a.movRegImm(RAX, 0)
	} else {
		e.loadV(rt, RAX)
	}
	if rn == 31 {
		e.a.store64(RAX, RSP, int32(offset))
	} else {
		e.loadV(rn, RCX)
		e.a.store64(RAX, RCX, int32(offset))
	}
}

func (e *x86EmuAsm) ldrbImm(rt, rn, offset uint32) {
	if rn == 31 {
		e.a.load8(RAX, RSP, int32(offset))
	} else {
		e.loadV(rn, RCX)
		e.a.load8(RAX, RCX, int32(offset))
	}
	if rt != 31 {
		e.storeV(rt, RAX)
	}
}

func (e *x86EmuAsm) strbImm(rt, rn, offset uint32) {
	if rt == 31 {
		e.a.movRegImm(RAX, 0)
	} else {
		e.loadV(rt, RAX)
	}
	if rn == 31 {
		e.a.store8(RAX, RSP, int32(offset))
	} else {
		e.loadV(rn, RCX)
		e.a.store8(RAX, RCX, int32(offset))
	}
}

func (e *x86EmuAsm) leaLabel(rd uint32, label int) {
	if rd == 31 {
		return
	}
	e.a.leaRip(RAX, label)
	e.storeV(rd, RAX)
}

func (e *x86EmuAsm) leaString(rd uint32, s string) string {
	if rd == 31 {
		return ""
	}
	e.a.leaString(RAX, s)
	e.storeV(rd, RAX)
	return ""
}

func (e *x86EmuAsm) copyWords(dst, src uint32, size int) {
	for off := 0; off < size; off += 8 {
		e.ldrImm(14, src, uint32(off))
		e.strImm(14, dst, uint32(off))
	}
}

func (e *x86EmuAsm) blr(rn uint32) {
	e.loadV(rn, RAX)
	e.a.callReg(RAX)
}

func (e *x86EmuAsm) platform() int { return 2 }

func (e *x86EmuAsm) syscall(number uint64) {
	e.movImm(16, number)
	e.a.call(e.bridgeLabel)
}

func (e *x86EmuAsm) ret() { e.a.ret() }

func (e *x86EmuAsm) jumpFail(rt nativeRuntime, lineReg uint32, msg string) {
	nativeJumpFail(e, rt, lineReg, msg)
}

func (e *x86EmuAsm) saveFrame(frame int, regs []nativeSavedReg, lrOff int) {
	nativeSaveFrame(e, frame, regs, lrOff)
}

func (e *x86EmuAsm) restoreFrame(frame int, regs []nativeSavedReg, lrOff int) {
	nativeRestoreFrame(e, frame, regs, lrOff)
}

func (e *x86EmuAsm) resolve() error {
	if !e.bridgeEmitted {
		e.bridgeEmitted = true
		e.emitSyscallBridge()
	}
	return e.a.resolve()
}

// emitDarwinToLinuxFlags translates the Darwin open/mmap flag bits used by
// the shared runtime into their Linux x86-64 values.
func emitDarwinToLinuxFlags(a *amd64Asm, src, dst, tmp uint32) {
	a.movReg(dst, src)
	a.andImm(dst, 3)
	for _, m := range []struct{ from, to int32 }{
		{0x8, 0x400},   // O_APPEND
		{0x200, 0x40},  // O_CREAT
		{0x400, 0x200}, // O_TRUNC
		{0x1000, 0x20}, // MAP_ANON
	} {
		skip := a.newLabel()
		a.movReg(tmp, src)
		a.andImm(tmp, m.from)
		a.jcc(ccEqual, skip)
		a.movRegImm(tmp, uint64(uint32(m.to)))
		a.orReg(dst, tmp)
		a.bind(skip)
	}
}

// emitSyscallBridge implements the Darwin ARM64 syscall ABI expected by the
// shared runtime on top of Linux x86-64 syscalls. It maps the few syscall
// numbers used by the runtime, converts Darwin flags, and translates Linux
// negative errno returns into the carry-flag convention of the virtual ISA.
// On success it stores the non-negative result in virtual x0 and sets x86 CF
// so that a following virtual condLO (x86 JB) succeeds; on error x0 becomes
// -1 and CF is clear so virtual condHS (x86 JAE) branches to failure paths.
func (e *x86EmuAsm) emitSyscallBridge() {
	a := e.a
	a.bind(e.bridgeLabel)
	writeL := a.newLabel()
	readL := a.newLabel()
	exitL := a.newLabel()
	openL := a.newLabel()
	closeL := a.newLabel()
	mmapL := a.newLabel()
	munmapL := a.newLabel()
	gettimeofdayL := a.newLabel()
	forkL := a.newLabel()
	execveL := a.newLabel()
	wait4L := a.newLabel()
	getpidL := a.newLabel()
	dup2L := a.newLabel()
	unlinkL := a.newLabel()
	rmdirL := a.newLabel()
	chmodL := a.newLabel()
	renameL := a.newLabel()
	mkdirL := a.newLabel()
	lstatL := a.newLabel()
	statL := a.newLabel()
	readlinkL := a.newLabel()
	defL := a.newLabel()
	afterL := a.newLabel()
	failL := a.newLabel()
	successL := a.newLabel()

	e.loadV(16, R11)
	for _, d := range []struct {
		num uint32
		lbl int
	}{
		{darwinWrite, writeL},
		{darwinRead, readL},
		{darwinExit, exitL},
		{darwinOpen, openL},
		{darwinClose, closeL},
		{darwinMmap, mmapL},
		{darwinMunmap, munmapL},
		{darwinGettimeofday, gettimeofdayL},
		{darwinFork, forkL},
		{darwinExecve, execveL},
		{darwinWait4, wait4L},
		{darwinGetpid, getpidL},
		{darwinDup2, dup2L},
		{darwinUnlink, unlinkL},
		{darwinRmdir, rmdirL},
		{darwinChmod, chmodL},
		{darwinRename, renameL},
		{darwinMkdir, mkdirL},
		{darwinLstat64, lstatL},
		{darwinStat64, statL},
		{darwinReadlink, readlinkL},
	} {
		a.cmpImm(R11, int32(d.num))
		a.jcc(ccEqual, d.lbl)
	}
	a.jmp(defL)

	// write(fd, buf, len)
	a.bind(writeL)
	e.loadV(0, RDI)
	e.loadV(1, RSI)
	e.loadV(2, RDX)
	a.movRegImm(RAX, 1)
	a.syscall()
	a.jmp(afterL)

	// read(fd, buf, len)
	a.bind(readL)
	e.loadV(0, RDI)
	e.loadV(1, RSI)
	e.loadV(2, RDX)
	a.movRegImm(RAX, 0)
	a.syscall()
	a.jmp(afterL)

	// exit(status) -> exit_group, never returns
	a.bind(exitL)
	e.loadV(0, RDI)
	a.movRegImm(RAX, 231)
	a.syscall()
	a.ud2()

	// open(path, flags, mode)
	a.bind(openL)
	e.loadV(0, RDI)
	e.loadV(1, R10)
	emitDarwinToLinuxFlags(a, R10, RSI, RCX)
	e.loadV(2, RDX)
	a.movRegImm(RAX, 2)
	a.syscall()
	a.jmp(afterL)

	// close(fd)
	a.bind(closeL)
	e.loadV(0, RDI)
	a.movRegImm(RAX, 3)
	a.syscall()
	a.jmp(afterL)

	// mmap(addr, len, prot, flags, fd, offset): the runtime only requests
	// anonymous private mappings, so pass addr=0 to let the kernel place it.
	a.bind(mmapL)
	a.movRegImm(RDI, 0)
	e.loadV(1, RSI)
	e.loadV(2, RDX)
	e.loadV(3, R10)
	emitDarwinToLinuxFlags(a, R10, RAX, RCX)
	a.movReg(R10, RAX)
	e.loadV(4, R8)
	e.loadV(5, R9)
	a.movRegImm(RAX, 9)
	a.syscall()
	a.jmp(afterL)

	// munmap(addr, len)
	a.bind(munmapL)
	e.loadV(0, RDI)
	e.loadV(1, RSI)
	a.movRegImm(RAX, 11)
	a.syscall()
	a.jmp(afterL)

	// gettimeofday(tv, tz)
	a.bind(gettimeofdayL)
	e.loadV(0, RDI)
	e.loadV(1, RSI)
	a.movRegImm(RAX, 96)
	a.syscall()
	a.jmp(afterL)

	// fork()
	a.bind(forkL)
	a.movRegImm(RAX, 57)
	a.syscall()
	a.jmp(afterL)

	// execve(path, argv, envp)
	a.bind(execveL)
	e.loadV(0, RDI)
	e.loadV(1, RSI)
	e.loadV(2, RDX)
	a.movRegImm(RAX, 59)
	a.syscall()
	a.jmp(afterL)

	// wait4(pid, status, options, rusage)
	a.bind(wait4L)
	e.loadV(0, RDI)
	e.loadV(1, RSI)
	e.loadV(2, RDX)
	e.loadV(3, R10)
	a.movRegImm(RAX, 61)
	a.syscall()
	a.jmp(afterL)

	// getpid()
	a.bind(getpidL)
	a.movRegImm(RAX, 39)
	a.syscall()
	a.jmp(afterL)

	// dup2(oldfd, newfd)
	a.bind(dup2L)
	e.loadV(0, RDI)
	e.loadV(1, RSI)
	a.movRegImm(RAX, 33)
	a.syscall()
	a.jmp(afterL)

	// unlink(path)
	a.bind(unlinkL)
	e.loadV(0, RDI)
	a.movRegImm(RAX, 87)
	a.syscall()
	a.jmp(afterL)

	// rmdir(path)
	a.bind(rmdirL)
	e.loadV(0, RDI)
	a.movRegImm(RAX, 84)
	a.syscall()
	a.jmp(afterL)

	// chmod(path, mode)
	a.bind(chmodL)
	e.loadV(0, RDI)
	e.loadV(1, RSI)
	a.movRegImm(RAX, 90)
	a.syscall()
	a.jmp(afterL)

	// rename(old, new)
	a.bind(renameL)
	e.loadV(0, RDI)
	e.loadV(1, RSI)
	a.movRegImm(RAX, 82)
	a.syscall()
	a.jmp(afterL)

	// mkdir(path, mode)
	a.bind(mkdirL)
	e.loadV(0, RDI)
	e.loadV(1, RSI)
	a.movRegImm(RAX, 83)
	a.syscall()
	a.jmp(afterL)

	// lstat(path, buf)
	a.bind(lstatL)
	e.loadV(0, RDI)
	e.loadV(1, RSI)
	a.movRegImm(RAX, 6)
	a.syscall()
	a.jmp(afterL)

	// stat(path, buf)
	a.bind(statL)
	e.loadV(0, RDI)
	e.loadV(1, RSI)
	a.movRegImm(RAX, 4)
	a.syscall()
	a.jmp(afterL)

	// readlink(path, buf, size)
	a.bind(readlinkL)
	e.loadV(0, RDI)
	e.loadV(1, RSI)
	e.loadV(2, RDX)
	a.movRegImm(RAX, 89)
	a.syscall()
	a.jmp(afterL)

	a.bind(defL)
	a.jmp(failL)

	a.bind(afterL)
	a.testReg(RAX, RAX)
	a.jcc(ccSign, failL)
	a.jmp(successL)

	a.bind(failL)
	a.movRegImm(RAX, ^uint64(0))
	e.storeV(0, RAX)
	a.clc()
	a.ret()

	a.bind(successL)
	e.storeV(0, RAX)
	a.stc()
	a.ret()
}
