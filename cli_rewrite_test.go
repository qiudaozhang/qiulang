package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

var (
	cliDumpOnce sync.Once
	cliDumpPath string
	cliDumpErr  error
)

// Build the Qiu CLI through the C transition backend for the same reason as
// the native and link differential harnesses: the combined Qiu frontend,
// codegen, linker and CLI exceed the Go bootstrap compiler's AArch64 ADR
// range. The generated objects/executables themselves are produced by Qiu.
func buildQiuCLI() (string, error) {
	dir, err := os.MkdirTemp("", "qiu-cli-")
	if err != nil {
		return "", err
	}
	bin := filepath.Join(dir, "ql-qiu")
	src, err := os.ReadFile("compiler/cli_dump.qiu")
	if err != nil {
		return "", err
	}
	c, err := translate("compiler/cli_dump.qiu", string(src), outputC)
	if err != nil {
		return "", err
	}
	cpath := filepath.Join(dir, "cli.c")
	if err := os.WriteFile(cpath, []byte(c), 0644); err != nil {
		return "", err
	}
	cc := os.Getenv("CC")
	if cc == "" {
		cc = "cc"
	}
	cmd := exec.Command(cc, "-O0", "-std=c11", "-o", bin, cpath)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("compile cli_dump C: %v\n%s", err, stderr.String())
	}
	return bin, nil
}

func qiuCLI(t *testing.T) string {
	t.Helper()
	cliDumpOnce.Do(func() {
		cliDumpPath, cliDumpErr = buildQiuCLI()
	})
	if cliDumpErr != nil {
		t.Fatal(cliDumpErr)
	}
	return cliDumpPath
}

type cliResult struct {
	out  string
	err  string
	code int
}

var cliChdirMu sync.Mutex

func runGoCLIIn(t *testing.T, dir string, args ...string) cliResult {
	t.Helper()
	cliChdirMu.Lock()
	defer cliChdirMu.Unlock()
	old, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := os.Chdir(old); err != nil {
			panic(err)
		}
	}()
	var code int
	out, stderr, _ := captureCLIOutput(t, func() error {
		code = runCLI(args)
		return nil
	})
	return cliResult{out: out, err: stderr, code: code}
}

func runQiuCLIIn(t *testing.T, bin, dir string, args ...string) cliResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	code := 0
	if err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			t.Fatalf("run qiu cli %v: %v (stderr=%q)", args, err, stderr.String())
		}
		code = exit.ExitCode()
	}
	return cliResult{out: stdout.String(), err: stderr.String(), code: code}
}

func compareCLI(t *testing.T, bin, dirGo, dirQiu string, args ...string) cliResult {
	t.Helper()
	want := runGoCLIIn(t, dirGo, args...)
	got := runQiuCLIIn(t, bin, dirQiu, args...)
	if got != want {
		t.Fatalf("CLI mismatch for %v\n Go: code=%d stdout=%q stderr=%q\nQiu: code=%d stdout=%q stderr=%q",
			args, want.code, want.out, want.err, got.code, got.out, got.err)
	}
	return got
}

func repoRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(wd, "std", "args.qiu")); err != nil {
		t.Fatal(err)
	}
	return wd
}

func newCLIWorkdir(t *testing.T) string {
	t.Helper()
	root := repoRoot(t)
	dir := t.TempDir()
	if err := os.Symlink(filepath.Join(root, "std"), filepath.Join(dir, "std")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "runtime"), filepath.Join(dir, "runtime")); err != nil {
		t.Fatal(err)
	}
	return dir
}

func writeBoth(t *testing.T, dirGo, dirQiu, name string, data []byte) {
	t.Helper()
	for _, dir := range []string{dirGo, dirQiu} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0644); err != nil {
			t.Fatal(err)
		}
	}
}

func writeBothText(t *testing.T, dirGo, dirQiu, name, src string) {
	t.Helper()
	writeBoth(t, dirGo, dirQiu, name, []byte(src))
}

func compareFiles(t *testing.T, dirGo, dirQiu string, names ...string) {
	t.Helper()
	for _, name := range names {
		a := filepath.Join(dirGo, name)
		b := filepath.Join(dirQiu, name)
		infoA, errA := os.Lstat(a)
		infoB, errB := os.Lstat(b)
		if (errA == nil) != (errB == nil) {
			t.Fatalf("file %s existence mismatch: Go=%v Qiu=%v", name, errA, errB)
		}
		if errA != nil {
			continue
		}
		if infoA.Mode() != infoB.Mode() {
			t.Fatalf("file %s mode mismatch: Go=%v Qiu=%v", name, infoA.Mode(), infoB.Mode())
		}
		dataA, err := os.ReadFile(a)
		if err != nil {
			t.Fatal(err)
		}
		dataB, err := os.ReadFile(b)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(dataA, dataB) {
			t.Fatalf("file %s bytes differ: len Go=%d Qiu=%d", name, len(dataA), len(dataB))
		}
	}
}

func TestCliRewriteUsageAndNotifications(t *testing.T) {
	bin := qiuCLI(t)
	dirGo, dirQiu := newCLIWorkdir(t), newCLIWorkdir(t)
	src := "void main(){println(1);}\n"
	writeBothText(t, dirGo, dirQiu, "prog.qiu", src)
	for _, args := range [][]string{
		{"--help"},
		{"-h"},
		{},
		{"check"},
		{"check", "hello.txt"},
		{"bad", "prog.qiu"},
		{"bad", "hello.txt"},
		{"check", "prog.qiu", "--release"},
		{"check", "prog.qiu", "--target", "linux/amd64"},
		{"build", "prog.qiu", "--target", "linux/amd64"},
		{"run", "prog.qiu", "-o", "out"},
		{"run", "prog.qiu", "unknown"},
		{"run", "prog.qiu", "--"},
		{"run", "prog.qiu", "--cache-stats"},
		{"run", "prog.qiu", "--cache-dir"},
		{"run", "prog.qiu", "--cache-dir", ""},
		{"run", "prog.qiu", "--cache-dir", "--", "x"},
		{"test", "prog.qiu", "--target", "linux/amd64"},
		{"test", "prog.qiu", "--", "value"},
		{"emit-exe", "prog.qiu", "--target", "linux/riscv64"},
		{"emit-obj", "prog.qiu", "--target", ""},
		{"emit-exe", "missing.qiu"},
		{"check", "missing.qiu"},
		{"cache"},
		{"cache", "clean"},
		{"cache", "store", "dir", "prog.txt"},
		{"cache", "bad", "dir", "prog.qiu"},
		{"cache", "clean", "dir", "extra"},
	} {
		compareCLI(t, bin, dirGo, dirQiu, args...)
	}
}

func TestCliRewriteDiagnostics(t *testing.T) {
	bin := qiuCLI(t)
	dirGo, dirQiu := newCLIWorkdir(t), newCLIWorkdir(t)
	writeBothText(t, dirGo, dirQiu, "tab.qiu", "void main(){\r\n\tint 中文 = 1; bad();\r\n}\n")
	writeBothText(t, dirGo, dirQiu, "type.qiu", "void main(){ int x = true; }\n")
	writeBothText(t, dirGo, dirQiu, "parse.qiu", "void main(){ println(\"ab);}\n")
	writeBothText(t, dirGo, dirQiu, "borrow.qiu", "class P{int n;} void f(mut P a,P b){} void main(){P x=P(1);f(x,x);}\n")
	writeBothText(t, dirGo, dirQiu, "unknown.qiu", "import std.missing; void main(){}\n")
	writeBothText(t, dirGo, dirQiu, "main.qiu", "import local.lib;\nvoid main(){}\nvoid f(){}\n")
	writeBothText(t, dirGo, dirQiu, "lib.qiu", "void f(){}\n")
	writeBothText(t, dirGo, dirQiu, "cycle.qiu", "import local.a;\nvoid main(){}\n")
	writeBothText(t, dirGo, dirQiu, "a.qiu", "import local.cycle;\n")
	writeBothText(t, dirGo, dirQiu, "localmissing.qiu", "import local.missing;\nvoid main(){}\n")
	writeBothText(t, dirGo, dirQiu, "privated.qiu", "import local.hid;void main(){_hidden();}")
	writeBothText(t, dirGo, dirQiu, "hid.qiu", "void _hidden(){}")
	writeBoth(t, dirGo, dirQiu, "utf8.qiu", []byte("void main(){\n  println(\"\xff\");\n}\n"))
	writeBoth(t, dirGo, dirQiu, "nul.qiu", []byte("void main(){\x00}\n"))
	writeBoth(t, dirGo, dirQiu, "comment.qiu", []byte("void main(){ /* unterminated"))
	writeBoth(t, dirGo, dirQiu, "long.qiu", []byte("void main(){"+strings.Repeat(" ", 300)+"bad();}\n"))
	for _, name := range []string{"tab.qiu", "type.qiu", "parse.qiu", "borrow.qiu", "unknown.qiu", "main.qiu",
		"cycle.qiu", "localmissing.qiu", "privated.qiu", "utf8.qiu", "nul.qiu", "comment.qiu", "long.qiu"} {
		for _, mode := range []string{"check", "emit-ir", "run"} {
			compareCLI(t, bin, dirGo, dirQiu, mode, name)
		}
	}
}

func TestCliRewriteBuildOutputs(t *testing.T) {
	bin := qiuCLI(t)
	dirGo, dirQiu := newCLIWorkdir(t), newCLIWorkdir(t)
	src := `import std.strings;
import std.args;
int add(int a, int b) { return a + b; }
void main() {
    println(add(20, 22));
    println(toUpper("qiu"));
    println(argCount());
}
`
	writeBothText(t, dirGo, dirQiu, "prog.qiu", src)
	compareCLI(t, bin, dirGo, dirQiu, "check", "prog.qiu")
	compareCLI(t, bin, dirGo, dirQiu, "emit-ir", "prog.qiu")
	compareCLI(t, bin, dirGo, dirQiu, "check", "prog.qiu", "--cache-dir", "cache")
	compareCLI(t, bin, dirGo, dirQiu, "emit-obj", "prog.qiu")
	compareFiles(t, dirGo, dirQiu, "prog.o")
	compareCLI(t, bin, dirGo, dirQiu, "emit-exe", "prog.qiu")
	compareFiles(t, dirGo, dirQiu, "prog")
	compareCLI(t, bin, dirGo, dirQiu, "build", "prog.qiu", "--release")
	compareFiles(t, dirGo, dirQiu, "prog")
	for _, target := range []string{"darwin/arm64", "linux/amd64", "linux/arm64"} {
		obj := strings.ReplaceAll(target, "/", "-") + ".o"
		exe := strings.ReplaceAll(target, "/", "-")
		compareCLI(t, bin, dirGo, dirQiu, "emit-obj", "prog.qiu", "--target", target, "-o", obj)
		compareCLI(t, bin, dirGo, dirQiu, "emit-exe", "prog.qiu", "--target", target, "-o", exe)
		compareFiles(t, dirGo, dirQiu, obj, exe)
	}
	// Default output uses the source basename in the current directory.
	writeBothText(t, dirGo, dirQiu, "sub/thing.qiu", "void main(){println(7);}\n")
	compareCLI(t, bin, dirGo, dirQiu, "emit-obj", "sub/thing.qiu")
	compareCLI(t, bin, dirGo, dirQiu, "emit-exe", "sub/thing.qiu")
	compareFiles(t, dirGo, dirQiu, "thing.o", "thing")
	compareCLI(t, bin, dirGo, dirQiu, "build", "sub/thing.qiu", "-o", "custom")
	compareFiles(t, dirGo, dirQiu, "custom")

	// Output policy: refuse source suffixes, wrong file kinds and symlinks.
	writeBothText(t, dirGo, dirQiu, "plain.txt", "keep")
	writeBothText(t, dirGo, dirQiu, "tool", "#!/bin/sh\nexit 0\n")
	for _, dir := range []string{dirGo, dirQiu} {
		os.Chmod(filepath.Join(dir, "tool"), 0755)
		os.Symlink("prog.qiu", filepath.Join(dir, "link"))
	}
	for _, args := range [][]string{
		{"emit-exe", "prog.qiu", "-o", "prog.qiu"},
		{"emit-obj", "prog.qiu", "-o", "upper.QIU"},
		{"emit-exe", "prog.qiu", "-o", "plain.txt"},
		{"emit-obj", "prog.qiu", "-o", "tool"},
		{"build", "prog.qiu", "-o", "plain.txt"},
		{"emit-obj", "prog.qiu", "-o", "link"},
		{"emit-exe", "prog.qiu", "-o", "link"},
		{"build", "prog.qiu", "-o", "link"},
		{"emit-exe", "prog.qiu", "-o", ""},
	} {
		compareCLI(t, bin, dirGo, dirQiu, args...)
	}
	compareFiles(t, dirGo, dirQiu, "plain.txt", "tool", "prog.qiu")
}

func TestCliRewriteRun(t *testing.T) {
	bin := qiuCLI(t)
	dirGo, dirQiu := newCLIWorkdir(t), newCLIWorkdir(t)
	writeBothText(t, dirGo, dirQiu, "args.qiu", `import std.args;
import std.strings;
void main() {
    println(argCount());
    List<String> xs = args();
    int i = 0;
    while (i < xs.size()) { println(xs[i]); i = i + 1; }
    println(toUpper("qiu"));
}
`)
	writeBothText(t, dirGo, dirQiu, "bounds.qiu", "void main(){int[] a={1};println(a[2]);}\n")
	writeBothText(t, dirGo, dirQiu, "argfail.qiu", "import std.args;void main(){println(arg(0));}\n")
	writeBothText(t, dirGo, dirQiu, "exit42.qiu", "import std.host;void main(){println(\"bye\");hostSetExit(42);}\n")
	writeBothText(t, dirGo, dirQiu, "diag.qiu", `import std.diagnostics;
import std.args;
void main(){
    if (argCount() > 0) {
        reportError(arg(0), 2, 5, "未知类型");
        reportError("lib", 3, 0, "缺少声明");
        reportError("", 0, 0, "编译失败");
    }
    println("done");
}
`)
	for _, args := range [][]string{
		{"run", "args.qiu"},
		{"run", "args.qiu", "--", "秋 浪", "", "--flag", "--", "--release"},
		{"run", "args.qiu", "--release", "--", "a\tb", "*", "$HOME"},
		{"run", "args.qiu", "--"},
		{"run", "bounds.qiu"},
		{"run", "argfail.qiu", "--"},
		{"run", "exit42.qiu"},
		{"run", "diag.qiu"},
		{"run", "diag.qiu", "--", "test.qiu"},
	} {
		compareCLI(t, bin, dirGo, dirQiu, args...)
	}
}

func TestCliRewriteTestRunner(t *testing.T) {
	bin := qiuCLI(t)
	dirGo, dirQiu := newCLIWorkdir(t), newCLIWorkdir(t)
	writeBothText(t, dirGo, dirQiu, "pass.qiu", `import std.test;
import std.strings;
void helper() { println("helper should not run"); }
void testing() {}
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
}
void test解析() { expect(true, "unicode name"); }
`)
	writeBothText(t, dirGo, dirQiu, "fail.qiu", `import std.test;
void testPass() { expect(true, "ok"); }
void testExpect() { expect(false, "plain failure"); }
void testInt() { expectInt(3, 5, "add"); }
void testBool() { expectBool(true, false, "flag"); }
void testString() { expectString("ab", "ac", "text"); }
void testFail() { fail("stop"); }
void testMultiple() {
    expectInt(1, 2, "first");
    expectBool(true, false, "second");
}
void testCrash() {
    println("before crash");
    int[] a = {1};
    println(a[2]);
}
void testAfter() { expect(true, "still runs"); }
`)
	writeBothText(t, dirGo, dirQiu, "logs.qiu", `import std.test;
void testBlank() {
    println("");
    println("");
    println("first");
    println("");
    println("last");
    println("");
    expect(false, "bad");
}
`)
	writeBothText(t, dirGo, dirQiu, "modmain.qiu", "import local.checks;\nimport std.test;\nvoid testEntry() { expect(true, \"entry\"); }\n")
	writeBothText(t, dirGo, dirQiu, "checks.qiu", `import std.test;
String _name() { return "秋浪"; }
void testLocal() {
    List<String> names = [_name() + 1];
    expectString(names[0], "秋浪1", "local module and collection");
}
`)
	writeBothText(t, dirGo, dirQiu, "exit42.qiu", "import std.test;\nimport std.host;\nvoid testExit() { println(\"stop\"); hostSetExit(42); }\n")
	writeBothText(t, dirGo, dirQiu, "notest.qiu", "void testA() {}\n")
	writeBothText(t, dirGo, dirQiu, "hasmain.qiu", "import std.test;\nvoid main() {}\n")
	writeBothText(t, dirGo, dirQiu, "badsig.qiu", "import std.test;\nint testBad() { return 1; }\n")
	writeBothText(t, dirGo, dirQiu, "badparam.qiu", "import std.test;\nvoid testBad(int x) {}\n")
	writeBothText(t, dirGo, dirQiu, "badgeneric.qiu", "import std.test;\nvoid testBad<T>() {}\n")
	writeBothText(t, dirGo, dirQiu, "none.qiu", "import std.test;\nvoid helper() {}\n")
	writeBothText(t, dirGo, dirQiu, "compileerr.qiu", "import std.test;\nvoid testBad() {\n    int value = \"bad\";\n}\n")
	writeBothText(t, dirGo, dirQiu, "syntaxerr.qiu", "import std.test;\nvoid testBad( {}\n")
	writeBothText(t, dirGo, dirQiu, "localmain.qiu", "import local.badmod;\nimport std.test;\nvoid testA() { expect(true, \"ok\"); }\n")
	writeBothText(t, dirGo, dirQiu, "badmod.qiu", "void main() {}\n")
	for _, args := range [][]string{
		{"test", "pass.qiu"},
		{"test", "pass.qiu", "--release"},
		{"test", "pass.qiu", "--cache-dir", "cache"},
		{"test", "fail.qiu"},
		{"test", "logs.qiu"},
		{"test", "modmain.qiu"},
		{"test", "exit42.qiu"},
		{"test", "notest.qiu"},
		{"test", "hasmain.qiu"},
		{"test", "badsig.qiu"},
		{"test", "badparam.qiu"},
		{"test", "badgeneric.qiu"},
		{"test", "none.qiu"},
		{"test", "compileerr.qiu"},
		{"test", "syntaxerr.qiu"},
		{"test", "localmain.qiu"},
		{"test", "missing.qiu"},
	} {
		compareCLI(t, bin, dirGo, dirQiu, args...)
	}
}

func TestCliRewriteExamples(t *testing.T) {
	bin := qiuCLI(t)
	root := repoRoot(t)
	matches, err := filepath.Glob("examples/*.qiu")
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(matches)
	matches = append(matches, "examples/modules/main.qiu")
	for _, file := range matches {
		// check produces no output on success.
		if res := compareCLI(t, bin, root, root, "check", file); res.code != 0 {
			t.Fatalf("example check %s failed", file)
		}
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		want, err := translate(file, string(src), outputIR)
		if err != nil {
			t.Fatalf("Go emit-ir %s: %v", file, err)
		}
		got := runQiuCLIIn(t, bin, root, "emit-ir", file)
		if got.code != 0 || got.err != "" || got.out != want {
			t.Fatalf("example emit-ir %s mismatch: code=%d stderr=%q out=%d want=%d", file, got.code, got.err, len(got.out), len(want))
		}
	}
}

func TestCliRewriteQiuTests(t *testing.T) {
	var status int
	out, stderr, _ := captureCLIOutput(t, func() error {
		status = runCLI([]string{"test", "compiler/cli_test.qiu"})
		return nil
	})
	if status != 0 || stderr != "" || !strings.HasSuffix(out, " passed, 0 failed\n") {
		t.Fatalf("status=%d stdout=%q stderr=%q", status, out, stderr)
	}
}
