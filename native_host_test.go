package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func hostTargetCode() int {
	switch runtime.GOOS + "/" + runtime.GOARCH {
	case "darwin/arm64":
		return 0
	case "linux/arm64":
		return 1
	case "linux/amd64":
		return 2
	}
	return 3
}

const nativeHostSource = `import std.host;
import std.files;
void main(){
    println(hostTarget());
    println(hostPid() > 0);
    String self = hostSelf();
    println(hostFileKind(self) == 2);
    println(hostSameFile(self, self));
    println(hostSameFile(self, hostEnv("QIU_HOST_SRC")));
    println(hostEnv("QIU_HOST_TEST") == "ok 秋");
    println(hostEnv("QIU_HOST_UNSET_VAR").isEmpty());
    String d = hostEnv("QIU_HOST_DIR");
    println(hostMkdir(d, 448));
    println(hostFileKind(d));
    println(writeFile(d + "/f", "hello").ok);
    println(hostFileKind(d + "/f"));
    println(hostChmod(d + "/f", 448));
    println(hostFileKind(d + "/f"));
    println(hostChmod(d + "/f", 420));
    println(hostFileKind(d + "/f"));
    println(hostRename(d + "/f", d + "/g"));
    println(hostFileKind(d + "/f"));
    println(hostFileKind(d + "/g"));
    List<String> cmd = ["-c", "printf out; printf err >&2; exit 42"];
    byte[] payload = new byte[hostArgsLength(cmd)];
    hostArgsFill(payload, cmd);
    println(hostRun("/bin/sh", payload, 1, d + "/out", d + "/err"));
    println(readFile(d + "/out").value);
    println(readFile(d + "/err").value);
    List<String> none = [];
    byte[] empty = new byte[0];
    println(hostRun("/nonexistent-qiu-program", empty, 0, "", ""));
    println(hostRun("/bin/sh", payload, 1, d + "/missing/out", d + "/err"));
    println(hostUnlink(d + "/g"));
    println(hostUnlink(d + "/out"));
    println(hostUnlink(d + "/err"));
    println(hostRmdir(d));
}`

func TestNativeHostPrograms(t *testing.T) {
	src := nativeHostSource
	want := fmt.Sprintf(`%d
true
true
1
0
true
true
0
3
true
1
0
2
0
1
0
0
1
42
out
err
127
-1
0
0
0
0
`, hostTargetCode())
	native := nativeCompile(t, src)
	baseline := collectionBinary(t, src)
	root := t.TempDir()
	sourcePath := filepath.Join(root, "source.qiu")
	if err := os.WriteFile(sourcePath, []byte(src), 0644); err != nil {
		t.Fatal(err)
	}
	runNative := func(sub string) (string, string, int, nativeStats) {
		dir := filepath.Join(root, sub)
		_ = os.RemoveAll(dir)
		t.Setenv("QIU_HOST_DIR", dir)
		t.Setenv("QIU_HOST_SRC", sourcePath)
		t.Setenv("QIU_HOST_TEST", "ok 秋")
		return platformRun(t, native, "", -1)
	}
	nout, nerr, ncode, nst := runNative("native")
	// The baseline C program reports no native stats; compare it separately.
	dir := filepath.Join(root, "c")
	_ = os.RemoveAll(dir)
	t.Setenv("QIU_HOST_DIR", dir)
	t.Setenv("QIU_HOST_SRC", sourcePath)
	t.Setenv("QIU_HOST_TEST", "ok 秋")
	cout, cerr, ccode, _ := nativeRunEnv(t, baseline, -1, false)
	if nout != want || nerr != "" || ncode != 0 || nst.live != 0 {
		t.Fatalf("native out=%q err=%q code=%d stats=%+v want=%q", nout, nerr, ncode, nst, want)
	}
	if cout != want || ccode != 0 || !strings.HasPrefix(cerr, "allocations=") || !strings.Contains(cerr, " live=0 ") {
		t.Fatalf("C out=%q err=%q code=%d want=%q", cout, cerr, ccode, want)
	}
}

func TestNativeHostExitCode(t *testing.T) {
	src := `import std.host; void main() { println("bye"); hostSetExit(42); }`
	out, stderr, code, st := platformRun(t, nativeCompile(t, src), "", -1)
	if out != "bye\n" || stderr != "" || code != 42 || st.live != 0 {
		t.Fatalf("native out=%q stderr=%q code=%d stats=%+v", out, stderr, code, st)
	}
	cout, cerr, ccode, _ := nativeRunEnv(t, collectionBinary(t, src), -1, false)
	if cout != "bye\n" || cerr != "" || ccode != 42 {
		t.Fatalf("C out=%q stderr=%q code=%d", cout, cerr, ccode)
	}
}

func TestNativeHostImageRewrite(t *testing.T) {
	bin := qiuNativeDump(t)
	src := `import std.host;
void main(){
    println(hostTarget());
    String self = hostSelf();
    println(hostEnv("HOME"));
    println(hostPid());
    hostSetExit(0);
    println(hostFileKind(self));
    println(hostSameFile(self, self));
    println(hostMkdir("a", 448));
    println(hostChmod("a", 448));
    println(hostRename("a", "b"));
    println(hostUnlink("b"));
    println(hostRmdir("b"));
    List<String> xs = ["x", "y"];
    byte[] payload = new byte[hostArgsLength(xs)];
    hostArgsFill(payload, xs);
    println(hostRun("/bin/echo", payload, 0, "", ""));
    println(hostRun("/bin/echo", payload, 1, "out", "err"));
}`
	path := filepath.Join(t.TempDir(), "host.qiu")
	if err := os.WriteFile(path, []byte(src), 0644); err != nil {
		t.Fatal(err)
	}
	for _, target := range nativeRewriteTargets {
		compareNativeImage(t, bin, target, path, src)
	}
}

func TestNativeHostTargetMissingEnvironment(t *testing.T) {
	// Empty TMPDIR and unset variables must not break host lookup helpers.
	src := `import std.host; void main(){ println(hostEnv("QIU_UNSET_ENV").isEmpty()); println(hostFileKind("missing-path")); }`
	native := nativeCompile(t, src)
	t.Setenv("QIU_UNSET_ENV", "")
	out, stderr, code, st := platformRun(t, native, "", -1)
	if out != "true\n0\n" || stderr != "" || code != 0 || st.live != 0 {
		t.Fatalf("out=%q stderr=%q code=%d stats=%+v", out, stderr, code, st)
	}
	if !strings.Contains(src, "hostEnv") {
		t.Fatal("unreachable")
	}
}
