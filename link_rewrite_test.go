package main

import (
	"bytes"
	"debug/macho"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
)

var (
	linkDumpOnce sync.Once
	linkDumpPath string
	linkDumpErr  error
)

// buildQiuLinkDump compiles compiler/link_dump.qiu through the C backend for
// the same reason as the native codegen harness: the combined Qiu frontend,
// codegen and linker exceed the Go AArch64 ADR range used by the bootstrap
// compiler. The linked images themselves are produced by the Qiu linker.
func buildQiuLinkDump() (string, error) {
	dir, err := os.MkdirTemp("", "qiu-link-dump-")
	if err != nil {
		return "", err
	}
	bin := filepath.Join(dir, "link-dump")
	src, err := os.ReadFile("compiler/link_dump.qiu")
	if err != nil {
		return "", err
	}
	c, err := translate("compiler/link_dump.qiu", string(src), outputC)
	if err != nil {
		return "", err
	}
	cpath := filepath.Join(dir, "link_dump.c")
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
		return "", fmt.Errorf("compile link_dump C: %v\n%s", err, stderr.String())
	}
	return bin, nil
}

func qiuLinkDump(t *testing.T) string {
	t.Helper()
	linkDumpOnce.Do(func() {
		linkDumpPath, linkDumpErr = buildQiuLinkDump()
	})
	if linkDumpErr != nil {
		t.Fatal(linkDumpErr)
	}
	return linkDumpPath
}

func runQiuLinkDump(t *testing.T, bin, target, path, root, outPath string, object bool) (string, string, int) {
	t.Helper()
	args := []string{path, outPath, root, "--target", target}
	if object {
		args = append(args, "--object")
	}
	cmd := exec.Command(bin, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	code := 0
	if err != nil {
		exit, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("run link dump: %v", err)
		}
		code = exit.ExitCode()
	}
	return stdout.String(), stderr.String(), code
}

func goLinkedBytes(t *testing.T, targetName, path, src string, object bool) []byte {
	t.Helper()
	program, err := CheckProgram(path, src, DefaultBuildContext(), DefaultGlobalResources())
	if err != nil {
		t.Fatal(err)
	}
	var data []byte
	if object {
		data, err = program.ObjectForTarget(targetName)
	} else {
		data, err = program.ExecutableForTarget(targetName)
	}
	if err != nil {
		t.Fatalf("Go link %s %s: %v", targetName, path, err)
	}
	return data
}

func compareLinkedBytes(t *testing.T, bin, targetName, path, src string, object bool) []byte {
	t.Helper()
	want := goLinkedBytes(t, targetName, path, src, object)
	kind := "exe"
	if object {
		kind = "obj"
	}
	outPath := filepath.Join(t.TempDir(), "linked-"+kind)
	stdout, stderr, status := runQiuLinkDump(t, bin, targetName, path, ".", outPath, object)
	if status != 0 || stderr != "" {
		t.Fatalf("Qiu link %s %s %s: status=%d stderr=%q stdout=%q", targetName, kind, path, status, stderr, stdout)
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, want) {
		at := -1
		n := len(data)
		if len(want) < n {
			n = len(want)
		}
		for i := 0; i < n; i++ {
			if data[i] != want[i] {
				at = i
				break
			}
		}
		if at < 0 {
			at = n
		}
		t.Fatalf("linked %s %s mismatch for %s at byte %d: got len=%d want len=%d\n", targetName, kind, path, at, len(data), len(want))
	}
	return data
}

func TestLinkRewriteExamples(t *testing.T) {
	bin := qiuLinkDump(t)
	files, err := filepath.Glob("examples/*.qiu")
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(files)
	files = append(files, "examples/modules/main.qiu")
	for _, target := range nativeRewriteTargets {
		for _, object := range []bool{false, true} {
			kind := "exe"
			if object {
				kind = "obj"
			}
			for _, file := range files {
				t.Run(target+" "+kind+" "+file, func(t *testing.T) {
					data, err := os.ReadFile(file)
					if err != nil {
						t.Fatal(err)
					}
					compareLinkedBytes(t, bin, target, file, string(data), object)
				})
			}
		}
	}
}

func TestLinkRewritePrograms(t *testing.T) {
	bin := qiuLinkDump(t)
	long := fmt.Sprintf(`void main(){String s=%q;println(s.length);println(s.contains("秋"));println(s.substring(1,3));}`, strings.Repeat("秋", 3000))
	cases := []struct{ name, path, src string }{
		{"flow recursion", "flow.qiu", `int add(int n){return n+1;}
int f(int x,int y){if(x<=0){return y;}else{return f(x-1,y*x);}}
void main(){int i=0;while(i<5&&i!=3){i=i+1;}println(f(add(i),2));}`},
		{"arrays faults", "arrays.qiu", `int read(byte[] a,byte[] b){return a[0]+b[0];}
int inner(mut int[] x,mut byte[] b){
  int[] y=new int[2];
  byte[] tmp=new byte[1];
  tmp[0]=255;
  tmp.resize(4);
  y[0]=tmp[3];
  tmp.resize(1);
  b[0]=tmp[0];
  tmp.resize(0);
  tmp.resize(2);
  if(tmp[0]==0){
    int[] z=new int[3];
    x[0]=read(b,b)+z[1];
    return x[0]+y[0];
  }
  return -1;
}
void main(){
  int[] a=new int[1];byte[] b=new byte[0];b.resize(1);
  println(inner(a,b));println(b[0]);
}`},
		{"strings generics", "strings.qiu", `T id<T>(T x){T y=x;return y;}
String build(String s){
  byte[] b=new byte[("a"+1).length];
  b[0]=65;b[1]=66;
  String snapshot=String(b);
  b.resize(1);b[0]=67;
  s=s.substring(1,s.length);
  if(id(true)&&id(s+"!").contains("!")){
    int[] a=new int[("x"+1).length];
    return id<String>(s+snapshot+String(b)+a[0]);
  }
  return "";
}
void main(){String x="甲"+"乙";println(build(x));}`},
		{"classes collections shared", "objects.qiu", `class Box<T>{T value;}
class Pair<T>{Box<T> left;Box<T> right;}
void main(){
  List<String> a=["x"+1,"y"+2];
  Map<String,List<String>> m={"k":a,"z":["q"+3]};
  a.add("w"+4);
  Pair<List<String>> p=Pair(Box(a),Box(m["k"]));
  shared Pair<List<String>> sh=p;
  p.left.value.add("tail");
  println(sh.left.value.length+p.right.value.length);
  println(a.contains("x"+5));
  println(a.indexOf("y"+6));
}`},
		{"stdlib files time args", "stdlib.qiu", `import std.strings;
import std.files;
import std.time;
import std.json;
import std.args;
import std.diagnostics;
void main(){
  String text=trim(toLower(" A "))+"秋";
  Result<String> r=readFile("examples/scores.json");
  if(r.ok){println(text+" "+jsonGet(r.value,"name").value);}
  println(parseTime("2024-02-29T00:00:00Z").ok);
  println(writeFile("out.bin","a\\x00b").ok);
  byte[] buf=new byte[4];
  Result<int> b=readBytes("out.bin",buf);
  if(b.ok){println(buf.length);}
  println(now().ok);
  println(argCount());
  reportError("x.qiu",1,2,"bad");
}`},
		{"long strings", "long.qiu", long},
	}
	for _, target := range nativeRewriteTargets {
		for _, object := range []bool{false, true} {
			kind := "exe"
			if object {
				kind = "obj"
			}
			for _, tc := range cases {
				t.Run(target+" "+kind+" "+tc.name, func(t *testing.T) {
					dir := t.TempDir()
					path := filepath.Join(dir, tc.path)
					if err := os.WriteFile(path, []byte(tc.src), 0644); err != nil {
						t.Fatal(err)
					}
					compareLinkedBytes(t, bin, target, path, tc.src, object)
				})
			}
		}
	}
}

func TestLinkRewriteLocalModules(t *testing.T) {
	bin := qiuLinkDump(t)
	dir := t.TempDir()
	files := map[string]string{
		"main.qiu": `import local.report.summary;
import local.report.title;
class Box<T>{T value;}
void main(){List<int> scores=[82,96,91];Box<String> b=Box(title()+" "+summary(scores));println(b.value.length);}`,
		"report/summary.qiu": `import local.report.format;
String _label(){return "最高分";}
String summary(List<int> scores){if(scores.isEmpty()){return "暂无";}int best=0;int i=0;while(i<scores.length){if(scores[i]>best){best=scores[i];}i=i+1;}return entry(_label(),String(best));}`,
		"report/format.qiu": `String _label(){return "课程";}
String entry(String label,String text){return label+"："+text;}`,
		"report/title.qiu": `String title(){return "秋浪";}`,
	}
	for name, src := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0644); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(dir, "main.qiu")
	for _, target := range nativeRewriteTargets {
		for _, object := range []bool{false, true} {
			kind := "exe"
			if object {
				kind = "obj"
			}
			t.Run(target+" "+kind, func(t *testing.T) {
				compareLinkedBytes(t, bin, target, path, files["main.qiu"], object)
			})
		}
	}
}

func TestLinkRewriteDeterminism(t *testing.T) {
	bin := qiuLinkDump(t)
	const src = `class Entry<T>{String name;T score;List<int> values;}
String describe(Entry<List<int>> e,int n){
  String s=e.name+":"+String(n);
  if(e.values.contains(n)){return s+"!";}
  return s;
}
void main(){
  List<int> row=[3,1,2];
  Map<String,List<int>> groups={"a":row};
  Entry<List<int>> e=Entry("score"+1,groups["a"],row);
  row.add(4);
  e.values.add(5);
  shared Entry<List<int>> sh=e;
  String out=describe(e,2)+String(e.values.length);
  byte[] b=new byte[3];
  b[0]=65;b[1]=66;b[2]=67;
  String copy=String(b);
  b.resize(1);b[0]=68;
  println(out+copy+String(sh.values.length));
}`
	dir := t.TempDir()
	path := filepath.Join(dir, "determinism.qiu")
	if err := os.WriteFile(path, []byte(src), 0644); err != nil {
		t.Fatal(err)
	}
	for _, target := range nativeRewriteTargets {
		for _, object := range []bool{false, true} {
			kind := "exe"
			if object {
				kind = "obj"
			}
			t.Run(target+" "+kind, func(t *testing.T) {
				first := compareLinkedBytes(t, bin, target, path, src, object)
				for i := 0; i < 5; i++ {
					outPath := filepath.Join(t.TempDir(), "again")
					stdout, stderr, status := runQiuLinkDump(t, bin, target, path, ".", outPath, object)
					if status != 0 || stderr != "" {
						t.Fatalf("repeat %d: status=%d stderr=%q stdout=%q", i, status, stderr, stdout)
					}
					again, err := os.ReadFile(outPath)
					if err != nil {
						t.Fatal(err)
					}
					if !bytes.Equal(first, again) {
						t.Fatalf("non-deterministic linked output at iteration %d", i)
					}
				}
			})
		}
	}
}

func inspectQiuMachObject(t *testing.T, data []byte) {
	t.Helper()
	file, err := macho.NewFile(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if file.Type != macho.TypeObj || file.Cpu != macho.CpuArm64 {
		t.Fatalf("unexpected Mach-O object header: %v %v", file.Type, file.Cpu)
	}
	if file.Section("__text") == nil || file.Section("__const") == nil || file.Symtab == nil {
		t.Fatal("Qiu Mach-O object is missing sections or symbols")
	}
	if file.Dysymtab == nil || file.Dysymtab.Nundefsym != 0 {
		t.Fatal("Qiu Mach-O object has undefined symbols")
	}
}

func TestLinkRewriteFormatChecks(t *testing.T) {
	bin := qiuLinkDump(t)
	hello, err := os.ReadFile("examples/hello.qiu")
	if err != nil {
		t.Fatal(err)
	}
	src := string(hello)
	t.Run("darwin executable", func(t *testing.T) {
		data := compareLinkedBytes(t, bin, "darwin/arm64", "examples/hello.qiu", src, false)
		inspectNativeExecutable(t, data)
	})
	t.Run("darwin object", func(t *testing.T) {
		data := compareLinkedBytes(t, bin, "darwin/arm64", "examples/hello.qiu", src, true)
		inspectQiuMachObject(t, data)
	})
	for _, target := range []string{"linux/arm64", "linux/amd64"} {
		native := targetLinuxARM64
		if target == "linux/amd64" {
			native = targetLinuxAMD64
		}
		t.Run(target+" executable", func(t *testing.T) {
			data := compareLinkedBytes(t, bin, target, "examples/hello.qiu", src, false)
			inspectLinuxStaticExecutable(t, data, native)
		})
		t.Run(target+" object", func(t *testing.T) {
			data := compareLinkedBytes(t, bin, target, "examples/hello.qiu", src, true)
			inspectLinuxObject(t, data, native)
		})
	}
}

func TestLinkRewriteRun(t *testing.T) {
	bin := qiuLinkDump(t)
	hello, err := os.ReadFile("examples/hello.qiu")
	if err != nil {
		t.Fatal(err)
	}
	src := string(hello)
	outPath := filepath.Join(t.TempDir(), "program")
	stdout, stderr, status := runQiuLinkDump(t, bin, "darwin/arm64", "examples/hello.qiu", ".", outPath, false)
	if status != 0 || stderr != "" || stdout != "" {
		t.Fatalf("Qiu link: status=%d stdout=%q stderr=%q", status, stdout, stderr)
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, goLinkedBytes(t, "darwin/arm64", "examples/hello.qiu", src, false)) {
		t.Fatal("Qiu executable differs from Go executable")
	}
	if runtime.GOOS == "darwin" && runtime.GOARCH == "arm64" {
		if err := os.Chmod(outPath, 0755); err != nil {
			t.Fatal(err)
		}
		out, errOut, code := nativeRun(t, outPath)
		if out != "你好，秋浪！\n" || errOut != "" || code != 0 {
			t.Fatalf("Qiu executable got %q %q %d", out, errOut, code)
		}
	}
	if runtime.GOOS == "darwin" && runtime.GOARCH == "arm64" {
		cc, err := exec.LookPath("cc")
		if err != nil {
			t.Skip("system linker unavailable")
		}
		objPath := filepath.Join(t.TempDir(), "hello.o")
		stdout, stderr, status := runQiuLinkDump(t, bin, "darwin/arm64", "examples/hello.qiu", ".", objPath, true)
		if status != 0 || stderr != "" || stdout != "" {
			t.Fatalf("Qiu link object: status=%d stdout=%q stderr=%q", status, stdout, stderr)
		}
		linked := filepath.Join(t.TempDir(), "linked")
		if out, err := exec.Command(cc, objPath, "-o", linked).CombinedOutput(); err != nil {
			t.Fatalf("system linker rejected Qiu object: %v\n%s", err, out)
		}
		out, errOut, code := nativeRun(t, linked)
		if out != "你好，秋浪！\n" || errOut != "" || code != 0 {
			t.Fatalf("linked Qiu object got %q %q %d", out, errOut, code)
		}
	}
}

func TestLinkRewriteErrors(t *testing.T) {
	bin := qiuLinkDump(t)
	t.Run("unsupported target", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "ok.qiu")
		if err := os.WriteFile(path, []byte("void main(){}"), 0644); err != nil {
			t.Fatal(err)
		}
		outPath := filepath.Join(dir, "out")
		_, wantErr := parseNativeTarget("bad/target")
		out, _, status := runQiuLinkDump(t, bin, "bad/target", path, ".", outPath, false)
		if status != 1 {
			t.Fatalf("status=%d stdout=%q", status, out)
		}
		if got := decodeNativeErr(t, out); got != wantErr.Error() {
			t.Fatalf("error mismatch: got %q want %q", got, wantErr.Error())
		}
		if _, err := os.Stat(outPath); !os.IsNotExist(err) {
			t.Fatalf("failed link unexpectedly wrote output: %v", err)
		}
	})
	t.Run("source diagnostic", func(t *testing.T) {
		const src = "void main(){int x=true;}"
		dir := t.TempDir()
		path := filepath.Join(dir, "bad.qiu")
		if err := os.WriteFile(path, []byte(src), 0644); err != nil {
			t.Fatal(err)
		}
		_, err := CheckProgram(path, src, DefaultBuildContext(), DefaultGlobalResources())
		if err == nil {
			t.Fatal("Go accepted invalid source")
		}
		var d diagnostic
		if !errors.As(err, &d) {
			t.Fatalf("not a diagnostic: %v", err)
		}
		outPath := filepath.Join(dir, "out")
		out, _, status := runQiuLinkDump(t, bin, "darwin/arm64", path, ".", outPath, false)
		if status != 1 {
			t.Fatalf("status=%d stdout=%q", status, out)
		}
		if got := decodeNativeErr(t, out); got != d.message {
			t.Fatalf("diagnostic message mismatch: got %q want %q", got, d.message)
		}
	})
	t.Run("missing local module", func(t *testing.T) {
		const src = "import local.missing;\nvoid main(){}\n"
		dir := t.TempDir()
		path := filepath.Join(dir, "bad.qiu")
		if err := os.WriteFile(path, []byte(src), 0644); err != nil {
			t.Fatal(err)
		}
		outPath := filepath.Join(dir, "out")
		out, _, status := runQiuLinkDump(t, bin, "linux/amd64", path, ".", outPath, false)
		if status != 1 {
			t.Fatalf("status=%d stdout=%q", status, out)
		}
		if got := decodeNativeErr(t, out); !strings.Contains(got, "读取模块 local.missing 失败") {
			t.Fatalf("unexpected missing module error %q", got)
		}
	})
}

func TestLinkRewriteQiuTests(t *testing.T) {
	var status int
	out, stderr, _ := captureCLIOutput(t, func() error {
		status = runCLI([]string{"test", "compiler/link_test.qiu"})
		return nil
	})
	if status != 0 || stderr != "" || !strings.HasSuffix(out, " passed, 0 failed\n") {
		t.Fatalf("status=%d stdout=%q stderr=%q", status, out, stderr)
	}
}
