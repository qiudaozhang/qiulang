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

func buildCheckerDump(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "checker-dump")
	if err := cli([]string{"build", "compiler/checker_dump.qiu", "-o", bin}); err != nil {
		t.Fatal(err)
	}
	return bin
}

func runCheckerDump(t *testing.T, bin, path string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(bin, path)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	code := 0
	if err != nil {
		exit, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("run checker dump: %v", err)
		}
		code = exit.ExitCode()
	}
	return stdout.String(), stderr.String(), code
}

func decodeHexField(t *testing.T, s string) string {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("bad hex field %q: %v", s, err)
	}
	return string(b)
}

func normalizeGoPrivateName(modules *moduleSet, s string) string {
	if modules != nil {
		for _, m := range modules.OrderedModules() {
			if m.PrivatePrefix != "" {
				s = strings.ReplaceAll(s, m.PrivatePrefix+"_", "_")
			}
		}
	}
	return s
}

type checkerDumpSummary struct {
	functions []string
	types     []string
	managed   []string
	natives   []string
}

func parseCheckerDumpSuccess(t *testing.T, out string) checkerDumpSummary {
	t.Helper()
	var s checkerDumpSummary
	for _, line := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
		fields := strings.Split(line, "\t")
		if len(fields) < 2 {
			t.Fatalf("bad checker dump line %q", line)
		}
		switch fields[0] {
		case "F":
			s.functions = append(s.functions, decodeHexField(t, fields[1]))
		case "T":
			s.types = append(s.types, decodeHexField(t, fields[1]))
		case "M":
			s.managed = append(s.managed, decodeHexField(t, fields[1]))
		case "A":
			s.natives = append(s.natives, decodeHexField(t, fields[1]))
		case "X":
			if len(fields) != 8 {
				t.Fatalf("bad X line %q", line)
			}
		default:
			t.Fatalf("unexpected success line %q", line)
		}
	}
	return s
}

func goFrontendSummary(t *testing.T, path, src string) (checkerDumpSummary, *moduleSet) {
	t.Helper()
	p, _, modules, err := runFrontend(path, src, DefaultBuildContext(), DefaultGlobalResources(), nil, false)
	if err != nil {
		t.Fatalf("Go frontend rejected valid source %s: %v", path, err)
	}
	var s checkerDumpSummary
	for _, f := range p.irList {
		s.functions = append(s.functions, normalizeGoPrivateName(modules, f.decl.name.text))
	}
	for _, name := range p.definedOrder {
		s.types = append(s.types, normalizeGoPrivateName(modules, name))
	}
	for name := range p.managed {
		s.managed = append(s.managed, normalizeGoPrivateName(modules, name))
	}
	sort.Strings(s.managed)
	for _, d := range p.declared {
		if d.category == declCategoryNative {
			s.natives = append(s.natives, normalizeGoPrivateName(modules, d.name.text))
		}
	}
	return s, modules
}

func compareStrings(t *testing.T, what string, want, got []string) {
	t.Helper()
	if len(want) != len(got) {
		t.Fatalf("%s count want %d (%v), got %d (%v)", what, len(want), want, len(got), got)
	}
	for i := range want {
		if want[i] != got[i] {
			t.Fatalf("%s[%d] want %q, got %q\nwant %v\ngot  %v", what, i, want[i], got[i], want, got)
		}
	}
}

func TestCheckerRewriteValidSources(t *testing.T) {
	bin := buildCheckerDump(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "valid.qiu")
	cases := []struct {
		name string
		src  string
	}{
		{"empty main", "void main(){}"},
		{"locals and println", "void main(){int x=1;bool b=true;String s=\"a\"+1+false;println(x);println(b);println(s);}"},
		{"operators", "void main(){println(1+2*3-4==3&&!false||true);println(1/2%3);println(1<2);println(\"a\"==\"b\");}"},
		{"unary min", "void main(){println(-9223372036854775808);}"},
		{"string conversion", "void main(){println(String(1));println(String(true));}"},
		{"arrays", "void main(){int[] a={1,2};byte[] b=new byte[2];a[0]=a[1]+b[0];println(a.length);b.resize(1);println(b[0]);}"},
		{"array params", "import std.arrays;void main(){int[] a={1,2};fill(a,3);println(sum(a));}"},
		{"classes", "class P{int x;String s;}class Q{P p;}void main(){P p=P(1,\"a\");Q q=Q(p);q.p.x=2;println(q.p.x);}"},
		{"shared", "class P{int x;}void edit(mut P p){p.x=1;}void main(){P p=P(1);shared P s=p;shared P t=s;P copy=s;edit(copy);println(s.x+t.x);}"},
		{"collections", "void main(){List<int> a=[1,2];a.add(3);a[0]=2;a.set(1,4);println(a[0]+a.get(1)+a.indexOf(3));Map<String,int> m={\"a\":1};m[\"b\"]=2;m.put(\"c\",3);println(m[\"a\"]+m.getOrDefault(\"z\",0));println(m.containsKey(\"b\"));m.remove(\"a\");List<String> ks=m.keys();println(ks.length);}"},
		{"nested collections", "void main(){List<List<int>> a=[[1]];a.add([2]);Map<String,List<int>> m={\"a\":[1]};println(m[\"a\"][0]);}"},
		{"collection empty", "void main(){List<int> a=[];Map<String,int> m={};List<int> b=List();Map<String,int> c=Map();a.clear();m.clear();}"},
		{"collection methods", "void main(){List<String> a=[\"a\"];println(a.contains(\"a\"));println(a.isEmpty());println(a.length);println(a.size());Map<int,int> m={};println(m.isEmpty());println(m.length);}"},
		{"string methods", "void main(){String s=\"hello\";println(s.length);println(s.size);println(s.byteLength);println(s.isEmpty());println(s.contains(\"ell\"));println(s.byteAt(0));println(s.substring(0,2));println(s.byteSlice(1,3));}"},
		{"control flow", "int f(int n){int sum=0;int i=0;while(i<n){if(i%2==0){sum=sum+i;}else{sum=sum+1;}i=i+1;}return sum;}void main(){println(f(4));}"},
		{"early return", "int f(bool b){if(b){return 1;}else{return 2;}}void main(){println(f(true));}"},
		{"generic function", "T id<T>(T x){return x;}void main(){println(id(1));println(id<int>(2));println(id(\"a\"));}"},
		{"generic class", "class Box<T>{T value;}void main(){Box<int> b=Box(1);Box<String> s=Box<String>(\"x\");println(b.value);println(s.value);}"},
		{"generic collections", "class Pair<K,V>{K key;V value;}T id<T>(T x){return x;}List<T> one<T>(T x){return [x];}void main(){Pair<int,String> p=Pair(1,\"a\");List<Pair<int,String>> xs=one(p);println(xs[0].value);}"},
		{"generic collection function", "void main(){List<int> a=[1];append(a,2);println(a[0]);}void append<T>(mut List<T> a,T x){a.add(x);}"},
		{"map map collection", "void main(){Map<String,List<int>> m={};m[\"a\"]=[1];List<int> v=m[\"a\"];v.add(2);m[\"a\"]=v;println(m[\"a\"][1]);}"},
		{"imports std", "import std.strings;import std.math;void main(){println(trim(\" a \"));println(max(1,2));}"},
		{"import std errors", "import std.errors;void main(){Result<int> r=success(1);println(r.value);}"},
		{"all std modules", "import std.args;import std.arrays;import std.diagnostics;import std.errors;import std.files;import std.json;import std.math;import std.strings;import std.test;import std.time;void main(){}"},
		{"unused generic not checked", "void main(){} T bad<T>(T x){int y=true;return x;}"},
		{"generic instance checked", "void main(){println(id(1));}T id<T>(T x){return x;}"},
		{"native declaration std", "import std.args;void main(){println(argCount());}"},
		{"typed empty expression", "void main(){List<int> a=List<int>();Map<String,int> b=Map<String,int>();}"},
		{"generic lists parameter", "void f<T>(List<T> a){println(a.length);}void main(){List<int> x=[];f(x);}"},
		{"generic class explicit args", "class Pair<K,V>{K k;V v;}void main(){Pair<int,String> p=Pair<int,String>(1,\"x\");println(p.v);}"},
		{"unused generic map template", "class Box<T>{Map<T,int> m;}void main(){}"},
		{"copy class value", "class P{int x;}void main(){P p=P(1);P q=p;println(q.x);q.x=2;println(q.x);}"},
		{"collection literal contexts", "List<int> one(){return [1];}List<int> emptyList(){return List();}Map<String,int> emptyMap(){return Map();}void main(){List<List<int>> a=[[1]];a.set(0,List());a.add([2]);Map<String,List<int>> m={};m.put(\"x\",[3]);m[\"y\"]=List();List<int> b=one();println(b[0]+emptyList().length);}"},
		{"generic explicit empty", "T make<T>(T fallback){return fallback;}void main(){println(make<int>(1));println(make(true));}"},
		{"generic nested class", "class Box<T>{T value;}void main(){Box<Box<int>> b=Box(Box(1));println(b.value.value);}"},
		{"generic mut", "void append<T>(mut List<T> a,T x){a.add(x);}void main(){List<String> a=[];append(a,\"x\");println(a[0]);}"},
		{"shared fields", "class P{int x;}class Q{P p;}void main(){Q q=Q(P(1));shared P s=q.p;shared P t=s;println(s.x+t.x);}"},
		{"function value no borrow", "class P{int x;}class Q{P p;}P keep(P p){return p;}void main(){P p=P(1);Q q=Q(p);q=Q(keep(p));println(p.x);}"},
		{"readonly methods in expression", "void show(List<int> a,Map<String,int> m){println(a.isEmpty());println(a.length);println(m.containsKey(\"x\"));}void main(){List<int> a=[];Map<String,int> m={};show(a,m);}"},
		{"field collection mutation", "class P{List<int> x;}void main(){P p=P(List<int>());p.x.add(1);p.x[0]=2;println(p.x[0]);}"},
		{"byte string conversions", "String take(){byte[] b=new byte[3];b[0]=65;return String(b);}String copy(byte[] p){return String(p);}void main(){byte[] b=new byte[1];b[0]=66;String s=String(b);println(s);println(String(255));}"},
		{"string escapes", "void main(){String a=\"a\\n\\x41\\u4e2d\\U0001F600\\101\\t\\\"\";println(a);String b=\"\\303\\251\";println(b);}"},
		{"byte array resize local", "void main(){byte[] b=new byte[0];b.resize(3);b[2]=255;b.resize(1);println(b[0]);}"},
		{"collection map keys values", "void main(){Map<String,int> m={\"a\":1,\"b\":2};List<String> ks=m.keys();List<int> vs=m.values();println(ks.size());println(vs.indexOf(2));}"},
		{"collection get methods", "void main(){List<int> a=[1,2];Map<String,int> m={\"a\":1};println(a.get(0));println(m.get(\"a\"));println(m.getOrDefault(\"z\",0));}"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(path, []byte(tc.src), 0644); err != nil {
				t.Fatal(err)
			}
			want, _ := goFrontendSummary(t, path, tc.src)
			out, stderr, status := runCheckerDump(t, bin, path)
			if status != 0 || stderr != "" {
				t.Fatalf("status=%d stdout=%q stderr=%q", status, out, stderr)
			}
			got := parseCheckerDumpSuccess(t, out)
			sort.Strings(got.managed)
			compareStrings(t, "checked functions", want.functions, got.functions)
			compareStrings(t, "defined types", want.types, got.types)
			compareStrings(t, "managed types", want.managed, got.managed)
			compareStrings(t, "native functions", want.natives, got.natives)
		})
	}
}

func TestCheckerRewriteErrors(t *testing.T) {
	bin := buildCheckerDump(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "bad.qiu")
	cases := []struct {
		name string
		src  string
	}{
		{"let mismatch", "void main(){int x=true;}"},
		{"let undefined", "void main(){int x=y;}"},
		{"println class", "class P{int x;}void main(){P p=P(1);println(p);}"},
		{"println array", "void main(){int[] a={1};println(a);}"},
		{"if nonbool", "void main(){if(1){}}"},
		{"while nonbool", "void main(){while(\"x\"){}}"},
		{"missing return path", "void main(){}int f(int b){if(b>0){return 1;}}"},
		{"array whole assign", "void main(){int[] a={1};a=a;}"},
		{"readonly borrow write", "class P{int x;}void bad(P p){p.x=1;}void main(){}"},
		{"shared write", "class P{int x;}void main(){shared P p=P(1);p.x=2;}"},
		{"mut primitive", "void main(){}void f(mut int x){}"},
		{"mut string", "void main(){}void f(mut String x){}"},
		{"mut temporary", "class P{int x;}void edit(mut P p){}void main(){edit(P(1));}"},
		{"borrow conflict mut mut", "class P{int x;}void both(mut P a,mut P b){}void main(){P p=P(1);both(p,p);}"},
		{"borrow conflict mut read", "class P{int x;}void both(mut P a,int b){}void main(){P p=P(1);both(p,p.x);}"},
		{"borrow nested call", "class P{int x;}class Pair{P a;P b;}int inc(mut P p){return p.x;}void nested(P a,int b){}void bad(mut Pair p){nested(p.a,inc(p.b));}void main(){}"},
		{"container mut temp call", "void f(mut List<int> a){}void main(){f(List());}"},
		{"empty source", ""},
		{"class named main", "class main{int x;}"},
		{"array read missing length", "void main(){int[] a={1};println(a.size);}"},
		{"array field expression resize", "void main(){int[] a=new int[1];println(a.resize);}"},
		{"condition int", "void main(){if(1){}}"},
		{"while string", "void main(){while(\"x\"){}}"},
		{"byte parameter", "void f(byte x){}void main(){}"},
		{"void parameter", "void f(void x){}void main(){}"},
		{"three class cycle", "void main(){}class A{B b;}class B{C c;}class C{A a;}"},
		{"shared mismatch", "class P{int x;}class Q{int y;}void main(){shared P p=Q(1);}"},
		{"unknown shared init class", "class P{int x;}void main(){shared P p=Q(1);}"},
		{"nested list literal element", "void main(){List<List<int>> a=[[true]];}"},
		{"return list literal element", "List<int> f(){return [true];}void main(){}"},
		{"assign list literal element", "void main(){List<int> a=[];a=[true];}"},
		{"method list literal element", "void main(){List<List<int>> a=[];a.add([true]);}"},
		{"map nested list literal element", "void main(){Map<String,List<int>> m={\"a\":[true]};}"},
		{"mut list temp", "void f(mut List<int> a){}void main(){f(List<int>());}"},
		{"list get key mismatch", "void main(){List<int> a=[];println(a.get(true));}"},
		{"string invalid hex byte", "void main(){String s=\"\\x80\";}"},
		{"generic class explicit conflict", "class Box<T>{T x;}void main(){Box<int> b=Box<int>(true);}"},
		{"generic class inferred swapped", "class Pair<K,V>{K k;V v;}void main(){Pair<int,String> p=Pair(\"x\",1);}"},
		{"comparison mismatch string int", "void main(){println(1<\"a\");}"},
		{"readonly assignment", "class P{int x;}void bad(P p){p=P(3);}void main(){}"},
		{"readonly field argument", "class P{int x;}class Pair{P a;P b;}void edit(mut P p){}void bad(Pair p){edit(p.a);}void main(){}"},
		{"shared field write nested", "class P{int x;}class Pair{P a;P b;}void main(){shared Pair p=Pair(P(1),P(2));p.a.x=3;}"},
		{"shared reassign", "class P{int x;}void main(){shared P p=P(1);p=P(2);}"},
		{"array return mismatch", "class P{int x;}P bad(){int[] a=new int[2];return a;}void main(){}"},
		{"list unknown element type", "void main(){List<Bad> a=[];}"},
		{"map index write key mismatch", "void main(){Map<String,int> a={};a[2]=1;}"},
		{"map getOrDefault mismatch", "void main(){Map<int,int> a={};a.getOrDefault(1,false);}"},
		{"map put as value", "void main(){Map<int,int> a={};println(a.put(0,1));}"},
		{"string method arg mismatch", "void main(){int i=\"a\".substring(0,true);}"},
		{"map remove readonly expression", "void bad(Map<int,int> x){println(x.remove(1));}void main(){}"},
		{"array alias borrow", "void bad(List<int> a,mut List<int> b){}void main(){List<int> a=[];bad(a,a);}"},
		{"field primitive assignment missing", "void main(){int n=0;n.x=1;}"},
		{"main call void value", "void main(){println(main());}"},
		{"array borrow read conflict", "void f(mut int[] a,int n){}void main(){int[] x={1};f(x,x[0]);}"},
		{"nested array borrow conflict", "void f(byte[] a,int n){}int edit(mut byte[] b){return 1;}void main(){byte[] x={1};f(x,edit(x));}"},
		{"mut array param resize", "void f(mut byte[] b){b.resize(1);}void main(){}"},
		{"local type arity", "void main(){List<int,String> a=[];}"},
		{"generic mut primitive instance", "void f<T>(mut T x){}void main(){int a=1;f(a);}"},
		{"generic class map key instance", "class Box<T>{Map<T,int> m;}void main(){Box<List<int>> b=Box(Map());}"},
		{"generic zero arg fails", "T make<T>(){T x=1;return x;}void main(){make();}"},
		{"shared list field method expression", "class P{List<int> x;}void main(){shared P p=P(List<int>());println(p.x.add(1));}"},
		{"container method temporary", "void main(){println(List<int>().add(1));}"},
		{"method chain readonly statement", "class P{List<int> x;}void bad(P p){p.x.isEmpty();}void main(){}"},
		{"assignment readonly shared field", "class P{int x;}void main(){shared P p=P(1);p.x=2;}"},
		{"borrow conflict call order", "class P{int x;}void f(mut P a,P b){}void main(){P p=P(1);f(p,p);}"},
		{"borrow conflict nonmut then mut", "class P{int x;}void f(P a,mut P b){}void main(){P p=P(1);f(p,p);}"},
		{"borrow conflict field later arg", "class P{int x;}void f(P a,P b){}void main(){P p=P(1);f(p,p.x);}"},
		{"container method temp", "void main(){println(List().add(1));}"},
		{"container readonly", "void bad(List<int> a){a.add(1);}void main(){}"},
		{"container index readonly", "void bad(List<int> a){a[0]=1;}void main(){}"},
		{"container field shared", "class P{List<int> x;}void main(){shared P p=P(List<int>());p.x.add(1);}"},
		{"array index readonly", "void bad(int[] a){a[0]=1;}void main(){}"},
		{"array element mismatch", "void main(){int[] a={1};a[0]=true;}"},
		{"array key mismatch", "void main(){int[] a={1};println(a[true]);}"},
		{"array literal mismatch", "void main(){int[] a={true};}"},
		{"new size mismatch", "void main(){int[] a=new int[true];}"},
		{"byte resize local", "void main(){byte[] b=new byte[1];b.resize(true);}"},
		{"byte resize literal", "void main(){byte[] b={1};b.resize(2);}"},
		{"byte resize mut param", "void bad(mut byte[] b){b.resize(2);}void main(){}"},
		{"byte resize readonly param", "void bad(byte[] b){b.resize(2);}void main(){}"},
		{"shared primitive", "void main(){shared int a=1;}"},
		{"shared container", "void main(){shared List<int> a=List();}"},
		{"shared mismatch", "class P{int x;}class Q{int y;}void main(){shared P p=P(1);P q=Q(2);q=p;}"},
		{"class field missing", "class P{int x;}void main(){P p=P(1);println(p.y);}"},
		{"primitive field", "void main(){int x=1;println(x.y);}"},
		{"unknown call", "void main(){nope();}"},
		{"call arg mismatch", "void f(int a){}void main(){f(true);}"},
		{"call too few", "void f(int a,int b){}void main(){f(1);}"},
		{"call too many", "void f(int a){}void main(){f(1,2);}"},
		{"class ctor mismatch", "class P{int x;}void main(){P p=P(true);}"},
		{"class ctor missing", "class P{int x;int y;}void main(){P p=P(1);}"},
		{"class ctor too many", "class P{int x;}void main(){P p=P(1,2);}"},
		{"void as value", "void main(){int x=f();}void f(){}"},
		{"container method void as value", "void main(){List<int> a=[];println(a.add(1));}"},
		{"collection element mismatch", "void main(){List<int> a=[true];}"},
		{"collection map key mismatch", "void main(){Map<int,int> m={true:1};}"},
		{"collection map value mismatch", "void main(){Map<int,int> m={1:true};}"},
		{"collection add mismatch", "void main(){List<int> a=[];a.add(true);}"},
		{"collection map put mismatch", "void main(){Map<int,int> m={};m.put(1,true);}"},
		{"collection index key mismatch", "void main(){List<int> a=[1];println(a[true]);}"},
		{"collection index write key", "void main(){Map<int,int> m={};m[true]=1;}"},
		{"collection index write value", "void main(){Map<int,int> m={};m[1]=true;}"},
		{"collection unsupported contains", "class P{int x;}void main(){List<P> a=[];println(a.contains(P(1)));}"},
		{"collection wrong method", "void main(){List<int> a=[];a.nope();}"},
		{"string wrong method", "void main(){println(\"a\".nope());}"},
		{"string arg mismatch", "void main(){println(\"a\".contains(1));}"},
		{"string contains arg position", "void main(){println(\"a\".contains(1));}"},
		{"String invalid arg", "class P{int x;}class Q{int y;}void main(){P p=P(1);println(String(p));}"},
		{"unary bang mismatch", "void main(){println(!1);}"},
		{"unary minus mismatch", "void main(){println(-true);}"},
		{"binary mismatch", "void main(){println(1+true);}"},
		{"binary bool plus", "void main(){println(true+true);}"},
		{"binary string minus", "void main(){println(\"a\"-\"b\");}"},
		{"binary int plus string", "void main(){println(1+\"a\");}"},
		{"array equality", "void main(){int[] a={1};println(a==a);}"},
		{"array ordering", "void main(){int[] a={1};println(a<a);}"},
		{"class equality", "class P{int x;}void main(){P p=P(1);println(p==p);}"},
		{"list equality", "void main(){List<int> a=[];println(a==a);}"},
		{"int overflow", "void main(){println(9223372036854775808);}"},
		{"int overflow unary", "void main(){println(-9223372036854775809);}"},
		{"string invalid utf8", "void main(){String s=\"\\xff\";}"},
		{"unknown type local", "void main(){Bad x=1;}"},
		{"unknown type param", "void f(Bad x){}void main(){}"},
		{"arity list", "void main(){List<int,int> a=[];}"},
		{"arity generic class", "class Box<T>{T x;}void main(){Box x=Box(1);}"},
		{"map key type", "void main(){Map<List<int>,int> a={};}"},
		{"value cycle", "void main(){}class A{B b;}class B{A a;}"},
		{"generic value cycle", "class Box<T>{Box<T> x;}void main(){Box<int> b=Box(1);}"},
		{"generic infer mismatch", "void f<T>(List<T> a){}void main(){f(1);}"},
		{"generic infer conflict", "T pick<T>(T a,T b){return a;}void main(){pick(1,true);}"},
		{"generic infer missing", "void f<T>(int a){}void main(){f();}"},
		{"generic array infer", "T id<T>(T x){return x;}void main(){int[] a={1};id(a);}"},
		{"generic explicit conflict", "T id<T>(T x){return x;}void main(){id<bool>(1);}"},
		{"generic explicit unknown no args", "T make<T>(){return 1;}void main(){make<Bad>();}"},
		{"generic count mismatch", "void f<T>(T x){}void main(){f<int,int>(1);}"},
		{"generic non generic type arg", "void f(int x){}void main(){f<int>(1);}"},
		{"generic class mismatch", "class Box<T>{T x;}void main(){Box<int> b=Box(true);}"},
		{"generic class conflict", "class Box<T>{T x;}void main(){Box<int> b=Box<bool>(true);}"},
		{"generic return missing", "void main(){println(id(1));}T id<T>(T x){if(true){return x;}}"},
		{"entry missing", "void f(){}"},
		{"entry wrong return", "int main(){return 0;}"},
		{"entry parameter", "void main(int x){}"},
		{"entry generic", "void main<T>(){}"},
		{"undefined local after block", "void main(){if(true){int x=1;}println(x);}"},
		{"readonly shared edit", "class P{int x;}void edit(mut P p){}void main(){shared P p=P(1);edit(p);}"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(path, []byte(tc.src), 0644); err != nil {
				t.Fatal(err)
			}
			_, _, _, goErr := runFrontend(path, tc.src, DefaultBuildContext(), DefaultGlobalResources(), nil, false)
			if goErr == nil {
				t.Fatalf("Go frontend accepted invalid source %q", tc.src)
			}
			var d diagnostic
			if !errors.As(goErr, &d) {
				t.Fatalf("Go error is not a diagnostic: %v", goErr)
			}
			want := fmt.Sprintf("E\t%d\t%d\t%d\t%x\n", d.pos.Line, d.pos.Column, d.pos.Offset, d.message)
			if d.related != nil {
				want += fmt.Sprintf("N\t%d\t%d\t%d\t%x\n", d.related.pos.Line, d.related.pos.Column, d.related.pos.Offset, d.related.message)
			}
			wantErr := d.Error() + "\n"
			out, stderr, status := runCheckerDump(t, bin, path)
			if status != 1 || out != want || stderr != wantErr {
				t.Fatalf("checker mismatch for %q\nwant status=1 stdout=%q stderr=%q\ngot  status=%d stdout=%q stderr=%q", tc.src, want, wantErr, status, out, stderr)
			}
		})
	}
}

func TestCheckerRewriteModuleErrors(t *testing.T) {
	bin := buildCheckerDump(t)
	cases := []struct {
		name  string
		main  string
		files map[string]string
	}{
		{"unknown std", "import std.missing;void main(){}", nil},
		{"missing local", "import local.missing;void main(){}", nil},
		{"local cycle", "import local.a;void main(){}", map[string]string{
			"a": "import local.b;",
			"b": "import local.a;",
		}},
		{"self cycle", "import local.self;void main(){}", map[string]string{
			"self": "import local.self;",
		}},
		{"import entry dotted path", "import local.main;void main(){}", nil},
		{"import entry", "import local.main;void main(){}", nil},
		{"second main", "import local.lib;void main(){}", map[string]string{
			"lib": "void main(){}",
		}},
		{"private call", "import local.lib;void main(){_hidden();}", map[string]string{
			"lib": "void _hidden(){}",
		}},
		{"duplicate public func", "import local.lib;void f(){}void main(){}", map[string]string{
			"lib": "void f(){}",
		}},
		{"duplicate public class", "import local.lib;class A{int x;}void main(){}", map[string]string{
			"lib": "class A{int y;}",
		}},
		{"local type error", "import local.lib;void main(){}", map[string]string{
			"lib": "int bad(){return true;}",
		}},
		{"local parse error", "import local.lib;void main(){}", map[string]string{
			"lib": "int bad( {return 1;}",
		}},
		{"local missing return", "import local.lib;void main(){}", map[string]string{
			"lib": "int bad(){int x=1;}",
		}},
		{"local unused type error", "import local.lib;void main(){}", map[string]string{
			"lib": "int bad(){int x=true;return 0;}",
		}},
		{"nested missing", "import local.a;void main(){}", map[string]string{
			"a": "import local.b;",
		}},
		{"native in local", "import local.lib;void main(){}", map[string]string{
			"lib": "int fake();",
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, src := range tc.files {
				path := filepath.Join(dir, name+".qiu")
				if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(src), 0644); err != nil {
					t.Fatal(err)
				}
			}
			path := filepath.Join(dir, "main.qiu")
			if tc.name == "import entry dotted path" {
				path = dir + "/./main.qiu"
			}
			if err := os.WriteFile(path, []byte(tc.main), 0644); err != nil {
				t.Fatal(err)
			}
			_, _, _, goErr := runFrontend(path, tc.main, DefaultBuildContext(), DefaultGlobalResources(), nil, false)
			if goErr == nil {
				t.Fatalf("Go frontend accepted invalid module case %q", tc.main)
			}
			var d diagnostic
			if !errors.As(goErr, &d) {
				t.Fatalf("Go error is not a diagnostic: %v", goErr)
			}
			want := fmt.Sprintf("E\t%d\t%d\t%d\t%x\n", d.pos.Line, d.pos.Column, d.pos.Offset, d.message)
			if d.related != nil {
				want += fmt.Sprintf("N\t%d\t%d\t%d\t%x\n", d.related.pos.Line, d.related.pos.Column, d.related.pos.Offset, d.related.message)
			}
			wantErr := d.Error() + "\n"
			out, stderr, status := runCheckerDump(t, bin, path)
			if status != 1 || out != want || stderr != wantErr {
				t.Fatalf("module checker mismatch\nwant status=1 stdout=%q stderr=%q\ngot  status=%d stdout=%q stderr=%q", want, wantErr, status, out, stderr)
			}
		})
	}
}

func TestCheckerRewriteExamplesAndStd(t *testing.T) {
	bin := buildCheckerDump(t)
	dir := t.TempDir()
	files := []string{
		"examples/arrays.qiu",
		"examples/classes.qiu",
		"examples/collections.qiu",
		"examples/hello.qiu",
		"examples/memory.qiu",
		"examples/points.qiu",
		"examples/scalar.qiu",
		"examples/stdlib.qiu",
		"examples/strings.qiu",
		"examples/sum.qiu",
		"examples/args.qiu",
		"examples/binary.qiu",
		"examples/modules/main.qiu",
		"compiler/lexer_dump.qiu",
		"compiler/parser_dump.qiu",
		"compiler/checker_dump.qiu",
	}
	for _, file := range files {
		t.Run(file, func(t *testing.T) {
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			want, _ := goFrontendSummary(t, file, string(data))
			out, stderr, status := runCheckerDump(t, bin, file)
			if status != 0 || stderr != "" {
				t.Fatalf("status=%d stdout=%q stderr=%q", status, out, stderr)
			}
			got := parseCheckerDumpSuccess(t, out)
			sort.Strings(got.managed)
			compareStrings(t, "checked functions", want.functions, got.functions)
			compareStrings(t, "defined types", want.types, got.types)
			compareStrings(t, "managed types", want.managed, got.managed)
			compareStrings(t, "native functions", want.natives, got.natives)
		})
	}
	std := []string{"args", "arrays", "diagnostics", "errors", "files", "json", "math", "strings", "test", "time"}
	for _, name := range std {
		t.Run("std/"+name, func(t *testing.T) {
			src := "import std." + name + ";void main(){}"
			path := filepath.Join(dir, name+".qiu")
			if err := os.WriteFile(path, []byte(src), 0644); err != nil {
				t.Fatal(err)
			}
			want, _ := goFrontendSummary(t, path, src)
			out, stderr, status := runCheckerDump(t, bin, path)
			if status != 0 || stderr != "" {
				t.Fatalf("status=%d stdout=%q stderr=%q", status, out, stderr)
			}
			got := parseCheckerDumpSuccess(t, out)
			sort.Strings(got.managed)
			compareStrings(t, "checked functions", want.functions, got.functions)
			compareStrings(t, "defined types", want.types, got.types)
			compareStrings(t, "managed types", want.managed, got.managed)
			compareStrings(t, "native functions", want.natives, got.natives)
		})
	}
}

func TestCheckerRewriteQiuTests(t *testing.T) {
	var status int
	out, stderr, _ := captureCLIOutput(t, func() error {
		status = runCLI([]string{"test", "compiler/checker_test.qiu"})
		return nil
	})
	if status != 0 || stderr != "" || !strings.HasSuffix(out, "8 passed, 0 failed\n") {
		t.Fatalf("status=%d stdout=%q stderr=%q", status, out, stderr)
	}
}

var _ = strconv.Itoa

func TestModulePathCleaning(t *testing.T) {
	var src strings.Builder
	src.WriteString("import std.test; import local.module_path; void testPaths() {\n")
	for _, path := range []string{"", ".", "./main.qiu", "a//b/../c.qiu", "/../../main.qiu", "../a/../../b", "目录/./文件.qiu", "/"} {
		fmt.Fprintf(&src, "expectString(cleanModulePath(%q), %q, %q);\n", path, filepath.Clean(path), path)
	}
	src.WriteString("}\n")
	var out bytes.Buffer
	if err := runQiuTests("compiler/module_path_test.qiu", src.String(), testRunnerOptions{}, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
}
