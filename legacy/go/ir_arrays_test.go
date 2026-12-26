package main

import (
	"os"
	"strings"
	"testing"
	"text/scanner"
)

func requireFullIR(t *testing.T, src string, ops ...string) {
	t.Helper()
	dump, err := translate("arrays.qiu", src, outputIR)
	if err != nil || strings.Contains(dump, "legacy ") {
		t.Fatalf("expected full IR: %v\n%s", err, dump)
	}
	for _, op := range ops {
		if !strings.Contains(dump, op) {
			t.Fatalf("missing %q in %s", op, dump)
		}
	}
}

func TestIRArrayLibrary(t *testing.T) {
	src, err := os.ReadFile("examples/arrays.qiu")
	if err != nil {
		t.Fatal(err)
	}
	requireFullIR(t, string(src), "func sum(borrow ", "func fill(mut ", "array.alloc.guarded", "array.length", "checked.index", "array.load", "array.store", "guard.drop")
}

func TestIRArrayFaults(t *testing.T) {
	src := `int read(byte[] a,byte[] b){return a[0]+b[0];}
 int inner(mut int[] x,mut byte[] b){
   int[] y=new int[2];
   byte[] tmp=new byte[1];
   tmp[0]=255;
   tmp.resize(4);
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
 }`
	requireFullIR(t, src, "array.resize", "checked.byte", "borrow v_a: byte[]", "mut v_x: int[]")
	bin := collectionBinary(t, src)
	n, peak := runCollection(t, bin, "510\n255\n", "", -1)
	if n != 8 || peak != 5 {
		t.Fatalf("allocations=%d peak=%d", n, peak)
	}
	for limit := 0; limit < n; limit++ {
		got, _ := runCollection(t, bin, "", "out of memory", limit)
		if got != limit {
			t.Fatalf("limit=%d allocations=%d", limit, got)
		}
	}
}

func TestIRArrayLoop(t *testing.T) {
	src := `void step(mut byte[] b,int i){
 byte[] temp=new byte[4];
 if(i%2==0){int[] x=new int[1];b[0]=x[0];return;}
 temp.resize(16);b[0]=temp[15];
 }
 void main(){
 int i=0;while(i<10000){
 int[] a=new int[1];byte[] b=new byte[1];step(b,i);
 i=i+1+a[0]+b[0];
 }println(i);
 }`
	requireFullIR(t, src)
	n, peak := runCollection(t, collectionBinary(t, src), "10000\n", "", -1)
	if n != 40000 || peak != 4 {
		t.Fatalf("allocations=%d peak=%d", n, peak)
	}
}

func TestIRArrayBounds(t *testing.T) {
	for _, tc := range []struct{ body, fail string }{
		{"a[-1]=3;", "array index out of bounds"},
		{"println(a[a.length]);", "array index out of bounds"},
		{"b.resize(0);println(b[0]);", "array index out of bounds"},
		{"b.resize(2);b[2]=1;", "array index out of bounds"},
		{"b[0]=-1;", "byte out of range"},
		{"byte[] x={0,256};", "byte out of range"},
		{"b.resize(-1);", "negative array length"},
		{"int[] x=new int[-1];", "negative array length"},
		{"int[] x=new int[9223372036854775807];", "array too large"},
		{"b.resize(9223372036854775807);", "array too large"},
	} {
		t.Run(tc.body, func(t *testing.T) {
			src := "void bad(int[] r){int[] a=new int[1];byte[] b=new byte[1];" + tc.body + "}void main(){int[] outer=new int[1];bad(outer);}"
			requireFullIR(t, src)
			runCollection(t, collectionBinary(t, src), "", tc.fail, -1)
		})
	}
}

func TestIRArrayReject(t *testing.T) {
	for _, src := range []string{
		"void f(mut int[] a,int n){} void main(){int[] x={1};f(x,x[0]);}",
		"void f(byte[] a,int n){} int edit(mut byte[] b){return 1;} void main(){byte[] x={1};f(x,edit(x));}",
		"void f(mut byte[] b){b.resize(1);}void main(){}",
		"void main(){byte[] b={1};b.resize(2);}",
		"void main(){int[] a={1};println(a==a);}",
		"void main(){int[] a={1};println(a[false]);}",
	} {
		if _, err := translate("bad.qiu", src, outputIR); err == nil || strings.Contains(err.Error(), "IR") {
			t.Fatalf("expected source error: %s: %v", src, err)
		}
	}
}

func TestIRArrayVerifier(t *testing.T) {
	pos := scanner.Position{Filename: "arrays.qiu", Line: 1, Column: 1}
	d := &decl{start: 1, name: token{text: "f", pos: pos}, ret: token{text: "void"}, fields: []binding{{typ: token{text: "byte[]"}, name: token{text: "r"}}}}
	op := func(name, dst, typ string, args ...string) instruction {
		return instruction{pos: pos, op: name, dst: dst, typ: typ, args: args}
	}
	size := op("const", "n", "int", "1")
	alloc := op("array.alloc.guarded", "b", "byte[]", "n")
	drop := op("guard.drop", "", "")
	idx := op("checked.index", "i", irIndexType, "b", "n")
	load := op("array.load", "v", "int", "b", "i")
	resize := op("array.resize", "", "", "b", "n")
	for i, code := range [][]instruction{
		{size, alloc}, {size, alloc, drop, drop}, {size, alloc, op("return", "", "")},
		{size, alloc, drop, resize}, {size, alloc, idx, resize, load, drop},
		{size, alloc, idx, op("array.load", "v", "int", "v_r", "i"), drop},
		{size, alloc, op("array.load", "v", "int", "b", "n"), drop},
		{size, alloc, idx, op("array.store", "", "", "b", "i", "n"), drop},
		{size, op("array.resize", "", "", "v_r", "n")},
		{size, op("checked.index", "i", irIndexType, "v_r", "n"), op("checked.byte", "val", "byte", "n"), op("array.store", "", "", "v_r", "i", "val")},
		{size, op("array.literal", "b", "byte[]", "n")},
	} {
		f := functionIR{decl: d, code: code}
		if f.verify(nil) == nil {
			t.Fatalf("accepted malformed array IR %d", i)
		}
	}
}
