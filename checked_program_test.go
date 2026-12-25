package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
)

func checkedTestProgram(t *testing.T, path, src string) (*CheckedProgram, []byte) {
	t.Helper()
	p, err := CheckProgram(path, src, DefaultBuildContext(), DefaultGlobalResources())
	if err != nil {
		t.Fatalf("CheckProgram(%s): %v", path, err)
	}
	data, err := p.Encode()
	if err != nil {
		t.Fatalf("Encode(%s): %v", path, err)
	}
	return p, data
}

func checkedTestRestore(t *testing.T, data []byte, path, src string) *CheckedProgram {
	t.Helper()
	p, err := RestoreCheckedProgram(data, path, src, DefaultBuildContext(), DefaultGlobalResources())
	if err != nil {
		t.Fatalf("RestoreCheckedProgram(%s): %v", path, err)
	}
	return p
}

func checkedNormalOutput(t *testing.T, path, src string, mode outputMode) string {
	t.Helper()
	out, err := translate(path, src, mode)
	if err != nil {
		t.Fatalf("translate(%s, mode=%d): %v", path, mode, err)
	}
	return out
}

func checkedDeclNames(ds []*decl) []string {
	names := make([]string, len(ds))
	for i, d := range ds {
		if d != nil {
			names[i] = d.name.text
		}
	}
	return names
}

func checkedCompareDecl(t *testing.T, where string, want, got *decl) {
	t.Helper()
	if want == nil || got == nil {
		t.Fatalf("%s: nil declaration: want=%v got=%v", where, want, got)
	}
	if want.name != got.name || want.ret != got.ret {
		t.Fatalf("%s: tokens differ: want %+v/%+v got %+v/%+v", where, want.name, want.ret, got.name, got.ret)
	}
	if want.category != got.category {
		t.Fatalf("%s: category want %q got %q", where, want.category, got.category)
	}
	if !slices.Equal(want.params, got.params) {
		t.Fatalf("%s: params want %v got %v", where, want.params, got.params)
	}
	if len(want.fields) != len(got.fields) {
		t.Fatalf("%s: fields count want %d got %d", where, len(want.fields), len(got.fields))
	}
	for i := range want.fields {
		if want.fields[i] != got.fields[i] {
			t.Fatalf("%s: field %d want %+v got %+v", where, i, want.fields[i], got.fields[i])
		}
	}
	if len(want.env) != len(got.env) {
		t.Fatalf("%s: env size want %d got %d", where, len(want.env), len(got.env))
	}
	for k, v := range want.env {
		if got.env[k] != v {
			t.Fatalf("%s: env %s want %q got %q", where, k, v, got.env[k])
		}
	}
}

func checkedAssertEquivalent(t *testing.T, want, got *CheckedProgram) {
	t.Helper()
	if want.CheckKey() != got.CheckKey() {
		t.Fatalf("check key want %s got %s", want.CheckKey(), got.CheckKey())
	}
	wantMods, gotMods := want.modules.OrderedModules(), got.modules.OrderedModules()
	if len(wantMods) != len(gotMods) {
		t.Fatalf("module count want %d got %d", len(wantMods), len(gotMods))
	}
	for i := range wantMods {
		w, g := wantMods[i], gotMods[i]
		if w.ID != g.ID || w.Kind != g.Kind || w.Path != g.Path || w.Source != g.Source ||
			w.PrivatePrefix != g.PrivatePrefix || w.HeaderPath != g.HeaderPath || w.Header != g.Header ||
			w.TokenStart != g.TokenStart || w.TokenEnd != g.TokenEnd {
			t.Fatalf("module %d differs: want %+v got %+v", i, w, g)
		}
	}
	if len(want.managed) != len(got.managed) {
		t.Fatalf("managed size want %d got %d", len(want.managed), len(got.managed))
	}
	for k, v := range want.managed {
		if got.managed[k] != v {
			t.Fatalf("managed %s want %v got %v", k, v, got.managed[k])
		}
	}
	if !slices.Equal(want.definedOrder, got.definedOrder) {
		t.Fatalf("defined order want %v got %v", want.definedOrder, got.definedOrder)
	}
	if !slices.Equal(checkedDeclNames(want.order), checkedDeclNames(got.order)) {
		t.Fatalf("order want %v got %v", checkedDeclNames(want.order), checkedDeclNames(got.order))
	}
	if !slices.Equal(checkedDeclNames(want.declared), checkedDeclNames(got.declared)) {
		t.Fatalf("declared want %v got %v", checkedDeclNames(want.declared), checkedDeclNames(got.declared))
	}
	if len(want.irList) != len(got.irList) {
		t.Fatalf("IR function count want %d got %d", len(want.irList), len(got.irList))
	}
	for i := range want.irList {
		wi, gi := want.irList[i], got.irList[i]
		if wi.decl.name.text != gi.decl.name.text {
			t.Fatalf("IR function %d name want %s got %s", i, wi.decl.name.text, gi.decl.name.text)
		}
		if got.funcs[gi.decl.name.text] != gi.decl || got.irs[gi.decl.name.text] != gi {
			t.Fatalf("IR function %s is not canonical in restored indexes", gi.decl.name.text)
		}
		checkedCompareDecl(t, "IR "+wi.decl.name.text, wi.decl, gi.decl)
		if len(wi.code) != len(gi.code) {
			t.Fatalf("IR %s instruction count want %d got %d", wi.decl.name.text, len(wi.code), len(gi.code))
		}
		for j := range wi.code {
			wx, gx := wi.code[j], gi.code[j]
			if wx.op != gx.op || wx.dst != gx.dst || wx.typ != gx.typ || wx.callee != gx.callee ||
				wx.field != gx.field || wx.pos != gx.pos || !slices.Equal(wx.args, gx.args) {
				t.Fatalf("IR %s instruction %d differs:\nwant %+v\ngot  %+v", wi.decl.name.text, j, wx, gx)
			}
		}
	}
	for _, m := range []struct {
		name string
		a, b map[string]*decl
	}{
		{"classes", want.classes, got.classes},
		{"funcs", want.funcs, got.funcs},
		{"instances", want.instances, got.instances},
	} {
		if len(m.a) != len(m.b) {
			t.Fatalf("%s size want %d got %d", m.name, len(m.a), len(m.b))
		}
		for name, wd := range m.a {
			gd := m.b[name]
			if gd == nil {
				t.Fatalf("%s missing %s", m.name, name)
			}
			checkedCompareDecl(t, m.name+" "+name, wd, gd)
			if m.name == "classes" {
				if got.modules.ModuleOf(gd) == nil {
					t.Fatalf("restored class %s has no module owner", name)
				}
			}
		}
	}
}

func TestCheckedProgramRoundTripBasics(t *testing.T) {
	cases := []struct{ name, src string }{
		{"empty", `void main() {}`},
		{"call", `int twice(int x) { return x + x; }
void main() { println(twice(21)); }`},
		{"recursive", `int fact(int n) {
    if (n <= 1) { return 1; }
    return n * fact(n - 1);
}
void main() { println(fact(6)); }`},
		{"branch", `void main() {
    int x = 1;
    if (x < 2) { println(x); } else { println(0); }
}`},
		{"loop", `void main() {
    int i = 0;
    int sum = 0;
    while (i < 5) { sum = sum + i; i = i + 1; }
    println(sum);
}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := tc.name + ".qiu"
			p, data := checkedTestProgram(t, path, tc.src)
			normalIR := checkedNormalOutput(t, path, tc.src, outputIR)
			normalC := checkedNormalOutput(t, path, tc.src, outputC)
			programIR, err := p.IR()
			if err != nil {
				t.Fatal(err)
			}
			programC, err := p.C()
			if err != nil {
				t.Fatal(err)
			}
			if programIR != normalIR {
				t.Fatal("checked program IR differs from normal path")
			}
			if programC != normalC {
				t.Fatal("checked program C differs from normal path")
			}
			restored := checkedTestRestore(t, data, path, tc.src)
			checkedAssertEquivalent(t, p, restored)
			restoredIR, err := restored.IR()
			if err != nil {
				t.Fatal(err)
			}
			restoredC, err := restored.C()
			if err != nil {
				t.Fatal(err)
			}
			if restoredIR != normalIR || restoredC != normalC {
				t.Fatal("restored IR/C differs from baseline path")
			}
			dataAgain, err := restored.Encode()
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(data, dataAgain) {
				t.Fatal("restored encoding is not byte-identical")
			}
		})
	}
}

func TestCheckedProgramExamplesRoundTrip(t *testing.T) {
	files, err := filepath.Glob("examples/*.qiu")
	if err != nil || len(files) == 0 {
		t.Fatalf("examples: %v", err)
	}
	for _, path := range files {
		t.Run(filepath.Base(path), func(t *testing.T) {
			srcBytes, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			src := string(srcBytes)
			p, data := checkedTestProgram(t, path, src)
			normalIR := checkedNormalOutput(t, path, src, outputIR)
			normalC := checkedNormalOutput(t, path, src, outputC)
			programIR, err := p.IR()
			if err != nil {
				t.Fatal(err)
			}
			programC, err := p.C()
			if err != nil {
				t.Fatal(err)
			}
			if programIR != normalIR || programC != normalC {
				t.Fatal("checked program output differs from normal path")
			}
			restored := checkedTestRestore(t, data, path, src)
			checkedAssertEquivalent(t, p, restored)
			restoredIR, err := restored.IR()
			if err != nil {
				t.Fatal(err)
			}
			restoredC, err := restored.C()
			if err != nil {
				t.Fatal(err)
			}
			if restoredIR != normalIR {
				t.Fatal("restored IR differs from normal path")
			}
			if restoredC != normalC {
				t.Fatal("restored C differs from normal path")
			}
			dataAgain, err := restored.Encode()
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(data, dataAgain) {
				t.Fatal("restored encoding differs")
			}
			t.Logf("%s bytes=%d IR=%d C=%d", path, len(data), len(restoredIR), len(restoredC))
		})
	}
}

func TestCheckedProgramDeclarationsAndTypes(t *testing.T) {
	src := `import std.errors;
class P { String text; }
class Box<T> { T value; }
int unused() { return success(7).value; }
void main() {
    P p = P("秋" + 42);
    Result<Box<P>> r = success(Box(p));
    shared Box<P> a = r.value;
    shared Box<P> b = a;
    println(b.value.text);
}`
	path := "A.qiu"
	p, data := checkedTestProgram(t, path, src)
	restored := checkedTestRestore(t, data, path, src)
	checkedAssertEquivalent(t, p, restored)
	for name, owner := range map[string]string{
		"main":            "main",
		"unused":          "main",
		"Box<P>":          "main",
		"success<Box<P>>": "std.errors",
		"Result<Box<P>>":  "std.errors",
		"success<int>":    "std.errors",
		"Box":             "main",
		"Result":          "std.errors",
	} {
		var d *decl
		if restored.funcs[name] != nil {
			d = restored.funcs[name]
		} else {
			d = restored.classes[name]
		}
		if d == nil {
			t.Fatalf("missing declaration %s", name)
		}
		m := restored.modules.ModuleOf(d)
		if m == nil || m.ID != owner {
			t.Fatalf("declaration %s owner=%v want %s", name, m, owner)
		}
	}
	box := restored.classes["Box<P>"]
	if box == nil || box.env["T"] != "P" || len(box.fields) != 1 || box.fields[0].name.text != "value" || box.fields[0].typ.text != "P" || box.fields[0].mut {
		t.Fatalf("unexpected concrete Box<P>: %+v", box)
	}
	result := restored.classes["Result<Box<P>>"]
	if result == nil || len(result.fields) != 3 {
		t.Fatalf("unexpected Result<Box<P>>: %+v", result)
	}
	if result.fields[0].name.text != "ok" || result.fields[0].typ.text != "bool" ||
		result.fields[1].name.text != "value" || result.fields[1].typ.text != "Box<P>" ||
		result.fields[2].name.text != "error" || result.fields[2].typ.text != "String" || result.env["T"] != "Box<P>" {
		t.Fatalf("Result<Box<P>> fields/env wrong: %+v", result)
	}
	if restored.instances["success<Box<P>>"] != restored.funcs["success<Box<P>>"] {
		t.Fatal("generic function instance is not the canonical lookup declaration")
	}
	ir, err := restored.IR()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ir, "func unused(") || !strings.Contains(ir, "func success<int>(") {
		t.Fatal("unreachable function or instance missing from IR")
	}
	c, err := restored.C()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(c, functionName("unused")) || strings.Contains(c, functionName("success<int>")) {
		t.Fatal("unreachable function body leaked into C")
	}
	runCollection(t, compileTestC(t, c), "秋42\n", "", -1)

	t.Run("nested classes", func(t *testing.T) {
		nested := `class Inner { int x; }
class Outer { Inner inner; String label; }
void main() {
    Outer o = Outer(Inner(39), "ok");
    println(o.inner.x + 3);
    println(o.label);
}`
		np, ndata := checkedTestProgram(t, "nested.qiu", nested)
		nr := checkedTestRestore(t, ndata, "nested.qiu", nested)
		checkedAssertEquivalent(t, np, nr)
		outer := nr.classes["Outer"]
		if outer == nil || len(outer.fields) != 2 || outer.fields[0].typ.text != "Inner" || outer.fields[1].typ.text != "String" {
			t.Fatalf("nested class fields wrong: %+v", outer)
		}
		nc, err := nr.C()
		if err != nil {
			t.Fatal(err)
		}
		runCollection(t, compileTestC(t, nc), "42\nok\n", "", -1)
	})
}

func TestCheckedProgramCollectionsStringsRuntime(t *testing.T) {
	src := `void main() {
    List<String> words = ["秋" + 1, "浪" + 2];
    Map<String, List<String>> rows = {"k": words};
    List<String> row = rows["k"];
    println(row[0] + row[1]);
    println("a\x00b".byteLength);
}`
	path := "B.qiu"
	p, data := checkedTestProgram(t, path, src)
	restored := checkedTestRestore(t, data, path, src)
	checkedAssertEquivalent(t, p, restored)
	if !slices.Equal(p.definedOrder, restored.definedOrder) {
		t.Fatal("type definition order changed")
	}
	listIdx := slices.Index(restored.definedOrder, "List<String>")
	mapIdx := slices.Index(restored.definedOrder, "Map<String,List<String>>")
	if listIdx < 0 || mapIdx < 0 || listIdx >= mapIdx {
		t.Fatalf("type order wrong: %v", restored.definedOrder)
	}
	foundNul := false
	foundUTF8 := false
	for _, f := range restored.irList {
		for _, x := range f.code {
			for _, arg := range x.args {
				if x.op == "string.literal" && arg == `"a\x00b"` {
					foundNul = true
					if x.pos.Filename != path || x.pos.Line != 6 || x.pos.Column < 1 || x.pos.Offset <= 0 {
						t.Fatalf("NUL string position lost: %+v", x.pos)
					}
				}
				if x.op == "string.literal" && strings.Contains(arg, "秋") {
					foundUTF8 = true
				}
			}
		}
	}
	if !foundNul || !foundUTF8 {
		t.Fatalf("string instructions missing after restore: nul=%v utf8=%v", foundNul, foundUTF8)
	}
	c, err := restored.C()
	if err != nil {
		t.Fatal(err)
	}
	restoredBin := compileTestC(t, c)
	n, peak := runCollection(t, restoredBin, "秋1浪2\n3\n", "", -1)
	normalBin := compileTestC(t, checkedNormalOutput(t, path, src, outputC))
	n2, peak2 := runCollection(t, normalBin, "秋1浪2\n3\n", "", -1)
	if n != n2 || peak != peak2 {
		t.Fatalf("memory behavior differs: restored %d/%d normal %d/%d", n, peak, n2, peak2)
	}
}

func TestCheckedProgramSharedMemoryFailure(t *testing.T) {
	src := `class Box<T> { T value; }
String work(int n) {
    Box<String> seed = Box("a" + n);
    shared Box<String> a = seed;
    shared Box<String> b = a;
    int[] pad = new int[1];
    pad[0] = a.value.length + b.value.length;
    if (n % 2 == 0) { return a.value + b.value + pad[0]; }
    return b.value + a.value + pad[0];
}
void main() {
    println(work(3) + "," + work(4));
}`
	path := "memory-roundtrip.qiu"
	p, data := checkedTestProgram(t, path, src)
	restored := checkedTestRestore(t, data, path, src)
	checkedAssertEquivalent(t, p, restored)
	normalC := checkedNormalOutput(t, path, src, outputC)
	restoredC, err := restored.C()
	if err != nil {
		t.Fatal(err)
	}
	if restoredC != normalC {
		t.Fatal("shared program restored C differs")
	}
	restoredBin := compileTestC(t, restoredC)
	normalBin := compileTestC(t, normalC)
	want := "a3a34,a4a44\n"
	n, peak := runCollection(t, restoredBin, want, "", -1)
	n2, peak2 := runCollection(t, normalBin, want, "", -1)
	if n != n2 || peak != peak2 {
		t.Fatalf("shared memory stats differ: restored %d/%d normal %d/%d", n, peak, n2, peak2)
	}
	for limit := 0; limit < n; limit++ {
		for _, bin := range []string{normalBin, restoredBin} {
			got, _ := runCollection(t, bin, "", "out of memory", limit)
			if got != limit {
				t.Fatalf("limit %d stopped at %d", limit, got)
			}
		}
	}
}

func TestCheckedProgramNativeFilesCallbacks(t *testing.T) {
	dir := t.TempDir()
	in, out := filepath.Join(dir, "in.txt"), filepath.Join(dir, "out.txt")
	if err := os.WriteFile(in, []byte("秋a秋"), 0600); err != nil {
		t.Fatal(err)
	}
	src := fmt.Sprintf(`import std.files;
String readOr(String p, String fallback) {
    Result<String> r = readFile(p);
    if (!r.ok) { return fallback + ":" + r.error; }
    return r.value;
}
void main() {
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
	path := "native-files.qiu"
	p, data := checkedTestProgram(t, path, src)
	restored := checkedTestRestore(t, data, path, src)
	checkedAssertEquivalent(t, p, restored)
	ir, err := restored.IR()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ir, "native @files_withFile") || !strings.Contains(ir, "call @files_withFile") ||
		!strings.Contains(ir, "call @files_read") || !strings.Contains(ir, "call @files_write") {
		t.Fatal("native file declarations/callbacks missing from restored IR")
	}
	normalC := checkedNormalOutput(t, path, src, outputC)
	restoredC, err := restored.C()
	if err != nil {
		t.Fatal(err)
	}
	if restoredC != normalC {
		t.Fatal("restored native file C differs from normal path")
	}
	restoredBin := compileTestC(t, restoredC)
	normalBin := compileTestC(t, normalC)
	const base = "秋a秋\ntrue\nabcd秋\n"
	for _, bin := range []string{normalBin, restoredBin} {
		runCollection(t, bin, base, "", -1)
	}
	got, err := os.ReadFile(out)
	if err != nil || string(got) != "abcd秋" {
		t.Fatalf("file content mismatch: %q err=%v", got, err)
	}
	for _, tc := range []struct{ fault, want, failure string }{
		{"read", "none:read failed\ntrue\n\n", ""},
		{"write", "秋a秋\nwrite:write failed\n", ""},
		{"close", "none:read failed\nwrite:write failed\n", ""},
		{"fatal", "", "injected read failure"},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			t.Setenv("QIU_IO_FAULT", tc.fault)
			runCollection(t, normalBin, tc.want, tc.failure, -1)
			runCollection(t, restoredBin, tc.want, tc.failure, -1)
		})
	}
}

func TestCheckedProgramNativeTimeAndTrim(t *testing.T) {
	src := `import std.time;
import std.files;
void main() {
    Result<int> t = now();
    println(t.ok);
    println(formatTime(0).value);
}`
	path := "native-time.qiu"
	p, data := checkedTestProgram(t, path, src)
	restored := checkedTestRestore(t, data, path, src)
	checkedAssertEquivalent(t, p, restored)
	c, err := restored.C()
	if err != nil {
		t.Fatal(err)
	}
	normalC := checkedNormalOutput(t, path, src, outputC)
	if c != normalC {
		t.Fatal("restored time C differs from normal path")
	}
	if !regexp.MustCompile(`fn_now\([0-9]+\)`).MatchString(c) {
		t.Fatal("native now line number missing")
	}
	if strings.Contains(c, "internal_files_") || strings.Contains(c, "file_scope") {
		t.Fatal("unused native files module was not trimmed")
	}
	if !strings.Contains(c, "ERR(") || !strings.Contains(c, "OK(") {
		t.Fatal("std.errors result macros missing from time header")
	}
	runCollection(t, compileTestC(t, c), "true\n1970-01-01T00:00:00Z\n", "", -1)
}

func TestCheckedProgramUnreachableTypesAndInstances(t *testing.T) {
	src := `import std.errors;
class OnlyUnreachable<T> { T value; }
int unused() {
    OnlyUnreachable<String> x = OnlyUnreachable("x");
    return success(7).value;
}
void main() { println(42); }`
	path := "unreachable.qiu"
	p, data := checkedTestProgram(t, path, src)
	restored := checkedTestRestore(t, data, path, src)
	checkedAssertEquivalent(t, p, restored)
	ir, err := restored.IR()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ir, "func unused(") || !strings.Contains(ir, "func success<int>(") {
		t.Fatal("unreachable function/instance missing from full IR")
	}
	c, err := restored.C()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(c, functionName("unused")) || strings.Contains(c, functionName("success<int>")) {
		t.Fatal("unreachable function body present in C")
	}
	if !strings.Contains(c, ctype("OnlyUnreachable<String>")) {
		t.Fatal("type helper for unreachable-only type was trimmed")
	}
	if !strings.Contains(c, "INT64_C(42)") {
		t.Fatal("reachable main body missing")
	}
}

func TestCheckedProgramModuleCollisionLocations(t *testing.T) {
	src := `import std.arrays;
void main() {
    int[] a = {1};
    println(a[1]);
}`
	path := "std/arrays.qiu"
	p, data := checkedTestProgram(t, path, src)
	restored := checkedTestRestore(t, data, path, src)
	checkedAssertEquivalent(t, p, restored)
	mainMod := restored.modules.Module("main")
	arrays := restored.modules.Module("std.arrays")
	if mainMod == nil || arrays == nil || mainMod.Path != path || arrays.Path != path {
		t.Fatalf("colliding module paths not preserved: main=%+v arrays=%+v", mainMod, arrays)
	}
	mainDecl := restored.funcs["main"]
	sumDecl := restored.funcs["sum"]
	if mainDecl == nil || sumDecl == nil {
		t.Fatal("missing declarations after collision restore")
	}
	if restored.modules.ModuleOf(mainDecl) != mainMod || restored.modules.ModuleOf(sumDecl) != arrays {
		t.Fatal("declaration module ownership lost under path collision")
	}
	if mainDecl.name.pos.Filename != path || sumDecl.name.pos.Filename != path {
		t.Fatalf("token filenames changed: main=%s sum=%s", mainDecl.name.pos.Filename, sumDecl.name.pos.Filename)
	}
	c, err := restored.C()
	if err != nil {
		t.Fatal(err)
	}
	bin := compileTestC(t, c)
	cmd := exec.Command(bin)
	out, err := cmd.CombinedOutput()
	if err == nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 1 {
		t.Fatalf("expected runtime bounds failure: out=%q err=%v", out, err)
	}
	if !strings.Contains(string(out), "line 4: array index out of bounds") {
		t.Fatalf("runtime error line changed: %q", out)
	}
}

func TestCheckedProgramRepeatedOutputsAndIsolation(t *testing.T) {
	src := `int add(int a, int b) { return a + b; }
void main() { println(add(1, 2)); }`
	path := "repeat.qiu"
	_, data := checkedTestProgram(t, path, src)
	restored := checkedTestRestore(t, data, path, src)
	ir0, err := restored.IR()
	if err != nil {
		t.Fatal(err)
	}
	c0, err := restored.C()
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []string{"ir", "c", "c", "ir"} {
		switch step {
		case "ir":
			got, err := restored.IR()
			if err != nil || got != ir0 {
				t.Fatalf("repeated IR changed: err=%v", err)
			}
		case "c":
			got, err := restored.C()
			if err != nil || got != c0 {
				t.Fatalf("repeated C changed: err=%v", err)
			}
		}
	}
	data2, err := restored.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(data, data2) {
		t.Fatal("re-encode after repeated outputs changed")
	}

	first := checkedTestRestore(t, data, path, src)
	second := checkedTestRestore(t, data, path, src)
	if first == second {
		t.Fatal("two restores returned the same program object")
	}
	for i := range first.irList {
		if first.irList[i] == second.irList[i] {
			t.Fatal("restores share function objects")
		}
		if len(first.irList[i].code) > 0 && &first.irList[i].code[0] == &second.irList[i].code[0] {
			t.Fatal("restores share instruction slices")
		}
	}
	if first.funcs["add"] == second.funcs["add"] || &first.funcs["add"].fields[0] == &second.funcs["add"].fields[0] {
		t.Fatal("restores share mutable declarations")
	}
	first.funcs["add"].fields[0].name.text = "changed"
	found := false
	for _, f := range first.irList {
		for i := range f.code {
			x := &f.code[i]
			if x.op == "const" && len(x.args) == 1 && x.args[0] == "1" {
				x.args[0] = "9"
				found = true
			}
		}
	}
	if !found {
		t.Fatal("did not find test constant to mutate")
	}
	secondIR, err := second.IR()
	if err != nil || secondIR != ir0 {
		t.Fatalf("mutating first restore affected second: err=%v", err)
	}
	secondC, err := second.C()
	if err != nil || secondC != c0 {
		t.Fatal("mutating first restore affected second C")
	}
	secondAgain, err := second.Encode()
	if err != nil || !slices.Equal(secondAgain, data) {
		t.Fatal("mutating first restore affected second encoding")
	}
	if second.funcs["add"].fields[0].name.text != "a" {
		t.Fatal("mutating first declaration affected second")
	}
}

func TestCheckedProgramDeterminismAndSubprocess(t *testing.T) {
	src := `import std.errors;
class Box<T> { T value; }
void main() {
    Result<Box<int>> r = success(Box(42));
    println(r.value.value);
}`
	path := "deterministic.qiu"
	base, err := CheckProgram(path, src, DefaultBuildContext(), DefaultGlobalResources())
	if err != nil {
		t.Fatal(err)
	}
	baseData, err := base.Encode()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		p, err := CheckProgram(path, src, DefaultBuildContext(), DefaultGlobalResources())
		if err != nil {
			t.Fatal(err)
		}
		data, err := p.Encode()
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(data, baseData) {
			t.Fatalf("encoding %d differs", i)
		}
	}
	wantIR, err := base.IR()
	if err != nil {
		t.Fatal(err)
	}
	wantC, err := base.C()
	if err != nil {
		t.Fatal(err)
	}

	t.Run("concurrent independent restores", func(t *testing.T) {
		var wg sync.WaitGroup
		errs := make(chan error, 8)
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				p, err := RestoreCheckedProgram(baseData, path, src, DefaultBuildContext(), DefaultGlobalResources())
				if err != nil {
					errs <- err
					return
				}
				ir, err := p.IR()
				if err != nil {
					errs <- err
					return
				}
				c, err := p.C()
				if err != nil {
					errs <- err
					return
				}
				if ir != wantIR || c != wantC {
					errs <- fmt.Errorf("worker %d output differs", i)
					return
				}
			}(i)
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Fatal(err)
		}
	})

	t.Run("concurrent outputs on one restore", func(t *testing.T) {
		p := checkedTestRestore(t, baseData, path, src)
		pIR, _ := p.IR()
		pC, _ := p.C()
		var wg sync.WaitGroup
		errs := make(chan error, 8)
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				if i%2 == 0 {
					ir, err := p.IR()
					if err != nil || ir != pIR {
						errs <- fmt.Errorf("worker %d IR differs or failed: %v", i, err)
					}
				} else {
					c, err := p.C()
					if err != nil || c != pC {
						errs <- fmt.Errorf("worker %d C differs or failed: %v", i, err)
					}
				}
			}(i)
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Fatal(err)
		}
	})

	t.Run("subprocess restore", func(t *testing.T) {
		dir := t.TempDir()
		sourcePath := filepath.Join(dir, "program.qiu")
		if err := os.WriteFile(sourcePath, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
		p, err := CheckProgram(sourcePath, src, DefaultBuildContext(), DefaultGlobalResources())
		if err != nil {
			t.Fatal(err)
		}
		data, err := p.Encode()
		if err != nil {
			t.Fatal(err)
		}
		wantPIR, _ := p.IR()
		wantPC, _ := p.C()
		dataFile := filepath.Join(dir, "program.bin")
		if err := os.WriteFile(dataFile, data, 0600); err != nil {
			t.Fatal(err)
		}
		outDir := filepath.Join(dir, "out")
		if err := os.Mkdir(outDir, 0700); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(os.Args[0], "-test.run=^TestCheckedProgramSubprocessHelper$")
		cmd.Env = append(os.Environ(),
			"QIU_CHECKED_HELPER=1",
			"QIU_CHECKED_DATA="+dataFile,
			"QIU_CHECKED_PATH="+sourcePath,
			"QIU_CHECKED_OUT="+outDir,
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("subprocess failed: %v\n%s", err, out)
		}
		gotIR, err := os.ReadFile(filepath.Join(outDir, "ir"))
		if err != nil {
			t.Fatal(err)
		}
		gotC, err := os.ReadFile(filepath.Join(outDir, "c"))
		if err != nil {
			t.Fatal(err)
		}
		gotData, err := os.ReadFile(filepath.Join(outDir, "encoded"))
		if err != nil {
			t.Fatal(err)
		}
		if string(gotIR) != wantPIR || string(gotC) != wantPC {
			t.Fatal("subprocess restored output differs")
		}
		if !slices.Equal(gotData, data) {
			t.Fatal("subprocess re-encoding differs")
		}
	})
}

func TestCheckedProgramSubprocessHelper(t *testing.T) {
	if os.Getenv("QIU_CHECKED_HELPER") != "1" {
		t.Skip("subprocess helper")
	}
	dataFile := os.Getenv("QIU_CHECKED_DATA")
	path := os.Getenv("QIU_CHECKED_PATH")
	outDir := os.Getenv("QIU_CHECKED_OUT")
	data, err := os.ReadFile(dataFile)
	if err != nil {
		t.Fatal(err)
	}
	srcBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	p, err := RestoreCheckedProgram(data, path, string(srcBytes), DefaultBuildContext(), DefaultGlobalResources())
	if err != nil {
		t.Fatal(err)
	}
	ir, err := p.IR()
	if err != nil {
		t.Fatal(err)
	}
	c, err := p.C()
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := p.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outDir, "ir"), []byte(ir), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outDir, "c"), []byte(c), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outDir, "encoded"), encoded, 0600); err != nil {
		t.Fatal(err)
	}
}
