package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
)

func mustTranslateModules(t *testing.T, path, src string, mode outputMode) (string, *moduleSet) {
	t.Helper()
	out, modules, err := translateWithModules(path, src, mode)
	if err != nil {
		t.Fatal(err)
	}
	if modules == nil {
		t.Fatal("missing module information")
	}
	return out, modules
}

func moduleIDs(modules *moduleSet) []string {
	var ids []string
	for _, m := range modules.OrderedModules() {
		ids = append(ids, m.ID)
	}
	return ids
}

func assertModuleIDs(t *testing.T, modules *moduleSet, want ...string) {
	t.Helper()
	got := moduleIDs(modules)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("module order %v, want %v", got, want)
	}
}

func dependencyStrings(deps []moduleDependency) []string {
	var out []string
	for _, d := range deps {
		out = append(out, fmt.Sprintf("%s -> %s [%s]", d.From, d.To, d.Kind))
	}
	sort.Strings(out)
	return out
}

func assertDependencies(t *testing.T, modules *moduleSet, want ...string) {
	t.Helper()
	got := dependencyStrings(modules.AllDependencies())
	sort.Strings(want)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("dependencies:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	seen := map[moduleDependency]bool{}
	for _, d := range modules.AllDependencies() {
		if seen[d] {
			t.Fatalf("duplicate dependency %v", d)
		}
		seen[d] = true
	}
}

func declsNamed(modules *moduleSet, name string) []*decl {
	var out []*decl
	for d := range modules.decls {
		if d.name.text == name {
			out = append(out, d)
		}
	}
	return out
}

func assertDeclOwner(t *testing.T, modules *moduleSet, name, want string) *decl {
	t.Helper()
	ds := declsNamed(modules, name)
	if len(ds) != 1 {
		t.Fatalf("declaration %s found %d times, want 1", name, len(ds))
	}
	m := modules.ModuleOf(ds[0])
	if m == nil || m.ID != want {
		got := "<nil>"
		if m != nil {
			got = m.ID
		}
		t.Fatalf("declaration %s belongs to %s, want %s", name, got, want)
	}
	return ds[0]
}

func declOccurrences(modules *moduleSet, name string) int {
	total := 0
	for _, m := range modules.OrderedModules() {
		for _, d := range m.Decls {
			if d.name.text == name {
				total++
			}
		}
	}
	return total
}

func moduleState(modules *moduleSet) string {
	var b strings.Builder
	for _, m := range modules.OrderedModules() {
		fmt.Fprintf(&b, "M %s|%s|%s|%s|%s|%s|%d|%d\n",
			m.ID, m.Kind, m.Path, m.PrivatePrefix, m.HeaderPath, m.Source, m.TokenStart, m.TokenEnd)
		for _, d := range m.Decls {
			fmt.Fprintf(&b, "D %s|%s|%s|%d|%v\n", d.name.text, d.ret.text, func() string {
				var fields []string
				for _, f := range d.fields {
					fields = append(fields, fmt.Sprintf("%s:%s:%t", f.name.text, f.typ.text, f.mut))
				}
				return strings.Join(fields, ",")
			}(), d.start, d.params)
		}
	}
	for _, d := range modules.AllDependencies() {
		fmt.Fprintf(&b, "E %s|%s|%s\n", d.From, d.To, d.Kind)
	}
	return b.String()
}

func TestModuleEmptyEntry(t *testing.T) {
	src := `void main() {}`
	ir, modules := mustTranslateModules(t, "empty.qiu", src, outputIR)
	assertModuleIDs(t, modules, "main")
	assertDependencies(t, modules)
	main := modules.Module("main")
	if main == nil || main.Kind != moduleUser || main.Path != "empty.qiu" || main.Source != src {
		t.Fatalf("unexpected main module: %+v", main)
	}
	if main.PrivatePrefix != "" || main.HeaderPath != "" || main.Header != "" {
		t.Fatalf("unexpected main resources: %+v", main)
	}
	if main.TokenStart != 0 || main.TokenEnd != len(lex("empty.qiu", src))-1 {
		t.Fatalf("unexpected main token range: %d..%d", main.TokenStart, main.TokenEnd)
	}
	assertDeclOwner(t, modules, "main", "main")
	if strings.Contains(ir, "func ") == false {
		t.Fatal("missing IR")
	}
}

func TestModuleArraysHasNoImplicitErrorsOrRuntime(t *testing.T) {
	src := `import std.arrays;
void main() {}`
	_, modules := mustTranslateModules(t, "arrays.qiu", src, outputIR)
	assertModuleIDs(t, modules, "main", "std.arrays")
	assertDependencies(t, modules, "main -> std.arrays [import]")
	if modules.Module("std.errors") != nil || modules.Module("runtime.collections") != nil {
		t.Fatal("arrays loaded unrelated modules")
	}
	arrays := modules.Module("std.arrays")
	if arrays.Kind != moduleStandard || arrays.Path != "std/arrays.qiu" || arrays.PrivatePrefix != "@arrays" ||
		arrays.Source == "" || arrays.HeaderPath != "" || len(arrays.Decls) == 0 {
		t.Fatalf("unexpected std.arrays module: %+v", arrays)
	}
}

func TestModuleStandardImplicitErrors(t *testing.T) {
	for _, tc := range []struct {
		name    string
		modules []string
		edges   []string
		runtime bool
	}{
		{"strings", []string{"main", "std.errors", "std.strings", "runtime.collections"}, []string{
			"main -> std.strings [import]",
			"std.strings -> std.errors [std-source]",
			"std.strings -> runtime.collections [runtime-collections]",
		}, true},
		{"files", []string{"main", "std.errors", "std.files"}, []string{
			"main -> std.files [import]",
			"std.files -> std.errors [std-source]",
		}, false},
		{"json", []string{"main", "std.errors", "std.json", "runtime.collections"}, []string{
			"main -> std.json [import]",
			"std.json -> std.errors [std-source]",
			"std.json -> runtime.collections [runtime-collections]",
		}, true},
		{"time", []string{"main", "std.errors", "std.time"}, []string{
			"main -> std.time [import]",
			"std.time -> std.errors [std-source]",
			"std.time -> std.errors [native]",
		}, false},
		{"math", []string{"main", "std.errors", "std.math"}, []string{
			"main -> std.math [import]",
			"std.math -> std.errors [std-source]",
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := "import std." + tc.name + ";\nvoid main() {}"
			_, modules := mustTranslateModules(t, "implicit.qiu", src, outputIR)
			assertModuleIDs(t, modules, tc.modules...)
			assertDependencies(t, modules, tc.edges...)
			if (modules.Module("runtime.collections") != nil) != tc.runtime {
				t.Fatalf("runtime presence mismatch for %s", tc.name)
			}
			errors := modules.Module("std.errors")
			if errors.Kind != moduleStandard || errors.Path != "std/errors.qiu" || errors.Source == "" ||
				errors.HeaderPath != "std/errors.h" || errors.Header == "" || errors.PrivatePrefix != "@errors" {
				t.Fatalf("unexpected errors module: %+v", errors)
			}
			lib := modules.Module("std." + tc.name)
			if lib.Kind != moduleStandard || lib.Path != "std/"+tc.name+".qiu" || lib.Source == "" ||
				lib.PrivatePrefix != "@"+tc.name || len(lib.Decls) == 0 {
				t.Fatalf("unexpected std.%s module: %+v", tc.name, lib)
			}
			wantHeader := tc.name == "time" || tc.name == "files"
			if wantHeader && (lib.HeaderPath != "std/"+tc.name+".h" || lib.Header == "") {
				t.Fatalf("%s native header missing: %+v", tc.name, lib)
			}
			if !wantHeader && lib.HeaderPath != "" {
				t.Fatalf("unexpected native header for %s: %+v", tc.name, lib)
			}
		})
	}
}

func TestModuleReferenceAAndOrder(t *testing.T) {
	edges := []string{
		"main -> std.time [import]",
		"main -> std.files [import]",
		"main -> std.errors [import]",
		"std.time -> std.errors [std-source]",
		"std.time -> std.errors [native]",
		"std.files -> std.errors [std-source]",
	}
	for _, tc := range []struct {
		name    string
		src     string
		modules []string
	}{
		{"reference A", `import std.time;
import std.files;
import std.errors;
void main() { println(42); }`, []string{"main", "std.errors", "std.time", "std.files"}},
		{"reverse order", `import std.errors;
import std.files;
import std.time;
void main() { println(42); }`, []string{"main", "std.errors", "std.files", "std.time"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ir, modules := mustTranslateModules(t, "a.qiu", tc.src, outputIR)
			assertModuleIDs(t, modules, tc.modules...)
			assertDependencies(t, modules, edges...)
			if modules.Module("runtime.collections") != nil {
				t.Fatal("runtime.collections loaded for reference A")
			}
			for _, want := range []string{"native now", "native @files_withFile", "native @files_read", "native @files_write"} {
				if !strings.Contains(ir, want) {
					t.Fatalf("IR missing %q", want)
				}
			}
			c, cmods := mustTranslateModules(t, "a.qiu", tc.src, outputC)
			assertModuleIDs(t, cmods, tc.modules...)
			defs := definedQiu(c, ir)
			if len(defs) != 1 || defs[0] != "main" {
				t.Fatalf("emitted Qiu definitions: %v", defs)
			}
			for _, forbidden := range []string{"internal_files_withFile", "internal_files_transfer", "internal_files_read", "internal_files_write", "fn_now", "#define OK", "#define ERR", "#define TEXT"} {
				if strings.Contains(c, forbidden) {
					t.Fatalf("unused native output %q leaked", forbidden)
				}
			}
			runCollection(t, compileTestC(t, c), "42\n", "", -1)
		})
	}
}

func TestModuleDiagnosticsBaseline(t *testing.T) {
	for _, tc := range []struct {
		name, path, src, want string
	}{
		{"duplicate import", "bad.qiu", "import std.time;import std.time;void main(){}", "bad.qiu:1:28: 重复导入 std.time"},
		{"unknown library", "bad.qiu", "import std.missing;void main(){}", "bad.qiu:1:12: 未知标准库 std.missing"},
		{"duplicate standard declaration", "bad.qiu", "import std.strings;void trim(){}void main(){}", "std/strings.qiu:5:8: 重复定义 trim"},
		{"duplicate user declaration", "bad.qiu", "int f(){return 1;}void f(){}void main(){}", "bad.qiu:1:24: 重复定义 f"},
		{"user native declaration std path", "std/time.qiu", "void fake();void main(){}", "std/time.qiu:1:12: 需要 \"{\"，得到 \";\""},
		{"user native declaration runtime path", "runtime/collections.qiu", "void fake();void main(){}", "runtime/collections.qiu:1:12: 需要 \"{\"，得到 \";\""},
		{"private library name", "bad.qiu", "import std.strings;void main(){println(_space(32));}", "bad.qiu:1:40: 未知函数或类 _space"},
		{"private json name", "bad.qiu", "import std.json;void main(){println(_space(32));}", "bad.qiu:1:37: 未知函数或类 _space"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := translateWithModules(tc.path, tc.src, outputC)
			if err == nil || err.Error() != tc.want {
				t.Fatalf("got %v, want %s", err, tc.want)
			}
		})
	}
}

func TestModuleReferenceBCollectionsRuntime(t *testing.T) {
	src := `import std.strings;
import std.json;
void main() { println(42); }`
	ir, modules := mustTranslateModules(t, "b.qiu", src, outputIR)
	assertModuleIDs(t, modules, "main", "std.errors", "std.strings", "std.json", "runtime.collections")
	assertDependencies(t, modules,
		"main -> std.strings [import]",
		"main -> std.json [import]",
		"std.strings -> std.errors [std-source]",
		"std.json -> std.errors [std-source]",
		"std.strings -> runtime.collections [runtime-collections]",
		"std.json -> runtime.collections [runtime-collections]",
	)
	if len(modules.DirectDependencies("runtime.collections")) != 0 {
		t.Fatal("runtime.collections has outgoing dependencies")
	}
	rt := modules.Module("runtime.collections")
	if rt.Kind != moduleRuntime || rt.Path != "runtime/collections.qiu" || rt.PrivatePrefix != "@runtime" ||
		rt.Source != collectionSource || rt.HeaderPath != "" || rt.TokenEnd <= rt.TokenStart {
		t.Fatalf("unexpected runtime module: %+v", rt)
	}
	rtLoads := 0
	for _, m := range modules.OrderedModules() {
		if m.ID == "runtime.collections" {
			rtLoads++
		}
	}
	if rtLoads != 1 {
		t.Fatalf("runtime loaded %d times", rtLoads)
	}
	c, _ := mustTranslateModules(t, "b.qiu", src, outputC)
	defs := definedQiu(c, ir)
	if len(defs) != 1 || defs[0] != "main" {
		t.Fatalf("emitted Qiu definitions: %v", defs)
	}
	runCollection(t, compileTestC(t, c), "42\n", "", -1)
}

func TestModuleCollectionsEdgesDeduplicate(t *testing.T) {
	src := `import std.strings;
import std.json;
void main() {
  List<String> xs = split("a,b", ",");
  Map<String, List<String>> m = {"x": xs, "y": xs};
  println(m["x"].length + m["y"].length);
}`
	ir, modules := mustTranslateModules(t, "collections.qiu", src, outputIR)
	assertModuleIDs(t, modules, "main", "std.errors", "std.strings", "std.json", "runtime.collections")
	assertDependencies(t, modules,
		"main -> std.strings [import]",
		"main -> std.json [import]",
		"main -> runtime.collections [runtime-collections]",
		"std.strings -> std.errors [std-source]",
		"std.json -> std.errors [std-source]",
		"std.strings -> runtime.collections [runtime-collections]",
		"std.json -> runtime.collections [runtime-collections]",
	)
	mainRuntime := 0
	for _, d := range modules.DirectDependencies("main") {
		if d.To == "runtime.collections" {
			mainRuntime++
		}
	}
	if mainRuntime != 1 {
		t.Fatalf("main has %d runtime edges", mainRuntime)
	}
	if len(modules.DirectDependencies("runtime.collections")) != 0 {
		t.Fatal("runtime.collections self-loop exists")
	}
	if !strings.Contains(ir, "call @runtime_add<String>") {
		t.Fatal("expected List runtime specialization in full IR")
	}
	c, _ := mustTranslateModules(t, "collections.qiu", src, outputC)
	runCollection(t, compileTestC(t, c), "4\n", "", -1)
}

func TestModuleOwnershipReferenceC(t *testing.T) {
	src := `import std.errors;
T id<T>(T x) { return x; }
void main() {
    List<int> xs = [id(42)];
    Result<int> r = success(xs[0]);
    println(r.value);
}`
	_, modules := mustTranslateModules(t, "c.qiu", src, outputIR)
	assertModuleIDs(t, modules, "main", "std.errors", "runtime.collections")
	assertDependencies(t, modules,
		"main -> std.errors [import]",
		"main -> runtime.collections [runtime-collections]",
	)
	if len(modules.DirectDependencies("std.errors")) != 0 {
		t.Fatalf("std.errors has unexpected dependencies: %v", modules.DirectDependencies("std.errors"))
	}
	for name, want := range map[string]string{
		"id":                        "main",
		"id<int>":                   "main",
		"main":                      "main",
		"Result":                    "std.errors",
		"Result<int>":               "std.errors",
		"success":                   "std.errors",
		"success<int>":              "std.errors",
		"@runtime_add":              "runtime.collections",
		"@runtime_add<int>":         "runtime.collections",
		"@runtime_prepareList":      "runtime.collections",
		"@runtime_prepareList<int>": "runtime.collections",
	} {
		assertDeclOwner(t, modules, name, want)
	}
	for _, name := range []string{"id<int>", "Result<int>", "success<int>", "@runtime_add<int>", "@runtime_prepareList<int>"} {
		if n := declOccurrences(modules, name); n != 1 {
			t.Fatalf("instance %s recorded %d times", name, n)
		}
	}
	c, _ := mustTranslateModules(t, "c.qiu", src, outputC)
	runCollection(t, compileTestC(t, c), "42\n", "", -1)
}

func TestModuleNonGenericClassOwnership(t *testing.T) {
	src := `import std.files;
import std.json;
class P { int x; }
void main() {}`
	_, modules := mustTranslateModules(t, "classes.qiu", src, outputIR)
	for name, want := range map[string]string{
		"P":                "main",
		"@files_ReadState": "std.files",
		"@json_Reader":     "std.json",
	} {
		assertDeclOwner(t, modules, name, want)
		if n := declOccurrences(modules, name); n != 1 {
			t.Fatalf("%s recorded %d times in module declarations", name, n)
		}
	}

	// Ordinary class fields, nesting and generic class instances keep working.
	nested := `class Leaf { int value; }
class Node { Leaf leaf; int n; }
class Box<T> { T value; }
Node build(int n) { return Node(Leaf(n + 1), n); }
void main() {
  Node node = build(40);
  Box<Node> box = Box(node);
  println(box.value.leaf.value + box.value.n);
}`
	ir, mods := mustTranslateModules(t, "nested-class.qiu", nested, outputIR)
	for name, want := range map[string]string{
		"Leaf":      "main",
		"Node":      "main",
		"Box":       "main",
		"Box<Node>": "main",
		"build":     "main",
		"main":      "main",
	} {
		assertDeclOwner(t, mods, name, want)
		if n := declOccurrences(mods, name); n != 1 {
			t.Fatalf("%s recorded %d times", name, n)
		}
	}
	if !strings.Contains(ir, "func build(") || !strings.Contains(ir, "func main(") {
		t.Fatalf("missing IR functions: %s", ir)
	}
	c, _ := mustTranslateModules(t, "nested-class.qiu", nested, outputC)
	runCollection(t, compileTestC(t, c), "81\n", "", -1)

	// p.classes must keep the original non-generic declaration object.
	identitySrc := "class P { int x; }\nclass Q { P p; }\nvoid main() {}"
	p := &parser{ts: lex("identity.qiu", identitySrc), classes: map[string]*decl{}, funcs: map[string]*decl{}}
	p.startModules("identity.qiu", identitySrc)
	p.imports()
	p.collect()
	var originalP, originalQ *decl
	for _, d := range p.order {
		if d.name.text == "P" {
			originalP = d
		}
		if d.name.text == "Q" {
			originalQ = d
		}
	}
	p.defined = map[string]bool{}
	p.defining = map[string]bool{}
	p.managed = map[string]bool{"String": true}
	p.instances = map[string]*decl{}
	for _, d := range p.order {
		if d.start != 0 && d.ret.text != "void" {
			p.validatePattern(d.ret, d)
		}
		for _, b := range d.fields {
			p.validatePattern(b.typ, d)
		}
		if len(d.params) > 0 {
			continue
		}
		if d.start == 0 {
			p.valid(d.name)
		} else {
			p.declare(d)
		}
	}
	if originalP == nil || p.classes["P"] != originalP {
		t.Fatal("non-generic class P was replaced by a concrete copy")
	}
	if originalQ == nil || p.classes["Q"] != originalQ {
		t.Fatal("nested non-generic class Q was replaced by a concrete copy")
	}
}

func TestModuleNestedGenericOwnership(t *testing.T) {
	src := `import std.errors;
class Box<T> { T value; }
Box<T> wrap<T>(T x) { Box<T> b = Box(x); return b; }
T id<T>(T x) { return x; }
void main() {
  List<int> xs = [id(42)];
  Result<Box<int>> r = success(Box(id(xs[0])));
  Box<int> b = wrap(r.value.value);
  println(b.value);
}`
	_, modules := mustTranslateModules(t, "nested.qiu", src, outputIR)
	assertModuleIDs(t, modules, "main", "std.errors", "runtime.collections")
	for name, want := range map[string]string{
		"Box":               "main",
		"Box<int>":          "main",
		"wrap":              "main",
		"wrap<int>":         "main",
		"id":                "main",
		"id<int>":           "main",
		"Result":            "std.errors",
		"Result<Box<int>>":  "std.errors",
		"success":           "std.errors",
		"success<Box<int>>": "std.errors",
		"@runtime_add<int>": "runtime.collections",
	} {
		assertDeclOwner(t, modules, name, want)
		if n := declOccurrences(modules, name); n != 1 {
			t.Fatalf("declaration %s recorded %d times", name, n)
		}
	}
	c, _ := mustTranslateModules(t, "nested.qiu", src, outputC)
	runCollection(t, compileTestC(t, c), "42\n", "", -1)
}

func TestModulePathAndSourceSeparation(t *testing.T) {
	valid := `void main() { println(42); }`
	c, modules := mustTranslateModules(t, "std/time.qiu", valid, outputC)
	assertModuleIDs(t, modules, "main")
	assertDependencies(t, modules)
	main := modules.Module("main")
	if main.Kind != moduleUser || main.Path != "std/time.qiu" || main.Source != valid {
		t.Fatalf("user module path/source mismatch: %+v", main)
	}
	assertDeclOwner(t, modules, "main", "main")
	runCollection(t, compileTestC(t, c), "42\n", "", -1)

	c, modules = mustTranslateModules(t, "runtime/collections.qiu", `void main(){List<int> xs=[1];println(xs[0]);}`, outputC)
	assertModuleIDs(t, modules, "main", "runtime.collections")
	if modules.Module("main").Path != "runtime/collections.qiu" || modules.Module("main").Kind != moduleUser {
		t.Fatalf("user runtime path changed ownership: %+v", modules.Module("main"))
	}
	if modules.Module("runtime.collections").Path != "runtime/collections.qiu" ||
		modules.Module("runtime.collections").Kind != moduleRuntime {
		t.Fatalf("runtime module metadata wrong: %+v", modules.Module("runtime.collections"))
	}
	assertDeclOwner(t, modules, "main", "main")
	assertDeclOwner(t, modules, "@runtime_add", "runtime.collections")
	assertDeclOwner(t, modules, "@runtime_add<int>", "runtime.collections")
	runCollection(t, compileTestC(t, c), "1\n", "", -1)

	colliding := `import std.time;
int local(int x) { return x + 1; }
void main() { println(local(41)); }`
	c, modules = mustTranslateModules(t, "std/time.qiu", colliding, outputC)
	assertModuleIDs(t, modules, "main", "std.errors", "std.time")
	if modules.Module("main").Path != "std/time.qiu" || modules.Module("main").Kind != moduleUser {
		t.Fatalf("entry module metadata wrong: %+v", modules.Module("main"))
	}
	if modules.Module("std.time").Path != "std/time.qiu" || modules.Module("std.time").Kind != moduleStandard {
		t.Fatalf("std.time metadata wrong: %+v", modules.Module("std.time"))
	}
	assertDeclOwner(t, modules, "local", "main")
	assertDeclOwner(t, modules, "now", "std.time")
	assertDeclOwner(t, modules, "isLeapYear", "std.time")
	runCollection(t, compileTestC(t, c), "42\n", "", -1)

	_, _, err := translateWithModules("std/time.qiu", "void fake();void main(){}", outputC)
	if err == nil || err.Error() != "std/time.qiu:1:12: 需要 \"{\"，得到 \";\"" {
		t.Fatalf("unexpected fake native diagnostic with library path: %v", err)
	}
}

func TestModulePrivateSymbols(t *testing.T) {
	_, modules := mustTranslateModules(t, "private.qiu", `import std.json;
import std.strings;
void main() { println(42); }`, outputIR)
	assertDeclOwner(t, modules, "@json_space", "std.json")
	assertDeclOwner(t, modules, "@strings_space", "std.strings")
	if declOccurrences(modules, "@json_space") != 1 || declOccurrences(modules, "@strings_space") != 1 {
		t.Fatal("private symbol duplicated across modules")
	}
	jsonModule := modules.Module("std.json")
	stringsModule := modules.Module("std.strings")
	if jsonModule.PrivatePrefix != "@json" || stringsModule.PrivatePrefix != "@strings" {
		t.Fatalf("unexpected private prefixes: %q %q", jsonModule.PrivatePrefix, stringsModule.PrivatePrefix)
	}
	if jsonModule.Source == stringsModule.Source {
		t.Fatal("module sources unexpectedly identical")
	}
	// User code cannot spell or access private embedded names.
	_, _, err := translateWithModules("bad.qiu", "import std.json;void main(){println(_space(32));}", outputC)
	if err == nil || err.Error() != "bad.qiu:1:37: 未知函数或类 _space" {
		t.Fatalf("unexpected private access error: %v", err)
	}
}

func TestModuleNativeSelection(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "input.txt")
	if err := os.WriteFile(path, []byte("秋"), 0600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name      string
		src       string
		want      string
		hasNow    bool
		hasFiles  bool
		hasMacros bool
	}{
		{"only now", fmt.Sprintf(`import std.files;
import std.time;
void main() { println(now().ok); }`), "true\n", true, false, true},
		{"only files", fmt.Sprintf(`import std.files;
import std.time;
void main() { println(readFile(%q).value); }`, path), "秋\n", false, true, false},
		{"both", fmt.Sprintf(`import std.files;
import std.time;
void main() { println(now().ok); println(readFile(%q).ok); }`, path), "true\ntrue\n", true, true, true},
		{"neither", `import std.files;
import std.time;
void main() { println(42); }`, "42\n", false, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, modules := mustTranslateModules(t, "native.qiu", tc.src, outputC)
			assertModuleIDs(t, modules, "main", "std.errors", "std.files", "std.time")
			for _, want := range []struct {
				ok   bool
				text string
			}{
				{tc.hasNow, "fn_now"},
				{tc.hasFiles, "internal_files_withFile"},
				{tc.hasFiles, "internal_files_transfer"},
				{tc.hasFiles, "internal_files_read"},
				{tc.hasFiles, "internal_files_write"},
				{tc.hasFiles, "internal_files_transfer((q_int)(intptr_t)&s,mode,text,result);"},
				{tc.hasMacros, "#define OK"},
				{tc.hasMacros, "#define ERR"},
				{tc.hasMacros, "#define TEXT"},
			} {
				if strings.Contains(c, want.text) != want.ok {
					t.Fatalf("%s presence=%v want %v", want.text, !want.ok, want.ok)
				}
			}
			if tc.hasNow {
				macro := strings.Index(c, "#define OK")
				clock := strings.Index(c, "fn_now")
				if macro < 0 || clock < 0 || macro > clock {
					t.Fatalf("result macros must precede clock implementation: %d %d", macro, clock)
				}
			}
			if tc.hasFiles {
				if !hasProto(c, functionName("@files_transfer")) || !hasDef(c, functionName("@files_transfer")) {
					t.Fatal("file callback missing prototype or definition")
				}
			} else if strings.Contains(c, "internal_files_") {
				t.Fatal("file implementation leaked")
			}
			if !tc.hasMacros && strings.Contains(c, "#define ") {
				// Runtime/string headers define no result macros; catch any accidental errors.h output.
				for _, macro := range []string{"#define OK", "#define ERR", "#define TEXT"} {
					if strings.Contains(c, macro) {
						t.Fatalf("unexpected result macro %q", macro)
					}
				}
			}
			runCollection(t, compileTestC(t, c), tc.want, "", -1)
		})
	}
}

func TestModuleUnreachableDependenciesStayLoaded(t *testing.T) {
	src := `import std.strings;
void unused() {
  List<String> a = split("a,b", ",");
  println(toUpper(join(a, "|")));
}
void main() { println(42); }`
	ir, modules := mustTranslateModules(t, "unreachable.qiu", src, outputIR)
	assertModuleIDs(t, modules, "main", "std.errors", "std.strings", "runtime.collections")
	assertDependencies(t, modules,
		"main -> std.strings [import]",
		"main -> runtime.collections [runtime-collections]",
		"std.strings -> std.errors [std-source]",
		"std.strings -> runtime.collections [runtime-collections]",
	)
	requireIRNames(t, ir, "unused", "split", "join", "toUpper", "@runtime_add<String>")
	c, _ := mustTranslateModules(t, "unreachable.qiu", src, outputC)
	if defs := definedQiu(c, ir); len(defs) != 1 || defs[0] != "main" {
		t.Fatalf("C was not function-trimmed: %v", defs)
	}
	runCollection(t, compileTestC(t, c), "42\n", "", -1)
}

func TestModuleSequentialCompileIsolation(t *testing.T) {
	steps := []struct {
		name    string
		src     string
		modules []string
		edges   int
	}{
		{"empty", `void main() {}`, []string{"main"}, 0},
		{"list", `void main(){List<int> xs=[1];println(xs[0]);}`, []string{"main", "runtime.collections"}, 1},
		{"empty again", `void main() {}`, []string{"main"}, 0},
		{"strings json", `import std.strings;import std.json;void main(){println(42);}`, []string{"main", "std.errors", "std.strings", "std.json", "runtime.collections"}, 6},
		{"time files errors", `import std.time;import std.files;import std.errors;void main(){println(42);}`, []string{"main", "std.errors", "std.time", "std.files"}, 6},
		{"empty third", `void main() {}`, []string{"main"}, 0},
		{"time only", `import std.time;void main(){println(now().ok);}`, []string{"main", "std.errors", "std.time"}, 3},
		{"list again", `void main(){List<int> xs=[1];println(xs[0]);}`, []string{"main", "runtime.collections"}, 1},
		{"empty last", `void main() {}`, []string{"main"}, 0},
	}
	for round := 0; round < 2; round++ {
		for _, step := range steps {
			ir, modules := mustTranslateModules(t, "isolate.qiu", step.src, outputIR)
			assertModuleIDs(t, modules, step.modules...)
			if got := len(modules.AllDependencies()); got != step.edges {
				t.Fatalf("%s edges=%d want %d", step.name, got, step.edges)
			}
			if strings.Join(step.modules, ",") == "main" {
				if len(modules.Module("main").Decls) != 1 || strings.Contains(ir, "func trim") || strings.Contains(ir, "func @runtime_add") {
					t.Fatalf("%s leaked declarations: %s", step.name, ir)
				}
			}
			c, _ := mustTranslateModules(t, "isolate.qiu", step.src, outputC)
			if len(step.modules) == 1 && (strings.Contains(c, "internal_files_") || strings.Contains(c, "fn_now") || strings.Contains(c, "runtime_")) {
				t.Fatalf("%s leaked C output", step.name)
			}
		}
	}
}

func TestModuleDeterministicAndConcurrent(t *testing.T) {
	src := `import std.strings;
import std.json;
import std.math;
import std.time;
import std.files;
class Box<T> { T value; }
T id<T>(T x) { return x; }
String unused(String p) {
  List<String> a = split(toUpper(p), ",");
  Map<String, String> m = {"k": jsonQuote(join(a, "|"))};
  return jsonObject(m).value;
}
int dead(int n) { if (n <= 0) { return 0; } return dead(n - 1) + n; }
void main() {
  List<String> a = ["秋" + 1, "b" + 2];
  Map<String, List<String>> m = {"x": a};
  List<String> row = m["x"];
  println(id(trim(row[0])));
  println(formatTime(0).value);
  println(now().ok);
  println(readFile("/nonexistent/秋").ok);
}`
	firstIR, mods := mustTranslateModules(t, "det.qiu", src, outputIR)
	firstState := moduleState(mods)
	firstC, cmods := mustTranslateModules(t, "det.qiu", src, outputC)
	if cState := moduleState(cmods); cState != firstState {
		t.Fatal("module state differs between IR and C modes")
	}
	for i := 0; i < 20; i++ {
		ir, m := mustTranslateModules(t, "det.qiu", src, outputIR)
		if ir != firstIR || moduleState(m) != firstState {
			t.Fatalf("IR/module state changed on iteration %d", i+1)
		}
		c, m := mustTranslateModules(t, "det.qiu", src, outputC)
		if c != firstC || moduleState(m) != firstState {
			t.Fatalf("C/module state changed on iteration %d", i+1)
		}
	}

	type sample struct {
		path, src, ir, c, state string
	}
	samples := []sample{
		{path: "conc_empty.qiu", src: "void main() {}"},
		{path: "conc_coll.qiu", src: "import std.strings;import std.json;void main(){List<String> a=split(\"a,b\",\",\");println(a[0]);}"},
		{path: "conc_a.qiu", src: "import std.time;import std.files;import std.errors;void main(){println(42);}"},
		{path: "conc_c.qiu", src: "import std.errors;T id<T>(T x){return x;}void main(){List<int> xs=[id(42)];Result<int> r=success(xs[0]);println(r.value);}"},
	}
	for i := range samples {
		ir, mods := mustTranslateModules(t, samples[i].path, samples[i].src, outputIR)
		c, cmods := mustTranslateModules(t, samples[i].path, samples[i].src, outputC)
		if moduleState(mods) != moduleState(cmods) {
			t.Fatalf("sample %s module state differs by mode", samples[i].path)
		}
		samples[i].ir, samples[i].c, samples[i].state = ir, c, moduleState(mods)
	}
	const workers = 6
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for round := 0; round < 4; round++ {
				for i := range samples {
					s := samples[(worker+round+i)%len(samples)]
					ir, mods, err := translateWithModules(s.path, s.src, outputIR)
					if err != nil || ir != s.ir || moduleState(mods) != s.state {
						errs <- fmt.Errorf("worker %d round %d %s IR/module mismatch: %v", worker, round, s.path, err)
						return
					}
					c, mods, err := translateWithModules(s.path, s.src, outputC)
					if err != nil || c != s.c || moduleState(mods) != s.state {
						errs <- fmt.Errorf("worker %d round %d %s C/module mismatch: %v", worker, round, s.path, err)
						return
					}
				}
			}
		}(w)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}
