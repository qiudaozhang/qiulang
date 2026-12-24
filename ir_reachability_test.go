package main

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"text/scanner"
)

func reachableC(t *testing.T, src string) string {
	t.Helper()
	c, err := translate("reach.qiu", src, outputC)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func hasProto(c, sym string) bool {
	re := regexp.MustCompile(`(?m)^static [^\n;]*\b` + regexp.QuoteMeta(sym) + `\([^\n;]*\);$`)
	return re.MatchString(c)
}

func hasDef(c, sym string) bool {
	re := regexp.MustCompile(`(?m)^static [^\n;]*\b` + regexp.QuoteMeta(sym) + `\([^\n;]*\) \{$`)
	return re.MatchString(c)
}

func countDefs(c, sym string) int {
	re := regexp.MustCompile(`(?m)^static [^\n;]*\b` + regexp.QuoteMeta(sym) + `\([^\n;]*\) \{$`)
	return len(re.FindAllString(c, -1))
}

func hasUse(c, sym string) bool {
	re := regexp.MustCompile(`\b` + regexp.QuoteMeta(sym) + `\(`)
	return re.MatchString(c)
}

func irNames(dump string) []string {
	var names []string
	for _, line := range strings.Split(dump, "\n") {
		if !strings.HasPrefix(line, "func ") {
			continue
		}
		rest := strings.TrimPrefix(line, "func ")
		if i := strings.IndexByte(rest, '('); i >= 0 {
			names = append(names, rest[:i])
		}
	}
	return names
}

func definedQiu(c, dump string) []string {
	var names []string
	for _, name := range irNames(dump) {
		if hasDef(c, functionName(name)) {
			names = append(names, name)
		}
	}
	return names
}

func requireIRNames(t *testing.T, dump string, want ...string) {
	t.Helper()
	got := map[string]bool{}
	for _, name := range irNames(dump) {
		got[name] = true
	}
	for _, name := range want {
		if !got[name] {
			t.Fatalf("missing IR function %q in %s", name, dump)
		}
	}
}

func TestIRReachabilityGraph(t *testing.T) {
	pos := scanner.Position{Filename: "graph.qiu", Line: 1, Column: 1}
	tok := func(name string) token { return token{text: name, pos: pos} }
	mkDecl := func(name string, start int) *decl {
		return &decl{name: tok(name), ret: tok("void"), start: start}
	}
	mkBody := func(name string, callees ...string) *functionIR {
		f := &functionIR{decl: mkDecl(name, 1)}
		for _, callee := range callees {
			f.code = append(f.code, instruction{pos: pos, op: "call", callee: callee})
		}
		return f
	}
	type testCase struct {
		name      string
		entry     string
		funcs     map[string]*decl
		bodies    map[string]*functionIR
		callbacks map[string][]string
		want      []string
		errHas    []string
	}
	mkCase := func(name string, funcs map[string]*decl, bodies map[string]*functionIR, callbacks map[string][]string, want []string, errHas ...string) testCase {
		return testCase{name: name, entry: "main", funcs: funcs, bodies: bodies, callbacks: callbacks, want: want, errHas: errHas}
	}
	cases := []testCase{
		mkCase("no calls", map[string]*decl{"main": mkDecl("main", 1)}, map[string]*functionIR{"main": mkBody("main")}, nil, []string{"main"}),
		mkCase("duplicate self join and unreachable cycle",
			map[string]*decl{"main": mkDecl("main", 1), "a": mkDecl("a", 1), "b": mkDecl("b", 1), "c": mkDecl("c", 1), "d": mkDecl("d", 1), "e": mkDecl("e", 1)},
			map[string]*functionIR{
				"main": mkBody("main", "a", "a", "b"),
				"a":    mkBody("a", "c"),
				"b":    mkBody("b", "c"),
				"c":    mkBody("c", "c"),
				"d":    mkBody("d", "e"),
				"e":    mkBody("e", "d"),
			}, nil, []string{"main", "a", "b", "c"}),
		mkCase("native callback closure",
			map[string]*decl{"main": mkDecl("main", 1), "native": mkDecl("native", nativeBody), "callback": mkDecl("callback", 1), "dep": mkDecl("dep", 1)},
			map[string]*functionIR{"main": mkBody("main", "native"), "callback": mkBody("callback", "dep"), "dep": mkBody("dep")},
			map[string][]string{"native": {"callback"}}, []string{"main", "native", "callback", "dep"}),
		mkCase("missing call declaration",
			map[string]*decl{"main": mkDecl("main", 1)},
			map[string]*functionIR{"main": mkBody("main", "ghost")}, nil, nil, "main", "ghost"),
		mkCase("missing function body",
			map[string]*decl{"main": mkDecl("main", 1), "missingBody": mkDecl("missingBody", 1)},
			map[string]*functionIR{"main": mkBody("main", "missingBody")}, nil, nil, "missingBody", "IR"),
		mkCase("missing callback declaration",
			map[string]*decl{"main": mkDecl("main", 1), "native": mkDecl("native", nativeBody)},
			map[string]*functionIR{"main": mkBody("main", "native")},
			map[string][]string{"native": {"ghostCallback"}}, nil, "native", "ghostCallback"),
		mkCase("callback missing body",
			map[string]*decl{"main": mkDecl("main", 1), "native": mkDecl("native", nativeBody), "callback": mkDecl("callback", 1)},
			map[string]*functionIR{"main": mkBody("main", "native")},
			map[string][]string{"native": {"callback"}}, nil, "native", "callback", "IR"),
		mkCase("callback target native",
			map[string]*decl{"main": mkDecl("main", 1), "native": mkDecl("native", nativeBody), "other": mkDecl("other", nativeBody)},
			map[string]*functionIR{"main": mkBody("main", "native")},
			map[string][]string{"native": {"other"}}, nil, "native", "other", "不是秋浪函数"),
		mkCase("callback target class",
			map[string]*decl{"main": mkDecl("main", 1), "native": mkDecl("native", nativeBody), "cls": mkDecl("cls", 0)},
			map[string]*functionIR{"main": mkBody("main", "native")},
			map[string][]string{"native": {"cls"}}, nil, "native", "cls", "不是秋浪函数"),
		mkCase("callback source not native",
			map[string]*decl{"main": mkDecl("main", 1), "fake": mkDecl("fake", 1), "dep": mkDecl("dep", 1)},
			map[string]*functionIR{"main": mkBody("main", "fake"), "fake": mkBody("fake"), "dep": mkBody("dep")},
			map[string][]string{"fake": {"dep"}}, nil, "fake", "不是原生声明"),
		mkCase("native node with body",
			map[string]*decl{"main": mkDecl("main", 1), "native": mkDecl("native", nativeBody)},
			map[string]*functionIR{"main": mkBody("main", "native"), "native": mkBody("native")}, nil, nil, "native", "不应具有 IR 函数体"),
		mkCase("missing entry",
			map[string]*decl{}, map[string]*functionIR{}, nil, nil, "main", "缺少声明"),
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := reachableIR(tc.entry, tc.funcs, tc.bodies, tc.callbacks)
			if len(tc.errHas) > 0 {
				if err == nil {
					t.Fatalf("accepted invalid graph: %v", got)
				}
				for _, part := range tc.errHas {
					if !strings.Contains(err.Error(), part) {
						t.Fatalf("error %q does not mention %q", err, part)
					}
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("got %v want %v", got, tc.want)
			}
			for _, name := range tc.want {
				if !got[name] {
					t.Fatalf("missing %s in %v", name, got)
				}
			}
		})
	}
}

// R01: an uncalled ordinary function stays in IR but has no C prototype or definition.
func TestIRReachabilityUnusedFunction(t *testing.T) {
	src := `int used(int x) { return x + 1; }
int unused(int x) { return x * 2; }
void main() { println(used(41)); }`
	ir, err := translate("reach.qiu", src, outputIR)
	if err != nil {
		t.Fatal(err)
	}
	requireIRNames(t, ir, "used", "unused", "main")
	c := reachableC(t, src)
	for _, name := range []string{"used", "main"} {
		sym := functionName(name)
		if !hasProto(c, sym) || !hasDef(c, sym) {
			t.Fatalf("missing reachable function %s", sym)
		}
	}
	if hasUse(c, functionName("unused")) || hasProto(c, functionName("unused")) || hasDef(c, functionName("unused")) {
		t.Fatal("unreachable function leaked into C")
	}
	runCollection(t, collectionBinary(t, src), "42\n", "", -1)
}

func TestIRReachabilityTransitiveAndForwardCalls(t *testing.T) {
	src := `void main() { println(a(20)); }
int a(int x) { return b(x) + c(x); }
int b(int x) { return c(x) + 1; }
int c(int x) { return x * 2; }`
	ir, err := translate("reach.qiu", src, outputIR)
	if err != nil {
		t.Fatal(err)
	}
	requireIRNames(t, ir, "main", "a", "b", "c")
	c := reachableC(t, src)
	for _, name := range []string{"main", "a", "b", "c"} {
		sym := functionName(name)
		if !hasProto(c, sym) || !hasDef(c, sym) {
			t.Fatalf("missing transitive function %s", sym)
		}
	}
	if strings.Index(c, hasProtoPattern("a")) < 0 {
		t.Fatal("missing prototype for forward call")
	}
	runCollection(t, collectionBinary(t, src), "81\n", "", -1)
}

func hasProtoPattern(name string) string {
	return "static q_int " + functionName(name) + "(q_int v_x);"
}

// R03: multiple callers and duplicate calls share one prototype and definition.
func TestIRReachabilitySharedTarget(t *testing.T) {
	src := `int target(int x) { return x + 1; }
int other(int x) { return target(x) + target(x); }
void main() { println(target(1) + other(2)); }`
	c := reachableC(t, src)
	sym := functionName("target")
	if got := countDefs(c, sym); got != 1 {
		t.Fatalf("target definitions=%d", got)
	}
	protos := regexp.MustCompile(`(?m)^static [^\n;]*\b`+regexp.QuoteMeta(sym)+`\([^\n;]*\);$`).FindAllString(c, -1)
	if len(protos) != 1 {
		t.Fatalf("target prototypes=%d", len(protos))
	}
	runCollection(t, collectionBinary(t, src), "8\n", "", -1)
}

// R04 and R05: direct and mutual recursion are retained and terminate.
func TestIRReachabilityRecursion(t *testing.T) {
	fact := `int fact(int n) { if (n <= 1) { return 1; } return n * fact(n - 1); }
void main() { println(fact(6)); }`
	cf := reachableC(t, fact)
	if !hasProto(cf, functionName("fact")) || countDefs(cf, functionName("fact")) != 1 {
		t.Fatal("bad direct recursion symbols")
	}
	runCollection(t, collectionBinary(t, fact), "720\n", "", -1)

	mutual := `bool even(int n) { if (n == 0) { return true; } return odd(n - 1); }
bool odd(int n) { if (n == 0) { return false; } return even(n - 1); }
void main() { println(even(10)); println(odd(9)); }`
	cm := reachableC(t, mutual)
	for _, name := range []string{"even", "odd"} {
		if !hasProto(cm, functionName(name)) || !hasDef(cm, functionName(name)) {
			t.Fatalf("missing mutual recursion function %s", name)
		}
	}
	runCollection(t, collectionBinary(t, mutual), "true\ntrue\n", "", -1)
}

// R06: an unreachable recursive cycle is removed and analysis terminates.
func TestIRReachabilityUnreachableCycle(t *testing.T) {
	src := `int a(int x) { return b(x); }
int b(int x) { return a(x); }
void main() { println(1); }`
	ir, err := translate("reach.qiu", src, outputIR)
	if err != nil {
		t.Fatal(err)
	}
	requireIRNames(t, ir, "a", "b", "main")
	c := reachableC(t, src)
	for _, name := range []string{"a", "b"} {
		sym := functionName(name)
		if hasProto(c, sym) || hasDef(c, sym) || hasUse(c, sym) {
			t.Fatalf("unreachable cycle function %s leaked into C", sym)
		}
	}
	runCollection(t, collectionBinary(t, src), "1\n", "", -1)
}

// R07: generic instances are pruned by their full internal names.
func TestIRReachabilityGenericInstances(t *testing.T) {
	src := `T id<T>(T x) { return x; }
String unused() { return id("dead"); }
void main() { println(id(42)); }`
	ir, err := translate("reach.qiu", src, outputIR)
	if err != nil {
		t.Fatal(err)
	}
	requireIRNames(t, ir, "id<int>", "id<String>", "unused", "main")
	c := reachableC(t, src)
	if !hasDef(c, functionName("id<int>")) || !hasProto(c, functionName("id<int>")) {
		t.Fatal("missing reachable generic instance")
	}
	if hasUse(c, functionName("id<String>")) || hasProto(c, functionName("id<String>")) || hasDef(c, functionName("id<String>")) {
		t.Fatal("unreachable generic instance leaked into C")
	}
	runCollection(t, collectionBinary(t, src), "42\n", "", -1)

	both := `T id<T>(T x) { return x; }
String dead() { return id("dead"); }
void main() { println(id(42)); println(id(true)); }`
	cb := reachableC(t, both)
	for _, name := range []string{"id<int>", "id<bool>"} {
		if !hasDef(cb, functionName(name)) {
			t.Fatalf("missing reachable instance %s", name)
		}
	}
	if hasUse(cb, functionName("id<String>")) {
		t.Fatal("unexpected String instance")
	}
	runCollection(t, collectionBinary(t, both), "42\ntrue\n", "", -1)
}

// R08: dynamically appended generic instances and their dependencies stay complete.
func TestIRReachabilityNestedGenericInstances(t *testing.T) {
	src := `List<T> wrap<T>(T x) { List<T> a = [x]; return a; }
T first<T>(List<T> a) { return a[0]; }
T id<T>(T x) { return x; }
void unused() { println(id("dead")); }
void main() { println(first(wrap(id(42)))); }`
	ir, err := translate("reach.qiu", src, outputIR)
	if err != nil {
		t.Fatal(err)
	}
	requireIRNames(t, ir, "id<int>", "wrap<int>", "first<int>", "id<String>", "main", "@runtime_add<int>")
	c := reachableC(t, src)
	for _, name := range []string{"id<int>", "wrap<int>", "first<int>", "@runtime_add<int>", "main"} {
		sym := functionName(name)
		if !hasProto(c, sym) || !hasDef(c, sym) {
			t.Fatalf("missing nested generic dependency %s", name)
		}
	}
	if hasProto(c, functionName("id<String>")) || hasDef(c, functionName("id<String>")) {
		t.Fatal("unreachable generic instance leaked into C")
	}
	runCollection(t, collectionBinary(t, src), "42\n", "", -1)
}

// R09: list runtime instances used only by dead functions are removed.
func TestIRReachabilityUnusedListRuntime(t *testing.T) {
	src := `void dead() {
  List<String> a = ["x" + 1];
  a.add("y" + 2);
  println(a[0]);
}
void main() { println(1); }`
	ir, err := translate("reach.qiu", src, outputIR)
	if err != nil {
		t.Fatal(err)
	}
	var runtime []string
	for _, name := range irNames(ir) {
		if strings.HasPrefix(name, "@runtime_") {
			runtime = append(runtime, name)
		}
	}
	if len(runtime) == 0 {
		t.Fatalf("input did not generate List runtime instances: %s", ir)
	}
	c := reachableC(t, src)
	for _, name := range runtime {
		sym := functionName(name)
		if hasProto(c, sym) || hasDef(c, sym) || hasUse(c, sym) {
			t.Fatalf("unreachable List runtime %s leaked into C", name)
		}
	}
	runCollection(t, collectionBinary(t, src), "1\n", "", -1)
}

// R10: map runtime instances are pruned per type instance without touching reachable ones.
func TestIRReachabilityReachableMapRuntime(t *testing.T) {
	src := `void dead() {
  Map<String, int> m = {};
  m["dead"] = 1;
  println(m["dead"]);
}
void main() {
  Map<int, int> m = {};
  m[1] = 2;
  println(m[1]);
}`
	ir, err := translate("reach.qiu", src, outputIR)
	if err != nil {
		t.Fatal(err)
	}
	requireIRNames(t, ir, "@runtime_put<String,int>", "@runtime_put<int,int>")
	c := reachableC(t, src)
	if !hasDef(c, functionName("@runtime_put<int,int>")) || !hasProto(c, functionName("@runtime_put<int,int>")) {
		t.Fatal("reachable map runtime instance was removed")
	}
	deadSym := functionName("@runtime_put<String,int>")
	if hasProto(c, deadSym) || hasDef(c, deadSym) || hasUse(c, deadSym) {
		t.Fatal("unreachable map runtime instance leaked into C")
	}
	runCollection(t, collectionBinary(t, src), "2\n", "", -1)
}

// R11: importing an unused standard module checks it in IR but emits no Qiu functions.
func TestIRReachabilityUnusedStdImport(t *testing.T) {
	src := `import std.strings;
import std.math;
import std.json;
void main() { println(42); }`
	ir, err := translate("reach.qiu", src, outputIR)
	if err != nil {
		t.Fatal(err)
	}
	requireIRNames(t, ir, "trim", "pow", "jsonValid", "main")
	c := reachableC(t, src)
	defs := definedQiu(c, ir)
	if len(defs) != 1 || defs[0] != "main" {
		t.Fatalf("emitted standard library functions: %v", defs)
	}
	runCollection(t, collectionBinary(t, src), "42\n", "", -1)
}

// R12: unused native modules and their callbacks are absent from C.
func TestIRReachabilityUnusedNativeModules(t *testing.T) {
	src := `import std.files;
import std.time;
void main() { println(42); }`
	c := reachableC(t, src)
	for _, forbidden := range []string{"internal_files_withFile", "internal_files_transfer", "internal_files_read", "internal_files_write", "fn_now", "#define OK"} {
		if strings.Contains(c, forbidden) {
			t.Fatalf("unused native module emitted %q", forbidden)
		}
	}
	runCollection(t, collectionBinary(t, src), "42\n", "", -1)
}

// R13: using only now() keeps the clock implementation and result macros.
func TestIRReachabilityTimeOnly(t *testing.T) {
	src := `import std.files;
import std.time;
void main() { println(now().ok); }`
	ir, err := translate("reach.qiu", src, outputIR)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ir, "native now") || !strings.Contains(ir, "native @files_withFile") {
		t.Fatalf("missing native declarations in IR: %s", ir)
	}
	c := reachableC(t, src)
	for _, want := range []string{"fn_now", "#define OK", "#define ERR", "#define TEXT"} {
		if !strings.Contains(c, want) {
			t.Fatalf("missing clock dependency %q", want)
		}
	}
	for _, forbidden := range []string{"internal_files_withFile", "internal_files_transfer", "internal_files_read", "internal_files_write"} {
		if strings.Contains(c, forbidden) {
			t.Fatalf("file module leaked with time-only input: %q", forbidden)
		}
	}
	runCollection(t, collectionBinary(t, src), "true\n", "", -1)
}

// R14: reading a file retains the hidden native callback and its transitive dependencies.
func TestIRReachabilityFileCallback(t *testing.T) {
	path := t.TempDir() + "/input.txt"
	if err := os.WriteFile(path, []byte("秋浪😀"), 0600); err != nil {
		t.Fatal(err)
	}
	src := fmt.Sprintf(`import std.files;
void main() {
    Result<String> r = readFile(%q);
    println(r.ok);
    println(r.value);
}`, path)
	ir, err := translate("reach.qiu", src, outputIR)
	if err != nil {
		t.Fatal(err)
	}
	requireIRNames(t, ir, "main", "@files_run", "@files_transfer", "@files_load", "@files_valid")
	c := reachableC(t, src)
	for _, name := range []string{"@files_run", "@files_transfer", "@files_load", "@files_valid"} {
		sym := functionName(name)
		if !hasProto(c, sym) || !hasDef(c, sym) {
			t.Fatalf("missing callback dependency %s", name)
		}
	}
	for _, native := range []string{"internal_files_withFile", "internal_files_read", "internal_files_write"} {
		if !strings.Contains(c, native) {
			t.Fatalf("missing native implementation %s", native)
		}
	}
	if !strings.Contains(c, "internal_files_transfer((q_int)(intptr_t)&s,mode,text,result);") {
		t.Fatal("missing C callback edge")
	}
	runCollection(t, collectionBinary(t, src), "true\n秋浪😀\n", "", -1)
}

// R15: write and append keep contents correct and close handles on all paths.
func TestIRReachabilityFileWriteFaults(t *testing.T) {
	path := t.TempDir() + "/out.txt"
	src := fmt.Sprintf(`import std.files;
import std.time;
void main() {
  String p = %q;
  println(writeFile(p, "a秋" + 1).ok);
  println(appendFile(p, "b😀" + 2).ok);
  println(readFile(p).value);
}`, path)
	ir, err := translate("reach.qiu", src, outputIR)
	if err != nil {
		t.Fatal(err)
	}
	requireIRNames(t, ir, "@files_transfer", "@files_run", "@files_load")
	if !strings.Contains(ir, "call @files_write") {
		t.Fatal("IR missing write native call")
	}
	c := reachableC(t, src)
	if !hasDef(c, functionName("@files_transfer")) || strings.Contains(c, "fn_now") {
		t.Fatal("bad file reachability result")
	}
	bin := collectionBinary(t, src)
	runCollection(t, bin, "true\ntrue\na秋1b😀2\n", "", -1)
	if got, err := os.ReadFile(path); err != nil || string(got) != "a秋1b😀2" {
		t.Fatalf("normal file content %q: %v", got, err)
	}
	t.Run("close fault", func(t *testing.T) {
		t.Setenv("QIU_IO_FAULT", "close")
		runCollection(t, bin, "false\nfalse\n\n", "", -1)
	})
	t.Run("fatal read fault", func(t *testing.T) {
		t.Setenv("QIU_IO_FAULT", "fatal")
		runCollection(t, bin, "true\ntrue\n", "injected read failure", -1)
	})
}

// R16: production translation rejects missing or wrong-category native callback
// dependencies, while the real callback closure remains the valid control.
func TestIRReachabilityNativeCallbackErrors(t *testing.T) {
	src := `import std.files;
void main() {
  Result<String> r = readFile("/nonexistent");
  println(r.ok);
}`
	original := nativeCallbacks["@files_withFile"]
	defer func() { nativeCallbacks["@files_withFile"] = original }()
	for _, tc := range []struct {
		targets []string
		want    []string
	}{
		{[]string{"@missing_callback"}, []string{"@files_withFile", "@missing_callback"}},
		{[]string{"@files_read"}, []string{"@files_withFile", "@files_read", "不是秋浪函数"}},
		{[]string{"@runtime_add<int>"}, []string{"@files_withFile", "@runtime_add<int>", "缺少声明"}},
	} {
		nativeCallbacks["@files_withFile"] = tc.targets
		_, err := translate("reach.qiu", src, outputC)
		if err == nil {
			t.Fatalf("accepted invalid callback targets %v", tc.targets)
		}
		for _, part := range tc.want {
			if !strings.Contains(err.Error(), part) {
				t.Fatalf("error %q does not mention %q", err, part)
			}
		}
	}
	// A non-native source carrying a callback dependency is also rejected.
	nativeCallbacks["readFile"] = []string{"@files_transfer"}
	defer delete(nativeCallbacks, "readFile")
	nativeCallbacks["@files_withFile"] = original
	_, err := translate("reach.qiu", src, outputC)
	if err == nil || !strings.Contains(err.Error(), "readFile") || !strings.Contains(err.Error(), "@files_transfer") || !strings.Contains(err.Error(), "不是原生声明") {
		t.Fatalf("unexpected callback source error: %v", err)
	}
	// Restoring the real table produces a valid translation.
	nativeCallbacks["@files_withFile"] = original
	delete(nativeCallbacks, "readFile")
	if _, err := translate("reach.qiu", src, outputC); err != nil {
		t.Fatalf("valid callback control failed: %v", err)
	}
}

// R17: diagnostics in unreachable functions keep the baseline message and location.
func TestIRReachabilityUnreachableTypeError(t *testing.T) {
	_, err := compile("bad.qiu", "int unused() { return \"invalid\"; }\nvoid main() { println(42); }")
	if err == nil || err.Error() != "bad.qiu:1:16: 需要 int，得到 String" {
		t.Fatalf("unexpected diagnostic: %v", err)
	}
}

// R18: unreachable borrow and shared errors are still diagnosed with baseline positions.
func TestIRReachabilityUnreachableBorrowAndSharedErrors(t *testing.T) {
	_, err := compile("bad.qiu", "class P {int x;}\nvoid unused(P p){ p.x=1; }\nvoid main(){ println(42); }")
	if err == nil || err.Error() != "bad.qiu:2:19: p 是只读借用或共享对象" {
		t.Fatalf("unexpected borrow diagnostic: %v", err)
	}
	_, err = compile("bad.qiu", "void unused(){ shared int a=2; }\nvoid main(){ println(42); }")
	if err == nil || err.Error() != "bad.qiu:1:23: shared 只支持类类型" {
		t.Fatalf("unexpected shared diagnostic: %v", err)
	}
}

// R19: generic errors from unreachable calls are kept, while uninstantiated templates are not expanded.
func TestIRReachabilityUnreachableGenericError(t *testing.T) {
	_, err := compile("bad.qiu", "T pick<T>(T a,T b){return a;}\nint unused(){ return pick(1,true); }\nvoid main(){ println(42); }")
	if err == nil || err.Error() != "bad.qiu:2:29: 类型参数 T 冲突，得到 int 和 bool" {
		t.Fatalf("unexpected generic diagnostic: %v", err)
	}
	_, err = compile("bad.qiu", "T id<T>(T x){ return \"bad\"; }\nvoid main(){ println(42); }")
	if err != nil {
		t.Fatalf("uninstantiated template was checked: %v", err)
	}
	_, err = compile("bad.qiu", "T id<T>(T x){ return \"bad\"; }\nint unused(){ return id(1); }\nvoid main(){ println(42); }")
	if err == nil || err.Error() != "bad.qiu:1:15: 需要 int，得到 String" {
		t.Fatalf("unexpected instantiated template diagnostic: %v", err)
	}
}

// R20: emit-ir keeps all verified functions, instances and imported native declarations.
func TestIRReachabilityEmitIRComplete(t *testing.T) {
	src := `import std.strings;
import std.files;
import std.time;
T id<T>(T x) { return x; }
String unused() { return id("dead"); }
void unused2() { println(toUpper("x")); }
void main() { println(id(42)); }`
	ir, err := translate("reach.qiu", src, outputIR)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"func unused(", "func unused2(", "func id<String>", "func id<int>", "func toUpper(", "native now", "native @files_withFile", "native @files_read", "native @files_write"} {
		if !strings.Contains(ir, want) {
			t.Fatalf("emit-ir missing %q", want)
		}
	}
	if strings.Contains(ir, "legacy ") {
		t.Fatal("emit-ir contains legacy fallback")
	}
	c := reachableC(t, src)
	defs := definedQiu(c, ir)
	if len(defs) != 2 || !((defs[0] == "main" && defs[1] == "id<int>") || (defs[0] == "id<int>" && defs[1] == "main")) {
		t.Fatalf("unexpected emitted Qiu definitions: %v", defs)
	}
	if strings.Contains(c, "internal_files_withFile") || strings.Contains(c, "fn_now") {
		t.Fatal("unused native module emitted in C")
	}
}

// R21: repeated generation of a complex program is byte-for-byte deterministic.
func TestIRReachabilityDeterministicOutput(t *testing.T) {
	src := `import std.strings;
import std.json;
import std.math;
import std.time;
import std.files;
class Box<T> { T value; }
T id<T>(T x) { return x; }
String build(String p) {
  List<String> a = split(toUpper(p), ",");
  Map<String, String> m = {"k": join(a, "|")};
  return jsonObject(m).value;
}
int dead(int n) { if (n <= 0) { return 0; } return dead(n - 1) + n; }
String unused(String p) {
  List<String> a = split(trim(p), ",");
  return jsonQuote(join(a, ":"));
}
void main() {
  println(build(" 秋,b "));
  println(id(formatTime(0).value));
  println(jsonValid(jsonQuote("秋")));
  println(readFile("/nonexistent/秋").ok);
}`
	ir, err := translate("reach.qiu", src, outputIR)
	if err != nil {
		t.Fatal(err)
	}
	requireIRNames(t, ir, "build", "unused", "dead", "id<String>", "split", "jsonObject", "formatTime")
	first, err := translate("reach.qiu", src, outputC)
	if err != nil {
		t.Fatal(err)
	}
	if hasDef(first, functionName("dead")) || hasDef(first, functionName("unused")) {
		t.Fatal("dead functions leaked into deterministic sample")
	}
	for i := 0; i < 25; i++ {
		next, err := translate("reach.qiu", src, outputC)
		if err != nil {
			t.Fatal(err)
		}
		if next != first {
			t.Fatalf("output changed on iteration %d", i+1)
		}
	}
}

// R22: legacy and pruned output match on deterministic success and failure paths.
func TestIRReachabilityDifferential(t *testing.T) {
	success := `import std.strings;
import std.json;
import std.time;
class Box<T> { T value; }
T id<T>(T x) { return x; }
String dead() { return id("dead") + toUpper("x"); }
void main() {
  List<String> a = ["b" + 2, "a" + 1];
  Map<String, String> m = {"k": jsonQuote(join(a, ":"))};
  Box<Map<String, String>> b = Box(m);
  shared Box<Map<String, String>> s = b;
  String doc = jsonObject(s.value).value;
  println(jsonDecodeString(jsonGet(doc, "k").value).value);
  println(formatTime(0).value);
  println(id(trim(" 秋 ")));
}`
	const wantSuccess = "b2:a1\n1970-01-01T00:00:00Z\n秋\n"
	lo, le, lc := runNativeDifferential(t, success, legacyC)
	ro, re, rc := runNativeDifferential(t, success, outputC)
	if lc != 0 || rc != 0 || lo != wantSuccess || ro != wantSuccess {
		t.Fatalf("legacy=%q/%d pruned=%q/%d want %q", lo, lc, ro, rc, wantSuccess)
	}
	if le != re || !strings.Contains(re, "live=0 ") {
		t.Fatalf("legacy stderr=%q pruned stderr=%q", le, re)
	}

	failure := `class Box<T> { T value; }
String fail(int n) {
  List<String> a = ["x" + 1];
  Box<List<String>> b = Box(a);
  shared Box<List<String>> s = b;
  if (n > 0) { return s.value[n + 1]; }
  return "";
}
void unused() { fail(0); }
void main() { println(fail(1)); }`
	lo, le, lc = runNativeDifferential(t, failure, legacyC)
	ro, re, rc = runNativeDifferential(t, failure, outputC)
	if lc != 1 || rc != 1 || lo != ro {
		t.Fatalf("legacy=%q/%d pruned=%q/%d", lo, lc, ro, rc)
	}
	if le != re || !strings.Contains(re, "line 6: array index out of bounds") {
		t.Fatalf("legacy stderr=%q pruned stderr=%q", le, re)
	}
}

// R23: shared values, managed objects and early returns clean up on every allocation failure.
func TestIRReachabilitySharedFailureCleanup(t *testing.T) {
	src := `class Box<T> { T value; }
String work(int n) {
  List<String> a = ["a" + 1, "b" + 2];
  Map<String, List<String>> m = {};
  m["k"] = a;
  shared Box<Map<String, List<String>>> s = Box(m);
  Box<Map<String, List<String>>> copy = s;
  if (n > 0) { return copy.value["k"][0] + "!"; }
  return copy.value["k"][1];
}
void unused() {
  List<int> dead = [1];
  println(dead[0]);
}
void main() {
  String first = work(1);
  String second = work(0);
  println(first);
  println(second);
}`
	ir, err := translate("reach.qiu", src, outputIR)
	if err != nil {
		t.Fatal(err)
	}
	requireIRNames(t, ir, "work", "unused", "main")
	c := reachableC(t, src)
	if hasDef(c, functionName("unused")) || hasDef(c, functionName("@runtime_add<int>")) {
		t.Fatal("unreachable list/runtime leaked into shared sample")
	}
	if !hasDef(c, functionName("@runtime_add<String>")) {
		t.Fatal("reachable list runtime was removed from shared sample")
	}
	bin := collectionBinary(t, src)
	n, _ := runCollection(t, bin, "a1!\nb2\n", "", -1)
	for limit := 0; limit < n; limit++ {
		got, _ := runCollection(t, bin, "", "out of memory", limit)
		if got != limit {
			t.Fatalf("limit=%d allocations=%d", limit, got)
		}
	}
}

// R24: an empty main generates, compiles and runs.
func TestIRReachabilityEmptyMain(t *testing.T) {
	src := `void main() {}`
	ir, err := translate("reach.qiu", src, outputIR)
	if err != nil {
		t.Fatal(err)
	}
	requireIRNames(t, ir, "main")
	c := reachableC(t, src)
	if !hasDef(c, functionName("main")) {
		t.Fatal("missing empty main")
	}
	runCollection(t, collectionBinary(t, src), "", "", -1)
}
