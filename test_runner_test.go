package main

import (
	"bufio"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func qiuTestExitCode(err error) int {
	if err == nil {
		return 0
	}
	var e interface{ ExitCode() int }
	if errors.As(err, &e) {
		return e.ExitCode()
	}
	return -1
}

func TestTestRunnerDiscovery(t *testing.T) {
	src := `import std.test;
void testing() {}
class testCase { int n; }
void test() {}
void testFirst() { expect(true, "ok"); }
void test_split() {}
void test解析() {}`
	tests, err := discoverQiuTests("suite.qiu", src)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"test", "testFirst", "test_split", "test解析"}
	if !slices.Equal(tests, want) {
		t.Fatalf("tests %v, want %v", tests, want)
	}

	for _, tc := range []struct{ name, src, want string }{
		{"missing std.test", "void testA(){}", "suite.qiu:1:1: 测试文件需要 import std.test;"},
		{"main", "import std.test; void main(){}", "测试文件不能定义 main()"},
		{"return type", "import std.test;\nint testBad(){return 1;}", "suite.qiu:2:5: 测试函数 testBad 必须是无参数、非泛型的 void 函数"},
		{"parameter", "import std.test;\nvoid testBad(int x){}", "suite.qiu:2:6: 测试函数 testBad 必须是无参数、非泛型的 void 函数"},
		{"generic", "import std.test;\nvoid testBad<T>(){}", "suite.qiu:2:6: 测试函数 testBad 必须是无参数、非泛型的 void 函数"},
		{"no tests", "import std.test;\nvoid helper(){}", "suite.qiu: 没有找到测试函数"},
	} {
		_, err := discoverQiuTests("suite.qiu", tc.src)
		if err == nil {
			t.Fatalf("%s: accepted invalid test file", tc.name)
		}
		if tc.name == "main" {
			if !strings.HasPrefix(err.Error(), "suite.qiu:1:23: ") || !strings.HasSuffix(err.Error(), tc.want) {
				t.Fatalf("%s: got %v, want suffix %q", tc.name, err, tc.want)
			}
			continue
		}
		if err.Error() != tc.want {
			t.Fatalf("%s: got %q, want %q", tc.name, err, tc.want)
		}
	}

	dir := t.TempDir()
	entry := writeModuleSource(t, dir, "main", "import local.suite;\nimport std.test;\nvoid testEntry() { expect(true, \"entry\"); }\n")
	writeModuleSource(t, dir, "suite", "import std.test;\nvoid testLocal() { expect(true, \"local\"); }\n")
	srcBytes, err := os.ReadFile(entry)
	if err != nil {
		t.Fatal(err)
	}
	tests, err = discoverQiuTests(entry, string(srcBytes))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"testEntry", "testLocal"}; !slices.Equal(tests, want) {
		t.Fatalf("multi-module tests %v, want %v", tests, want)
	}
}

func TestTestRunnerCLI(t *testing.T) {
	if _, ok := hostNativeTarget(); !ok {
		t.Skip("requires native host")
	}
	dir := t.TempDir()
	path := writeModuleSource(t, dir, "suite", `import std.test;
import std.strings;
void helper() { println("helper should not run"); }
void testArithmetic() {
    println("noise");
    expect(1 + 2 == 3, "addition");
    expectInt(7 * 6, 42, "multiplication");
    expectBool(1 < 2, true, "comparison");
}
void testStrings() {
    expectString(trim("  秋浪\t"), "秋浪", "trim");
    expectString(toUpper("abc"), "ABC", "upper");
    expectString(join(split("a,,b", ","), "|"), "a||b", "split");
}`)
	// On a native host, ql test must build without invoking CC or any tool on PATH.
	marker := filepath.Join(dir, "cc-called")
	fakeCC := filepath.Join(dir, "fake-cc")
	if err := os.WriteFile(fakeCC, []byte("#!/bin/sh\necho called > "+marker+"\nexit 99\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CC", fakeCC)
	t.Setenv("PATH", "")
	cache := filepath.Join(dir, "cache")
	want := "PASS testArithmetic\nPASS testStrings\n2 passed, 0 failed\n"
	for i := 0; i < 2; i++ {
		var status int
		out, stderr, _ := captureCLIOutput(t, func() error {
			status = runCLI([]string{"test", path, "--release", "--cache-dir", cache, "--cache-stats"})
			return nil
		})
		if status != 0 || out != want {
			t.Fatalf("run %d: status=%d out=%q stderr=%q", i, status, out, stderr)
		}
		wantCache := "cache exact=false "
		if i == 1 {
			wantCache = "cache exact=true reused=0 checked=0"
		}
		if !strings.Contains(stderr, wantCache) {
			t.Fatalf("run %d: cache stderr %q missing %q", i, stderr, wantCache)
		}
		if _, err := os.Stat(marker); err == nil {
			t.Fatal("ql test invoked CC on a native host")
		}
	}
	for _, args := range [][]string{
		{"test", path, "-o", filepath.Join(dir, "out")},
		{"test", path, "--target", "linux/amd64"},
		{"test", path, "--cache-stats"},
		{"test", path, "--", "value"},
		{"test", path, "--cache-dir"},
		{"test", path, "--cache-dir", ""},
	} {
		if err := cli(args); err == nil || err.Error() != usage {
			t.Fatalf("accepted invalid options %q: %v", args, err)
		}
	}
}

func TestTestRunnerFailures(t *testing.T) {
	src := `import std.test;
void testPass() { expect(true, "ok"); }
void testExpect() { expect(false, "plain failure"); }
void testInt() { expectInt(3, 5, "add"); }
void testBool() { expectBool(true, false, "flag"); }
void testString() { expectString("ab", "ac", "text"); }
void testFail() { fail("stop"); }
void testMultiple() {
    expectInt(1, 2, "first");
    expectBool(true, false, "second");
}`
	var out bytes.Buffer
	err := runQiuTests(filepath.Join(t.TempDir(), "suite.qiu"), src, testRunnerOptions{}, &out)
	if qiuTestExitCode(err) != 1 {
		t.Fatalf("exit code %d from %v", qiuTestExitCode(err), err)
	}
	want := `PASS testPass
FAIL testExpect
  plain failure
FAIL testInt
  add (expected 5, got 3)
FAIL testBool
  flag (expected false, got true)
FAIL testString
  text (expected "ac", got "ab")
FAIL testFail
  stop
FAIL testMultiple
  first (expected 2, got 1)
  second (expected false, got true)
1 passed, 6 failed
`
	if out.String() != want {
		t.Fatalf("output:\n%s\nwant:\n%s", out.String(), want)
	}

	dir := t.TempDir()
	path := writeModuleSource(t, dir, "fail", "import std.test;\nvoid testBad() { expect(false, \"boom\"); }\n")
	var status int
	cliOut, stderr, _ := captureCLIOutput(t, func() error {
		status = runCLI([]string{"test", path})
		return nil
	})
	if status != 1 || cliOut != "FAIL testBad\n  boom\n0 passed, 1 failed\n" || stderr != "" {
		t.Fatalf("status=%d out=%q stderr=%q", status, cliOut, stderr)
	}
}

func TestTestRunnerRuntimeFailure(t *testing.T) {
	src := `import std.test;
void testBefore() { expectInt(1, 1, "ok"); }
void testCrash() {
    println("before crash");
    int[] a = {1};
    println(a[2]);
}
void testAfter() { expect(true, "still runs"); }`
	var out bytes.Buffer
	err := runQiuTests(filepath.Join(t.TempDir(), "suite.qiu"), src, testRunnerOptions{}, &out)
	if qiuTestExitCode(err) != 1 {
		t.Fatalf("exit code %d from %v", qiuTestExitCode(err), err)
	}
	want := `PASS testBefore
FAIL testCrash
  before crash
  line 6: array index out of bounds
PASS testAfter
2 passed, 1 failed
`
	if out.String() != want {
		t.Fatalf("output:\n%s\nwant:\n%s", out.String(), want)
	}
}

func TestTestRunnerModules(t *testing.T) {
	dir := t.TempDir()
	entry := writeModuleSource(t, dir, "main", "import local.checks;\nimport std.test;\nvoid testEntry() { expect(true, \"entry\"); }\n")
	writeModuleSource(t, dir, "checks", `import std.test;
String _name() { return "秋浪"; }
void testLocal() {
    List<String> names = [_name() + 1];
    expectString(names[0], "秋浪1", "local module and collection");
}
`)
	srcBytes, err := os.ReadFile(entry)
	if err != nil {
		t.Fatal(err)
	}
	src := string(srcBytes)
	tests, err := discoverQiuTests(entry, src)
	if err != nil {
		t.Fatal(err)
	}
	harness := buildTestSource(src, tests)
	_, modules, err := translateWithModules(entry, harness, outputIR)
	if err != nil {
		t.Fatal(err)
	}
	assertModuleIDs(t, modules, "main", "local.checks", "std.args", "std.diagnostics", "std.test", "runtime.collections")
	assertDependencies(t, modules,
		"main -> local.checks [import]",
		"main -> std.test [import]",
		"local.checks -> std.test [import]",
		"local.checks -> runtime.collections [runtime-collections]",
		"std.args -> runtime.collections [runtime-collections]",
		"std.test -> std.args [std-source]",
		"std.test -> std.diagnostics [std-source]",
	)
	assertDeclOwner(t, modules, "expectString", "std.test")
	assertDeclOwner(t, modules, "argCount", "std.args")
	assertDeclOwner(t, modules, "reportError", "std.diagnostics")
	assertDeclOwner(t, modules, "testLocal", "local.checks")

	var out bytes.Buffer
	if err := runQiuTests(entry, src, testRunnerOptions{}, &out); err != nil {
		t.Fatal(err)
	}
	if want := "PASS testEntry\nPASS testLocal\n2 passed, 0 failed\n"; out.String() != want {
		t.Fatalf("output %q, want %q", out.String(), want)
	}
}

func TestTestRunnerSourcePositions(t *testing.T) {
	path := writeModuleSource(t, t.TempDir(), "bad", "import std.test;\nvoid testBad() {\n    int value = \"bad\";\n}")
	var status int
	out, stderr, _ := captureCLIOutput(t, func() error {
		status = runCLI([]string{"test", path})
		return nil
	})
	if status != 1 || out != "" || !strings.Contains(stderr, path+":3:") || !strings.Contains(stderr, "需要 int，得到 String") || !strings.Contains(stderr, " 3 |     int value = \"bad\";\n") {
		t.Fatalf("status=%d out=%q stderr=%q", status, out, stderr)
	}
}

func TestTestRunnerDifferential(t *testing.T) {
	if _, ok := hostNativeTarget(); !ok {
		t.Skip("requires native host")
	}
	src := `import std.test;
import std.strings;
void testPass() {
    List<String> parts = split("a,,b", ",");
    expectInt(parts.length, 3, "parts");
    expectString(trim(" 秋 "), "秋", "trim");
}
void testExpect() { expectInt(1 + 1, 3, "sum"); }
void testCrash() {
    byte[] b = new byte[2];
    b[3] = 1;
}`
	path := filepath.Join(t.TempDir(), "suite.qiu")
	var nativeOut, cOut bytes.Buffer
	nativeErr := runQiuTests(path, src, testRunnerOptions{}, &nativeOut)
	cErr := runQiuTests(path, src, testRunnerOptions{forceC: true}, &cOut)
	if qiuTestExitCode(nativeErr) != 1 || qiuTestExitCode(cErr) != 1 {
		t.Fatalf("native err=%v C err=%v", nativeErr, cErr)
	}
	if nativeOut.String() != cOut.String() {
		t.Fatalf("native output:\n%s\nC output:\n%s", nativeOut.String(), cOut.String())
	}
	want := `PASS testPass
FAIL testExpect
  sum (expected 3, got 2)
FAIL testCrash
  line 11: array index out of bounds
1 passed, 2 failed
`
	if nativeOut.String() != want {
		t.Fatalf("output:\n%s\nwant:\n%s", nativeOut.String(), want)
	}
}

func TestTestRunnerAssertions(t *testing.T) {
	src := `import std.test;
void main() {
    String tag = "x" + 1;
    expect(true, "ok");
    expectInt(2, 2, "int");
    expectBool(false, false, "bool");
    expectString(tag, "x1", "string");
    println("done");
}`
	runCollection(t, collectionBinary(t, src), "done\n", "", -1)
	bin := nativeCompile(t, src)
	out, stderr, code := nativeRun(t, bin)
	if out != "done\n" || stderr != "" || code != 0 {
		t.Fatalf("native out=%q stderr=%q code=%d", out, stderr, code)
	}
	if _, ok := hostNativeTarget(); !ok {
		t.Skip("requires native host for the failure check")
	}
	failing := `import std.test;
void main() {
    expectInt(1, 2, "id");
    println("after");
}`
	bin = nativeCompile(t, failing)
	out, stderr, code = nativeRun(t, bin)
	if out != "after\n" || stderr != "id (expected 2, got 1)\n" || code != 1 {
		t.Fatalf("native failure out=%q stderr=%q code=%d", out, stderr, code)
	}
}

func TestTestRunnerExample(t *testing.T) {
	var status int
	out, stderr, _ := captureCLIOutput(t, func() error {
		status = runCLI([]string{"test", "examples/tests/strings_test.qiu"})
		return nil
	})
	want := "PASS testTrim\nPASS testSplitJoin\nPASS testParseInt\n3 passed, 0 failed\n"
	if status != 0 || out != want || stderr != "" {
		t.Fatalf("status=%d out=%q stderr=%q", status, out, stderr)
	}
}

func TestTestRunnerLogFormatting(t *testing.T) {
	long := strings.Repeat("x", 8192)
	for _, input := range []string{"", "\n\n", "\nfirst\n\nlast\n\n", long, long + "\n" + long + "!\n"} {
		var got bytes.Buffer
		out := bufio.NewWriter(&got)
		wrote, err := writeTestLog(out, strings.NewReader(input))
		if err != nil {
			t.Fatal(err)
		}
		if err := out.Flush(); err != nil {
			t.Fatal(err)
		}
		want := strings.TrimRight(input, "\n")
		if want != "" {
			want = "  " + strings.ReplaceAll(want, "\n", "\n  ") + "\n"
		}
		if got.String() != want || wrote != (want != "") {
			t.Fatalf("input length %d: wrote=%v, got %d bytes, want %d", len(input), wrote, got.Len(), len(want))
		}
	}
}

func TestTestRunnerReportError(t *testing.T) {
	if err := executeQiuTests("", nil, errorReportWriter{}); err == nil {
		t.Fatal("expected report write failure")
	}
}

type errorReportWriter struct{}

func (errorReportWriter) Write([]byte) (int, error) {
	return 0, errors.New("report unavailable")
}
