package main

import "fmt"

// Linux arm64 passes the syscall number in x8 and returns -errno in x0.
// Preserve x8 (the shared ABI's return slot) and synthesize carry on error.
func (a *arm64Asm) linuxSyscall(call uint64) {
	var number uint64
	switch call {
	case darwinRead:
		number = 63
	case darwinWrite:
		number = 64
	case darwinExit:
		number = 94 // exit_group
	case darwinClose:
		number = 57
	case darwinGettimeofday:
		number = 169
	case darwinMunmap:
		number = 215
	case darwinMmap:
		number = 222
		a.movImm(0, 0)
		a.movImm(3, 0x22) // MAP_PRIVATE | MAP_ANONYMOUS
	case darwinOpen:
		number = 56 // openat(AT_FDCWD, path, flags, mode)
		a.movReg(3, 2)
		a.movImm(2, 0)
		ready := a.newLabel()
		a.cbz(1, ready)
		a.cmpImm(1, 0x601)
		a.movImm(2, 0x241) // O_WRONLY | O_CREAT | O_TRUNC
		a.bCond(condEQ, ready)
		a.movImm(2, 0x441) // O_WRONLY | O_CREAT | O_APPEND
		a.bind(ready)
		a.movReg(1, 0)
		a.movImm(0, ^uint64(99))
	default:
		panic("unknown native runtime syscall")
	}
	a.movReg(16, 8)
	a.movImm(8, number)
	a.emit(0xd4000001) // svc #0
	a.movReg(8, 16)
	a.addsImm(regXZR, 0, 4095) // CMN x0,#4095
}

func (p *CheckedProgram) linuxARM64ELF(object bool) ([]byte, error) {
	n, err := p.nativeImage(targetLinuxARM64)
	if err != nil {
		return nil, err
	}
	a := n.asm
	image := elfImage{machine: elfMachineARM64, entry: 4 * a.labels[n.mainLabel], code: n.textBytes(), rodata: a.cstring}
	offsets := make(map[string]int, len(a.stringNames))
	for i, name := range a.stringNames {
		offsets[name] = a.stringOffsets[i]
	}
	for _, r := range a.dataRelocs {
		offset, ok := offsets[r.symbol]
		if !ok {
			return nil, fmt.Errorf("native 字符串符号 %s 缺失", r.symbol)
		}
		image.relocs = append(image.relocs, elfReloc{4 * r.adrp, offset, elfRelPage21}, elfReloc{4 * r.add, offset, elfRelLow12})
	}
	return image.encode(object)
}
