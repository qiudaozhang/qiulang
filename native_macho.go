package main

import (
	"encoding/binary"
	"fmt"
	"sort"
)

// Mach-O constants for an arm64 object file.
const (
	machoMagic64      = 0xFEEDFACF
	machoCPUArm64     = 0x0100000C
	machoSubtypeArm64 = 0
	machoTypeObject   = 1

	machoSegment64   = 0x19
	machoBuildVer    = 0x32
	machoSymtab      = 0x02
	machoDysymtab    = 0x0B
	machoPlatformMac = 1
	// 11.0.0 is the first macOS release supported on arm64.
	machoMacOSVersion = 11 << 16

	machoSectCStringLiterals      = 0x02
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
	writeSection(sectionBase+machoSection64Size, "__cstring", "__TEXT", uint64(len(text)), uint64(len(cstring)),
		uint32(cstringOffset), 0, 0, 0, machoSectCStringLiterals)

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
