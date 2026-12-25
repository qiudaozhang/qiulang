package main

import (
	"bytes"
	"crypto/sha256"
	"debug/macho"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type nativeExecAudit struct {
	entryOff    uint64
	sigOff      uint32
	sigSize     uint32
	dylinker    string
	hasDylib    bool
	hasSymtab   bool
	hasDysymtab bool
	textFileOff uint32
	textSize    uint64
}

func cStringAt(data []byte, off int) string {
	end := bytes.IndexByte(data[off:], 0)
	if end < 0 {
		return string(data[off:])
	}
	return string(data[off : off+end])
}

// inspectNativeExecutable validates the executable load commands and ad-hoc
// CodeDirectory without invoking codesign or any other external process.
func inspectNativeExecutable(t *testing.T, data []byte) nativeExecAudit {
	t.Helper()
	if len(data) < machoHeaderSize {
		t.Fatalf("executable too small: %d", len(data))
	}
	le := binary.LittleEndian
	if le.Uint32(data[0:]) != machoMagic64 || le.Uint32(data[4:]) != machoCPUArm64 || le.Uint32(data[12:]) != machoTypeExec {
		t.Fatalf("unexpected Mach-O executable header")
	}
	ncmds := int(le.Uint32(data[16:]))
	cmdsSize := int(le.Uint32(data[20:]))
	if ncmds != 9 || machoHeaderSize+cmdsSize > len(data) {
		t.Fatalf("unexpected load commands: %d/%d", ncmds, cmdsSize)
	}
	var audit nativeExecAudit
	off := machoHeaderSize
	for i := 0; i < ncmds; i++ {
		if off+8 > machoHeaderSize+cmdsSize {
			t.Fatalf("load command %d exceeds header", i)
		}
		cmd := le.Uint32(data[off:])
		size := int(le.Uint32(data[off+4:]))
		if size < 8 || off+size > len(data) {
			t.Fatalf("invalid load command %d size %d", i, size)
		}
		switch cmd {
		case machoLoadDylinker:
			nameOff := int(le.Uint32(data[off+8:]))
			audit.dylinker = cStringAt(data, off+nameOff)
		case machoLoadMain:
			audit.entryOff = le.Uint64(data[off+8:])
		case machoCodeSignature:
			audit.sigOff = le.Uint32(data[off+8:])
			audit.sigSize = le.Uint32(data[off+12:])
		case 0xc, 0x80000018, 0x20: // LC_LOAD_DYLIB, LC_LOAD_WEAK_DYLIB, LC_LAZY_LOAD_DYLIB
			audit.hasDylib = true
		case machoSymtab:
			audit.hasSymtab = true
		case machoDysymtab:
			audit.hasDysymtab = true
		}
		off += size
	}
	if off != machoHeaderSize+cmdsSize {
		t.Fatalf("load commands end %d, want %d", off, machoHeaderSize+cmdsSize)
	}
	if audit.dylinker != machoDylinkerPath || audit.hasDylib {
		t.Fatalf("unexpected dynamic loader/dependencies: %q dylib=%t", audit.dylinker, audit.hasDylib)
	}
	if audit.hasSymtab || audit.hasDysymtab {
		t.Fatalf("direct executable unexpectedly carries symbol/undefined tables")
	}
	if audit.sigOff == 0 || audit.sigSize == 0 || int(audit.sigOff+audit.sigSize) != len(data) {
		t.Fatalf("bad signature bounds off=%d size=%d file=%d", audit.sigOff, audit.sigSize, len(data))
	}

	// Verify the embedded ad-hoc SuperBlob and its SHA-256 page slots.
	sig := data[audit.sigOff:]
	be := binary.BigEndian
	if be.Uint32(sig[0:]) != machoSuperBlobMagic || be.Uint32(sig[8:]) != 1 {
		t.Fatalf("bad code signature superblob")
	}
	superLen := be.Uint32(sig[4:])
	if superLen > uint32(len(sig)) || be.Uint32(sig[12:]) != 0 || be.Uint32(sig[16:]) != 20 {
		t.Fatalf("bad code signature index: len=%d", superLen)
	}
	cd := sig[20:]
	if be.Uint32(cd[0:]) != machoCodeDirectorySig || be.Uint32(cd[8:]) != machoCodeDirectoryVer {
		t.Fatalf("bad CodeDirectory header")
	}
	cdLen := be.Uint32(cd[4:])
	if int(cdLen) > len(cd) || int(20+cdLen) > int(superLen) {
		t.Fatalf("bad CodeDirectory length %d", cdLen)
	}
	hashOff := be.Uint32(cd[16:])
	identOff := be.Uint32(cd[20:])
	if be.Uint32(cd[24:]) != 0 || be.Uint32(cd[32:]) != audit.sigOff ||
		cd[36] != sha256.Size || cd[37] != machoHashSHA256 || cd[39] != machoCodePageLog2 {
		t.Fatalf("unexpected CodeDirectory fields")
	}
	if ident := cStringAt(cd, int(identOff)); ident != "ql" {
		t.Fatalf("unexpected CodeDirectory identifier %q", ident)
	}
	slots := int(be.Uint32(cd[28:]))
	limit := int(audit.sigOff)
	if slots != (limit+machoCodePageSize-1)/machoCodePageSize {
		t.Fatalf("unexpected code slot count %d for %d bytes", slots, limit)
	}
	for i := 0; i < slots; i++ {
		start := i * machoCodePageSize
		end := start + machoCodePageSize
		if end > limit {
			end = limit
		}
		want := sha256.Sum256(data[start:end])
		got := cd[int(hashOff)+i*sha256.Size : int(hashOff)+(i+1)*sha256.Size]
		if !bytes.Equal(want[:], got) {
			t.Fatalf("signature hash mismatch on page %d", i)
		}
	}

	file, err := macho.NewFile(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if file.Type != macho.TypeExec || file.Cpu != macho.CpuArm64 || file.Symtab != nil || file.Dysymtab != nil {
		t.Fatalf("unexpected parsed executable: type=%v cpu=%v symtab=%v", file.Type, file.Cpu, file.Symtab)
	}
	libs, err := file.ImportedLibraries()
	if err != nil || len(libs) != 0 {
		t.Fatalf("unexpected imported libraries: %v err=%v", libs, err)
	}
	for _, name := range []string{"__PAGEZERO", "__TEXT", "__LINKEDIT"} {
		if file.Segment(name) == nil {
			t.Fatalf("missing segment %s", name)
		}
	}
	text := file.Section("__text")
	cstring := file.Section("__cstring")
	if text == nil || cstring == nil {
		t.Fatal("missing __text or __cstring")
	}
	textSeg := file.Segment("__TEXT")
	if cstring.Addr < text.Addr || cstring.Addr < textSeg.Addr ||
		text.Addr+text.Size > textSeg.Addr+textSeg.Memsz {
		t.Fatalf("section addresses outside __TEXT")
	}
	if audit.entryOff < uint64(text.Offset) || audit.entryOff >= uint64(text.Offset)+text.Size || audit.entryOff%4 != 0 {
		t.Fatalf("entry offset %d outside __text %d..%d", audit.entryOff, text.Offset, uint64(text.Offset)+text.Size)
	}
	audit.textFileOff = text.Offset
	audit.textSize = text.Size
	return audit
}

func TestNativeExecutableMachO(t *testing.T) {
	for _, path := range []string{"examples/hello.qiu", "examples/scalar.qiu", "examples/collections.qiu", "examples/stdlib.qiu"} {
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		executable := nativeExecutable(t, string(src))
		again := nativeExecutable(t, string(src))
		if !bytes.Equal(executable, again) {
			t.Fatalf("%s: executable is not deterministic", path)
		}
		inspectNativeExecutable(t, executable)
	}
}

func TestNativeExecutableStringRelocations(t *testing.T) {
	big := strings.Repeat("秋", 3000)
	src := fmt.Sprintf(`void main(){String s=%q;println(s.length);println(s.contains("秋"));println(s.substring(1,3));}`, big)
	bin := nativeCompile(t, src)
	out, errOut, code := nativeRun(t, bin)
	if out != "3000\ntrue\n秋秋\n" || errOut != "" || code != 0 {
		t.Fatalf("got out=%q err=%q code=%d", out, errOut, code)
	}
}

func TestNativeEmitExecutableCLI(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "input.qiu")
	src := `void main(){String s="direct"+"-exe";println(s);}`
	if err := os.WriteFile(path, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "program")
	if err := cli([]string{"emit-exe", path, "-o", out, "--target", "darwin/arm64"}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	inspectNativeExecutable(t, data)
	info, err := os.Stat(out)
	if err != nil || info.Mode()&0111 == 0 {
		t.Fatalf("emitted executable is not executable: %v %v", info, err)
	}
	if nativeHost() {
		got, errOut, code := nativeRun(t, out)
		if got != "direct-exe\n" || errOut != "" || code != 0 {
			t.Fatalf("got %q %q %d", got, errOut, code)
		}
	}
	out2 := filepath.Join(dir, "program2")
	if err := cli([]string{"emit-exe", path, "-o", out2, "--target", "darwin/arm64"}); err != nil {
		t.Fatal(err)
	}
	again, err := os.ReadFile(out2)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, again) {
		t.Fatal("emit-exe is not deterministic")
	}
	cacheDir := filepath.Join(dir, "cache")
	out3 := filepath.Join(dir, "program3")
	if err := cli([]string{"emit-exe", path, "-o", out3, "--target", "darwin/arm64", "--cache-dir", cacheDir}); err != nil {
		t.Fatal(err)
	}
	cached, err := os.ReadFile(out3)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, cached) {
		t.Fatal("cached emit-exe differs from uncached output")
	}
	if err := cli([]string{"emit-exe", path, "-o", out + ".qiu", "--target", "darwin/arm64"}); err == nil {
		t.Fatal("accepted source suffix as executable output")
	}
	if err := cli([]string{"bad-exe", path}); err == nil {
		t.Fatal("accepted unknown mode")
	}
}

func captureCLIOutput(t *testing.T, fn func() error) (string, string, error) {
	t.Helper()
	oldOut, oldErr := os.Stdout, os.Stderr
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout, os.Stderr = outW, errW
	runErr := fn()
	outW.Close()
	errW.Close()
	os.Stdout, os.Stderr = oldOut, oldErr
	out, err := io.ReadAll(outR)
	if err != nil {
		t.Fatal(err)
	}
	outR.Close()
	errOut, err := io.ReadAll(errR)
	if err != nil {
		t.Fatal(err)
	}
	errR.Close()
	return string(out), string(errOut), runErr
}

func TestNativeDirectBuildAndRun(t *testing.T) {
	if !nativeHost() {
		t.Skip("direct native build requires macOS arm64")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "input.qiu")
	src := `void main(){println("built"+"-directly");}`
	if err := os.WriteFile(path, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	// A fake CC and empty PATH prove build/run do not spawn a C compiler,
	// assembler or linker while building the executable.
	marker := filepath.Join(dir, "compiler-called")
	fakeCC := filepath.Join(dir, "fake-cc")
	script := "#!/bin/sh\necho invoked > " + marker + "\nexit 99\n"
	if err := os.WriteFile(fakeCC, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CC", fakeCC)
	t.Setenv("PATH", "")

	exe := filepath.Join(dir, "program")
	if err := cli([]string{"build", path, "--release", "-o", exe}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("build invoked CC")
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	inspectNativeExecutable(t, data)
	got, errOut, code := nativeRun(t, exe)
	if got != "built-directly\n" || errOut != "" || code != 0 {
		t.Fatalf("built program got %q %q %d", got, errOut, code)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("build/run invoked CC")
	}

	out, errOut, err := captureCLIOutput(t, func() error {
		return cli([]string{"run", path})
	})
	if err != nil || out != "built-directly\n" || errOut != "" {
		t.Fatalf("run got out=%q err=%q runErr=%v", out, errOut, err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("run invoked CC")
	}

	// Build with cache statistics still writes the same direct executable.
	cacheDir := filepath.Join(dir, "cache")
	exe2 := filepath.Join(dir, "program2")
	out, errOut, err = captureCLIOutput(t, func() error {
		return cli([]string{"build", path, "-o", exe2, "--cache-dir", cacheDir, "--cache-stats"})
	})
	if err != nil || out != "" || !strings.Contains(errOut, "cache exact=false") {
		t.Fatalf("cached build out=%q err=%q err=%v", out, errOut, err)
	}
	data2, err := os.ReadFile(exe2)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, data2) {
		t.Fatal("cached build executable differs")
	}
	out, errOut, err = captureCLIOutput(t, func() error {
		return cli([]string{"run", path, "--cache-dir", cacheDir, "--cache-stats"})
	})
	if err != nil || out != "built-directly\n" || !strings.Contains(errOut, "cache exact=true") {
		t.Fatalf("hot cached run out=%q err=%q err=%v", out, errOut, err)
	}

	// A failing program still returns its exit status through run.
	badPath := filepath.Join(dir, "bad.qiu")
	if err := os.WriteFile(badPath, []byte("void main(){println(1/0);}"), 0600); err != nil {
		t.Fatal(err)
	}
	_, errOut, err = captureCLIOutput(t, func() error {
		return cli([]string{"run", badPath})
	})
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 || errOut != "line 1: division by zero\n" {
		t.Fatalf("failing run err=%v stderr=%q", err, errOut)
	}
}
