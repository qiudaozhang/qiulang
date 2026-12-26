package main

import "fmt"

// Fault codes parsed from QIU_IO_FAULT for the native file adapter. The values
// mirror the C files.h fault injection used by the differential tests.
const (
	nativeFaultNone = iota
	nativeFaultRead
	nativeFaultShort
	nativeFaultFatal
	nativeFaultWrite
	nativeFaultZero
	nativeFaultClose
)

func emitNativePlatformHelpers(a nativeAsm, rt nativeRuntime) {
	// read(x0=fd, x1=buffer, x2=len) -> bytes or -1
	a.bind(rt.sysRead)
	a.movImm(15, 0)
	a.cmpImm(15, 1)
	a.syscall(darwinRead)
	okRead := a.newLabel()
	a.bCond(condLO, okRead)
	a.movImm(0, ^uint64(0))
	a.bind(okRead)
	a.ret()

	// open(x0=path, x1=flags, x2=mode) -> fd or -1
	a.bind(rt.sysOpen)
	a.movImm(15, 0)
	a.cmpImm(15, 1)
	a.syscall(darwinOpen)
	okOpen := a.newLabel()
	a.bCond(condLO, okOpen)
	a.movImm(0, ^uint64(0))
	a.bind(okOpen)
	a.ret()

	// close(x0=fd) -> 0 or -1
	a.bind(rt.sysClose)
	a.movImm(15, 0)
	a.cmpImm(15, 1)
	a.syscall(darwinClose)
	okClose := a.newLabel()
	a.bCond(condLO, okClose)
	a.movImm(0, ^uint64(0))
	a.bind(okClose)
	a.ret()

	// gettimeofday(x0=timeval pointer) -> 0 or -1. libsyscall clears x2 as
	// well; leaving an earlier write count there makes the syscall EFAULT.
	a.bind(rt.sysGettimeofday)
	a.movImm(1, 0)
	a.movImm(2, 0)
	a.movImm(15, 0)
	a.cmpImm(15, 1)
	a.syscall(darwinGettimeofday)
	okTime := a.newLabel()
	a.bCond(condLO, okTime)
	a.movImm(0, ^uint64(0))
	a.bind(okTime)
	a.ret()

	// closeFile(x0=scope pointer): close the fd and record the status.
	a.bind(rt.closeFile)
	{
		const frame = 32
		regs := []nativeSavedReg{{19, 16}}
		a.saveFrame(frame, regs, 24)
		a.movReg(19, 0)
		a.ldrImm(0, 19, 0)
		a.bl(rt.sysClose)
		keep := a.newLabel()
		a.ldrImm(1, 28, nativeStateFault)
		a.cmpImm(1, nativeFaultClose)
		a.bCond(condNE, keep)
		a.movImm(0, ^uint64(0))
		a.bind(keep)
		a.strImm(0, 19, 8)
		a.restoreFrame(frame, regs, 24)
		a.ret()
	}

	// envEq(x0=value, x1=literal, x2=len) -> bool; requires a NUL terminator.
	a.bind(rt.envEq)
	{
		loop := a.newLabel()
		end := a.newLabel()
		no := a.newLabel()
		a.movImm(3, 0)
		a.bind(loop)
		a.cmpReg(3, 2)
		a.bCond(condHS, end)
		a.addReg(4, 0, 3)
		a.ldrbImm(5, 4, 0)
		a.addReg(6, 1, 3)
		a.ldrbImm(7, 6, 0)
		a.cmpReg(5, 7)
		a.bCond(condNE, no)
		a.addImm(3, 3, 1)
		a.b(loop)
		a.bind(end)
		a.addReg(4, 0, 2)
		a.ldrbImm(5, 4, 0)
		a.cbnz(5, no)
		a.movImm(0, 1)
		a.ret()
		a.bind(no)
		a.movImm(0, 0)
		a.ret()
	}
}

func emitNativeNow(a nativeAsm, rt nativeRuntime) {
	const frame = 32
	regs := []nativeSavedReg{{19, 16}}
	a.saveFrame(frame, regs, 24)
	a.movReg(19, 8)
	a.addImm(0, regSP, 0)
	a.bl(rt.sysGettimeofday)
	fail := a.newLabel()
	done := a.newLabel()
	a.cbnz(0, fail)
	a.movImm(1, 1)
	a.strImm(1, 19, 0)
	a.ldrImm(1, regSP, 0)
	a.strImm(1, 19, 8)
	a.leaString(2, "")
	a.strImm(2, 19, 16)
	a.strImm(31, 19, 24)
	a.strImm(31, 19, 32)
	a.b(done)
	a.bind(fail)
	a.strImm(31, 19, 0)
	a.strImm(31, 19, 8)
	a.leaString(2, "clock unavailable")
	a.strImm(2, 19, 16)
	a.movImm(3, uint64(len("clock unavailable")))
	a.strImm(3, 19, 24)
	a.strImm(31, 19, 32)
	a.bind(done)
	a.restoreFrame(frame, regs, 24)
	a.ret()
}

func emitNativeRead(a nativeAsm, rt nativeRuntime) {
	const frame = 48
	regs := []nativeSavedReg{{19, 0}, {20, 8}, {21, 16}, {22, 24}}
	a.saveFrame(frame, regs, 32)
	a.movReg(19, 0)
	a.movReg(20, 1)
	a.ldrImm(21, 19, 0) // scope pointer
	a.ldrImm(2, 19, 16)
	a.ldrImm(3, 19, 32)
	errLabel := a.newLabel()
	done := a.newLabel()
	a.cmpImm(3, 0)
	a.bCond(condLT, errLabel)
	a.cmpReg(3, 2)
	a.bCond(condGE, errLabel)
	a.subReg(22, 2, 3) // count
	a.ldrImm(4, 28, nativeStateFault)
	notRead := a.newLabel()
	a.cmpImm(4, nativeFaultRead)
	a.bCond(condNE, notRead)
	a.ldrImm(5, 21, 16)
	a.addImm(6, 5, 1)
	a.strImm(6, 21, 16)
	a.cbnz(5, errLabel)
	a.bind(notRead)
	notShort := a.newLabel()
	a.cmpImm(4, nativeFaultShort)
	a.bCond(condNE, notShort)
	a.movImm(5, 3)
	a.cmpReg(22, 5)
	a.bCond(condLE, notShort)
	a.movReg(22, 5)
	a.bind(notShort)
	notFatal := a.newLabel()
	a.cmpImm(4, nativeFaultFatal)
	a.bCond(condNE, notFatal)
	a.ldrImm(5, 21, 16)
	a.addImm(6, 5, 1)
	a.strImm(6, 21, 16)
	a.cbz(5, notFatal)
	a.jumpFail(rt, 20, "injected read failure")
	a.bind(notFatal)
	a.ldrImm(1, 19, 8)
	a.addReg(1, 1, 3)
	a.ldrImm(0, 21, 0)
	a.movReg(2, 22)
	a.bl(rt.sysRead)
	a.b(done)
	a.bind(errLabel)
	a.movImm(0, ^uint64(0))
	a.bind(done)
	a.restoreFrame(frame, regs, 32)
	a.ret()
}

func emitNativeWrite(a nativeAsm, rt nativeRuntime) {
	const frame = 48
	regs := []nativeSavedReg{{19, 0}, {20, 8}, {21, 16}, {22, 24}}
	a.saveFrame(frame, regs, 32)
	a.movReg(19, 0)
	a.movReg(20, 1)
	a.ldrImm(21, 19, 0) // scope pointer
	a.ldrImm(2, 19, 16)
	a.ldrImm(3, 19, 32)
	errLabel := a.newLabel()
	done := a.newLabel()
	a.cmpImm(3, 0)
	a.bCond(condLT, errLabel)
	a.cmpReg(3, 2)
	a.bCond(condGE, errLabel)
	a.subReg(22, 2, 3) // count
	a.ldrImm(4, 28, nativeStateFault)
	notWrite := a.newLabel()
	a.cmpImm(4, nativeFaultWrite)
	a.bCond(condNE, notWrite)
	a.ldrImm(5, 21, 16)
	a.addImm(6, 5, 1)
	a.strImm(6, 21, 16)
	a.cbnz(5, errLabel)
	a.bind(notWrite)
	notZero := a.newLabel()
	a.cmpImm(4, nativeFaultZero)
	a.bCond(condNE, notZero)
	a.movImm(0, 0)
	a.b(done)
	a.bind(notZero)
	noLimit := a.newLabel()
	a.cbz(4, noLimit)
	a.movImm(5, 3)
	a.cmpReg(22, 5)
	a.bCond(condLE, noLimit)
	a.movReg(22, 5)
	a.bind(noLimit)
	a.ldrImm(1, 19, 8)
	a.addReg(1, 1, 3)
	a.ldrImm(0, 21, 0)
	a.movReg(2, 22)
	a.bl(rt.sysWrite)
	a.b(done)
	a.bind(errLabel)
	a.movImm(0, ^uint64(0))
	a.bind(done)
	a.restoreFrame(frame, regs, 32)
	a.ret()
}

func emitNativeWithFile(a nativeAsm, rt nativeRuntime, transfer, payloadSize int) {
	// Scope at 0, guard at 24, callback arguments at 56. The first two
	// callback arguments are handle and mode, followed by the original
	// buffer descriptors and result pointer.
	saved := alignNative16(72 + payloadSize)
	frame := saved + 48
	regs := []nativeSavedReg{{19, saved}, {20, saved + 8}, {21, saved + 16}, {22, saved + 24}, {23, saved + 32}}
	a.saveFrame(frame, regs, saved+40)
	a.movReg(19, 0) // arg block pointer
	a.movReg(22, 1) // call line
	a.ldrImm(20, 19, 24)
	badMode := a.newLabel()
	done := a.newLabel()
	a.cmpImm(20, 2)
	a.bCond(condHI, badMode)
	// Allocate and fill the NUL-terminated path buffer.
	a.ldrImm(21, 19, 8)
	a.addImm(0, 21, 1)
	a.movImm(1, 1)
	a.movReg(2, 22)
	a.bl(rt.alloc)
	a.movReg(23, 0)
	a.ldrImm(4, 19, 0)
	a.ldrImm(5, 19, 8)
	a.movImm(6, 0)
	copyLoop := a.newLabel()
	copyDone := a.newLabel()
	a.bind(copyLoop)
	a.cmpReg(6, 5)
	a.bCond(condHS, copyDone)
	a.addReg(7, 4, 6)
	a.ldrbImm(8, 7, 0)
	a.addReg(9, 23, 6)
	a.strbImm(8, 9, 0)
	a.addImm(6, 6, 1)
	a.b(copyLoop)
	a.bind(copyDone)
	a.addReg(7, 23, 5)
	a.movImm(8, 0)
	a.strbImm(8, 7, 0)
	// fopen modes: rb, wb (truncate/create), ab (append/create).
	a.movImm(1, 0)
	haveFlags := a.newLabel()
	a.cbz(20, haveFlags)
	a.movImm(1, 0x601)
	a.cmpImm(20, 1)
	a.bCond(condEQ, haveFlags)
	a.movImm(1, 0x209)
	a.bind(haveFlags)
	a.movReg(0, 23)
	a.movImm(2, 0666)
	a.bl(rt.sysOpen)
	a.movReg(21, 0)
	a.movReg(0, 23)
	a.bl(rt.dealloc)
	a.cmpImm(21, 0)
	a.bCond(condLT, badMode)
	// scope: fd, status, calls
	a.strImm(21, regSP, 0)
	a.strImm(31, regSP, 8)
	a.strImm(31, regSP, 16)
	// Close the stream during failure unwinding and after a normal callback.
	addrFromSP(a, 0, 24)
	a.addImm(1, regSP, 0)
	a.movImm(2, 0)
	a.leaLabel(3, rt.closeFile)
	a.bl(rt.pushGuard)
	a.addImm(0, regSP, 0)
	a.strImm(0, regSP, 56)
	a.strImm(20, regSP, 64)
	for off := 0; off < payloadSize; off += 8 {
		a.ldrImm(0, 19, uint32(32+off))
		a.strImm(0, regSP, uint32(72+off))
	}
	a.addImm(0, regSP, 56)
	a.bl(transfer)
	a.bl(rt.popGuard)
	a.ldrImm(0, regSP, 8)
	a.cmpImm(0, 0)
	okStatus := a.newLabel()
	a.bCond(condEQ, okStatus)
	a.movImm(0, ^uint64(1)) // -2
	a.b(done)
	a.bind(okStatus)
	a.movImm(0, 0)
	a.b(done)
	a.bind(badMode)
	a.movImm(0, ^uint64(0))
	a.bind(done)
	a.restoreFrame(frame, regs, saved+40)
	a.ret()
}

func emitNativeDeclarations(a nativeAsm, rt nativeRuntime, decls []*decl, labels map[string]int) error {
	for _, d := range decls {
		name := d.name.text
		label := a.newLabel()
		labels[name] = label
		a.bind(label)
		switch name {
		case "@diagnostics_report":
			emitNativeReport(a, rt)
		case "argCount":
			a.ldrImm(0, 28, nativeStateArgc)
			a.ret()
		case "arg":
			emitNativeArg(a, rt)
		case "now":
			emitNativeNow(a, rt)
		case "@files_withFile", "@files_withBytes":
			callback := "@files_transfer"
			payload := 24 + 8 // String and result pointer
			if name == "@files_withBytes" {
				callback = "@files_transferBytes"
				payload = 2*24 + 8 // two byte slices and result pointer
			}
			transfer, ok := labels[callback]
			if !ok {
				return fmt.Errorf("native 回调目标 %s 不在可达函数中", callback)
			}
			emitNativeWithFile(a, rt, transfer, payload)
		case "@files_read":
			emitNativeRead(a, rt)
		case "@files_write", "@files_writeBytes": // String and byte[] share data/length offsets.
			emitNativeWrite(a, rt)
		case "@host_string":
			emitNativeHostString(a, rt)
		case "@host_info":
			emitNativeHostInfo(a, rt)
		case "@host_fileKind":
			emitNativeHostFileKind(a, rt)
		case "@host_sameFile":
			emitNativeHostSameFile(a, rt)
		case "@host_fs":
			emitNativeHostFs(a, rt)
		case "@host_run":
			emitNativeHostRun(a, rt)
		default:
			return fmt.Errorf("native 后端暂不支持原生函数 %s", name)
		}
	}
	return nil
}

// arg(index) returns a borrowed UTF-8 string. argv remains valid for the
// process lifetime, so a null owner has the same semantics as a literal.
func emitNativeArg(a nativeAsm, rt nativeRuntime) {
	validIndex := a.newLabel()
	a.ldrImm(3, 0, 0)
	a.ldrImm(4, 28, nativeStateArgc)
	a.cmpReg(3, 4)
	a.bCond(condLO, validIndex) // unsigned comparison also rejects negative indices
	a.jumpFail(rt, 1, "argument index out of bounds")
	a.bind(validIndex)
	const frame = 32
	regs := []nativeSavedReg{{19, 0}, {20, 8}, {21, 16}}
	a.saveFrame(frame, regs, 24)
	a.movReg(19, 1)
	a.ldrImm(4, 28, nativeStateArgv)
	a.lslImm(3, 3, 3)
	a.addReg(4, 4, 3)
	a.ldrImm(20, 4, 0)
	a.movImm(21, 0)
	loop, end, valid := a.newLabel(), a.newLabel(), a.newLabel()
	a.bind(loop)
	a.addReg(4, 20, 21)
	a.ldrbImm(5, 4, 0)
	a.cbz(5, end)
	a.addImm(21, 21, 1)
	a.b(loop)
	a.bind(end)
	a.movReg(0, 20)
	a.movReg(1, 21)
	a.bl(rt.validUTF8)
	a.cbnz(0, valid)
	a.jumpFail(rt, 19, "invalid UTF-8")
	a.bind(valid)
	a.movReg(0, 20)
	a.movReg(1, 21)
	a.movImm(2, 0)
	a.restoreFrame(frame, regs, 24)
	a.ret()
}

// Diagnostics are recoverable: keep running so callers can report more than
// one error and use normal scope cleanup. The entry returns the sticky status.
func emitNativeReport(a nativeAsm, rt nativeRuntime) {
	const frame = 32
	regs := []nativeSavedReg{{19, 0}, {20, 8}}
	a.saveFrame(frame, regs, 24)
	a.movImm(3, 1)
	a.strImm(3, 28, nativeStateExitCode)
	a.ldrImm(19, 0, 0)
	a.ldrImm(20, 0, 8)
	loop, done := a.newLabel(), a.newLabel()
	a.bind(loop)
	a.cbz(20, done)
	a.movImm(0, 2)
	a.movReg(1, 19)
	a.movReg(2, 20)
	a.bl(rt.sysWrite)
	a.cmpImm(0, 0)
	a.bCond(condLE, done)
	a.addReg(19, 19, 0)
	a.subReg(20, 20, 0)
	a.b(loop)
	a.bind(done)
	a.restoreFrame(frame, regs, 24)
	a.ret()
}
