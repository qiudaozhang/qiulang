package main

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// linuxAggregateProgram exercises managed strings, arrays, classes, generic
// instances, collections, shared objects and a platform declaration (now)
// in one native Linux x86-64 image.
const linuxAggregateProgram = `import std.time;
class Box<T>{T value;}
T id<T>(T x){return x;}
void main(){
  List<String> xs=["秋"+"浪","ab"];
  Map<String,int> m={"k":2};
  shared Box<List<String>> b=Box(xs);
  byte[] raw={65,66};
  String s=String(raw);
  raw[0]=67;
  println(b.value[0]+String(m["k"]));
  println(s);
  println(id(true) && now().ok);
}`

func linuxTargetProgram(t *testing.T, src string) *CheckedProgram {
	t.Helper()
	program, err := CheckProgram("test.qiu", src, DefaultBuildContext(), DefaultGlobalResources())
	if err != nil {
		t.Fatal(err)
	}
	return program
}

func linuxHostTarget(t *testing.T) nativeTarget {
	t.Helper()
	target, ok := hostNativeTarget()
	if !ok || target.GOOS != "linux" {
		t.Skip("requires a supported Linux host")
	}
	return target
}
func linuxExecutableBytes(t *testing.T, src string) []byte {
	t.Helper()
	exe, err := linuxTargetProgram(t, src).ExecutableForTarget("linux/amd64")
	if err != nil {
		t.Fatal(err)
	}
	return exe
}

func linuxObjectBytes(t *testing.T, src string) []byte {
	t.Helper()
	obj, err := linuxTargetProgram(t, src).ObjectForTarget("linux/amd64")
	if err != nil {
		t.Fatal(err)
	}
	return obj
}

func writeLinuxExecutable(t *testing.T, data []byte) string {
	t.Helper()
	linuxHostTarget(t)
	bin := filepath.Join(t.TempDir(), "program")
	if err := os.WriteFile(bin, data, 0755); err != nil {
		t.Fatal(err)
	}
	return bin
}

func linuxMachine(target nativeTarget) elf.Machine {
	if target == targetLinuxARM64 {
		return elf.EM_AARCH64
	}
	return elf.EM_X86_64
}

type linuxExecAudit struct {
	entry      uint64
	textAddr   uint64
	textSize   uint64
	rodataAddr uint64
	rodataSize uint64
}

// inspectLinuxStaticExecutable verifies the minimal ELF contract without
// invoking readelf, ldd or any external process.
func inspectLinuxStaticExecutable(t *testing.T, data []byte, target nativeTarget) linuxExecAudit {
	t.Helper()
	if len(data) < elfHeaderSize {
		t.Fatalf("ELF executable too small: %d", len(data))
	}
	if !bytes.Equal(data[:4], []byte{0x7f, 'E', 'L', 'F'}) || data[4] != 2 || data[5] != 1 || data[6] != 1 {
		t.Fatalf("bad ELF identification")
	}
	le := binary.LittleEndian
	if le.Uint16(data[16:]) != elfTypeExec || elf.Machine(le.Uint16(data[18:])) != linuxMachine(target) || le.Uint32(data[20:]) != 1 {
		t.Fatalf("unexpected ELF executable header type=%d machine=%d", le.Uint16(data[16:]), le.Uint16(data[18:]))
	}
	entry := le.Uint64(data[24:])
	phoff := le.Uint64(data[32:])
	shoff := le.Uint64(data[40:])
	if phoff != elfHeaderSize || le.Uint16(data[52:]) != elfHeaderSize || le.Uint16(data[54:]) != elfProgramSize ||
		le.Uint16(data[56:]) != 2 || le.Uint16(data[58:]) != elfSectionSize || le.Uint16(data[60:]) != 4 || le.Uint16(data[62:]) != 3 {
		t.Fatalf("unexpected ELF executable header layout")
	}
	if shoff == 0 || shoff+4*elfSectionSize > uint64(len(data)) {
		t.Fatalf("bad section header bounds: %d/%d", shoff, len(data))
	}

	var (
		loads      int
		loadFlags  uint32
		loadVaddr  uint64
		loadFilesz uint64
		gnuStack   int
		stackFlags uint32
	)
	for i := 0; i < 2; i++ {
		at := int(phoff) + i*elfProgramSize
		typ := le.Uint32(data[at:])
		flags := le.Uint32(data[at+4:])
		off := le.Uint64(data[at+8:])
		vaddr := le.Uint64(data[at+16:])
		paddr := le.Uint64(data[at+24:])
		filesz := le.Uint64(data[at+32:])
		memsz := le.Uint64(data[at+40:])
		align := le.Uint64(data[at+48:])
		switch typ {
		case elfPTLoad:
			loads++
			loadFlags, loadVaddr, loadFilesz = flags, vaddr, filesz
			wantAlign := uint64(4096)
			if target == targetLinuxARM64 {
				wantAlign = 65536
			}
			if paddr != vaddr || align != wantAlign || off%align != vaddr%align || filesz == 0 || memsz != filesz {
				t.Fatalf("bad PT_LOAD: off=%d vaddr=%d paddr=%d filesz=%d memsz=%d align=%d", off, vaddr, paddr, filesz, memsz, align)
			}
			if off != 0 || vaddr != elfBaseAddress || flags != elfPFRead|elfPFExecute || filesz > uint64(len(data)) {
				t.Fatalf("unexpected PT_LOAD: off=%d vaddr=%d flags=%d filesz=%d", off, vaddr, flags, filesz)
			}
		case elfPTGNUStack:
			gnuStack++
			stackFlags = flags
			if off != 0 || vaddr != 0 || paddr != 0 || filesz != 0 || memsz != 0 || align != 16 || flags != elfPFRead|elfPFWrite {
				t.Fatalf("unexpected PT_GNU_STACK")
			}
		default:
			t.Fatalf("unexpected program header type 0x%x (dynamic/interp sections are forbidden)", typ)
		}
	}
	if loads != 1 || gnuStack != 1 || loadFlags != elfPFRead|elfPFExecute || stackFlags&elfPFExecute != 0 {
		t.Fatalf("unexpected program headers loads=%d gnuStack=%d", loads, gnuStack)
	}
	if entry < loadVaddr+elfHeaderSize || entry >= loadVaddr+loadFilesz {
		t.Fatalf("entry %#x outside PT_LOAD", entry)
	}

	type section struct {
		flags uint64
		addr  uint64
		off   uint64
		size  uint64
		link  uint32
		info  uint32
	}
	shstrOff := le.Uint64(data[int(shoff)+3*elfSectionSize+24:])
	shstrSize := le.Uint64(data[int(shoff)+3*elfSectionSize+32:])
	if int(shstrOff+shstrSize) > len(data) {
		t.Fatal("bad .shstrtab bounds")
	}
	shstr := data[shstrOff : shstrOff+shstrSize]
	nameAt := func(off uint32) string {
		if int(off) >= len(shstr) {
			t.Fatalf("section name offset %d outside table", off)
		}
		end := bytes.IndexByte(shstr[off:], 0)
		if end < 0 {
			t.Fatalf("unterminated section name")
		}
		return string(shstr[off : int(off)+end])
	}
	sections := map[string]section{}
	for i := 1; i < 4; i++ {
		at := int(shoff) + i*elfSectionSize
		name := nameAt(le.Uint32(data[at:]))
		sections[name] = section{
			flags: le.Uint64(data[at+8:]),
			addr:  le.Uint64(data[at+16:]),
			off:   le.Uint64(data[at+24:]),
			size:  le.Uint64(data[at+32:]),
			link:  le.Uint32(data[at+40:]),
			info:  le.Uint32(data[at+44:]),
		}
	}
	for _, forbidden := range []string{".dynamic", ".dynsym", ".dynstr", ".interp", ".symtab", ".strtab"} {
		if _, ok := sections[forbidden]; ok {
			t.Fatalf("static executable unexpectedly has %s", forbidden)
		}
	}
	text, okText := sections[".text"]
	rodata, okRodata := sections[".rodata"]
	_, okNames := sections[".shstrtab"]
	if !okText || !okRodata || !okNames {
		t.Fatalf("missing executable sections: %+v", sections)
	}
	if text.flags != elfSHFAlloc|elfSHFExecInstr || text.off%16 != 0 || text.addr != loadVaddr+text.off ||
		rodata.flags != elfSHFAlloc || rodata.addr != loadVaddr+rodata.off ||
		text.off+text.size > rodata.off || rodata.off+rodata.size > loadFilesz {
		t.Fatalf("unexpected section layout text=%+v rodata=%+v", text, rodata)
	}
	if entry < text.addr || entry >= text.addr+text.size {
		t.Fatalf("entry %#x outside .text %#x..%#x", entry, text.addr, text.addr+text.size)
	}

	// Cross-check with Go's standard ELF parser and ensure no dynamic deps.
	file, err := elf.NewFile(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if file.Type != elf.ET_EXEC || file.Machine != linuxMachine(target) {
		t.Fatalf("unexpected parsed ELF header: %v %v", file.Type, file.Machine)
	}
	if libs, err := file.ImportedLibraries(); err == nil && len(libs) != 0 {
		t.Fatalf("static executable has imported libraries: %v", libs)
	}
	for _, p := range file.Progs {
		if p.Type == elf.PT_DYNAMIC || p.Type == elf.PT_INTERP {
			t.Fatalf("static executable has dynamic program header %v", p.Type)
		}
	}
	return linuxExecAudit{
		entry: entry, textAddr: text.addr, textSize: text.size,
		rodataAddr: rodata.addr, rodataSize: rodata.size,
	}
}

func inspectLinuxObject(t *testing.T, data []byte, target nativeTarget) {
	t.Helper()
	if len(data) < elfHeaderSize || !bytes.Equal(data[:4], []byte{0x7f, 'E', 'L', 'F'}) || data[4] != 2 || data[5] != 1 {
		t.Fatal("bad ELF object identification")
	}
	le := binary.LittleEndian
	if le.Uint16(data[16:]) != elfTypeRel || elf.Machine(le.Uint16(data[18:])) != linuxMachine(target) || le.Uint64(data[24:]) != 0 ||
		le.Uint64(data[32:]) != 0 || le.Uint16(data[56:]) != 0 || le.Uint16(data[60:]) != 8 || le.Uint16(data[62:]) != 7 {
		t.Fatalf("unexpected ELF object header")
	}
	file, err := elf.NewFile(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if file.Type != elf.ET_REL || file.Machine != linuxMachine(target) {
		t.Fatalf("unexpected parsed object: %v %v", file.Type, file.Machine)
	}
	text := file.Section(".text")
	rodata := file.Section(".rodata")
	rela := file.Section(".rela.text")
	symtab := file.Section(".symtab")
	if text == nil || rodata == nil || rela == nil || symtab == nil {
		t.Fatal("missing object sections")
	}
	if text.Type != elf.SHT_PROGBITS || text.Flags&elf.SHF_ALLOC == 0 || text.Flags&elf.SHF_EXECINSTR == 0 {
		t.Fatalf("unexpected .text flags: %v %v", text.Type, text.Flags)
	}
	if rodata.Type != elf.SHT_PROGBITS || rodata.Flags&elf.SHF_ALLOC == 0 || rodata.Flags&elf.SHF_EXECINSTR != 0 {
		t.Fatalf("unexpected .rodata flags: %v %v", rodata.Type, rodata.Flags)
	}
	sectionIndex := func(name string) int {
		for i, sec := range file.Sections {
			if sec.Name == name {
				return i
			}
		}
		return -1
	}
	textIndex, symtabIndex := uint32(sectionIndex(".text")), uint32(sectionIndex(".symtab"))
	if rela.Type != elf.SHT_RELA || rela.Link != symtabIndex || rela.Info != textIndex || rela.Entsize != elfRelaSize {
		t.Fatalf("unexpected .rela.text metadata: type=%v link=%d info=%d entsize=%d", rela.Type, rela.Link, rela.Info, rela.Entsize)
	}
	if symtab.Type != elf.SHT_SYMTAB || symtab.Entsize != elfSymbolSize || symtab.Link == 0 {
		t.Fatalf("unexpected .symtab metadata")
	}
	for _, forbidden := range []string{".dynamic", ".dynsym", ".dynstr", ".interp"} {
		if file.Section(forbidden) != nil {
			t.Fatalf("object unexpectedly has %s", forbidden)
		}
	}
	if note := file.Section(".note.GNU-stack"); note == nil || note.Size != 0 || note.Flags != 0 {
		t.Fatalf("missing empty non-executable stack note: %v", note)
	}
	syms, err := file.Symbols()
	if err != nil {
		t.Fatalf("read symbols: %v", err)
	}
	foundStart := false
	for _, sym := range syms {
		if sym.Section == elf.SHN_UNDEF && sym.Name != "" {
			t.Fatalf("object has undefined symbol %q", sym.Name)
		}
		if sym.Name == "_start" {
			foundStart = true
			if elf.ST_BIND(sym.Info) != elf.STB_GLOBAL || elf.ST_TYPE(sym.Info) != elf.STT_FUNC || uint32(sym.Section) != textIndex || sym.Value == 0 {
				t.Fatalf("unexpected _start symbol: %+v", sym)
			}
		}
	}
	if !foundStart {
		t.Fatal("object is missing defined _start symbol")
	}
	relaData, err := rela.Data()
	if err != nil {
		t.Fatal(err)
	}
	if len(relaData)%elfRelaSize != 0 || len(relaData) == 0 {
		t.Fatalf("bad relocation table size %d", len(relaData))
	}
	// Section symbol 2 names .rodata in this object layout.
	for i := 0; i < len(relaData); i += elfRelaSize {
		off := le.Uint64(relaData[i:])
		info := le.Uint64(relaData[i+8:])
		symIdx := info >> 32
		typ := uint32(info)
		want := uint32(elf.R_X86_64_PC32)
		if target == targetLinuxARM64 {
			if len(relaData)%(2*elfRelaSize) != 0 {
				t.Fatal("unpaired ADRP/ADD")
			}
			want = uint32(elf.R_AARCH64_ADR_PREL_PG_HI21)
			if i/elfRelaSize%2 == 1 {
				want = uint32(elf.R_AARCH64_ADD_ABS_LO12_NC)
				if off != le.Uint64(relaData[i-elfRelaSize:])+4 || le.Uint64(relaData[i+16:]) != le.Uint64(relaData[i-elfRelaSize+16:]) {
					t.Fatal("mismatched ADRP/ADD")
				}
			}
		}
		if typ != want || symIdx != 2 || off+4 > text.Size {
			t.Fatalf("unexpected relocation: off=%d sym=%d type=%d", off, symIdx, typ)
		}
	}
	if len(relaData) < elfRelaSize {
		t.Fatal("expected at least one string relocation for _start messages")
	}
}

func TestLinuxStaticExecutableELF(t *testing.T) {
	for _, tc := range []struct {
		name, src, literal string
	}{
		{"scalar", "void main(){println(6);}", ""},
		{"hello", "void main(){println(\"你好，秋浪！\");}", "你好，秋浪！"},
		{"control", `int fib(int n){if(n<2){return n;}return fib(n-1)+fib(n-2);}
void main(){int i=0;while(i<8){println(fib(i));i=i+1;}}`, ""},
		{"aggregate", linuxAggregateProgram, "秋"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			exe := linuxExecutableBytes(t, tc.src)
			again := linuxExecutableBytes(t, tc.src)
			if !bytes.Equal(exe, again) {
				t.Fatal("Linux ELF executable is not deterministic")
			}
			audit := inspectLinuxStaticExecutable(t, exe, targetLinuxAMD64)
			if audit.textSize == 0 || audit.rodataSize == 0 {
				t.Fatalf("empty sections: %+v", audit)
			}
			if tc.literal != "" && !bytes.Contains(exe, []byte(tc.literal)) {
				t.Fatalf(".rodata does not contain expected literal %q", tc.literal)
			}
		})
	}
}

func TestLinuxStaticExecutableNoLibcRun(t *testing.T) {
	linuxHostTarget(t)
	for _, tc := range []struct {
		name, src, out, errOut string
		code                   int
	}{
		{"scalar", `int gcd(int a,int b){while(b!=0){int next=a%b;a=b;b=next;}return a;}
void main(){int n=gcd(84,30);if(n>0&&84/n==14){println(n);}else{println(0);}}`, "6\n", "", 0},
		{"hello", `void main(){println("你好，秋浪！");}`, "你好，秋浪！\n", "", 0},
		{"recursive", `int show(int i){println(i);return i;}
int fact(int n){if(n<=1){return 1;}else{return n*fact(n-1);}}
void main(){println(fact(6));println(show(1)+show(2));println(-9223372036854775808%-1);}`, "720\n1\n2\n3\n0\n", "", 0},
		{"flow", `int show(int a){println(a);return a;}
int f(int x,int y){if(x<=0){return y;}else{return f(x-1,y*x);}}
void main(){int i=0;while(i<5&&i!=3){i=i+1;}println(f(show(i),show(1)));
println(false&&show(9)==0);println(true||show(8)==0);if(i>=3){println(-i);}else{println(0);}}`, "3\n1\n6\nfalse\ntrue\n-3\n", "", 0},
		{"mutual", `int isEven(int n){if(n==0){return 1;}return isOdd(n-1);}
int isOdd(int n){if(n==0){return 0;}return isEven(n-1);}
void main(){println(isEven(10));println(isOdd(7));println(isEven(10)==1);}`, "1\n1\ntrue\n", "", 0},
		{"stack args", `int sum(int a,int b,int c,int d,int e,int f,int g,int h,int i,int j){return a+b+c+d+e+f+g+h+i+j;}
void main(){println(sum(1,2,3,4,5,6,7,8,9,10));}`, "55\n", "", 0},
		{"min int", `void main(){println(-9223372036854775808);println(-7/3);println(-7%3);println(true);}`, "-9223372036854775808\n-2\n-1\ntrue\n", "", 0},
		{"generic scalar", `T id<T>(T x){return x;} void main(){println(id<int>(3));println(id<bool>(true));}`, "3\ntrue\n", "", 0},
		{"overflow", `void main(){println(9223372036854775807+1);}`, "", "line 1: integer overflow\n", 1},
		{"multiply overflow", `void main(){int a=9223372036854775807;println(a*2);}`, "", "line 1: integer overflow\n", 1},
		{"divide zero", "void main(){\nprintln(1/0);}", "", "line 2: division by zero\n", 1},
		{"divide overflow", `void main(){println(-9223372036854775808 / -1);}`, "", "line 1: integer overflow\n", 1},
		{"rem zero", `void main(){int a=1;int b=0;println(a%b);}`, "", "line 1: division by zero\n", 1},
		{"neg overflow", "void main(){int a=-9223372036854775808;\nprintln(-a);}", "", "line 2: integer overflow\n", 1},
		{"sub overflow", `void main(){println(-9223372036854775808-1);}`, "", "line 1: integer overflow\n", 1},
		{"aggregate", linuxAggregateProgram, "秋浪2\nAB\ntrue\n", "", 0},
		{"invalid utf8", `void main(){byte[] b=new byte[3];b[0]=255;b[1]=254;b[2]=253;println(String(b));}`, "", "line 1: invalid UTF-8\n", 1},
		{"missing map key", `void main(){Map<String,int> m={"a":1};println(m["b"+"c"]);}`, "", "line 1: missing map key\n", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin := nativeCompile(t, tc.src)
			out, errOut, code := nativeRun(t, bin)
			if out != tc.out || errOut != tc.errOut || code != tc.code {
				t.Fatalf("got out=%q err=%q code=%d, want %q %q %d", out, errOut, code, tc.out, tc.errOut, tc.code)
			}
		})
	}
}

func TestLinuxUnsupportedNativeDeclarationError(t *testing.T) {
	// All language features and the standard platform declarations now have
	// Linux x86-64 lowering. Unknown platform bindings still fail explicitly.
	program, err := CheckProgram("bad.qiu", `import std.time; void main(){println(now().ok);}`, DefaultBuildContext(), DefaultGlobalResources())
	if err != nil {
		t.Fatal(err)
	}
	program.funcs["now"].name.text = "mystery"
	for _, emit := range []func() ([]byte, error){
		func() ([]byte, error) { return program.ExecutableForTarget("linux/amd64") },
		func() ([]byte, error) { return program.ObjectForTarget("linux/amd64") },
	} {
		if _, err := emit(); err == nil || !strings.Contains(err.Error(), "native 后端暂不支持原生函数 mystery") {
			t.Fatalf("expected clear unsupported native declaration error, got %v", err)
		}
	}
}

func TestLinuxELFObject(t *testing.T) {
	src := `int gcd(int a,int b){while(b!=0){int next=a%b;a=b;b=next;}return a;}
void main(){println(gcd(84,30));}`
	for _, source := range []string{src, linuxAggregateProgram} {
		obj := linuxObjectBytes(t, source)
		again := linuxObjectBytes(t, source)
		if !bytes.Equal(obj, again) {
			t.Fatal("Linux ELF object is not deterministic")
		}
		inspectLinuxObject(t, obj, targetLinuxAMD64)
	}
	// The object has exactly one relocatable string reference per unique error
	// message plus any literal used by print; non-trivial input must have some.
	if _, err := linuxTargetProgram(t, `void main(){println("ok");}`).ObjectForTarget("linux/amd64"); err != nil {
		t.Fatal(err)
	}
	inspectLinuxObject(t, linuxObjectBytes(t, `void main(){println("ok");}`), targetLinuxAMD64)
}

func TestLinuxELFLinkWithSystemLD(t *testing.T) {
	linuxHostTarget(t)
	ld, err := exec.LookPath("ld")
	if err != nil {
		t.Skip("system ld unavailable")
	}
	obj, err := linuxTargetProgram(t, linuxAggregateProgram).ObjectForTarget(linuxHostTarget(t).String())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	objPath := filepath.Join(dir, "program.o")
	bin := filepath.Join(dir, "program")
	if err := os.WriteFile(objPath, obj, 0644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(ld, "-static", "-o", bin, objPath).CombinedOutput(); err != nil {
		t.Fatalf("ld failed: %v\n%s", err, out)
	}
	got, errOut, code := nativeRun(t, bin)
	if got != "秋浪2\nAB\ntrue\n" || errOut != "" || code != 0 {
		t.Fatalf("linked program got %q %q %d", got, errOut, code)
	}
}

func TestLinuxELFCLI(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "input.qiu")
	src := linuxAggregateProgram
	if err := os.WriteFile(path, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "program")
	if err := cli([]string{"emit-exe", path, "-o", exe, "--target", "linux/amd64"}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	inspectLinuxStaticExecutable(t, data, targetLinuxAMD64)
	info, err := os.Stat(exe)
	if err != nil || info.Mode()&0111 == 0 {
		t.Fatalf("emitted ELF is not executable: %v %v", info, err)
	}
	again := filepath.Join(dir, "program2")
	if err := cli([]string{"emit-exe", path, "-o", again, "--target", "linux/amd64"}); err != nil {
		t.Fatal(err)
	}
	data2, err := os.ReadFile(again)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, data2) {
		t.Fatal("emit-exe --target linux/amd64 is not deterministic")
	}
	cacheDir := filepath.Join(dir, "cache")
	cachedPath := filepath.Join(dir, "program3")
	if err := cli([]string{"emit-exe", path, "-o", cachedPath, "--target", "linux/amd64", "--cache-dir", cacheDir}); err != nil {
		t.Fatal(err)
	}
	cached, err := os.ReadFile(cachedPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, cached) {
		t.Fatal("cached Linux emit-exe differs")
	}
	// Frontend cache entries are isolated by the explicit target context.
	darwinOut := filepath.Join(dir, "program-darwin")
	_, statsErr, err := captureCLIOutput(t, func() error {
		return cli([]string{"emit-exe", path, "-o", darwinOut, "--target", "darwin/arm64", "--cache-dir", cacheDir, "--cache-stats"})
	})
	if err != nil || !strings.Contains(statsErr, "cache exact=false") {
		t.Fatalf("cross-target cache was not isolated: err=%v stats=%q", err, statsErr)
	}
	_, statsErr, err = captureCLIOutput(t, func() error {
		return cli([]string{"emit-exe", path, "-o", filepath.Join(dir, "program-linux-again"), "--target", "linux/amd64", "--cache-dir", cacheDir, "--cache-stats"})
	})
	if err != nil || !strings.Contains(statsErr, "cache exact=true") {
		t.Fatalf("repeat Linux target cache did not hit: err=%v stats=%q", err, statsErr)
	}

	objPath := filepath.Join(dir, "program.o")
	if err := cli([]string{"emit-obj", path, "-o", objPath, "--target", "linux/amd64"}); err != nil {
		t.Fatal(err)
	}
	obj, err := os.ReadFile(objPath)
	if err != nil {
		t.Fatal(err)
	}
	inspectLinuxObject(t, obj, targetLinuxAMD64)
	cachedObj := filepath.Join(dir, "program-cached.o")
	if err := cli([]string{"emit-obj", path, "-o", cachedObj, "--target", "linux/amd64", "--cache-dir", cacheDir}); err != nil {
		t.Fatal(err)
	}
	obj2, err := os.ReadFile(cachedObj)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(obj, obj2) {
		t.Fatal("cached Linux emit-obj differs")
	}

	if target, ok := hostNativeTarget(); ok && target.GOOS == "linux" {
		defaultOut := filepath.Join(dir, "default-program")
		if err := cli([]string{"emit-exe", path, "-o", defaultOut}); err != nil {
			t.Fatal(err)
		}
		defaultData, err := os.ReadFile(defaultOut)
		if err != nil {
			t.Fatal(err)
		}
		inspectLinuxStaticExecutable(t, defaultData, target)
		if target == targetLinuxAMD64 && !bytes.Equal(data, defaultData) {
			t.Fatal("Linux host default emit-exe target is not linux/amd64")
		}
	}
	if err := cli([]string{"emit-exe", path, "-o", filepath.Join(dir, "bad"), "--target", "linux/riscv64"}); err == nil || !strings.Contains(err.Error(), "不支持的原生目标") {
		t.Fatalf("accepted unsupported target: %v", err)
	}
	if err := cli([]string{"build", path, "--target", "linux/amd64"}); err == nil {
		t.Fatal("accepted --target on build")
	}
	if err := cli([]string{"emit-exe", path, "-o", filepath.Join(dir, "bad.qiu"), "--target", "linux/amd64"}); err == nil {
		t.Fatal("accepted source suffix as ELF output")
	}
}

func TestLinuxNativeBuildAndRun(t *testing.T) {
	linuxHostTarget(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "input.qiu")
	dataPath := filepath.Join(dir, "data.txt")
	src := fmt.Sprintf(`import std.time;
import std.files;
class Box<T>{T value;}
void main(){
  List<String> xs=["秋"+"浪","ab"];
  Map<String,int> m={"k":2};
  shared Box<List<String>> b=Box(xs);
  byte[] raw={65,66};
  String rawCopy=String(raw);
  raw[0]=67;
  println(b.value[0]+String(m["k"]));
  println(rawCopy);
  println(writeFile(%q,"秋").ok);
  println(appendFile(%q,"浪").ok);
  Result<String> r=readFile(%q);
  println(r.ok && r.value=="秋浪");
  println(now().ok);
}`, dataPath, dataPath, dataPath)
	if err := os.WriteFile(path, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(dir, "compiler-called")
	fakeCC := filepath.Join(dir, "fake-cc")
	script := "#!/bin/sh\necho invoked > " + marker + "\nexit 99\n"
	if err := os.WriteFile(fakeCC, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CC", fakeCC)
	t.Setenv("PATH", "")
	exe := filepath.Join(dir, "program")
	if err := cli([]string{"build", path, "-o", exe}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("Linux native build invoked CC")
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	inspectLinuxStaticExecutable(t, data, linuxHostTarget(t))
	const wantOutput = "秋浪2\nAB\ntrue\ntrue\ntrue\ntrue\n"
	got, errOut, code := nativeRun(t, exe)
	if got != wantOutput || errOut != "" || code != 0 {
		t.Fatalf("built program got %q %q %d", got, errOut, code)
	}
	out, errOut, err := captureCLIOutput(t, func() error { return cli([]string{"run", path}) })
	if err != nil || out != wantOutput || errOut != "" {
		t.Fatalf("run got out=%q err=%q err=%v", out, errOut, err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("Linux native build/run invoked CC")
	}
}

func TestLinuxStaticELFMetricsAndFaults(t *testing.T) {
	linuxHostTarget(t)
	src := `class Box<T>{T value;}
void main(){
  List<String> a=["hi"+1,"hi"+2];
  Map<String,List<String>> m={"k":a};
  shared Box<List<String>> b=Box(a);
  println(b.value[0]);
}`
	exeBytes, err := linuxTargetProgram(t, src).ExecutableForTarget(linuxHostTarget(t).String())
	if err != nil {
		t.Fatal(err)
	}
	inspectLinuxStaticExecutable(t, exeBytes, linuxHostTarget(t))
	bin := writeLinuxExecutable(t, exeBytes)
	cbin := collectionBinary(t, src)
	out, errOut, code, st := platformRun(t, bin, "", -1)
	cout, cerr, ccode, cst := platformRun(t, cbin, "", -1)
	if out != "hi1\n" || errOut != "" || code != 0 || st.live != 0 || st.alloc <= 0 || st.peak <= 0 {
		t.Fatalf("native run out=%q err=%q code=%d stats=%+v", out, errOut, code, st)
	}
	if out != cout || errOut != cerr || code != ccode || st != cst {
		t.Fatalf("native/C mismatch: native=%q/%q/%d/%+v C=%q/%q/%d/%+v", out, errOut, code, st, cout, cerr, ccode, cst)
	}
	for limit := 0; limit < st.alloc; limit++ {
		out, errOut, code, failSt := platformRun(t, bin, "", limit)
		cout, cerr, ccode, failC := platformRun(t, cbin, "", limit)
		if out != cout || errOut != cerr || code != ccode || failSt != failC {
			t.Fatalf("limit %d mismatch: native=%q/%q/%d/%+v C=%q/%q/%d/%+v",
				limit, out, errOut, code, failSt, cout, cerr, ccode, failC)
		}
		if out != "" || code != 1 || !strings.HasSuffix(errOut, ": out of memory\n") || failSt.live != 0 || failSt.alloc != limit {
			t.Fatalf("limit %d out=%q err=%q code=%d stats=%+v", limit, out, errOut, code, failSt)
		}
	}
}

func TestLinuxTargetHostHelpers(t *testing.T) {
	if _, err := parseNativeTarget("linux/amd64"); err != nil {
		t.Fatal(err)
	}
	if _, err := parseNativeTarget("darwin/arm64"); err != nil {
		t.Fatal(err)
	}
	if _, err := parseNativeTarget("windows/amd64"); err == nil {
		t.Fatal("accepted unsupported target")
	}
	// Default target must be one of the explicit targets on every host.
	if _, err := parseNativeTarget(defaultOutputTarget().String()); err != nil {
		t.Fatalf("bad default target: %v", err)
	}
}

func TestLinuxARM64ELF(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "input.qiu")
	src := linuxAggregateProgram
	if err := os.WriteFile(path, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"emit-exe", "emit-obj"} {
		t.Run(mode, func(t *testing.T) {
			var first []byte
			for i := 0; i < 3; i++ {
				out := filepath.Join(dir, mode)
				args := []string{mode, path, "--target", "linux/arm64", "-o", out}
				if i > 0 {
					args = append(args, "--cache-dir", filepath.Join(dir, "cache"))
				}
				if err := cli(args); err != nil {
					t.Fatal(err)
				}
				data, err := os.ReadFile(out)
				if err != nil {
					t.Fatal(err)
				}
				if i == 0 {
					first = data
				} else if !bytes.Equal(data, first) {
					t.Fatal("non-deterministic ELF output")
				}
			}
			if mode == "emit-obj" {
				inspectLinuxObject(t, first, targetLinuxARM64)
			} else {
				inspectLinuxStaticExecutable(t, first, targetLinuxARM64)
			}
		})
	}
}
