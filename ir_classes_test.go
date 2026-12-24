package main

import (
	"os"
	"strings"
	"testing"
	"text/scanner"
)

func TestIRClassExample(t *testing.T) {
	src, err := os.ReadFile("examples/classes.qiu")
	if err != nil {
		t.Fatal(err)
	}
	requireFullIR(t, string(src), "func rename(mut v_name: Box<String>", "func update(borrow v_original: Entry", "class.field .name", "class.local", "class.new", "class.return", "class.guard")
	runCollection(t, collectionBinary(t, string(src)), "秋1\n秋浪2\n", "", -1)
	requireFullIR(t, `import std.errors; class Box<T>{T item;}
 void main(){Result<Box<String>> r=success(Box("a"+1));println(r.value.item);}`, "call success<Box<String>>", "Result<Box<String>>")
	dump, err := translate("nested.qiu", `class Inner{List<int> nums;}class Outer{Inner item;}
 int read(Outer x){return x.item.nums[0];}void main(){}`, outputIR)
	if err != nil || !strings.Contains(dump, "func read(") {
		t.Fatalf("%v %s", err, dump)
	}
}

const classWork = `
class Box<T>{T value;}
class Pair<T>{Box<T> left; Box<T> right;}
T copy<T>(T x){return x;}
void reset(mut Box<String> b,String s){b=Box(s+"!");}
Pair<String> step(Pair<String> input,int n){
 Pair<String> p=copy(input);
 p.left=p.left;
 p.right=p.left;
 String next=p.right.value+n;reset(p.left,next);
 if(n%2==0){Pair<String> q=Pair(p.left,p.right);return q;}
 return p;
}
`

func TestIRClassCleanup(t *testing.T) {
	src := classWork + `void main(){
 Pair<String> p=Pair(Box("a"+1),Box("b"+2));
 Pair<String> q=step(p,0);
 q=step(q,1);
 println(q.left.value+q.right.value+p.right.value);
 }`
	requireFullIR(t, src, "class.copy", "class.replace", "call copy<Pair<String>>")
	bin := collectionBinary(t, src)
	n, _ := runCollection(t, bin, "a10!1!a10!b2\n", "", -1)
	if n != 8 {
		t.Fatalf("allocations=%d", n)
	}
	for i := 0; i < n; i++ {
		got, _ := runCollection(t, bin, "", "out of memory", i)
		if got != i {
			t.Fatalf("limit=%d got=%d", i, got)
		}
	}
	loop := classWork + `void main(){Pair<String> p=Pair(Box("a"+1),Box("b"+2));
 int i=0;while(i<10000){Pair<String> q=step(p,i);i=i+1;}
 println(p.left.value);}`
	requireFullIR(t, loop)
	n, peak := runCollection(t, collectionBinary(t, loop), "a1\n", "", -1)
	if n != 20002 || peak != 4 {
		t.Fatalf("allocations=%d peak=%d", n, peak)
	}
}

func TestIRClassVerifier(t *testing.T) {
	pos := scanner.Position{Filename: "bad.qiu", Line: 1, Column: 1}
	typ := func(name string) token { return token{text: name, pos: pos} }
	field := func(name, kind string) binding { return binding{name: typ(name), typ: typ(kind)} }
	classes := map[string]*decl{"Box": {fields: []binding{field("s", "String")}}, "Pair": {fields: []binding{field("a", "Box"), field("b", "Box")}}}
	param := field("p", "Pair")
	param.mut = true
	d := &decl{start: 1, name: typ("test"), ret: typ("void"), fields: []binding{param, field("r", "Box")}}
	mut := field("a", "Box")
	mut.mut = true
	funcs := map[string]*decl{"edit": {start: 1, ret: typ("void"), fields: []binding{mut, field("b", "Box")}}}
	op := func(name, dst, kind string, args ...string) instruction {
		return instruction{pos: pos, op: name, dst: dst, typ: kind, args: args}
	}
	proj := func(dst, kind, root, name string) instruction {
		x := op("class.field", dst, kind, root)
		x.field = name
		return x
	}
	a := proj("a", "Box", "v_p", "a")
	b := proj("b", "Box", "v_p", "b")
	call := op("call", "", "void", "a", "b")
	call.callee = "edit"
	copyBox := op("class.copy", "tmp", "Box", "v_r")
	drop := op("temp.drop", "", "")
	for i, code := range [][]instruction{
		{a, b, call},
		{proj("s", "String", "v_r", "s"), op("string.replace", "", "", "s", "s")},
		{proj("s", "int", "v_r", "s")},
		{proj("s", "String", "v_r", "missing")},
		{copyBox, proj("s", "String", "tmp", "s"), drop, op("print", "", "", "s")},
		{op("class.new", "x", "Box", "v_r"), drop},
		{op("class.local", "x", "Box", "v_r")},
		{op("class.replace", "", "", "v_r", "v_r")},
	} {
		f := functionIR{decl: d, classes: classes, managed: map[string]bool{"Box": true, "Pair": true}, code: code}
		if f.verify(funcs) == nil {
			t.Fatalf("accepted invalid class IR %d", i)
		}
	}
}
