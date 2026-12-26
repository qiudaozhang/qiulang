package main

import (
	"os"
	"strings"
	"testing"
	"text/scanner"
)

func TestIRSharedExample(t *testing.T) {
	src, err := os.ReadFile("examples/memory.qiu")
	if err != nil {
		t.Fatal(err)
	}
	requireFullIR(t, string(src), "shared.new", "shared.alias", "shared.guard")
	runCollection(t, collectionBinary(t, string(src)), "3\n4\n", "", -1)
}

func TestIRSharedNameReuse(t *testing.T) {
	src := `class P { int x; }
 void main() {
   if (true) {
     shared P p = P(1);
     shared P q = p;
     println(q.x);
   }
   int p = 2;
   P q = P(3);
   println(p);
   println(q.x);
 }`
	requireFullIR(t, src, "shared.new", "shared.alias")
	runCollection(t, collectionBinary(t, src), "1\n2\n3\n", "", -1)
}

func TestIRSharedCleanup(t *testing.T) {
	src := `class P {int x;}
 void roundtrip(int i){shared P x=P(i);int[] a=new int[32];
 if(i%2==0){shared P y=x;int[] b=new int[1];b[0]=y.x;return;}
 a[0]=x.x;}
 void main(){int i=0;while(i<10000){int[] v=new int[1];roundtrip(i);i=i+1;}println(i);}`
	requireFullIR(t, src, "shared.new", "shared.alias", "shared.guard", "guard.drop")
	n, peak := runCollection(t, collectionBinary(t, src), "10000\n", "", -1)
	if n != 35000 || peak != 4 {
		t.Fatalf("allocations=%d peak=%d", n, peak)
	}
}

func TestIRSharedFaults(t *testing.T) {
	src := `class Box<T> { T value; }
 String work(int n) {
   Box<String> seed = Box("x" + n);
   shared Box<String> a = seed;
   shared Box<String> b = a;
   int[] pad = new int[1];
   pad[0] = a.value.length + b.value.length;
   return a.value + b.value + pad[0];
 }
 void main(){println(work(3));}`
	requireFullIR(t, src, "shared.new", "shared.alias", "shared.guard")
	bin := collectionBinary(t, src)
	n, peak := runCollection(t, bin, "x3x34\n", "", -1)
	if n != 5 || peak != 5 {
		t.Fatalf("allocations=%d peak=%d", n, peak)
	}
	for limit := 0; limit < n; limit++ {
		got, _ := runCollection(t, bin, "", "out of memory", limit)
		if got != limit {
			t.Fatalf("limit=%d allocations=%d", limit, got)
		}
	}
}

func TestIRSharedManagedReturn(t *testing.T) {
	src := `class Box<T> { T value; }
 Box<String> snapshot(Box<String> p) {
   shared Box<String> a = p;
   if (true) { shared Box<String> b = a; return b; }
   return p;
 }
 void main() {
   Box<String> base = Box("a" + "b");
   Box<String> s = snapshot(base);
   println(s.value + base.value);
 }`
	requireFullIR(t, src, "shared.new", "shared.alias", "shared.guard", "class.return")
	bin := collectionBinary(t, src)
	n, _ := runCollection(t, bin, "abab\n", "", -1)
	if n != 3 {
		t.Fatalf("allocations=%d", n)
	}
	for limit := 0; limit < n; limit++ {
		got, _ := runCollection(t, bin, "", "out of memory", limit)
		if got != limit {
			t.Fatalf("limit=%d allocations=%d", limit, got)
		}
	}
}

func TestIRSharedReject(t *testing.T) {
	for _, tc := range []struct{ src, msg string }{
		{"class P{int x;}class Pair{P a;P b;}void edit(mut P p){p.x=1;}" +
			"void bad(){shared P p=P(1);edit(p);}void main(){}", "可写"},
		{"class P{int x;}class Pair{P a;P b;}" +
			"void bad(){shared Pair p=Pair(P(1),P(2));p.a.x=3;}void main(){}", "只读"},
		{"class P{int x;}class Pair{P a;P b;}" +
			"void bad(){shared P p=P(1);p=P(2);}void main(){}", "只读"},
		{"class P{int x;}class Pair{P a;P b;}" +
			"void bad(){shared int a=2;}void main(){}", "只支持"},
		{"class P{List<int> x;}void bad(){shared P p=P(List<int>());p.x.add(1);}void main(){}", "只读"},
	} {
		_, err := translate("bad.qiu", tc.src, outputIR)
		if err == nil || !strings.Contains(err.Error(), tc.msg) || strings.Contains(err.Error(), "IR") {
			t.Fatalf("%s: got %v, want %s", tc.src, err, tc.msg)
		}
	}
}

func TestIRSharedVerifier(t *testing.T) {
	pos := scanner.Position{Filename: "bad.qiu", Line: 1, Column: 1}
	typ := func(name string) token { return token{text: name, pos: pos} }
	field := func(name, kind string) binding { return binding{name: typ(name), typ: typ(kind)} }
	classes := map[string]*decl{
		"P": {fields: []binding{field("x", "int")}},
		"Q": {fields: []binding{field("x", "int")}},
		"S": {fields: []binding{field("s", "String")}},
	}
	d := &decl{start: 1, name: typ("test"), ret: typ("void")}
	mut := field("p", "P")
	mut.mut = true
	funcs := map[string]*decl{
		"edit": {start: 1, ret: typ("void"), fields: []binding{mut}},
	}
	op := func(name, dst, kind string, args ...string) instruction {
		return instruction{pos: pos, op: name, dst: dst, typ: kind, args: args}
	}
	one := op("const", "one", "int", "1")
	a := []instruction{one, op("class.new", "a", "P", "one")}
	fresh := []instruction{op("shared.new", "s", "P", "a"), op("shared.guard", "", "", "s")}
	join := func(groups ...[]instruction) []instruction {
		var code []instruction
		for _, g := range groups {
			code = append(code, g...)
		}
		return code
	}
	drop := op("guard.drop", "", "")
	ret := op("return", "", "")
	lit := op("string.literal", "lit", "String", `"a"`)
	proj := op("class.field", "f", "int", "s")
	proj.field = "x"
	sval := []instruction{lit, op("class.new", "sv", "S", "lit")}
	sfresh := []instruction{op("shared.new", "ss", "S", "sv"), op("shared.guard", "", "", "ss")}
	sfield := op("class.field", "sf", "String", "ss")
	sfield.field = "s"
	for i, tc := range []struct {
		code    []instruction
		managed map[string]bool
	}{
		{join([]instruction{lit, op("shared.new", "s", "String", "lit")}), nil},
		{join(a, []instruction{op("shared.new", "s", "P", "one")}), nil},
		{join(a, fresh, []instruction{op("shared.new", "t", "P", "s")}), nil},
		{join(a, []instruction{op("shared.alias", "t", "P", "a")}), nil},
		{join(a, fresh, []instruction{op("shared.alias", "t", "Q", "s")}), nil},
		{join(a, []instruction{op("shared.new", "s", "P", "a"), op("shared.guard", "", "", "a")}), nil},
		{join(a, fresh, []instruction{op("shared.guard", "", "", "s")}), nil},
		{join(a, []instruction{op("shared.new", "s", "P", "a"), op("shared.new", "t", "P", "a")}), nil},
		{join(a, fresh, []instruction{ret}), nil},
		{join(a, []instruction{op("shared.new", "s", "P", "a"), drop}), nil},
		{join(a, fresh, []instruction{op("shared.new", "s", "P", "a")}), nil},
		{join(a, fresh), map[string]bool{"P": true}},
		{join(a, fresh, []instruction{proj, op("store", "", "", "f", "one"), drop}), nil},
		{join(a, fresh, []instruction{op("class.replace", "", "", "s", "s"), drop}), nil},
		{join(a, fresh, []instruction{{pos: pos, op: "call", typ: "void", callee: "edit", args: []string{"s"}}, drop}), nil},
		{join(a, []instruction{
			op("string.literal", "l1", "String", `"a"`),
			op("string.literal", "l2", "String", `"b"`),
			op("string.concat", "cat", "String", "l1", "l2"),
			op("shared.new", "s", "P", "a"),
			op("shared.guard", "", "", "s"),
		}), nil},
		{join(sval, sfresh, []instruction{sfield, op("string.replace", "", "", "sf", "sf"), drop}), nil},
	} {
		f := functionIR{decl: d, classes: classes, managed: tc.managed, code: tc.code}
		if f.verify(funcs) == nil {
			t.Fatalf("accepted invalid shared IR %d", i)
		}
	}
	valid := join(a, fresh, []instruction{drop, ret})
	if err := (&functionIR{decl: d, classes: classes, code: valid}).verify(funcs); err != nil {
		t.Fatalf("rejected valid shared IR: %v", err)
	}
	managed := map[string]bool{"P": true}
	validTemp := join(a, []instruction{
		op("shared.new", "s", "P", "a"), op("temp.drop", "", ""),
		op("shared.guard", "", "", "s"), drop, ret,
	})
	if err := (&functionIR{decl: d, classes: classes, managed: managed, code: validTemp}).verify(funcs); err != nil {
		t.Fatalf("rejected valid shared temp IR: %v", err)
	}
	alias := join(a, fresh, []instruction{
		op("shared.alias", "t", "P", "s"), op("shared.guard", "", "", "t"),
		drop, drop, ret,
	})
	if err := (&functionIR{decl: d, classes: classes, code: alias}).verify(funcs); err != nil {
		t.Fatalf("rejected valid shared alias IR: %v", err)
	}
}
