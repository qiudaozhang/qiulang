package main

import (
	"os"
	"strings"
	"testing"
	"text/scanner"
)

func TestIRCollectionExample(t *testing.T) {
	src, err := os.ReadFile("examples/collections.qiu")
	if err != nil {
		t.Fatal(err)
	}
	requireFullIR(t, string(src), "collection.empty", "collection.get", "collection.unique", "collection.allocate", "collection.append", "collection.store", "collection.value", "call @runtime_add<String>", "call @runtime_put<String,int>")
	runCollection(t, collectionBinary(t, string(src)), "秋浪的分数是 90\n0\n", "", -1)
}

const collectionWork = `
class Book<T>{List<T> row; Map<String,List<T>> pages;}
Book<String> edit(Book<String> original,int i){
 Book<String> b=original;
 b.row.add("item"+i);
 b.pages["key"]=b.row;
 b.row.clear();
 if(i%2==0){return b;}
 b.pages.put("key",b.pages["key"]);
 return b;
}
void main(){
 List<String> first=["old"+1];
 Map<String,List<String>> pages={"key":first};
 Book<String> b=Book(first,pages);
 int i=0;
 while(i<10000){
   List<String> row=edit(b,i).pages["key"];
   if(row.length!=2 || row[0]!="old1"){println(false);}
   i=i+1;
 }
 println(b.pages["key"].length);
}`

func TestIRCollectionCleanup(t *testing.T) {
	requireFullIR(t, collectionWork, "class.copy", "collection.clear", "collection.store", "collection.value", "call @runtime_get<String,List<String>>")
	bin := collectionBinary(t, collectionWork)
	n, peak := runCollection(t, bin, "1\n", "", -1)
	t.Logf("allocations=%d peak=%d", n, peak)
	if n != 30003 || peak != 6 {
		t.Fatalf("allocations=%d peak=%d", n, peak)
	}
}

func TestIRCollectionFailures(t *testing.T) {
	// Exercise both return paths, including a replacement of the existing key.
	src := strings.Replace(collectionWork, "i<10000", "i<2", 1)
	requireFullIR(t, src)
	bin := collectionBinary(t, src)
	n, _ := runCollection(t, bin, "1\n", "", -1)
	if n != 9 {
		t.Fatalf("allocations=%d", n)
	}
	for i := 0; i < n; i++ {
		got, _ := runCollection(t, bin, "", "out of memory", i)
		if got != i {
			t.Fatalf("limit=%d allocations=%d", i, got)
		}
	}
}

func TestIRCollectionVerifier(t *testing.T) {
	pos := scanner.Position{Filename: "test.qiu", Line: 1, Column: 1}
	typ := func(name string) token { return token{text: name, pos: pos} }
	const list = "List<String>"
	d := &decl{start: 1, name: typ("test"), ret: typ("void"), fields: []binding{{name: typ("xs"), typ: typ(list)}, {name: typ("i"), typ: typ("int")}}}
	op := func(name, dst, kind string, args ...string) instruction {
		return instruction{pos: pos, op: name, dst: dst, typ: kind, args: args}
	}
	empty := op("collection.empty", "a", list)
	drop := op("temp.drop", "", "")
	get := op("collection.get", "value", "String", "v_xs", "v_i")
	for i, code := range [][]instruction{
		{op("collection.clear", "", "void", "v_xs")},
		{op("collection.get", "x", "int", "v_xs", "v_i")},
		{op("collection.get", "x", "String", "v_xs", "v_xs"), drop},
		{empty, op("collection.erase", "", "void", "a", "v_i"), drop},
		{empty, drop, op("collection.size", "n", "int", "a")},
		{get, drop, op("print", "", "", "value")},
		{get},
	} {
		f := functionIR{decl: d, managed: map[string]bool{list: true, "String": true}, code: code}
		if f.verify(nil) == nil {
			t.Fatalf("accepted invalid collection IR %d", i)
		}
	}
}
