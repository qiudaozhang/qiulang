package main

import (
	"encoding/binary"
	"fmt"
	"sort"
)

// ELF64 constants for the Linux static outputs.
const (
	elfHeaderSize   = 64
	elfProgramSize  = 56
	elfSectionSize  = 64
	elfSymbolSize   = 24
	elfRelaSize     = 24
	elfMachineAMD64 = 62
	elfMachineARM64 = 183
	elfRelPage21    = 275 // R_AARCH64_ADR_PREL_PG_HI21
	elfRelLow12     = 277 // R_AARCH64_ADD_ABS_LO12_NC
	elfTypeRel      = 1
	elfTypeExec     = 2
	elfBaseAddress  = 0x400000

	elfPTLoad     = 1
	elfPTGNUStack = 0x6474e551
	elfPFExecute  = 1
	elfPFWrite    = 2
	elfPFRead     = 4

	elfSHTNull     = 0
	elfSHTProgBits = 1
	elfSHTSymtab   = 2
	elfSHTStrtab   = 3
	elfSHTRela     = 4

	elfSHFAlloc     = 2
	elfSHFExecInstr = 4
	elfSHFInfoLink  = 0x40

	elfSTBLocal   = 0
	elfSTBGlobal  = 1
	elfSTTSection = 3
	elfSTTFunc    = 2

	elfRelX86_64PC32 = 2
)

func elfSectionNameTable(names ...string) ([]byte, []uint32) {
	table := []byte{0}
	offsets := make([]uint32, len(names))
	for i, name := range names {
		offsets[i] = uint32(len(table))
		table = append(table, name...)
		table = append(table, 0)
	}
	return table, offsets
}

func putELFHeader(out []byte, machine, typ uint16, entry, phoff, shoff uint64, phentsize, phnum, shentsize, shnum, shstrndx uint16) {
	copy(out[0:4], []byte{0x7f, 'E', 'L', 'F'})
	out[4] = 2 // ELFCLASS64
	out[5] = 1 // ELFDATA2LSB
	out[6] = 1 // EV_CURRENT
	out[7] = 0 // ELFOSABI_NONE
	be := binary.LittleEndian
	be.PutUint16(out[16:], typ)
	be.PutUint16(out[18:], machine)
	be.PutUint32(out[20:], 1)
	be.PutUint64(out[24:], entry)
	be.PutUint64(out[32:], phoff)
	be.PutUint64(out[40:], shoff)
	be.PutUint32(out[48:], 0)
	be.PutUint16(out[52:], elfHeaderSize)
	be.PutUint16(out[54:], phentsize)
	be.PutUint16(out[56:], phnum)
	be.PutUint16(out[58:], shentsize)
	be.PutUint16(out[60:], shnum)
	be.PutUint16(out[62:], shstrndx)
}

func putELFProgramHeader(out []byte, at int, typ, flags uint32, offset, vaddr, paddr, filesz, memsz, align uint64) {
	le := binary.LittleEndian
	le.PutUint32(out[at:], typ)
	le.PutUint32(out[at+4:], flags)
	le.PutUint64(out[at+8:], offset)
	le.PutUint64(out[at+16:], vaddr)
	le.PutUint64(out[at+24:], paddr)
	le.PutUint64(out[at+32:], filesz)
	le.PutUint64(out[at+40:], memsz)
	le.PutUint64(out[at+48:], align)
}

func putELFSectionHeader(out []byte, at int, name, typ uint32, flags uint64, addr uint64, offset, size uint64, link, info uint32, align, entsize uint64) {
	le := binary.LittleEndian
	le.PutUint32(out[at:], name)
	le.PutUint32(out[at+4:], typ)
	le.PutUint64(out[at+8:], flags)
	le.PutUint64(out[at+16:], addr)
	le.PutUint64(out[at+24:], offset)
	le.PutUint64(out[at+32:], size)
	le.PutUint32(out[at+40:], link)
	le.PutUint32(out[at+44:], info)
	le.PutUint64(out[at+48:], align)
	le.PutUint64(out[at+56:], entsize)
}

func putELFSymbol(out []byte, at int, name uint32, info byte, shndx uint16, value, size uint64) {
	le := binary.LittleEndian
	le.PutUint32(out[at:], name)
	out[at+4] = info
	out[at+5] = 0
	le.PutUint16(out[at+6:], shndx)
	le.PutUint64(out[at+8:], value)
	le.PutUint64(out[at+16:], size)
}

// All references are relative to the .rodata section symbol.
type elfReloc struct {
	at, offset int
	kind       uint32
}
type elfImage struct {
	machine      uint16
	code, rodata []byte
	relocs       []elfReloc
	entry        int
}

func (n *amd64Image) elfImage() elfImage {
	a := n.asm
	image := elfImage{machine: elfMachineAMD64, code: a.code, rodata: a.rodata, entry: n.entry}
	for _, r := range a.strFixups {
		image.relocs = append(image.relocs, elfReloc{r.at, r.offset, elfRelX86_64PC32})
	}
	return image
}

func (a elfImage) encode(object bool) ([]byte, error) {
	if a.entry < 0 || a.entry >= len(a.code) {
		return nil, fmt.Errorf("ELF 入口 %d 超出代码范围 %d", a.entry, len(a.code))
	}
	for _, r := range a.relocs {
		if r.at < 0 || r.at+4 > len(a.code) || r.offset < 0 || r.offset >= len(a.rodata) {
			return nil, fmt.Errorf("ELF 字符串重定位越界")
		}
	}
	if object {
		return a.object()
	}
	return a.executable()
}

// encodeELFExecutable writes a static ET_EXEC image with a single RX PT_LOAD
// and a non-executable GNU stack note. There is no PT_INTERP, PT_DYNAMIC,
// dynamic symbol table or undefined symbol. References to .rodata are patched
// directly using the final virtual addresses.
func (a elfImage) executable() ([]byte, error) {
	entry := a.entry
	align := uint64(4096)
	if a.machine == elfMachineARM64 {
		align = 65536
	}
	const phnum = 2
	textAlign := 16
	if a.machine == elfMachineARM64 {
		// Internal ADRP/ADD label references assume a page-aligned text base.
		textAlign = 4096
	}
	textOff := alignUp(elfHeaderSize+phnum*elfProgramSize, textAlign)
	rodataOff := alignUp(textOff+len(a.code), 16)
	loadEnd := rodataOff + len(a.rodata)
	shstr, names := elfSectionNameTable(".text", ".rodata", ".shstrtab")
	shstrOff := alignUp(loadEnd, 8)
	shoff := alignUp(shstrOff+len(shstr), 8)
	total := shoff + 4*elfSectionSize
	out := make([]byte, total)
	le := binary.LittleEndian

	putELFHeader(out, a.machine, elfTypeExec, uint64(elfBaseAddress+textOff+entry), elfHeaderSize, uint64(shoff), elfProgramSize, phnum, elfSectionSize, 4, 3)
	putELFProgramHeader(out, elfHeaderSize, elfPTLoad, elfPFRead|elfPFExecute, 0, elfBaseAddress, elfBaseAddress, uint64(loadEnd), uint64(loadEnd), align)
	putELFProgramHeader(out, elfHeaderSize+elfProgramSize, elfPTGNUStack, elfPFRead|elfPFWrite, 0, 0, 0, 0, 0, 16)

	copy(out[textOff:], a.code)
	copy(out[rodataOff:], a.rodata)
	for _, f := range a.relocs {
		target := elfBaseAddress + rodataOff + f.offset
		pc := elfBaseAddress + textOff + f.at
		site := out[textOff+f.at:]
		switch f.kind {
		case elfRelX86_64PC32:
			delta := int64(target) - int64(pc+4)
			if delta < -(1<<31) || delta >= 1<<31 {
				return nil, fmt.Errorf("amd64 字符串地址超出 RIP 相对范围")
			}
			le.PutUint32(site, uint32(delta))
		case elfRelPage21:
			word, err := patchADRP(le.Uint32(site), uint64(pc), uint64(target))
			if err != nil {
				return nil, err
			}
			le.PutUint32(site, word)
		case elfRelLow12:
			le.PutUint32(site, patchPageOffset(le.Uint32(site), uint64(target)))
		default:
			return nil, fmt.Errorf("未知 ELF 重定位 %d", f.kind)
		}
	}
	copy(out[shstrOff:], shstr)

	textAddr := uint64(elfBaseAddress + textOff)
	rodataAddr := uint64(elfBaseAddress + rodataOff)
	putELFSectionHeader(out, shoff+1*elfSectionSize, names[0], elfSHTProgBits, elfSHFAlloc|elfSHFExecInstr, textAddr, uint64(textOff), uint64(len(a.code)), 0, 0, uint64(textAlign), 0)
	putELFSectionHeader(out, shoff+2*elfSectionSize, names[1], elfSHTProgBits, elfSHFAlloc, rodataAddr, uint64(rodataOff), uint64(len(a.rodata)), 0, 0, 16, 0)
	putELFSectionHeader(out, shoff+3*elfSectionSize, names[2], elfSHTStrtab, 0, 0, uint64(shstrOff), uint64(len(shstr)), 0, 0, 1, 0)
	return out, nil
}

// Internal branches are already resolved. Leave data addresses to the linker.
func (a elfImage) object() ([]byte, error) {
	entry := a.entry
	shstr, names := elfSectionNameTable(".text", ".rodata", ".rela.text", ".symtab", ".strtab", ".note.GNU-stack", ".shstrtab")
	strtab := []byte{0}
	strtab = append(strtab, "_start"...)
	strtab = append(strtab, 0)
	const startName = 1

	relocs := a.relocs
	sort.SliceStable(relocs, func(i, j int) bool { return relocs[i].at < relocs[j].at })
	textAlign := uint64(16)
	if a.machine == elfMachineARM64 {
		textAlign = 4096
	}
	textOff := alignUp(elfHeaderSize, 16)
	rodataOff := alignUp(textOff+len(a.code), 16)
	relaOff := alignUp(rodataOff+len(a.rodata), 8)
	relaSize := len(relocs) * elfRelaSize
	symOff := alignUp(relaOff+relaSize, 8)
	const symCount = 4
	symSize := symCount * elfSymbolSize
	strOff := symOff + symSize
	shstrOff := strOff + len(strtab)
	noteOff := shstrOff + len(shstr)
	shoff := alignUp(noteOff, 8)
	const shnum = 8
	total := shoff + shnum*elfSectionSize
	out := make([]byte, total)
	le := binary.LittleEndian

	putELFHeader(out, a.machine, elfTypeRel, 0, 0, uint64(shoff), 0, 0, elfSectionSize, shnum, 7)
	copy(out[textOff:], a.code)
	copy(out[rodataOff:], a.rodata)

	for i, r := range relocs {
		at := relaOff + i*elfRelaSize
		le.PutUint64(out[at:], uint64(r.at))
		le.PutUint64(out[at+8:], uint64(2)<<32|uint64(r.kind))
		addend := int64(r.offset)
		if r.kind == elfRelX86_64PC32 {
			addend -= 4
		}
		le.PutUint64(out[at+16:], uint64(addend))
	}

	putELFSymbol(out, symOff+1*elfSymbolSize, 0, elfSTBLocal<<4|elfSTTSection, 1, 0, 0)
	putELFSymbol(out, symOff+2*elfSymbolSize, 0, elfSTBLocal<<4|elfSTTSection, 2, 0, 0)
	putELFSymbol(out, symOff+3*elfSymbolSize, startName, elfSTBGlobal<<4|elfSTTFunc, 1, uint64(entry), uint64(len(a.code)-entry))
	copy(out[strOff:], strtab)
	copy(out[shstrOff:], shstr)

	const (
		secText     = 1
		secRodata   = 2
		secRela     = 3
		secSymtab   = 4
		secStrtab   = 5
		secGNUStack = 6
		secShstr    = 7
	)
	putELFSectionHeader(out, shoff+secText*elfSectionSize, names[0], elfSHTProgBits, elfSHFAlloc|elfSHFExecInstr, 0, uint64(textOff), uint64(len(a.code)), 0, 0, textAlign, 0)
	putELFSectionHeader(out, shoff+secRodata*elfSectionSize, names[1], elfSHTProgBits, elfSHFAlloc, 0, uint64(rodataOff), uint64(len(a.rodata)), 0, 0, 16, 0)
	putELFSectionHeader(out, shoff+secRela*elfSectionSize, names[2], elfSHTRela, elfSHFInfoLink, 0, uint64(relaOff), uint64(relaSize), secSymtab, secText, 8, elfRelaSize)
	putELFSectionHeader(out, shoff+secSymtab*elfSectionSize, names[3], elfSHTSymtab, 0, 0, uint64(symOff), uint64(symSize), secStrtab, 3, 8, elfSymbolSize)
	putELFSectionHeader(out, shoff+secStrtab*elfSectionSize, names[4], elfSHTStrtab, 0, 0, uint64(strOff), uint64(len(strtab)), 0, 0, 1, 0)
	putELFSectionHeader(out, shoff+secGNUStack*elfSectionSize, names[5], elfSHTProgBits, 0, 0, uint64(noteOff), 0, 0, 0, 1, 0)
	putELFSectionHeader(out, shoff+secShstr*elfSectionSize, names[6], elfSHTStrtab, 0, 0, uint64(shstrOff), uint64(len(shstr)), 0, 0, 1, 0)
	return out, nil
}
