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
	"strconv"
	"strings"
	"testing"
)

func buildQiuIR(t *testing.T, dir string) string {
	t.Helper()
	bin := filepath.Join(dir, "ir-dump")
	if err := cli([]string{"build", "compiler/ir_dump.qiu", "-o", bin}); err != nil {
		t.Fatal(err)
	}
	return bin
}

func runQiuIR(t *testing.T, bin string, args ...string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(bin, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	code := 0
	if err != nil {
		exit, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("run ir dump: %v", err)
		}
		code = exit.ExitCode()
	}
	return stdout.String(), stderr.String(), code
}

func decodeHex(t *testing.T, s string) string {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("bad hex %q: %v", s, err)
	}
	return string(b)
}

func qiuReachability(t *testing.T, bin, path string) map[string]bool {
	t.Helper()
	out, stderr, status := runQiuIR(t, bin, path, "--reach")
	if status != 0 || stderr != "" {
		t.Fatalf("reach %s: status=%d stderr=%q stdout=%q", path, status, stderr, out)
	}
	got := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
		fields := strings.Split(line, "\t")
		if len(fields) != 2 || fields[0] != "R" {
			t.Fatalf("bad reach line %q", line)
		}
		got[decodeHex(t, fields[1])] = true
	}
	if len(got) == 0 {
		t.Fatalf("empty reachability for %s", path)
	}
	return got
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func compareIRAndReach(t *testing.T, bin, path, src string) {
	t.Helper()
	want, err := translate(path, src, outputIR)
	if err != nil {
		t.Fatalf("Go emit-ir %s: %v", path, err)
	}
	got, stderr, status := runQiuIR(t, bin, path)
	if status != 0 || stderr != "" {
		t.Fatalf("Qiu ir %s: status=%d stderr=%q stdout=%q", path, status, stderr, got)
	}
	if got != want {
		t.Fatalf("IR mismatch for %s\nwant:\n%s\ngot:\n%s", path, want, got)
	}
	p, _, _, err := runFrontend(path, src, DefaultBuildContext(), DefaultGlobalResources(), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	wantReach, err := reachableIR("main", p.funcs, p.irs, nativeCallbacks)
	if err != nil {
		t.Fatalf("Go reachability %s: %v", path, err)
	}
	gotReach := qiuReachability(t, bin, path)
	wk, gk := sortedKeys(wantReach), sortedKeys(gotReach)
	if strings.Join(wk, "\n") != strings.Join(gk, "\n") {
		t.Fatalf("reachability mismatch for %s\nwant %v\ngot  %v", path, wk, gk)
	}
}

func irTestDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	bin := buildQiuIR(t, dir)
	return bin
}

func TestIRRewriteExamples(t *testing.T) {
	bin := buildQiuIR(t, t.TempDir())
	files := []string{"examples/modules/main.qiu"}
	matches, err := filepath.Glob("examples/*.qiu")
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(matches)
	files = append(matches, files...)
	for _, file := range files {
		t.Run(file, func(t *testing.T) {
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			compareIRAndReach(t, bin, file, string(data))
		})
	}
}

func TestIRRewritePrograms(t *testing.T) {
	bin := buildQiuIR(t, t.TempDir())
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
		{"classes", "classes.qiu", classWork + `void main(){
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
		{"generic cross module", "generic.qiu", `import std.errors;
class P{String text;}
class Box<T>{T value;}
int unused(){return success(7).value;}
void main(){P p=P("秋"+42);Result<Box<P>> r=success(Box(p));shared Box<P> a=r.value;shared Box<P> b=a;println(b.value.text);}`},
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
		{"std json math arrays", "stdmore.qiu", `import std.json; import std.math; import std.arrays;
void main(){int[] a={3,1,2};fill(a,4);println(sum(a));println(max(2,7));println(jsonQuote("a\"b"));}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, tc.path)
			if err := os.WriteFile(path, []byte(tc.src), 0644); err != nil {
				t.Fatal(err)
			}
			compareIRAndReach(t, bin, path, tc.src)
		})
	}
}

func TestIRRewriteLocalModules(t *testing.T) {
	bin := buildQiuIR(t, t.TempDir())
	dir := t.TempDir()
	files := map[string]string{
		"main.qiu": `import local.report.summary;
void main(){List<int> scores=[82,96,91];println(title()+" "+summary(scores)+" "+String(report(scores).length));}`,
		"report/summary.qiu": `import local.report.format;
String _label(){return "最高分";}
String summary(List<int> scores){if(scores.isEmpty()){return "暂无";}int best=0;int i=0;while(i<scores.length){if(scores[i]>best){best=scores[i];}i=i+1;}return entry(_label(),String(best));}`,
		"report/format.qiu": `String _label(){return "课程";}
String entry(String label,String text){return label+"："+text;}`,
		"report/title.qiu": `String title(){return "秋浪";}`,
	}
	// report(scores) is not defined; add a valid function in summary through main usage.
	files["report/summary.qiu"] = `import local.report.format;
String _label(){return "最高分";}
String summary(List<int> scores){if(scores.isEmpty()){return "暂无";}int best=0;int i=0;while(i<scores.length){if(scores[i]>best){best=scores[i];}i=i+1;}return entry(_label(),String(best));}`
	files["main.qiu"] = `import local.report.summary;
import local.report.title;
void main(){List<int> scores=[82,96,91];println(title()+" "+summary(scores));}`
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
	compareIRAndReach(t, bin, path, files["main.qiu"])
}

func TestIRRewriteErrors(t *testing.T) {
	bin := buildQiuIR(t, t.TempDir())
	cases := []struct{ name, src string }{
		{"missing main", "void f(){}"},
		{"type error", "void main(){int x=true;}"},
		{"borrow conflict", "class P{int x;}void both(mut P a,mut P b){}void main(){P p=P(1);both(p,p);}"},
		{"bad native", "int fake();void main(){}"},
		{"array whole assign", "void main(){int[] a={1};a=a;}"},
		{"shared primitive", "void main(){shared int a=1;}"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "bad.qiu")
			if err := os.WriteFile(path, []byte(tc.src), 0644); err != nil {
				t.Fatal(err)
			}
			_, err := translate(path, tc.src, outputIR)
			if err == nil {
				t.Fatal("Go accepted invalid source")
			}
			var d diagnostic
			if !errors.As(err, &d) {
				t.Fatalf("not diagnostic: %v", err)
			}
			out, _, status := runQiuIR(t, bin, path)
			if status != 1 {
				t.Fatalf("status=%d stdout=%q", status, out)
			}
			line := strings.TrimSuffix(out, "\n")
			fields := strings.Split(line, "\t")
			if len(fields) != 5 || fields[0] != "E" {
				t.Fatalf("bad dump error %q", out)
			}
			gotLine, _ := strconv.Atoi(fields[1])
			gotCol, _ := strconv.Atoi(fields[2])
			gotOff, _ := strconv.Atoi(fields[3])
			gotMsg := decodeHex(t, fields[4])
			if gotLine != d.pos.Line || gotCol != d.pos.Column || gotOff != d.pos.Offset || gotMsg != d.message {
				t.Fatalf("diagnostic mismatch for %q: Go %d:%d@%d %q, Qiu %d:%d@%d %q", tc.src, d.pos.Line, d.pos.Column, d.pos.Offset, d.message, gotLine, gotCol, gotOff, gotMsg)
			}
		})
	}
}

func TestIRRewriteQiuTests(t *testing.T) {
	var status int
	out, stderr, _ := captureCLIOutput(t, func() error {
		status = runCLI([]string{"test", "compiler/ir_test.qiu"})
		return nil
	})
	if status != 0 || stderr != "" || !strings.HasSuffix(out, " passed, 0 failed\n") {
		t.Fatalf("status=%d stdout=%q stderr=%q", status, out, stderr)
	}
}

var _ = fmt.Sprintf
