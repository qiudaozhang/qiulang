package main

import (
	"os/exec"
	"strings"
	"testing"
	"text/scanner"
)

func TestIRDifferential(t *testing.T) {
	for _, tc := range []struct{ name, src, out, fail string }{
		{"collections", `void main(){List<String> a=["x"+1];Map<int,List<String>> m={1:a};
 Map<int,List<String>> old=m;a.set(0,"y"+2);m.put(1,a);a.clear();
 println(m[1][0]+old[1][0]);println(old.remove(1)&&old.isEmpty());}`, "y2x1\ntrue\n", ""},
		{"listTrap", `void main(){List<String> a=["x"+1];List<String> b=a;
 b[1]="bad"+2;}`, "", "line 2: array index out of bounds"},
		{"mapTrap", `void main(){Map<String,List<String>> m={"a":["x"+1]};
 println(m["k"+1][0]);}`, "", "line 2: missing map key"},
		{"classes", `class Item{String s;int n;}class Record{Item item;int value;}
 int edit(mut Item x){x.s="changed";x.n=9;return x.n;}
 int read(){return Item("tmp"+2,7).n;}
 void main(){Item x=Item("a"+1,1);Record r=Record(x,edit(x));
 println(r.item.s+r.item.n);println(x.s);println(read());}`, "a11\nchanged\n7\n", ""},
		{"classTrap", classWork + `void main(){Pair<String> p=Pair(Box("a"+1),Box("b"+2));
 println(step(p,0).left.value.byteAt(99));}`, "", "array index out of bounds"},
		{"strings", `T pick<T>(T x,int n){if(n>0){return pick(x,n-1);}return x;}
 String text(){byte[] b=new byte[1];b[0]=65;return String(b);}
 void main(){String a=pick("秋"+text(),2);a=a.substring(1,2)+String(-2)+true;
 println(a+"\x00"+pick(false,1));println(pick<int>(a.length,1));}`, "A-2true\x00false\n7\n", ""},
		{"stringTrap", `String failText(String x){byte[] b=new byte[1];b[0]=255;
 return String(b);}
 void main(){println(("outer"+1)+failText("inner"+2));}`, "", "line 2: invalid UTF-8"},
		{"sliceTrap", `void main(){String a="秋"+1;
 println(("x"+1)+a.byteSlice(1,3));}`, "", "line 2: invalid UTF-8 slice"},
		{"arrayOrder", `int change(mut int[] x){x[0]=9;return 1;}
 void main(){int[] a={2};byte[] b={255,0};
 println(a[0]+change(a));println(a[0]);println(b[0]);}`, "3\n9\n255\n", ""},
		{"arrayTrap", `int effect(){println(42);return 1;}
 void main(){int[] outer=new int[1]; byte[] b=new byte[2];
 b.resize(1);b[1]=effect();}`, "", "line 3: array index out of bounds"},
		{"flow", `int show(int a){println(a);return a;}
 int f(int x,int y){if(x<=0){return y;}else{return f(x-1,y*x);}}
 void print(bool b){println(b);return;}
 void main(){
 int i=0;while(i<5&&i!=3){i=i+1;}
 println(f(show(i),show(1)));print(!false&&(true||show(42)==0));
 print(false&&1/0==0);println(-9223372036854775808 % -1);
 if(i>=3){int n=08;println(-n);}else{int n=0;println(n);}
 }`, "3\n1\n6\ntrue\nfalse\n0\n-8\n", ""},
		{"overflow", `void main(){
 int a=-9223372036854775808;
 println(-a);
 }`, "", "line 3: integer overflow"},
		{"mixed", `int div(int n){
 return 7/n;}
 class Item{int n;}void main(){shared Item x=Item(42);List<String> a=["item"+42];println(div(0));}`, "", "line 2: division by zero"},
		{"reverse", `class Item{int n;}bool show(int n){shared Item x=Item(n);List<int> xs=[x.n];println("item"+xs[0]);return true;}
 void main(){println(show(4)||show(5));}`, "item4\ntrue\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dump, e := translate("ir.qiu", tc.src, outputIR)
			if e != nil || !strings.Contains(dump, "func ") || strings.Contains(dump, "legacy ") != (tc.name == "mixed" || tc.name == "reverse") {
				t.Fatalf("%v %s", e, dump)
			}
			var reference string
			for _, mode := range []outputMode{legacyC, outputC} {
				c, e := translate("ir.qiu", tc.src, mode)
				if e != nil {
					t.Fatal(e)
				}
				bin := compileTestC(t, c)
				cmd := exec.Command(bin)
				var stderr strings.Builder
				cmd.Stderr = &stderr
				out, err := cmd.Output()
				if cmd.ProcessState == nil {
					t.Fatal(err)
				}
				status := 0
				if tc.fail != "" {
					status = 1
				}
				diag := stderr.String()
				if cmd.ProcessState.ExitCode() != status || string(out) != tc.out || !strings.Contains(diag, " live=0 ") || !strings.HasSuffix(diag, tc.fail+"\n") || mode == outputC && diag != reference {
					t.Fatalf("mode=%v: %q %s %v", mode, out, diag, err)
				}
				reference = diag
			}
		})
	}
}

func TestIRVerify(t *testing.T) {
	pos := scanner.Position{Filename: "bad.qiu", Line: 1, Column: 1}
	d := &decl{start: 1, name: token{text: "main", pos: pos}, ret: token{text: "void"}}
	c := instruction{pos: pos, op: "const", dst: "a", typ: "int", args: []string{"1"}}
	b := instruction{pos: pos, op: "const", dst: "b", typ: "bool", args: []string{"true"}}
	op := func(name string, args ...string) instruction { return instruction{pos: pos, op: name, args: args} }
	for i, code := range [][]instruction{
		{c, c}, {c, op("if", "a"), op("end")}, {op("print", "missing")}, {op("end")}, {op("loop"), op("end")},
		{b, op("if", "b"), c, op("end"), op("print", "a")}, {b, op("if", "b")}, {op("return"), op("return")},
		{c, op("store", "a", "a")}, {c, b, {pos: pos, op: "checked.add", dst: "z", typ: "int", args: []string{"a", "b"}}},
		{{pos: pos, op: "call", typ: "void", callee: "unknown"}}, {{op: "return"}},
	} {
		f := &functionIR{decl: d, code: code}
		if f.verify(nil) == nil {
			t.Fatalf("accepted malformed IR %d", i)
		}
	}
}

func TestIRDump(t *testing.T) {
	src := "int add(int n){return n+1;}\nvoid main(){println(add(2));}"
	dump, err := translate("sample.qiu", src, outputIR)
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"func add(v_n: int) -> int", "checked.add", "@1:24", "call add", "func main() -> void"} {
		if !strings.Contains(dump, part) {
			t.Fatalf("missing %q in %s", part, dump)
		}
	}
	if strings.Contains(dump, "legacy") || strings.Contains(dump, "INT64_C") {
		t.Fatal(dump)
	}
}
