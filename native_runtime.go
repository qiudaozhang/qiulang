package main

// x28 points at this per-process runtime state while generated code runs.
// Keeping the state in the entry frame avoids writable Mach-O sections and
// keeps the object file free of undefined symbols.
const (
	nativeStateGuardTop = 0
	nativeStateLive     = 8
	nativeStateAllocs   = 16
	nativeStateRetains  = 24
	nativeStatePeak     = 32
	nativeStateLimit    = 40
	nativeStateStats    = 48
	nativeStateFault    = 56
	nativeStateArgc     = 64
	nativeStateArgv     = 72
	nativeStateExitCode = 80
	nativeStateEnv      = 88
	nativeStateFree     = 96
	nativeStateSize     = 112

	nativePointerLimit = uint64(1) << 47
)

type nativeRuntime struct {
	sysWrite, sysExit, formatUint int
	printInt, printBool, printStr int
	fail                          int
	alloc, dealloc, retain        int
	pushGuard, popGuard           int
	initRuntime, finishRuntime    int
	printStats, writeStat         int
	sysRead, sysOpen, sysClose    int
	sysGettimeofday, closeFile    int
	envEq                         int

	dropString, keepString, replaceString  int
	makeSlice, makeBytes, resizeBytes      int
	stringAlloc, concat, appendInt         int
	stringInt, stringBool, stringLength    int
	stringByteAt, stringContains           int
	stringSame, stringSub, stringByteSlice int
	stringBytes, validUTF8                 int
	hashInt, hashBool, hashString          int
}

func nativeJumpFail(a nativeAsm, rt nativeRuntime, lineReg uint32, msg string) {
	if lineReg != 0 {
		a.movReg(0, lineReg)
	}
	a.leaString(1, msg)
	a.movImm(2, uint64(len(msg)))
	a.b(rt.fail)
}

type nativeSavedReg struct {
	reg uint32
	off int
}

func (a *arm64Asm) jumpFail(rt nativeRuntime, lineReg uint32, msg string) {
	nativeJumpFail(a, rt, lineReg, msg)
}

func nativeSaveFrame(a nativeAsm, frame int, regs []nativeSavedReg, lrOff int) {
	adjustNativeSP(a, frame, true)
	if lrOff >= 0 {
		a.strImm(30, regSP, uint32(lrOff))
	}
	for _, r := range regs {
		a.strImm(r.reg, regSP, uint32(r.off))
	}
}

func (a *arm64Asm) saveFrame(frame int, regs []nativeSavedReg, lrOff int) {
	nativeSaveFrame(a, frame, regs, lrOff)
}

func nativeRestoreFrame(a nativeAsm, frame int, regs []nativeSavedReg, lrOff int) {
	if lrOff >= 0 {
		a.ldrImm(30, regSP, uint32(lrOff))
	}
	for _, r := range regs {
		a.ldrImm(r.reg, regSP, uint32(r.off))
	}
	adjustNativeSP(a, frame, false)
}

func (a *arm64Asm) restoreFrame(frame int, regs []nativeSavedReg, lrOff int) {
	nativeRestoreFrame(a, frame, regs, lrOff)
}

func (a *arm64Asm) blLabel(label int) {
	a.bl(label)
}

// emitNativeRuntime writes the self-contained platform/runtime layer shared
// by the native targets. On macOS arm64 the helpers issue Darwin syscalls; on
// Linux x86-64 the shared lowering is translated and svc goes through the
// Linux syscall bridge. Every helper is reached by internal branches; no libc
// or project C runtime symbol is referenced.
func emitNativeRuntime(a nativeAsm) nativeRuntime {
	var rt nativeRuntime
	newLabel := func() int {
		l := a.newLabel()
		return l
	}
	rt.sysWrite, rt.sysExit, rt.formatUint = newLabel(), newLabel(), newLabel()
	rt.printInt, rt.printBool, rt.printStr = newLabel(), newLabel(), newLabel()
	rt.fail = newLabel()
	rt.alloc, rt.dealloc, rt.retain = newLabel(), newLabel(), newLabel()
	rt.pushGuard, rt.popGuard = newLabel(), newLabel()
	rt.initRuntime, rt.finishRuntime = newLabel(), newLabel()
	rt.printStats, rt.writeStat = newLabel(), newLabel()
	rt.sysRead, rt.sysOpen, rt.sysClose = newLabel(), newLabel(), newLabel()
	rt.sysGettimeofday, rt.closeFile, rt.envEq = newLabel(), newLabel(), newLabel()
	rt.dropString, rt.keepString, rt.replaceString = newLabel(), newLabel(), newLabel()
	rt.makeSlice, rt.makeBytes, rt.resizeBytes = newLabel(), newLabel(), newLabel()
	rt.stringAlloc, rt.concat, rt.appendInt = newLabel(), newLabel(), newLabel()
	rt.stringInt, rt.stringBool, rt.stringLength = newLabel(), newLabel(), newLabel()
	rt.stringByteAt, rt.stringContains = newLabel(), newLabel()
	rt.stringSame, rt.stringSub, rt.stringByteSlice = newLabel(), newLabel(), newLabel()
	rt.stringBytes, rt.validUTF8 = newLabel(), newLabel()
	rt.hashInt, rt.hashBool, rt.hashString = newLabel(), newLabel(), newLabel()

	emitNativeSyscallHelpers(a, rt)
	emitNativePlatformHelpers(a, rt)
	emitNativeAllocator(a, rt)
	emitNativeGuardHelpers(a, rt)
	emitNativeStatsHelpers(a, rt)
	emitNativeFail(a, rt)
	emitNativeStringHelpers(a, rt)
	emitNativeArrayHelpers(a, rt)
	emitNativeHashHelpers(a, rt)
	emitNativeEnvHelpers(a, rt)
	return rt
}

func emitNativeSyscallHelpers(a nativeAsm, rt nativeRuntime) {
	// x0=fd, x1=buffer, x2=len -> bytes written or -1
	a.bind(rt.sysWrite)
	a.movImm(15, 0)
	a.cmpImm(15, 1)
	a.syscall(darwinWrite)
	okWrite := a.newLabel()
	a.bCond(condLO, okWrite)
	a.movImm(0, ^uint64(0))
	a.bind(okWrite)
	a.ret()

	// x0=exit status
	a.bind(rt.sysExit)
	a.syscall(darwinExit)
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
	a.movImm(9, 0)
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

	// x0=pointer to a 24-byte String value: bytes and newline on stdout.
	a.bind(rt.printStr)
	a.subImm(regSP, regSP, 32)
	a.strImm(30, regSP, 24)
	a.strImm(0, regSP, 16)
	a.ldrImm(1, 0, 0)
	a.ldrImm(2, 0, 8)
	a.movImm(0, 1)
	a.bl(rt.sysWrite)
	a.leaString(1, "\n")
	a.movImm(2, 1)
	a.movImm(0, 1)
	a.bl(rt.sysWrite)
	a.ldrImm(30, regSP, 24)
	a.addImm(regSP, regSP, 32)
	a.ret()
}

func emitNativeAllocator(a nativeAsm, rt nativeRuntime) {
	// alloc(x0=count, x1=size, x2=line) -> x0=zeroed pointer
	a.bind(rt.alloc)
	a.saveFrame(48, []nativeSavedReg{{19, 32}, {20, 24}, {21, 16}, {22, 8}}, 40)
	a.movReg(19, 0)
	a.movReg(20, 1)
	a.movReg(21, 2)
	tooLarge := a.newLabel()
	outOfMemory := a.newLabel()
	limitOK := a.newLabel()
	skipInject := a.newLabel()
	fromMmap := a.newLabel()
	obtained := a.newLabel()
	zeroLoop := a.newLabel()
	zeroDone := a.newLabel()
	// Compute a conservative upper bound without overflowing.
	a.movImm(3, nativePointerLimit)
	a.cbz(20, tooLarge)
	a.cmpReg(20, 3)
	a.bCond(condHI, tooLarge)
	a.udiv(4, 3, 20)
	a.cmpReg(19, 4)
	a.bCond(condHI, tooLarge)
	a.mulReg(5, 19, 20)
	// Optional test limit: stop before the N+1th allocation.
	a.ldrImm(6, 28, nativeStateLimit)
	a.cmpImm(6, 0)
	a.bCond(condLT, skipInject)
	a.ldrImm(7, 28, nativeStateAllocs)
	a.cmpReg(7, 6)
	a.bCond(condHS, outOfMemory)
	a.bind(skipInject)
	// Reserve a 16-byte header and round the mapping to 16 KiB pages.
	a.addImm(1, 5, 16)
	a.addImmWide(1, 1, 16383)
	a.lsrImm(1, 1, 14)
	a.lslImm(1, 1, 14)
	a.movReg(22, 1)
	// Reuse a freed single-page block before mapping new memory.
	a.movImm(4, 16384)
	a.cmpReg(22, 4)
	a.bCond(condNE, fromMmap)
	a.ldrImm(0, 28, nativeStateFree)
	a.cbz(0, fromMmap)
	a.ldrImm(4, 0, 8)
	a.strImm(4, 28, nativeStateFree)
	a.strImm(22, 0, 0)
	a.addImm(22, 0, 16)
	a.b(obtained)
	a.bind(fromMmap)
	a.addImm(0, regSP, 0)
	a.movImm(2, 3) // PROT_READ|PROT_WRITE
	a.movImm(3, 0x1002)
	a.movImm(4, ^uint64(0))
	a.movImm(5, 0)
	a.syscall(darwinMmap)
	a.bCond(condHS, outOfMemory)
	a.strImm(22, 0, 0)
	a.addImm(0, 0, 16)
	a.movReg(22, 0)
	a.bind(obtained)
	// Fresh mappings are zeroed by the kernel; reused blocks need clearing.
	a.mulReg(7, 19, 20)
	a.addImm(7, 7, 7)
	a.lsrImm(7, 7, 3)
	a.movReg(6, 22)
	a.cbz(7, zeroDone)
	a.bind(zeroLoop)
	a.strImm(regXZR, 6, 0)
	a.addImm(6, 6, 8)
	a.subImm(7, 7, 1)
	a.cbnz(7, zeroLoop)
	a.bind(zeroDone)
	a.ldrImm(6, 28, nativeStateLive)
	a.addImm(6, 6, 1)
	a.strImm(6, 28, nativeStateLive)
	a.ldrImm(7, 28, nativeStateAllocs)
	a.addImm(7, 7, 1)
	a.strImm(7, 28, nativeStateAllocs)
	a.ldrImm(8, 28, nativeStatePeak)
	a.cmpReg(6, 8)
	a.bCond(condLS, limitOK)
	a.strImm(6, 28, nativeStatePeak)
	a.bind(limitOK)
	a.movReg(0, 22)
	a.restoreFrame(48, []nativeSavedReg{{19, 32}, {20, 24}, {21, 16}, {22, 8}}, 40)
	a.ret()
	a.bind(tooLarge)
	a.jumpFail(rt, 21, "allocation too large")
	a.bind(outOfMemory)
	a.jumpFail(rt, 21, "out of memory")

	// dealloc(x0=pointer)
	a.bind(rt.dealloc)
	done := a.newLabel()
	large := a.newLabel()
	a.cbz(0, done)
	a.subImm(3, 0, 16)
	a.ldrImm(1, 3, 0)
	a.ldrImm(2, 28, nativeStateLive)
	a.subImm(2, 2, 1)
	a.strImm(2, 28, nativeStateLive)
	a.movImm(4, 16384)
	a.cmpReg(1, 4)
	a.bCond(condNE, large)
	a.ldrImm(4, 28, nativeStateFree)
	a.strImm(4, 3, 8)
	a.strImm(3, 28, nativeStateFree)
	a.b(done)
	a.bind(large)
	a.movReg(0, 3)
	a.syscall(darwinMunmap)
	a.bind(done)
	a.ret()
}

func emitNativeGuardHelpers(a nativeAsm, rt nativeRuntime) {
	// retain(x0=refs pointer, x1=line)
	a.bind(rt.retain)
	a.ldrImm(2, 0, 0)
	a.movImm(3, ^uint64(0))
	a.cmpReg(2, 3)
	ok := a.newLabel()
	a.bCond(condNE, ok)
	a.jumpFail(rt, 1, "reference count overflow")
	a.bind(ok)
	a.addImm(2, 2, 1)
	a.strImm(2, 0, 0)
	a.ldrImm(3, 28, nativeStateRetains)
	a.addImm(3, 3, 1)
	a.strImm(3, 28, nativeStateRetains)
	a.ret()

	// pushGuard(x0=record, x1=ptr, x2=refs, x3=drop callback or 0)
	a.bind(rt.pushGuard)
	a.ldrImm(4, 28, nativeStateGuardTop)
	a.strImm(4, 0, 0)
	a.strImm(1, 0, 8)
	a.strImm(2, 0, 16)
	a.strImm(3, 0, 24)
	a.strImm(0, 28, nativeStateGuardTop)
	a.ret()

	// popGuard(): pop the most recent cleanup record, mirroring the C runtime.
	a.bind(rt.popGuard)
	a.saveFrame(48, []nativeSavedReg{{19, 32}, {20, 24}, {21, 16}, {22, 8}}, 40)
	bad := a.newLabel()
	done := a.newLabel()
	noRefs := a.newLabel()
	freePtr := a.newLabel()
	a.ldrImm(19, 28, nativeStateGuardTop)
	a.cbz(19, bad)
	a.ldrImm(0, 19, 0)
	a.strImm(0, 28, nativeStateGuardTop)
	a.ldrImm(20, 19, 8)
	a.ldrImm(21, 19, 16)
	a.cbz(21, noRefs)
	a.ldrImm(1, 21, 0)
	a.subImm(1, 1, 1)
	a.strImm(1, 21, 0)
	a.cbnz(1, done)
	a.bind(noRefs)
	a.ldrImm(22, 19, 24)
	a.cbz(22, freePtr)
	a.movReg(0, 20)
	a.blr(22)
	a.cbz(21, done)
	a.b(freePtr)
	a.bind(freePtr)
	a.movReg(0, 20)
	a.bl(rt.dealloc)
	a.b(done)
	a.bind(bad)
	a.movImm(0, 1)
	a.bl(rt.sysExit)
	a.bind(done)
	a.restoreFrame(48, []nativeSavedReg{{19, 32}, {20, 24}, {21, 16}, {22, 8}}, 40)
	a.ret()
}

func emitNativeStatsHelpers(a nativeAsm, rt nativeRuntime) {
	// writeStat(x0=label pointer, x1=label length, x2=value): stderr fragment.
	a.bind(rt.writeStat)
	a.saveFrame(96, []nativeSavedReg{{19, 64}, {20, 56}, {21, 48}}, 88)
	a.movReg(19, 0)
	a.movReg(20, 1)
	a.movReg(21, 2)
	a.movImm(0, 2)
	a.movReg(1, 19)
	a.movReg(2, 20)
	a.bl(rt.sysWrite)
	a.movReg(0, 21)
	a.addImm(1, regSP, 32)
	a.bl(rt.formatUint)
	a.movReg(2, 1)
	a.movReg(1, 0)
	a.movImm(0, 2)
	a.bl(rt.sysWrite)
	a.restoreFrame(96, []nativeSavedReg{{19, 64}, {20, 56}, {21, 48}}, 88)
	a.ret()

	// printStats(): allocations/retains/live/peak on stderr when enabled.
	a.bind(rt.printStats)
	a.saveFrame(16, nil, 8)
	label := func(text string, stateOff uint32) {
		a.leaString(0, text)
		a.movImm(1, uint64(len(text)))
		a.ldrImm(2, 28, stateOff)
		a.bl(rt.writeStat)
	}
	label("allocations=", nativeStateAllocs)
	label(" retains=", nativeStateRetains)
	label(" live=", nativeStateLive)
	label(" peak=", nativeStatePeak)
	a.leaString(1, "\n")
	a.movImm(2, 1)
	a.movImm(0, 2)
	a.bl(rt.sysWrite)
	a.restoreFrame(16, nil, 8)
	a.ret()
}

func emitNativeFail(a nativeAsm, rt nativeRuntime) {
	// fail(x0=line, x1=message pointer, x2=message length): unwind, report, exit 1.
	a.bind(rt.fail)
	a.subImm(regSP, regSP, 80)
	a.strImm(0, regSP, 0)
	a.strImm(1, regSP, 8)
	a.strImm(2, regSP, 16)
	unwind := a.newLabel()
	unwound := a.newLabel()
	a.bind(unwind)
	a.ldrImm(0, 28, nativeStateGuardTop)
	a.cbz(0, unwound)
	a.bl(rt.popGuard)
	a.b(unwind)
	a.bind(unwound)
	noStats := a.newLabel()
	a.ldrImm(0, 28, nativeStateStats)
	a.cbz(0, noStats)
	a.bl(rt.printStats)
	a.bind(noStats)
	write := func(ptrReg, lenReg uint32) {
		a.movImm(0, 2)
		if ptrReg != 1 {
			a.movReg(1, ptrReg)
		}
		if lenReg != 2 {
			a.movReg(2, lenReg)
		}
		a.bl(rt.sysWrite)
	}
	a.leaString(1, "line ")
	a.movImm(2, uint64(len("line ")))
	write(1, 2)
	a.ldrImm(0, regSP, 0)
	a.addImm(1, regSP, 48)
	a.bl(rt.formatUint)
	a.movReg(2, 1)
	a.movReg(1, 0)
	a.movImm(0, 2)
	a.bl(rt.sysWrite)
	a.leaString(1, ": ")
	a.movImm(2, 2)
	a.movImm(0, 2)
	a.bl(rt.sysWrite)
	a.ldrImm(1, regSP, 8)
	a.ldrImm(2, regSP, 16)
	a.movImm(0, 2)
	a.bl(rt.sysWrite)
	a.leaString(1, "\n")
	a.movImm(2, 1)
	a.movImm(0, 2)
	a.bl(rt.sysWrite)
	a.movImm(0, 1)
	a.bl(rt.sysExit)
}

// emitNativeEntry receives argc, argv and envp in x0..x2 on every backend.
func emitNativeEntry(a nativeAsm, rt nativeRuntime, mainLabel int) {
	const frame = nativeStateSize + 16
	a.subImm(regSP, regSP, frame)
	a.strImm(28, regSP, nativeStateSize)
	a.strImm(30, regSP, nativeStateSize+8)
	a.addImm(28, regSP, 0)
	for off := uint32(0); off < nativeStateArgc; off += 8 {
		a.strImm(regXZR, 28, off)
	}
	// Exclude argv[0] even when launched from a temporary run directory.
	empty := a.newLabel()
	a.cbz(0, empty)
	a.subImm(0, 0, 1)
	a.addImm(1, 1, 8)
	a.bind(empty)
	a.strImm(0, 28, nativeStateArgc)
	a.strImm(1, 28, nativeStateArgv)
	a.strImm(2, 28, nativeStateEnv)
	a.strImm(regXZR, 28, nativeStateFree)
	a.strImm(regXZR, 28, nativeStateExitCode)
	a.movImm(0, ^uint64(0))
	a.strImm(0, 28, nativeStateLimit)
	a.movReg(0, 2)
	a.bl(rt.initRuntime)
	a.bl(mainLabel)
	a.bl(rt.finishRuntime)
	a.ldrImm(0, 28, nativeStateExitCode)
	a.ldrImm(28, regSP, nativeStateSize)
	a.ldrImm(30, regSP, nativeStateSize+8)
	a.addImm(regSP, regSP, frame)
}
