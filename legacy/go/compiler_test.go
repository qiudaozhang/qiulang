package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestReject(t *testing.T) {
	for _, tc := range []struct{ src, msg string }{
		{"void main() { int i; }", "需要"},
		{"void main() { int i = true; }", "得到 bool"},
		{"void main() { if (1) {} }", "需要 bool"},
		{"void main() { println(x); }", "未定义"},
		{"void main() { if(true){int x=1;} println(x); }", "未定义"},
		{"void main() { int x=1; int x=2; }", "已定义"},
		{"void main() { println(9223372036854775808); }", "超出"},
		{"void main() { int n=0; n.x=1; }", "没有字段"},
		{"void main() { println(main()); }", "不能用作值"},
		{"void main() { return; println(1); }", "不可达"},
		{"void main() {} int f(bool b){if(b){return 1;}}", "未返回"},
		{"void main() {} class A{B b;} class B{A a;}", "循环"},
		{"void main() {} void main() {}", "重复"},
		{"void main() { f(); } void f(int a){}", "实参"},
		{"void main() { /*", "comment"},
		{"void main() {", "末尾"},
		{"int main(){return 0;}", "入口"},
	} {
		_, err := compile("bad.qiu", tc.src)
		if err == nil || !strings.Contains(err.Error(), tc.msg) || !strings.HasPrefix(err.Error(), "bad.qiu:1:") {
			t.Errorf("%s => %v, want %s", tc.src, err, tc.msg)
		}
	}
}
func TestNative(t *testing.T) {
	for _, tc := range []struct {
		name, src, want string
		fail            bool
	}{
		{"calls", `void main(){
 println(fact(5)); println(1+2*3-4); println(show(1)+show(2));
 println(false && 1/0==0); println(true || 1/0==0);
 println("你\x00好"!="你\x00坏");println("你\x00好");
 println(-9223372036854775808 % -1);
 }
 int show(int i){println(i);return i;}
 int fact(int n){ if(n<=1){return 1;}else{return n*fact(n-1);} }`, "120\n3\n1\n2\n3\nfalse\ntrue\ntrue\n你\x00好\n0\n", false},
		{"values", `class Box {Item v;} class Item {int x;}
 void main(){Box b=Box(Item(08));Box c=b;c.v.x=10;while(c.v.x<20){c.v.x=c.v.x+1;}println(b.v.x);println(c.v.x);}`, "8\n20\n", false},
		{"array", "void main(){int[] a={9,2,3};a[1]=a[0]+a.length;println(a[1]);}", "12\n", false},
		{"bounds", "void main(){int[] a={1};a[-1]=2;}", "line 1: array index out of bounds\n", true},
		{"upper", "void main(){int[] a={1};println(a[1]);}", "line 1: array index out of bounds\n", true},
		{"overflow", "void main(){println(9223372036854775807+1);}", "line 1: integer overflow\n", true},
		{"divide", "void main(){\n println(1/0);}", "line 2: division by zero\n", true},
		{"min", "void main(){println(-9223372036854775808 / -1);}", "line 1: integer overflow\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "test.qiu")
			bin := filepath.Join(dir, "test")
			if err := os.WriteFile(path, []byte(tc.src), 0600); err != nil {
				t.Fatal(err)
			}
			if err := cli([]string{"build", path, "--release", "-o", bin}); err != nil {
				t.Fatal(err)
			}
			out, err := exec.Command(bin).CombinedOutput()
			if (err != nil) != tc.fail || string(out) != tc.want {
				t.Fatalf("got %q %v, want %q", out, err, tc.want)
			}
		})
	}
}
func BenchmarkCompile(b *testing.B) {
	src, err := os.ReadFile("examples/points.qiu")
	if err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := compile("points.qiu", string(src)); err != nil {
			b.Fatal(err)
		}
	}
}

func TestSourceSuffix(t *testing.T) {
	if err := cli([]string{"check", "examples/hello.qiu"}); err != nil {
		t.Fatal(err)
	}
	if err := cli([]string{"check", "hello.txt"}); err == nil || err.Error() != usage {
		t.Fatal("expected suffix error")
	}
	if err := cli([]string{"build", "examples/hello.qiu", "-o", filepath.Join(t.TempDir(), "out.qiu")}); err == nil {
		t.Fatal("source suffix accepted for binary")
	}
}
