package main

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"sort"
)

// Mach-O constants for an arm64 object file.
const (
	machoMagic64       = 0xFEEDFACF
	machoCPUArm64      = 0x0100000C
	machoSubtypeArm64  = 0
	machoTypeObject    = 1
	machoTypeExec      = 2
	machoExecuteFlags  = 0x00200085 // MH_PIE | MH_TWOLEVEL | MH_DYLDLINK | MH_NOUNDEFS
	machoVMBase        = 0x100000000
	machoImagePageSize = 16384
	machoCodePageSize  = 4096

	machoSegment64   = 0x19
	machoBuildVer    = 0x32
	machoSymtab      = 0x02
	machoDysymtab    = 0x0B
	machoPlatformMac = 1
	// 11.0.0 is the first macOS release supported on arm64.
	machoMacOSVersion = 11 << 16

	// Length-delimited strings can contain NUL. Keep the linker from splitting them.
	machoSectRegular              = 0
	machoSectPureInstructions     = 0x80000000
	machoSectSomeInstructions     = 0x00000400
	machoSymSection               = 0x0E
	machoSymExternal              = 0x01
	machoSegmentProtectionAll     = 7
	machoSymbolTableEntrySize     = 16
	machoRelocationEntrySize      = 8
	machoSection64Size            = 80
	machoBuildVersionCommandSize  = 24
	machoDysymtabCommandSize      = 80
	machoSymtabCommandSize        = 24
	machoHeaderSize               = 32
	machoArm64RelocPage21         = 3
	machoArm64RelocPageOff12      = 4
	machoSegmentCommandHeaderSize = 72

	machoLoadDylinker     = 0x0e
	machoLoadMain         = 0x80000028
	machoUUID             = 0x1b
	machoSourceVersion    = 0x2a
	machoCodeSignature    = 0x1d
	machoDylinkerPath     = "/usr/lib/dyld"
	machoCodeDirectoryVer = 0x00020400
	machoCodeDirectorySig = 0xfade0c02
	machoSuperBlobMagic   = 0xfade0cc0
	machoAdhocFlags       = 0x00020002 // adhoc | linker-signed
	machoHashSHA256       = 2
	machoCodePageLog2     = 12
	machoSectionTextFlags = 0x80000400
)

type machoSymbol struct {
	name    string
	local   bool
	section uint8
	value   uint64
}

type machoReloc struct {
	offset uint32
	symbol uint32
	pcrel  bool
	extern bool
	typ    uint8
}

func alignUp(n, align int) int {
	return (n + align - 1) &^ (align - 1)
}

func putFixed16(out []byte, at int, s string) {
	var b [16]byte
	copy(b[:], s)
	copy(out[at:], b[:])
}

func putSymbolStringTable(symbols []machoSymbol) ([]byte, []uint32) {
	table := []byte{0}
	offsets := make([]uint32, len(symbols))
	seen := map[string]uint32{}
	for i, s := range symbols {
		if off, ok := seen[s.name]; ok {
			offsets[i] = off
			continue
		}
		offsets[i] = uint32(len(table))
		seen[s.name] = offsets[i]
		table = append(table, s.name...)
		table = append(table, 0)
	}
	return table, offsets
}

// encodeMachOObject lays out a two-section arm64 MH_OBJECT file. All code and
// helper calls are resolved inside __text; only local string references need
// ARM64 page relocations.
func encodeMachOObject(text, cstring []byte, symbols []machoSymbol, relocs []machoReloc) ([]byte, error) {
	locals := 0
	externals := 0
	for _, s := range symbols {
		if s.local {
			if externals != 0 {
				return nil, fmt.Errorf("native 符号表本地符号必须位于外部符号之前")
			}
			locals++
		} else {
			externals++
		}
	}
	if len(relocs) > 0 {
		sort.SliceStable(relocs, func(i, j int) bool { return relocs[i].offset < relocs[j].offset })
	}
	for _, r := range relocs {
		if r.symbol >= uint32(len(symbols)) {
			return nil, fmt.Errorf("native 重定位引用了未知符号 %d", r.symbol)
		}
		if r.offset >= uint32(len(text)) || r.offset%4 != 0 {
			return nil, fmt.Errorf("native 重定位地址无效 %d", r.offset)
		}
	}

	strtab, nameOffsets := putSymbolStringTable(symbols)
	sectionCount := 2
	sectionsSize := sectionCount * machoSection64Size
	segmentSize := machoSegmentCommandHeaderSize + sectionsSize
	cmdsSize := segmentSize + machoBuildVersionCommandSize + machoSymtabCommandSize + machoDysymtabCommandSize
	textOffset := alignUp(machoHeaderSize+cmdsSize, 8)
	cstringOffset := textOffset + len(text)
	segmentFileSize := len(text) + len(cstring)
	relocOffset := alignUp(cstringOffset+len(cstring), 8)
	relocBytes := len(relocs) * machoRelocationEntrySize
	symOffset := alignUp(relocOffset+relocBytes, 8)
	symBytes := len(symbols) * machoSymbolTableEntrySize
	strOffset := symOffset + symBytes
	totalSize := strOffset + len(strtab)

	out := make([]byte, totalSize)
	le := binary.LittleEndian
	put32 := func(off int, v uint32) { le.PutUint32(out[off:], v) }
	put64 := func(off int, v uint64) { le.PutUint64(out[off:], v) }

	// mach_header_64
	put32(0, machoMagic64)
	put32(4, machoCPUArm64)
	put32(8, machoSubtypeArm64)
	put32(12, machoTypeObject)
	put32(16, 4) // LC_SEGMENT_64, LC_BUILD_VERSION, LC_SYMTAB, LC_DYSYMTAB
	put32(20, uint32(cmdsSize))
	put32(24, 0)
	put32(28, 0)

	// LC_SEGMENT_64 with one anonymous file segment holding __TEXT sections.
	off := machoHeaderSize
	put32(off, machoSegment64)
	put32(off+4, uint32(segmentSize))
	// segname is left empty for object files.
	put64(off+24, 0) // vmaddr
	put64(off+32, uint64(segmentFileSize))
	put64(off+40, uint64(textOffset)) // fileoff
	put64(off+48, uint64(segmentFileSize))
	put32(off+56, machoSegmentProtectionAll)
	put32(off+60, machoSegmentProtectionAll)
	put32(off+64, uint32(sectionCount))
	put32(off+68, 0)

	writeSection := func(at int, name, segname string, addr, size uint64, fileOff, align, relOff, nreloc, flags uint32) {
		putFixed16(out, at, name)
		putFixed16(out, at+16, segname)
		put64(at+32, addr)
		put64(at+40, size)
		put32(at+48, fileOff)
		put32(at+52, align)
		put32(at+56, relOff)
		put32(at+60, nreloc)
		put32(at+64, flags)
		put32(at+68, 0)
		put32(at+72, 0)
		put32(at+76, 0)
	}
	sectionBase := off + machoSegmentCommandHeaderSize
	textRelOff := uint32(0)
	if relocBytes > 0 {
		textRelOff = uint32(relocOffset)
	}
	writeSection(sectionBase, "__text", "__TEXT", 0, uint64(len(text)), uint32(textOffset), 2,
		textRelOff, uint32(len(relocs)), machoSectPureInstructions|machoSectSomeInstructions)
	writeSection(sectionBase+machoSection64Size, "__const", "__TEXT", uint64(len(text)), uint64(len(cstring)),
		uint32(cstringOffset), 0, 0, 0, machoSectRegular)

	off += segmentSize
	// LC_BUILD_VERSION
	put32(off, machoBuildVer)
	put32(off+4, machoBuildVersionCommandSize)
	put32(off+8, machoPlatformMac)
	put32(off+12, machoMacOSVersion)
	put32(off+16, machoMacOSVersion)
	put32(off+20, 0)
	off += machoBuildVersionCommandSize

	// LC_SYMTAB
	put32(off, machoSymtab)
	put32(off+4, machoSymtabCommandSize)
	put32(off+8, uint32(symOffset))
	put32(off+12, uint32(len(symbols)))
	put32(off+16, uint32(strOffset))
	put32(off+20, uint32(len(strtab)))
	off += machoSymtabCommandSize

	// LC_DYSYMTAB
	put32(off, machoDysymtab)
	put32(off+4, machoDysymtabCommandSize)
	put32(off+8, 0) // ilocalsym
	put32(off+12, uint32(locals))
	put32(off+16, uint32(locals)) // iextdefsym
	put32(off+20, uint32(externals))
	put32(off+24, uint32(len(symbols))) // iundefsym
	put32(off+28, 0)
	off += machoDysymtabCommandSize

	copy(out[textOffset:], text)
	copy(out[cstringOffset:], cstring)
	rel := relocOffset
	for _, r := range relocs {
		if !r.extern || r.symbol >= 1<<24 {
			return nil, fmt.Errorf("native 不支持的重定位")
		}
		info := r.symbol & 0x00FFFFFF
		if r.pcrel {
			info |= 1 << 24
		}
		info |= 2 << 25 // 4-byte address
		info |= 1 << 27 // external symbol index
		info |= uint32(r.typ) << 28
		put32(rel, r.offset)
		put32(rel+4, info)
		rel += machoRelocationEntrySize
	}
	sym := symOffset
	for i, s := range symbols {
		put32(sym, nameOffsets[i])
		typ := uint8(machoSymSection)
		if !s.local {
			typ |= machoSymExternal
		}
		out[sym+4] = typ
		out[sym+5] = s.section
		// n_desc at +6 stays zero.
		put64(sym+8, s.value)
		sym += machoSymbolTableEntrySize
	}
	copy(out[strOffset:], strtab)
	return out, nil
}

// patchExecutableStrings resolves the ADRP/ADD pairs used for string
// addresses directly against the final executable layout. No relocation
// entries or external linker are needed in the resulting image.
func patchExecutableStrings(a *arm64Asm, textFileOff, cstringFileOff int) ([]uint32, error) {
	words := append([]uint32(nil), a.words...)
	offsets := make(map[string]int, len(a.stringNames))
	for i, name := range a.stringNames {
		offsets[name] = a.stringOffsets[i]
	}
	for _, r := range a.dataRelocs {
		if r.adrp < 0 || r.adrp >= len(words) || r.add < 0 || r.add >= len(words) {
			return nil, fmt.Errorf("native 字符串重定位索引无效")
		}
		off, ok := offsets[r.symbol]
		if !ok {
			return nil, fmt.Errorf("native 字符串符号 %s 缺失", r.symbol)
		}
		target := uint64(machoVMBase) + uint64(cstringFileOff) + uint64(off)
		pc := uint64(machoVMBase) + uint64(textFileOff) + uint64(r.adrp*4)
		delta := int64(target>>12) - int64(pc>>12)
		if delta < -(1<<20) || delta >= 1<<20 {
			return nil, fmt.Errorf("native 字符串地址超出 ADRP 范围")
		}
		imm := uint32(delta) & 0x1fffff
		rd := words[r.adrp] & 31
		words[r.adrp] = 0x90000000 | (imm&3)<<29 | ((imm>>2)&0x7ffff)<<5 | rd
		words[r.add] = (words[r.add] &^ (0xfff << 10)) | uint32(target&0xfff)<<10
	}
	return words, nil
}

func wordsToText(words []uint32) []byte {
	text := make([]byte, 4*len(words))
	for i, w := range words {
		text[i*4] = byte(w)
		text[i*4+1] = byte(w >> 8)
		text[i*4+2] = byte(w >> 16)
		text[i*4+3] = byte(w >> 24)
	}
	return text
}

// encodeMachOExecutable writes a self-contained arm64 MH_EXECUTE image with
// __PAGEZERO, __TEXT (__text/__const) and __LINKEDIT. LC_MAIN names the
// entry stub, LC_LOAD_DYLINKER invokes the system dyld, and LC_CODE_SIGNATURE
// carries a deterministic ad-hoc SHA-256 signature. There is no LC_LOAD_DYLIB
// and no undefined symbol table: the runtime uses raw Darwin syscalls.
func encodeMachOExecutable(a *arm64Asm, entryWord int) ([]byte, error) {
	const (
		pagezeroCmdSize  = 72
		textCmdSize      = 72 + 2*machoSection64Size
		linkeditCmdSize  = 72
		dylinkerCmdSize  = 32 // align8(12 + len("/usr/lib/dyld\x00"))
		mainCmdSize      = 24
		buildCommandSize = 24
		uuidCmdSize      = 24
		sourceCmdSize    = 16
		codesigCmdSize   = 16
		commandCount     = 9
	)
	cmdsSize := pagezeroCmdSize + textCmdSize + linkeditCmdSize + dylinkerCmdSize +
		mainCmdSize + buildCommandSize + uuidCmdSize + sourceCmdSize + codesigCmdSize
	textFileOff := alignUp(machoHeaderSize+cmdsSize, 16)
	cstringFileOff := textFileOff + 4*len(a.words)
	linkeditFileOff := alignUp(cstringFileOff+len(a.cstring), machoImagePageSize)

	words, err := patchExecutableStrings(a, textFileOff, cstringFileOff)
	if err != nil {
		return nil, err
	}
	text := wordsToText(words)

	// CodeDirectory v20400 fixed header plus identifier and per-page hashes.
	const cdHeaderSize = 88
	ident := []byte("ql\x00")
	codeLimit := uint64(linkeditFileOff)
	if codeLimit > 0xffffffff {
		return nil, fmt.Errorf("native 可执行文件超出签名范围")
	}
	codeSlots := (int(codeLimit) + machoCodePageSize - 1) / machoCodePageSize
	cdLen := cdHeaderSize + len(ident) + codeSlots*sha256.Size
	superLen := 12 + 8 + cdLen
	sigSize := alignUp(superLen, 16)
	linkeditVM := uint64(machoVMBase) + uint64(linkeditFileOff)
	linkeditVMSize := uint64(alignUp(sigSize, machoImagePageSize))
	totalSize := linkeditFileOff + sigSize

	out := make([]byte, totalSize)
	le := binary.LittleEndian
	put32 := func(off int, v uint32) { le.PutUint32(out[off:], v) }
	put64 := func(off int, v uint64) { le.PutUint64(out[off:], v) }

	// mach_header_64
	put32(0, machoMagic64)
	put32(4, machoCPUArm64)
	put32(8, machoSubtypeArm64)
	put32(12, machoTypeExec)
	put32(16, commandCount)
	put32(20, uint32(cmdsSize))
	put32(24, machoExecuteFlags)
	put32(28, 0)

	off := machoHeaderSize
	writeSegment := func(name string, cmdsize, vmaddr, vmsize, fileoff, filesize uint64, maxprot, initprot, nsects, flags uint32) int {
		at := off
		put32(at, machoSegment64)
		put32(at+4, uint32(cmdsize))
		putFixed16(out, at+8, name)
		put64(at+24, vmaddr)
		put64(at+32, vmsize)
		put64(at+40, fileoff)
		put64(at+48, filesize)
		put32(at+56, maxprot)
		put32(at+60, initprot)
		put32(at+64, nsects)
		put32(at+68, flags)
		off += int(cmdsize)
		return at
	}
	writeSection := func(at int, name, segname string, addr, size uint64, fileOff, align, flags uint32) {
		putFixed16(out, at, name)
		putFixed16(out, at+16, segname)
		put64(at+32, addr)
		put64(at+40, size)
		put32(at+48, fileOff)
		put32(at+52, align)
		put32(at+56, 0)
		put32(at+60, 0)
		put32(at+64, flags)
		put32(at+68, 0)
		put32(at+72, 0)
		put32(at+76, 0)
	}

	writeSegment("__PAGEZERO", pagezeroCmdSize, 0, machoVMBase, 0, 0, 0, 0, 0, 0)
	textSeg := writeSegment("__TEXT", textCmdSize, machoVMBase, uint64(linkeditFileOff), 0, uint64(linkeditFileOff), 5, 5, 2, 0)
	writeSection(textSeg+72, "__text", "__TEXT", uint64(machoVMBase)+uint64(textFileOff), uint64(len(text)),
		uint32(textFileOff), 2, machoSectionTextFlags)
	writeSection(textSeg+72+machoSection64Size, "__const", "__TEXT", uint64(machoVMBase)+uint64(cstringFileOff), uint64(len(a.cstring)),
		uint32(cstringFileOff), 0, machoSectRegular)
	writeSegment("__LINKEDIT", linkeditCmdSize, linkeditVM, linkeditVMSize, uint64(linkeditFileOff), uint64(sigSize), 1, 1, 0, 0)

	// LC_LOAD_DYLINKER: system dyld, no linked dylib.
	put32(off, machoLoadDylinker)
	put32(off+4, dylinkerCmdSize)
	put32(off+8, 12)
	copy(out[off+12:], machoDylinkerPath)
	off += dylinkerCmdSize

	// LC_MAIN: entry file offset relative to __TEXT.
	put32(off, machoLoadMain)
	put32(off+4, mainCmdSize)
	put64(off+8, uint64(textFileOff+entryWord*4))
	put64(off+16, 0)
	off += mainCmdSize

	// LC_BUILD_VERSION
	put32(off, machoBuildVer)
	put32(off+4, buildCommandSize)
	put32(off+8, machoPlatformMac)
	put32(off+12, 11<<16)
	put32(off+16, 11<<16)
	put32(off+20, 0)
	off += buildCommandSize

	// Deterministic LC_UUID derived from the generated image content.
	sum := sha256.Sum256(append(append([]byte(nil), text...), a.cstring...))
	uuid := sum[:16]
	uuid[6] = (uuid[6] & 0x0f) | 0x40
	uuid[8] = (uuid[8] & 0x3f) | 0x80
	put32(off, machoUUID)
	put32(off+4, uuidCmdSize)
	copy(out[off+8:], uuid)
	off += uuidCmdSize

	// LC_SOURCE_VERSION
	put32(off, machoSourceVersion)
	put32(off+4, sourceCmdSize)
	put64(off+8, 0)
	off += sourceCmdSize

	// LC_CODE_SIGNATURE
	put32(off, machoCodeSignature)
	put32(off+4, codesigCmdSize)
	put32(off+8, uint32(linkeditFileOff))
	put32(off+12, uint32(sigSize))
	off += codesigCmdSize
	if off != textFileOff {
		return nil, fmt.Errorf("native 可执行文件加载命令布局不一致")
	}

	copy(out[textFileOff:], text)
	copy(out[cstringFileOff:], a.cstring)

	// Build the ad-hoc CodeDirectory over the exact code bytes preceding the
	// signature, then wrap it in a SuperBlob.
	cd := make([]byte, cdLen)
	be := binary.BigEndian
	be.PutUint32(cd[0:], machoCodeDirectorySig)
	be.PutUint32(cd[4:], uint32(cdLen))
	be.PutUint32(cd[8:], machoCodeDirectoryVer)
	be.PutUint32(cd[12:], machoAdhocFlags)
	hashOffset := cdHeaderSize + len(ident)
	be.PutUint32(cd[16:], uint32(hashOffset))
	be.PutUint32(cd[20:], cdHeaderSize)
	be.PutUint32(cd[24:], 0)
	be.PutUint32(cd[28:], uint32(codeSlots))
	be.PutUint32(cd[32:], uint32(codeLimit))
	cd[36] = sha256.Size
	cd[37] = machoHashSHA256
	cd[38] = 0
	cd[39] = machoCodePageLog2
	be.PutUint64(cd[64:], 0)
	be.PutUint64(cd[72:], uint64(len(text)))
	be.PutUint64(cd[80:], 1) // main executable
	copy(cd[cdHeaderSize:], ident)
	for i := 0; i < codeSlots; i++ {
		start := i * machoCodePageSize
		end := start + machoCodePageSize
		if end > len(out) || end > int(codeLimit) {
			end = int(codeLimit)
		}
		hash := sha256.Sum256(out[start:end])
		copy(cd[hashOffset+i*sha256.Size:], hash[:])
	}
	sigStart := linkeditFileOff
	be.PutUint32(out[sigStart:], machoSuperBlobMagic)
	be.PutUint32(out[sigStart+4:], uint32(superLen))
	be.PutUint32(out[sigStart+8:], 1)
	be.PutUint32(out[sigStart+12:], 0)
	be.PutUint32(out[sigStart+16:], 20)
	copy(out[sigStart+20:], cd)
	return out, nil
}

func (n *nativeImage) executable() ([]byte, error) {
	if n == nil || n.asm == nil {
		return nil, fmt.Errorf("native 可执行文件缺少代码镜像")
	}
	entry, ok := n.asm.labels[n.mainLabel]
	if !ok {
		return nil, fmt.Errorf("native 可执行文件缺少入口标签")
	}
	return encodeMachOExecutable(n.asm, entry)
}
