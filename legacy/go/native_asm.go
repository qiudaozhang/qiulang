package main

// nativeAsm is the instruction-emission surface shared by the AArch64
// Mach-O backend and the x86-64 backend that reuses the same lowering.
// Register 31 is SP in add/sub/load/store base forms and XZR elsewhere,
// matching the AArch64 virtual ISA the shared lowering targets.
type nativeAsm interface {
	newLabel() int
	bind(label int)
	b(label int)
	bl(label int)
	bCond(cond uint32, label int)
	cbz(rt uint32, label int)
	cbnz(rt uint32, label int)
	movImm(rd uint32, value uint64)
	addImm(rd, rn, imm uint32)
	addImmWide(rd, rn, imm uint32)
	subImm(rd, rn, imm uint32)
	addReg(rd, rn, rm uint32)
	addsReg(rd, rn, rm uint32)
	subReg(rd, rn, rm uint32)
	subsReg(rd, rn, rm uint32)
	negReg(rd, rm uint32)
	negsReg(rd, rm uint32)
	mulReg(rd, rn, rm uint32)
	smulh(rd, rn, rm uint32)
	sdiv(rd, rn, rm uint32)
	udiv(rd, rn, rm uint32)
	msub(rd, rn, rm, ra uint32)
	asrImm(rd, rn uint32, shift uint)
	lslImm(rd, rn uint32, shift uint)
	lsrImm(rd, rn uint32, shift uint)
	movReg(rd, rm uint32)
	cmpReg(rn, rm uint32)
	cmpImm(rn, imm uint32)
	cset(rd, cond uint32)
	ldrImm(rt, rn, offset uint32)
	strImm(rt, rn, offset uint32)
	strbImm(rt, rn, offset uint32)
	ldrbImm(rt, rn, offset uint32)
	andReg(rd, rn, rm uint32)
	eorReg(rd, rn, rm uint32)
	orrReg(rd, rn, rm uint32)
	leaLabel(rd uint32, label int)
	leaString(rd uint32, s string) string
	copyWords(dst, src uint32, size int)
	syscall(number uint64)
	platform() int
	blr(rn uint32)
	ret()
	resolve() error

	jumpFail(rt nativeRuntime, lineReg uint32, msg string)
	saveFrame(frame int, regs []nativeSavedReg, lrOff int)
	restoreFrame(frame int, regs []nativeSavedReg, lrOff int)
}

// Shared runtime calls use the Darwin ABI. Linux backends translate them.
const (
	darwinExit         = 1
	darwinRead         = 3
	darwinWrite        = 4
	darwinOpen         = 5
	darwinClose        = 6
	darwinGettimeofday = 116
	darwinMmap         = 197
	darwinMunmap       = 73
	darwinFork         = 2
	darwinWait4        = 7
	darwinUnlink       = 10
	darwinChmod        = 15
	darwinGetpid       = 20
	darwinReadlink     = 58
	darwinExecve       = 59
	darwinDup2         = 90
	darwinRename       = 128
	darwinMkdir        = 136
	darwinRmdir        = 137
	darwinProcInfo     = 336
	darwinStat64       = 338
	darwinLstat64      = 340
)
