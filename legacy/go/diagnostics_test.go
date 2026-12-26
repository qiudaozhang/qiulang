package main

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestDiagnosticsSource(t *testing.T) {
	for _, tc := range []struct{ src, header, excerpt string }{
		{"void main(){\r\n\tint 中文 = 1; bad();\r\n}", "bad.qiu:2:14: 未知函数或类 bad", " 2 |     int 中文 = 1; bad();\n   |                   ^\n"},
		{"void main(){println(\"ab);}", "bad.qiu:1:21: literal not terminated", " 1 | void main(){println(\"ab);}\n   |                     ^\n"},
		{"class P{int n;} void f(mut P a,P b){} void main(){P x=P(1);f(x,x);}", "bad.qiu:1:64: x 借用冲突", "bad.qiu:1:62: 注：此前的借用从这里开始\n"},
	} {
		_, err := compile("bad.qiu", tc.src)
		if err == nil || err.Error() != tc.header {
			t.Fatalf("header: %v", err)
		}
		var b strings.Builder
		writeDiagnostic(&b, err)
		if !strings.HasPrefix(b.String(), tc.header+"\n") || !strings.Contains(b.String(), tc.excerpt) {
			t.Errorf("excerpt: %q", b.String())
		}
	}
}

func TestDiagnosticsCLI(t *testing.T) {
	dir := t.TempDir()
	path := writeModuleSource(t, dir, "main", "import local.lib;\nvoid main(){}\nvoid f(){}")
	lib := writeModuleSource(t, dir, "lib", "void f(){}")
	var status int
	out, stderr, _ := captureCLIOutput(t, func() error { status = runCLI([]string{"check", path, "--cache-dir", t.TempDir()}); return nil })
	want := lib + ":1:6: 重复定义 f\n 1 | void f(){}\n   |      ^\n" + path + ":3:6: 注：首次定义在这里\n 3 | void f(){}\n   |      ^\n"
	if status != 1 || out != "" || stderr != want {
		t.Fatalf("status=%d out=%q stderr=%q", status, out, stderr)
	}
}

func TestDiagnosticsPrivateName(t *testing.T) {
	dir := t.TempDir()
	path := writeModuleSource(t, dir, "main", "import local.lib;void main(){_hidden();}")
	writeModuleSource(t, dir, "lib", "void _hidden(){}")
	err := cli([]string{"check", path})
	if err == nil || !strings.HasSuffix(err.Error(), "未知函数或类 _hidden") {
		t.Fatalf("private name: %v", err)
	}
}

const diagnosticProgram = `import std.diagnostics;
import std.args;
void main(){
 if(argCount()>0){
 reportError(arg(0),2,5,"未知类型");
 reportError("lib",3,0,"缺少声明");
 reportError("lib",0,9,"读取失败");
 reportError("",0,0,"编译失败");
 }
 println("done");
}`
const diagnosticMessages = "test.qiu:2:5: 未知类型\nlib:3: 缺少声明\nlib: 读取失败\n编译失败\n"

func checkDiagnosticProgram(t *testing.T, bin string) string {
	t.Helper()
	var results string
	for status := 0; status <= 1; status++ {
		cmd := exec.Command(bin)
		want := ""
		if status == 1 {
			cmd.Args = append(cmd.Args, "test.qiu")
			want = diagnosticMessages
		}
		cmd.Env = append(os.Environ(), "QIU_MEMORY_TEST=1")
		var out, stderr bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = &stderr
		err := cmd.Run()
		stats, ok := strings.CutPrefix(stderr.String(), want+"allocations=")
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != status || out.String() != "done\n" || !ok || !strings.Contains(stats, " live=0 ") {
			t.Fatalf("status want %d, got %v stdout=%q stderr=%q", status, err, out.String(), stderr.String())
		}
		results += stderr.String()
	}
	return results
}

func TestDiagnosticsNative(t *testing.T) {
	checkDiagnosticProgram(t, nativeCompile(t, diagnosticProgram))
	path := writeModuleSource(t, t.TempDir(), "main", diagnosticProgram)
	cache := t.TempDir()
	for i := 0; i < 2; i++ {
		var status int
		out, stderr, _ := captureCLIOutput(t, func() error {
			status = runCLI([]string{"run", path, "--cache-dir", cache, "--", "test.qiu"})
			return nil
		})
		if status != 1 || out != "done\n" || stderr != diagnosticMessages {
			t.Fatalf("run %d: status=%d stdout=%q stderr=%q", i, status, out, stderr)
		}
	}
}

func TestDiagnosticsDifferential(t *testing.T) {
	c := checkDiagnosticProgram(t, collectionBinary(t, diagnosticProgram))
	n := checkDiagnosticProgram(t, nativeCompile(t, diagnosticProgram))
	if c != n {
		t.Fatalf("C %q native %q", c, n)
	}
	src, err := compile("unused.qiu", "import std.diagnostics; void main(){}")
	if err != nil || strings.Contains(src, "rt_reported_error") {
		t.Fatalf("unused diagnostics retained: %v", err)
	}
}
