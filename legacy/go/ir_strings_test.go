package main

import (
	"os"
	"strings"
	"testing"
	"text/scanner"
)

func TestIRStringExample(t *testing.T) {
	src, err := os.ReadFile("examples/strings.qiu")
	if err != nil {
		t.Fatal(err)
	}
	requireFullIR(t, string(src), "func choose<int>(", "call choose<String>", "string.param.retain", "string.return.retain", "temp.drop", "string.bytes.take")
	runCollection(t, collectionBinary(t, string(src)), "秋浪 1\n", "", -1)
	dump, err := translate("test.qiu", "import std.strings;void main(){println(trim(toLower(\" A \")));}", outputIR)
	if err != nil || !strings.Contains(dump, "func trim(") || !strings.Contains(dump, "func @strings_changeCase(") || !strings.Contains(dump, "func split(") {
		t.Fatalf("%v\n%s", err, dump)
	}
}

func TestIRStringFaults(t *testing.T) {
	src := `T id<T>(T x){T y=x;return y;}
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
 void main(){String x="甲"+"乙";println(build(x));}`
	requireFullIR(t, src, "string.bytes.copy", "string.replace", "string.guard", "call id<bool>", "string.substring", "string.contains")
	bin := collectionBinary(t, src)
	n, _ := runCollection(t, bin, "乙ABC0\n", "", -1)
	if n != 12 {
		t.Fatalf("allocations %d", n)
	}
	for i := 0; i < n; i++ {
		got, _ := runCollection(t, bin, "", "out of memory", i)
		if got != i {
			t.Fatalf("limit %d got %d", i, got)
		}
	}
}

func TestIRStringLoop(t *testing.T) {
	src := `String part(String s){
 s=s;
 if(s.byteLength>3){return s.byteSlice(0,3);}
 return s;
 }
 void main(){
 int i=0;
 while(i<10000 && ("x"+i).contains("x")){
 String s=part("秋"+i);
 if(s!="秋"||false&&s.byteAt(-1)==0){println(0);}
 i=i+1;
 }
 println(i);
 }`
	requireFullIR(t, src, "string.byteSlice", "string.byteAt", "string.byteLength")
	n, peak := runCollection(t, collectionBinary(t, src), "10000\n", "", -1)
	if n != 20000 || peak != 1 {
		t.Fatalf("allocations=%d peak=%d", n, peak)
	}
}

func TestIRStringVerifier(t *testing.T) {
	pos := scanner.Position{Filename: "bad.qiu", Line: 1, Column: 1}
	d := &decl{start: 1, name: token{text: "bad", pos: pos}, ret: token{text: "void"}}
	op := func(name, dst, typ string, args ...string) instruction {
		return instruction{pos: pos, op: name, dst: dst, typ: typ, args: args}
	}
	lit := op("string.literal", "s", "String", `"ok"`)
	tmp := op("string.retain", "t", "String", "s")
	drop := op("temp.drop", "", "")
	pop := op("guard.drop", "", "")
	n := op("const", "n", "int", "1")
	alloc := op("array.alloc.guarded", "b", "byte[]", "n")
	take := op("string.bytes.take", "text", "String", "b")
	for i, code := range [][]instruction{
		{lit, tmp}, {lit, tmp, drop, op("print", "", "", "t")}, {lit, drop},
		{lit, op("string.replace", "", "", "s", "s")},
		{lit, op("string.local.retain", "x", "String", "s"), op("print", "", "", "x"), op("string.guard", "", "", "x"), pop},
		{lit, tmp, n, alloc, drop, pop},
		{n, alloc, take, op("array.resize", "", "", "b", "n"), drop, pop},
		{n, op("checked.byte", "c", "byte", "n"), op("array.literal", "b", "byte[]", "c"), take, drop},
		{lit, op("string.return.retain", "r", "String", "s"), op("return", "", "")},
		{op("string.literal", "s", "String", `"\xff"`)},
	} {
		f := functionIR{decl: d, code: code}
		if f.verify(nil) == nil {
			t.Fatalf("accepted malformed IR %d", i)
		}
	}
}
