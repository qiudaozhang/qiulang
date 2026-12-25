package main

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
)

var (
	nativeDumpOnce sync.Once
	nativeDumpPath string
	nativeDumpErr  error
)

// buildQiuNativeDump compiles compiler/native_dump.qiu. The helper is built
// through the C backend because the complete Qiu frontend plus machine-code
// generator is larger than the current AArch64 ADR range used by the Go
// self-host bootstrap; the generated image itself is independent of how the
// harness binary was built.
func buildQiuNativeDump() (string, error) {
	dir, err := os.MkdirTemp("", "qiu-native-dump-")
	if err != nil {
		return "", err
	}
	bin := filepath.Join(dir, "native-dump")
	src, err := os.ReadFile("compiler/native_dump.qiu")
	if err != nil {
		return "", err
	}
	c, err := translate("compiler/native_dump.qiu", string(src), outputC)
	if err != nil {
		return "", err
	}
	cpath := filepath.Join(dir, "native_dump.c")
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
		return "", fmt.Errorf("compile native_dump C: %v\n%s", err, stderr.String())
	}
	return bin, nil
}

func qiuNativeDump(t *testing.T) string {
	t.Helper()
	nativeDumpOnce.Do(func() {
		nativeDumpPath, nativeDumpErr = buildQiuNativeDump()
	})
	if nativeDumpErr != nil {
		t.Fatal(nativeDumpErr)
	}
	return nativeDumpPath
}

func runQiuNativeDump(t *testing.T, bin string, args ...string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(bin, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	code := 0
	if err != nil {
		exit, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("run native dump: %v", err)
		}
		code = exit.ExitCode()
	}
	return stdout.String(), stderr.String(), code
}

func appendHexLines(out *strings.Builder, tag string, data []byte, per int) {
	for i := 0; i < len(data); i += per {
		end := i + per
		if end > len(data) {
			end = len(data)
		}
		out.WriteString(tag)
		for _, b := range data[i:end] {
			fmt.Fprintf(out, " %02x", b)
		}
		out.WriteByte('\n')
	}
}

func appendWordLines(out *strings.Builder, words []uint32) {
	for i := 0; i < len(words); i += 12 {
		end := i + 12
		if end > len(words) {
			end = len(words)
		}
		out.WriteString("W")
		for _, w := range words[i:end] {
			fmt.Fprintf(out, " %08x", w)
		}
		out.WriteByte('\n')
	}
}

func dumpGoNativeImage(t *testing.T, targetName, path, src string) (string, error) {
	t.Helper()
	program, err := CheckProgram(path, src, DefaultBuildContext(), DefaultGlobalResources())
	if err != nil {
		return "", err
	}
	target, err := parseNativeTarget(targetName)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	if target == targetLinuxAMD64 {
		img, err := program.amd64Image()
		if err != nil {
			return "", err
		}
		a := img.asm
		fmt.Fprintf(&out, "T\t%s\n", targetName)
		appendHexLines(&out, "X", a.code, 32)
		appendHexLines(&out, "D", a.rodata, 32)
		for _, r := range a.strFixups {
			fmt.Fprintf(&out, "P\t%d\t%d\n", r.at, r.offset)
		}
		fmt.Fprintf(&out, "EN\t%d\n", img.entry)
		return out.String(), nil
	}
	img, err := program.nativeImage(target)
	if err != nil {
		return "", err
	}
	a := img.asm
	fmt.Fprintf(&out, "T\t%s\n", targetName)
	appendWordLines(&out, a.words)
	cbytes := make([]byte, len(a.cstring))
	for i, v := range a.cstring {
		cbytes[i] = byte(v)
	}
	appendHexLines(&out, "C", cbytes, 32)
	for i, name := range a.stringNames {
		fmt.Fprintf(&out, "S\t%d\t%x\t%d\n", i, []byte(name), a.stringOffsets[i])
	}
	for _, r := range a.dataRelocs {
		fmt.Fprintf(&out, "R\t%d\t%d\t%x\n", r.adrp, r.add, []byte(r.symbol))
	}
	for _, f := range img.funcs {
		name := f.decl.name.text
		lab := img.labels[name]
		fmt.Fprintf(&out, "F\t%x\t%d\n", []byte(name), a.labels[lab])
	}
	if v, ok := a.labels[img.mainLabel]; ok {
		fmt.Fprintf(&out, "EN\t%d\n", v)
	}
	return out.String(), nil
}

func compareNativeImage(t *testing.T, bin, targetName, path, src string) {
	t.Helper()
	want, err := dumpGoNativeImage(t, targetName, path, src)
	if err != nil {
		t.Fatalf("Go native image %s %s: %v", targetName, path, err)
	}
	got, stderr, status := runQiuNativeDump(t, bin, path, "--target", targetName)
	if status != 0 || stderr != "" {
		t.Fatalf("Qiu native image %s %s: status=%d stderr=%q stdout=%q", targetName, path, status, stderr, got)
	}
	if got != want {
		wl := strings.Split(want, "\n")
		gl := strings.Split(got, "\n")
		for i := 0; i < len(wl) || i < len(gl); i++ {
			var w, g string
			if i < len(wl) {
				w = wl[i]
			}
			if i < len(gl) {
				g = gl[i]
			}
			if w != g {
				t.Fatalf("native image mismatch %s %s at line %d\nwant: %s\ngot:  %s", targetName, path, i+1, w, g)
			}
		}
		t.Fatalf("native image mismatch %s %s", targetName, path)
	}
}

var nativeRewriteTargets = []string{"darwin/arm64", "linux/arm64", "linux/amd64"}

func TestNativeRewriteExamples(t *testing.T) {
	bin := qiuNativeDump(t)
	files := []string{"examples/modules/main.qiu"}
	matches, err := filepath.Glob("examples/*.qiu")
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(matches)
	files = append(matches, files...)
	for _, target := range nativeRewriteTargets {
		for _, file := range files {
			t.Run(target+" "+file, func(t *testing.T) {
				data, err := os.ReadFile(file)
				if err != nil {
					t.Fatal(err)
				}
				compareNativeImage(t, bin, target, file, string(data))
			})
		}
	}
}

func TestNativeRewritePrograms(t *testing.T) {
	bin := qiuNativeDump(t)
	cases := []struct{ name, path, src string }{
		{"empty main", "empty.qiu", "void main(){}"},
		{"flow recursion", "flow.qiu", `int add(int n){return n+1;}
int f(int x,int y){if(x<=0){return y;}else{return f(x-1,y*x);}}
void main(){int i=0;while(i<5&&i!=3){i=i+1;}println(f(add(i),2));}`},
		{"array faults", "arrays.qiu", `int read(byte[] a,byte[] b){return a[0]+b[0];}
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
		{"strings faults", "strings.qiu", `T id<T>(T x){T y=x;return y;}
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
		{"string escapes", "escapes.qiu", `void main(){String a="a\n\x41\u4e2d\U0001F600\101\t\"";String b="\x00\x1f\a\b\f\r\v\u00ad";println(a+b);}`},
		{"classes", "classes.qiu", `class Box<T>{T value;}
class Pair<T>{Box<T> left;Box<T> right;}
Pair<String> step(Pair<String> p,int n){
  Box<String> b=Box("v"+n);
  if(n==0){return Pair(b,p.right);}
  return Pair(p.left,b);
}
void main(){
  Pair<String> p=Pair(Box("a"+1),Box("b"+2));
  Pair<String> q=step(p,0);
  q=step(q,1);
  println(q.left.value+q.right.value+p.right.value);
}`},
		{"collections nested", "coll.qiu", `void main(){
  List<String> a=["x"+1,"y"+2];
  Map<String,List<String>> m={"k":a,"z":["q"+3]};
  a.add("w"+4);
  println(a.contains("x"+5));
  println(a.indexOf("y"+6));
  println(m.containsKey("k"+7));
  println(m.getOrDefault("k",a).length);
  a.remove(0);
  println(m.getOrDefault("k",List()).length);
}`},
		{"shared memory", "shared.qiu", `class P{String s;List<int> xs;}
void main(){
  List<int> one=[1];
  P p=P("a"+1,one);
  shared P a=p;
  shared P b=a;
  P copy=b;
  copy.xs.add(2);
  println(a.s+b.s+copy.xs.length+a.xs.length);
}`},
		{"stdlib and files", "stdlib.qiu", `import std.strings;
import std.files;
import std.time;
import std.json;
void main(){
  String text=trim(toLower(" A "))+"秋";
  Result<String> r=readFile("examples/scores.json");
  if(r.ok){println(text+" "+jsonGet(r.value,"name").value);}
  println(parseTime("2024-02-29T00:00:00Z").ok);
}`},
		{"write files", "write.qiu", `import std.files;
import std.time;
void main(){
  Result<bool> w=writeFile("out.bin","a\x00b");
  println(w.ok);
  Result<bool> a=appendFile("out.bin","c");
  println(a.ok);
  byte[] buf = new byte[4];
  Result<int> b=readBytes("out.bin",buf);
  if(b.ok){println(buf.length);}
  println(now().ok);
}`},
		{"args and diagnostics", "args.qiu", `import std.args;
import std.diagnostics;
void main(){
  println(argCount());
  if(argCount()>0){println(arg(0));}
  reportError("x.qiu",1,2,"bad");
}`},
		{"std test", "teststub.qiu", `import std.test;
void main(){
  expect(true,"ok");
  expectInt(1,2,"mismatch");
}`},
	}
	for _, target := range nativeRewriteTargets {
		for _, tc := range cases {
			t.Run(target+" "+tc.name, func(t *testing.T) {
				dir := t.TempDir()
				path := filepath.Join(dir, filepath.Base(tc.path))
				if err := os.WriteFile(path, []byte(tc.src), 0644); err != nil {
					t.Fatal(err)
				}
				compareNativeImage(t, bin, target, path, tc.src)
			})
		}
	}
}

func TestNativeRewriteLocalModules(t *testing.T) {
	bin := qiuNativeDump(t)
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
		t.Run(target, func(t *testing.T) {
			compareNativeImage(t, bin, target, path, files["main.qiu"])
		})
	}
}

func TestNativeRewriteDeterminism(t *testing.T) {
	bin := qiuNativeDump(t)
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
		t.Run(target, func(t *testing.T) {
			compareNativeImage(t, bin, target, path, src)
			first, stderr, status := runQiuNativeDump(t, bin, path, "--target", target)
			if status != 0 || stderr != "" {
				t.Fatalf("first run: status=%d stderr=%q", status, stderr)
			}
			for i := 0; i < 20; i++ {
				again, stderr, status := runQiuNativeDump(t, bin, path, "--target", target)
				if status != 0 || stderr != "" || again != first {
					t.Fatalf("non-deterministic output at iteration %d (status=%d stderr=%q)", i, status, stderr)
				}
			}
		})
	}
}

func decodeNativeErr(t *testing.T, out string) string {
	t.Helper()
	line := strings.TrimSuffix(out, "\n")
	fields := strings.Split(line, "\t")
	if len(fields) != 2 || fields[0] != "ERR" {
		t.Fatalf("bad error line %q", out)
	}
	b, err := hex.DecodeString(fields[1])
	if err != nil {
		t.Fatalf("bad error hex %q: %v", fields[1], err)
	}
	return string(b)
}

func TestNativeRewriteErrors(t *testing.T) {
	bin := qiuNativeDump(t)
	t.Run("unsupported target", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "ok.qiu")
		if err := os.WriteFile(path, []byte("void main(){}"), 0644); err != nil {
			t.Fatal(err)
		}
		_, wantErr := parseNativeTarget("bad/target")
		out, _, status := runQiuNativeDump(t, bin, path, "--target", "bad/target")
		if status != 1 {
			t.Fatalf("status=%d stdout=%q", status, out)
		}
		if got := decodeNativeErr(t, out); got != wantErr.Error() {
			t.Fatalf("error mismatch: got %q want %q", got, wantErr.Error())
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
		out, _, status := runQiuNativeDump(t, bin, path, "--target", "darwin/arm64")
		if status != 1 {
			t.Fatalf("status=%d stdout=%q", status, out)
		}
		if got := decodeNativeErr(t, out); got != d.message {
			t.Fatalf("diagnostic message mismatch: got %q want %q", got, d.message)
		}
	})
	t.Run("unknown native declaration", func(t *testing.T) {
		dir := t.TempDir()
		root := filepath.Join(dir, "root")
		if err := os.MkdirAll(filepath.Join(root, "std"), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(root, "runtime"), 0755); err != nil {
			t.Fatal(err)
		}
		rt, err := os.ReadFile("runtime/collections.qiu")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "runtime", "collections.qiu"), rt, 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "std", "foo.qiu"), []byte("int mystery();\n"), 0644); err != nil {
			t.Fatal(err)
		}
		mainPath := filepath.Join(dir, "main.qiu")
		const src = "import std.foo;\nvoid main(){println(mystery());}\n"
		if err := os.WriteFile(mainPath, []byte(src), 0644); err != nil {
			t.Fatal(err)
		}
		out, _, status := runQiuNativeDump(t, bin, mainPath, root, "--target", "darwin/arm64")
		if status != 1 {
			t.Fatalf("status=%d stdout=%q", status, out)
		}
		if got := decodeNativeErr(t, out); got != "native 后端暂不支持原生函数 mystery" {
			t.Fatalf("unexpected error %q", got)
		}
		// The same declaration is ignored when no reachable function uses it.
		okPath := filepath.Join(dir, "ok.qiu")
		const okSrc = "import std.foo;\nvoid main(){println(7);}\n"
		if err := os.WriteFile(okPath, []byte(okSrc), 0644); err != nil {
			t.Fatal(err)
		}
		got, stderr, okStatus := runQiuNativeDump(t, bin, okPath, root, "--target", "darwin/arm64")
		if okStatus != 0 || stderr != "" {
			t.Fatalf("unused native failed: status=%d stderr=%q stdout=%q", okStatus, stderr, got)
		}
	})
}

func TestNativeRewriteQiuTests(t *testing.T) {
	var status int
	out, stderr, _ := captureCLIOutput(t, func() error {
		status = runCLI([]string{"test", "compiler/native_test.qiu"})
		return nil
	})
	if status != 0 || stderr != "" || !strings.HasSuffix(out, " passed, 0 failed\n") {
		t.Fatalf("status=%d stdout=%q stderr=%q", status, out, stderr)
	}
}
