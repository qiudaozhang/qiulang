package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"text/scanner"
)

func TestIRNativeTime(t *testing.T) {
	src := `import std.time;
 void main(){
   Result<int> t = now();
   println(t.ok && t.value > 0);
   println(now().ok && now().value > 0);
   int i = 0;
   while (i < 1000) { if (!now().ok) { println("bad"); return; } i = i + 1; }
   println(i);
 }`
	requireFullIR(t, src, "native now", "call now", "temp.drop", "class.guard")
	bin := collectionBinary(t, src)
	n, _ := runCollection(t, bin, "true\ntrue\n1000\n", "", -1)
	if n != 0 {
		t.Fatalf("allocations=%d", n)
	}
}

func TestIRNativeFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "files.txt")
	src := fmt.Sprintf(`import std.files;
 void main(){
   String p = %q;
   println(writeFile(p, "a" + 1).ok);
   println(appendFile(p, "b" + 2).ok);
   Result<String> r = readFile(p);
   println(r.ok);
   println(r.value);
   println(readFile(p).value);
   println(writeFile(p, "秋" + 3).ok && readFile(p).value == "秋3");
 }`, path)
	requireFullIR(t, src, "native @files_withFile", "native @files_read", "native @files_write",
		"call @files_withFile", "call @files_read", "call @files_write")
	runCollection(t, collectionBinary(t, src), "true\ntrue\ntrue\na1b2\na1b2\ntrue\n", "", -1)
}

func TestIRNativeNestedCalls(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested.txt")
	src := fmt.Sprintf(`import std.files;
 import std.time;
 import std.errors;
 Result<String> stamp(){
   Result<int> t = now();
   if (!t.ok) { return failure("", t.error); }
   String day = formatTime(0).value;
   return success(day + ":" + String(t.value > 0));
 }
 String load(String p){
   Result<String> r = readFile(p);
   return orElse(r, "missing");
 }
 void main(){
   String p = %q;
   println(stamp().value);
   if (writeFile(p, "nested" + 1).ok) { println(load(p)); }
 }`, path)
	requireFullIR(t, src, "call now", "call formatTime", "call readFile",
		"call @files_withFile", "call @files_read", "call orElse<String>", "call success<String>", "call failure<String>")
	bin := collectionBinary(t, src)
	runCollection(t, bin, "1970-01-01T00:00:00Z:true\nnested1\n", "", -1)
}

func TestIRNativeMutParameters(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chunks")
	text := strings.Repeat("秋a", 200)
	src := fmt.Sprintf(`import std.files;
 void main(){
   String p = %q;
   String text = %q;
   Result<bool> w = writeFile(p, text);
   if (!w.ok) { println("write:" + w.error); return; }
   Result<bool> a = appendFile(p, "😀");
   if (!a.ok) { println("append:" + a.error); return; }
   Result<String> r = readFile(p);
   if (!r.ok) { println("read:" + r.error); return; }
   println(r.value == text + "😀");
 }`, path, text)
	requireFullIR(t, src, "call @files_withFile", "call @files_read", "call @files_write")
	bin := collectionBinary(t, src)
	t.Setenv("QIU_IO_FAULT", "short")
	runCollection(t, bin, "true\n", "", -1)
	got, err := os.ReadFile(path)
	if err != nil || string(got) != text+"😀" {
		t.Fatalf("file content mismatch: %v", err)
	}
}

func TestIRNativeFileFailures(t *testing.T) {
	dir := t.TempDir()
	in, out := filepath.Join(dir, "in"), filepath.Join(dir, "out")
	if err := os.WriteFile(in, []byte("秋a秋"), 0600); err != nil {
		t.Fatal(err)
	}
	src := fmt.Sprintf(`import std.files;
 String readOr(String p, String fallback){
   Result<String> r = readFile(p);
   if (!r.ok) { return fallback + ":" + r.error; }
   return r.value;
 }
 void main(){
   String in = %q;
   String out = %q;
   println(readOr(in, "none"));
   Result<bool> w = writeFile(out, "abcd");
   if (!w.ok) { println("write:" + w.error); return; }
   println(w.ok);
   Result<bool> a = appendFile(out, "秋");
   if (!a.ok) { println("append:" + a.error); return; }
   println(readFile(out).value);
 }`, in, out)
	requireFullIR(t, src, "call @files_withFile", "call @files_read", "call @files_write")
	bin := collectionBinary(t, src)
	const base = "秋a秋\ntrue\nabcd秋\n"
	runCollection(t, bin, base, "", -1)
	allocSrc := fmt.Sprintf(`import std.files;
 void main(){
   String in = %q;
   String out = %q;
   Result<String> r = readFile(in);
   Result<bool> w = writeFile(out, "abcd");
   Result<bool> a = appendFile(out, "秋");
   Result<String> back = readFile(out);
   println(r.ok && r.value == "秋a秋");
   println(w.ok && a.ok && back.ok && back.value == "abcd秋");
 }`, in, out)
	allocBin := collectionBinary(t, allocSrc)
	n, _ := runCollection(t, allocBin, "true\ntrue\n", "", -1)
	for limit := 0; limit < n; limit++ {
		got, _ := runCollection(t, allocBin, "", "out of memory", limit)
		if got != limit {
			t.Fatalf("limit=%d allocations=%d", limit, got)
		}
	}
	for _, tc := range []struct{ fault, want, failure string }{
		{"read", "none:read failed\ntrue\n\n", ""},
		{"write", "秋a秋\nwrite:write failed\n", ""},
		{"close", "none:read failed\nwrite:write failed\n", ""},
		{"fatal", "", "injected read failure"},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			t.Setenv("QIU_IO_FAULT", tc.fault)
			runCollection(t, bin, tc.want, tc.failure, -1)
		})
	}
}

func TestIRNativeLineNumbers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lines.txt")
	src := fmt.Sprintf(`import std.files;
 import std.time;
 int twice(int x){ return x + x; }
 void main(){
   int x = 1;
   Result<int> t = now();
   println(twice(x));
   println(t.ok);
   println(writeFile(%q, "abc").ok);
   println(readFile(%q).ok);
 }`, path, path)
	c, err := translate("lines.qiu", src, outputC)
	if err != nil {
		t.Fatal(err)
	}
	for name, pattern := range map[string]string{
		"now line":      `fn_now\(6\)`,
		"withFile line": `internal_files_withFile\([^\n;]*, 90\)`,
		"read first":    `internal_files_read\([^\n;]*, 46\)`,
		"read probe":    `internal_files_read\([^\n;]*, 52\)`,
		"write line":    `internal_files_write\([^\n;]*, 80\)`,
		"ordinary call": `fn_twice\(t[0-9]+\)`,
		"no extra line": `fn_twice\(t[0-9]+,`,
	} {
		re := regexp.MustCompile(pattern)
		matched := re.MatchString(c)
		if name == "no extra line" {
			if matched {
				t.Fatalf("ordinary call received a line argument: %s", pattern)
			}
			continue
		}
		if !matched {
			t.Fatalf("missing %s (%s) in generated C", name, pattern)
		}
	}
	runCollection(t, compileTestC(t, c), "2\ntrue\ntrue\ntrue\n", "", -1)
}

func TestIRExamplesNoLegacy(t *testing.T) {
	files, err := filepath.Glob("examples/*.qiu")
	if err != nil || len(files) == 0 {
		t.Fatalf("examples: %v", err)
	}
	for _, path := range files {
		t.Run(filepath.Base(path), func(t *testing.T) {
			src, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			dump, err := translate(path, string(src), outputIR)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(dump, "legacy ") || !strings.Contains(dump, "func ") {
				t.Fatalf("%s still contains a legacy fallback", path)
			}
			if path == "examples/stdlib.qiu" && (!strings.Contains(dump, "native now") ||
				!strings.Contains(dump, "native @files_withFile") || !strings.Contains(dump, "call @files_withFile")) {
				t.Fatalf("stdlib example IR does not show native declarations/calls")
			}
		})
	}
}

func runNativeDifferential(t *testing.T, src string, mode outputMode) (string, string, int) {
	t.Helper()
	c, err := translate("native.qiu", src, mode)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(compileTestC(t, c))
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if cmd.ProcessState == nil {
		t.Fatal(err)
	}
	return string(out), stderr.String(), cmd.ProcessState.ExitCode()
}

func TestIRNativeDifferential(t *testing.T) {
	path := filepath.Join(t.TempDir(), "diff.txt")
	src := fmt.Sprintf(`import std.files;
 import std.time;
 void main(){
   String p = %q;
   Result<bool> w = writeFile(p, "a" + 1);
   if (!w.ok) { println("write:" + w.error); return; }
   Result<bool> a = appendFile(p, "b" + 2);
   if (!a.ok) { println("append:" + a.error); return; }
   Result<String> r = readFile(p);
   println(r.ok);
   println(r.value);
   println(now().ok);
   println(formatTime(0).value);
   println(readFile(p + "\x00bad").ok);
 }`, path)
	const want = "true\na1b2\ntrue\n1970-01-01T00:00:00Z\nfalse\n"
	legacyOut, legacyErr, legacyCode := runNativeDifferential(t, src, legacyC)
	irOut, irErr, irCode := runNativeDifferential(t, src, outputC)
	if legacyOut != want || irOut != want || legacyCode != 0 || irCode != 0 {
		t.Fatalf("legacy=%q/%d IR=%q/%d want %q", legacyOut, legacyCode, irOut, irCode, want)
	}
	if legacyErr != irErr || !strings.Contains(irErr, "live=0 ") {
		t.Fatalf("legacy stderr=%q IR stderr=%q", legacyErr, irErr)
	}
}

func TestIRNativeVerifier(t *testing.T) {
	pos := scanner.Position{Filename: "bad.qiu", Line: 1, Column: 1}
	typ := func(name string) token { return token{text: name, pos: pos} }
	field := func(name, kind string) binding { return binding{name: typ(name), typ: typ(kind)} }
	mutField := func(name, kind string) binding {
		b := field(name, kind)
		b.mut = true
		return b
	}
	resultString := &decl{fields: []binding{field("ok", "bool"), field("value", "String"), field("error", "String")}}
	classes := map[string]*decl{
		"P":              {fields: []binding{field("x", "int")}},
		"Result<int>":    {fields: []binding{field("ok", "bool"), field("value", "int"), field("error", "String")}},
		"Result<String>": resultString,
	}
	managed := map[string]bool{"Result<int>": true, "Result<String>": true}
	funcs := map[string]*decl{
		"nat": {
			start: nativeBody, name: typ("nat"), ret: typ("int"),
			fields: []binding{field("n", "int"), field("s", "String"), mutField("p", "P"), mutField("b", "byte[]")},
		},
		"now": {
			start: nativeBody, name: typ("now"), ret: typ("Result<int>"),
		},
		"save": {
			start: nativeBody, name: typ("save"), ret: typ("void"),
			fields: []binding{mutField("r", "Result<String>")},
		},
		"badNative": {
			start: nativeBody, name: typ("badNative"), ret: typ("void"),
			fields: []binding{mutField("n", "int")},
		},
		"goodNative": {
			start: nativeBody, name: typ("goodNative"), ret: typ("void"),
			fields: []binding{field("n", "int")},
		},
		"plain": {
			start: 1, name: typ("plain"), ret: typ("int"), fields: []binding{field("n", "int")},
		},
	}
	d := &decl{start: 1, name: typ("test"), ret: typ("void"), fields: []binding{
		mutField("p", "P"), mutField("b", "byte[]"), mutField("r", "Result<String>"),
	}}
	op := func(name, dst, kind string, args ...string) instruction {
		return instruction{pos: pos, op: name, dst: dst, typ: kind, args: args}
	}
	call := func(callee, dst, kind string, args ...string) instruction {
		x := op("call", dst, kind, args...)
		x.callee = callee
		return x
	}
	lit := op("string.literal", "lit", "String", `"a"`)
	one := op("const", "one", "int", "1")
	join := func(groups ...[]instruction) []instruction {
		var code []instruction
		for _, g := range groups {
			code = append(code, g...)
		}
		return code
	}
	proj := op("class.field", "v", "int", "t")
	proj.field = "value"
	ret := op("return", "", "")
	drop := op("temp.drop", "", "")
	valid := join([]instruction{lit, one, call("nat", "r", "int", "one", "lit", "v_p", "v_b")},
		[]instruction{op("print", "", "", "r"), call("now", "t", "Result<int>"), proj, op("print", "", "", "v"), drop},
		[]instruction{call("save", "", "void", "v_r"), ret})
	if err := (&functionIR{decl: d, classes: classes, managed: managed, code: valid}).verify(funcs); err != nil {
		t.Fatalf("rejected valid native calls: %v", err)
	}
	if err := (&functionIR{decl: d, classes: classes, managed: managed,
		code: join([]instruction{lit, one},
			[]instruction{call("plain", "r", "int", "one"), op("print", "", "", "r"), ret})}).verify(funcs); err != nil {
		t.Fatalf("rejected valid ordinary call: %v", err)
	}
	roP := &decl{start: 1, name: typ("roP"), ret: typ("void"), fields: []binding{
		field("p", "P"), mutField("b", "byte[]"),
	}}
	roB := &decl{start: 1, name: typ("roB"), ret: typ("void"), fields: []binding{
		mutField("p", "P"), field("b", "byte[]"),
	}}
	roResult := &decl{start: 1, name: typ("roResult"), ret: typ("void"), fields: []binding{
		field("r", "Result<String>"),
	}}
	for i, tc := range []struct {
		decl *decl
		code []instruction
	}{
		{d, []instruction{lit, one, call("nat", "r", "int", "one", "lit", "v_p")}},
		{d, []instruction{lit, one, call("nat", "r", "int", "lit", "lit", "v_p", "v_b")}},
		{d, []instruction{lit, one, call("nat", "r", "bool", "one", "lit", "v_p", "v_b")}},
		{roP, []instruction{lit, one, call("nat", "r", "int", "one", "lit", "v_p", "v_b")}},
		{roB, []instruction{lit, one, call("nat", "r", "int", "one", "lit", "v_p", "v_b")}},
		{roResult, []instruction{call("save", "", "void", "v_r")}},
		{d, []instruction{call("missing", "", "void")}},
		{d, []instruction{call("", "", "void")}},
		{d, []instruction{call("now", "t", "Result<int>", "one")}},
		{d, []instruction{one, call("now", "t", "int")}},
		{d, []instruction{one, call("nope", "t", "int", "one")}},
	} {
		if err := (&functionIR{decl: tc.decl, classes: classes, managed: managed, code: tc.code}).verify(funcs); err == nil {
			t.Fatalf("accepted invalid native call IR %d", i)
		}
	}
	localInt := op("local", "v_i", "int", "one")
	badCall := call("badNative", "", "void", "v_i")
	if err := (&functionIR{decl: d, classes: classes, managed: managed,
		code: []instruction{one, localInt, badCall, ret}}).verify(funcs); err == nil {
		t.Fatal("accepted native declaration with mut primitive parameter")
	}
	goodCall := call("goodNative", "", "void", "v_i")
	if err := (&functionIR{decl: d, classes: classes, managed: managed,
		code: []instruction{one, localInt, goodCall, ret}}).verify(funcs); err != nil {
		t.Fatalf("rejected valid native call with writable int argument: %v", err)
	}
	nativeVoid := &decl{start: nativeBody, name: typ("nativeVoid"), ret: typ("void")}
	irVoid := &decl{start: 1, name: typ("irVoid"), ret: typ("void")}
	validBody := []instruction{ret}
	if err := (&functionIR{decl: nativeVoid, classes: classes, managed: managed, code: validBody}).verify(funcs); err == nil {
		t.Fatal("native declaration verified as an IR function body")
	}
	if err := (&functionIR{decl: irVoid, classes: classes, managed: managed, code: validBody}).verify(funcs); err != nil {
		t.Fatalf("rejected valid void IR function body: %v", err)
	}
}
