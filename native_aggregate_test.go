package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
)

type nativeStats struct {
	alloc, retains, live, peak int
}

func nativeRunEnv(t *testing.T, bin string, limit int, stats bool) (string, string, int, nativeStats) {
	t.Helper()
	cmd := exec.Command(bin)
	var env []string
	for _, e := range os.Environ() {
		if strings.HasPrefix(e, "QIU_MEMORY_TEST=") || strings.HasPrefix(e, "QIU_TEST_LIMIT=") {
			continue
		}
		env = append(env, e)
	}
	if stats {
		env = append(env, "QIU_MEMORY_TEST=1")
	}
	if limit >= 0 {
		env = append(env, "QIU_TEST_LIMIT="+strconv.Itoa(limit))
	}
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	code := 0
	if err != nil {
		exit, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatal(err)
		}
		code = exit.ExitCode()
	}
	var st nativeStats
	if stats {
		line, rest, _ := strings.Cut(stderr.String(), "\n")
		if _, err := fmt.Sscanf(line, "allocations=%d retains=%d live=%d peak=%d", &st.alloc, &st.retains, &st.live, &st.peak); err != nil {
			t.Fatalf("bad native stats %q: %v (stdout=%q)", stderr.String(), err, stdout.String())
		}
		stderr.Reset()
		stderr.WriteString(rest)
	}
	return stdout.String(), stderr.String(), code, st
}

func nativeCompile(t *testing.T, src string) string {
	t.Helper()
	return nativeLink(t, nativeObject(t, src))
}

func TestNativeAggregatePrograms(t *testing.T) {
	if testing.Short() {
		t.Skip("native link tests")
	}
	for _, tc := range []struct {
		name, src, out string
		alloc, peak    int
	}{
		{"array faults", `int read(byte[] a,byte[] b){return a[0]+b[0];}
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
 }`, "510\n255\n", 8, 5},
		{"string faults", `T id<T>(T x){T y=x;return y;}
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
 void main(){String x="甲"+"乙";println(build(x));}`, "乙ABC0\n", 12, 0},
		{"class cleanup", `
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
 void main(){
  Pair<String> p=Pair(Box("a"+1),Box("b"+2));
  Pair<String> q=step(p,0);
  q=step(q,1);
  println(q.left.value+q.right.value+p.right.value);
 }`, "a10!1!a10!b2\n", 8, 0},
		{"collections cleanup", `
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
 }`, "1\n", 30003, 6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin := nativeCompile(t, tc.src)
			out, stderr, code, st := nativeRunEnv(t, bin, -1, true)
			if out != tc.out || stderr != "" || code != 0 {
				t.Fatalf("out=%q stderr=%q code=%d", out, stderr, code)
			}
			if st.live != 0 {
				t.Fatalf("live=%d", st.live)
			}
			if tc.alloc > 0 && (st.alloc != tc.alloc || tc.peak > 0 && st.peak != tc.peak) {
				t.Fatalf("stats=%+v, want alloc=%d peak=%d", st, tc.alloc, tc.peak)
			}
			if tc.alloc > 0 && tc.alloc <= 20 {
				for limit := 0; limit < tc.alloc; limit++ {
					out, stderr, code, st := nativeRunEnv(t, bin, limit, true)
					if out != "" || code != 1 || !strings.HasSuffix(stderr, ": out of memory\n") || st.live != 0 || st.alloc != limit {
						t.Fatalf("limit=%d out=%q stderr=%q code=%d stats=%+v", limit, out, stderr, code, st)
					}
				}
			}
		})
	}
}

func TestNativeFeatureCases(t *testing.T) {
	for _, tc := range []struct {
		name, src, out, errText string
		code                    int
	}{
		{"memory example", `class Point { int x; int y; }
 void shift(mut Point p) { p.x = p.x + 1; }
 void store(mut int[] output, Point p) { output[0] = p.x; output[1] = p.y; }
 void main() {
  Point p = Point(3, 4);
  shared Point snapshot = p;
  shift(p);
  int[] result = new int[2];
  if (p.x == 4) { shared Point alias = snapshot; store(result, alias); }
  println(result[0]); println(p.x);
 }`, "3\n4\n", "", 0},
		{"shared name reuse", `class P { int x; }
 void main() {
  if (true) { shared P p = P(1); shared P q = p; println(q.x); }
  int p = 2; P q = P(3); println(p); println(q.x);
 }`, "1\n2\n3\n", "", 0},
		{"shared managed return", `class Box<T> { T value; }
 Box<String> snapshot(Box<String> p) {
  shared Box<String> a = p;
  if (true) { shared Box<String> b = a; return b; }
  return p;
 }
 void main() { Box<String> base = Box("a" + "b"); Box<String> s = snapshot(base); println(s.value + base.value); }`, "abab\n", "", 0},
		{"collection utf8", `String suffix(String s){s=s+"😀";return s.substring(1,s.length);}
 void main(){String a="甲"+"乙\x00";String b=suffix(a);a="";println(b);println(b.length);println(b.contains("乙\x00"));println("值="+(-9223372036854775808)+true);println(a.isEmpty());}`, "乙\x00😀\n3\ntrue\n值=-9223372036854775808true\ntrue\n", "", 0},
		{"collection generics", `class Pair<K,V>{K key;V value;}
 T id<T>(T x){return x;}
 V lookup<K,V>(Map<K,V> m,K k){return m[k];}
 void append<T>(mut List<T> a,T x){a.add(x);}
 List<T> singleton<T>(T a){return [a];}
 void main(){Pair<int,String> a=Pair(2,"a"+"b");List<Pair<int,String>> b=singleton(a);append(b,a);a.value="z";println(b[1].value);
 Map<int,List<String>> m={1:["x"+"a","y"]};List<String> c=lookup(m,1);c.clear();println(m[1][0]);println(id<int>(9));println(id(false));}`, "ab\nxa\n9\nfalse\n", "", 0},
		{"collection copy", `class Item<T>{T v;}
 void main(){List<String> a=["a"+"b","cd","ef","g"];a.add(a.get(0));List<String> b=a;a[1]=a[0];a.remove(0);a.set(0,"x");println(b[1]);println(a[3]);println(a.contains("x"));println(a.indexOf("ef"));
 shared Item<List<String>> s=Item(a);shared Item<List<String>> t=s;a.clear();println(t.v[0]);
 Map<bool,String> m={true:"v"+1};Map<bool,String> n=m;m.put(true,m.get(true)+"!");println(n[true]);println(m[true]);println(m.remove(true));println(m.remove(true));println(m.isEmpty());}`, "cd\nab\ntrue\n1\nx\nv1\nv1!\ntrue\nfalse\ntrue\n", "", 0},
		{"collection keys values", `void main(){Map<String,String> m={"a\x00"+"b":"v"+1,"a\x00c":"v"+2};List<String> keys=m.keys();List<String> values=m.values();m.clear();println(keys.contains("a\x00b"));println(values.contains("v2"));println(keys.size());}`, "true\ntrue\n2\n", "", 0},
		{"missing key", `void main(){Map<String,String> m={"foo":"a"+"b"};println(m["foo"+2]);}`, "", "missing map key", 1},
		{"list bounds", `void main(){List<String> a=["foo"+1];a.remove(-1);}`, "", "array index out of bounds", 1},
		{"substring", `void main(){String a="foo"+1;println(a.substring(0,5));}`, "", "invalid substring range", 1},
		{"map collisions", `void main(){
 Map<String,int> m={"f":1,"n":2,"v":3,"~":4,"F":5,"N":6};
 Map<String,int> saved=m;
 println(m.remove("V")); m.remove("f"); m["N"]=60; println(m.length); println(m["N"]);
 m.remove("n");m.remove("v");m.remove("~"); m["V"]=7;
 println(m.length);println(m["F"]+m["N"]+m["V"]);
 println(saved.length);println(saved["f"]+saved["N"]);
 m.clear();println(saved["~"]);
 }`, "false\n5\n60\n3\n72\n6\n7\n4\n", "", 0},
		{"collection specialization", `class Point{int x;}
 void main(){
  Map<int,List<int>> m={0:List()}; m[1]=List(); m.put(2,[42]);
  List<int> saved=m.getOrDefault(2,List()); m.clear();
  println(saved[0]); println(m.getOrDefault(0,List()).isEmpty());
  List<Point> pts=[Point(3)]; pts.add(Point(4)); pts[0]=pts[1]; println(pts[0].x);
  Map<bool,Point> ps={true:Point(1)}; println(ps.getOrDefault(false,Point(5)).x);
 }`, "42\ntrue\n4\n5\n", "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin := nativeCompile(t, tc.src)
			out, stderr, code, st := nativeRunEnv(t, bin, -1, true)
			if out != tc.out || code != tc.code {
				t.Fatalf("out=%q code=%d stderr=%q stats=%+v", out, code, stderr, st)
			}
			if tc.errText != "" {
				if !strings.HasSuffix(stderr, ": "+tc.errText+"\n") {
					t.Fatalf("stderr=%q want suffix %q", stderr, ": "+tc.errText+"\n")
				}
			} else if stderr != "" {
				t.Fatalf("stderr=%q", stderr)
			}
			if st.live != 0 {
				t.Fatalf("stats=%+v", st)
			}
		})
	}
}

func TestNativeSharedAndStress(t *testing.T) {
	for _, tc := range []struct {
		name, src, out string
		alloc, peak    int
		faults         bool
	}{
		{"shared cleanup", `class P {int x;}
 void roundtrip(int i){shared P x=P(i);int[] a=new int[32];
 if(i%2==0){shared P y=x;int[] b=new int[1];b[0]=y.x;return;}
 a[0]=x.x;}
 void main(){int i=0;while(i<10000){int[] v=new int[1];roundtrip(i);i=i+1;}println(i);}`, "10000\n", 35000, 4, false},
		{"shared faults", `class Box<T> { T value; }
 String work(int n) {
  Box<String> seed = Box("x" + n);
  shared Box<String> a = seed;
  shared Box<String> b = a;
  int[] pad = new int[1];
  pad[0] = a.value.length + b.value.length;
  return a.value + b.value + pad[0];
 }
 void main(){println(work(3));}`, "x3x34\n", 5, 5, true},
		{"shared managed return", `class Box<T> { T value; }
 Box<String> snapshot(Box<String> p) {
  shared Box<String> a = p;
  if (true) { shared Box<String> b = a; return b; }
  return p;
 }
 void main() { Box<String> base = Box("a" + "b"); Box<String> s = snapshot(base); println(s.value + base.value); }`, "abab\n", 3, 0, true},
		{"array loop", `void step(mut byte[] b,int i){
 byte[] temp=new byte[4];
 if(i%2==0){int[] x=new int[1];b[0]=x[0];return;}
 temp.resize(16);b[0]=temp[15];
 }
 void main(){
 int i=0;while(i<10000){
 int[] a=new int[1];byte[] b=new byte[1];step(b,i);
 i=i+1+a[0]+b[0];
 }println(i);
 }`, "10000\n", 40000, 4, false},
		{"string loop", `String part(String s){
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
 }`, "10000\n", 20000, 1, false},
		{"collection stress", `void main(){
 Map<String,int> m={};List<String> words=[];int i=0;
 while(i<10000){String k="第"+i;m[k]=i;words.add(k);i=i+1;}
 Map<String,int> old=m;
 i=0;while(i<10000){m.remove(words[i]);i=i+2;}
 i=0;while(i<10000){m[words[i]]=i+1;i=i+1;}
 int total=0;i=0;
 while(i<10000){total=total+m["第"+i]+old[words[i]];i=i+1;}
 println(total);println(m.size());println(words.length);
 old.clear();m.clear();words.clear();
 }`, "100000000\n10000\n10000\n", 0, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin := nativeCompile(t, tc.src)
			out, stderr, code, st := nativeRunEnv(t, bin, -1, true)
			if out != tc.out || stderr != "" || code != 0 || st.live != 0 {
				t.Fatalf("out=%q stderr=%q code=%d stats=%+v", out, stderr, code, st)
			}
			if tc.alloc > 0 && (st.alloc != tc.alloc || tc.peak > 0 && st.peak != tc.peak) {
				t.Fatalf("stats=%+v want alloc=%d peak=%d", st, tc.alloc, tc.peak)
			}
			if tc.faults {
				for limit := 0; limit < st.alloc; limit++ {
					out, stderr, code, failSt := nativeRunEnv(t, bin, limit, true)
					if out != "" || code != 1 || !strings.HasSuffix(stderr, ": out of memory\n") || failSt.live != 0 || failSt.alloc != limit {
						t.Fatalf("limit=%d out=%q stderr=%q code=%d stats=%+v", limit, out, stderr, code, failSt)
					}
				}
			}
		})
	}
}

func TestNativeCollectionFaultsAndNested(t *testing.T) {
	src := `class Box<T>{T value;}
 String work(){
 List<String> a=["hi"+1,"hi"+2,"hi"+3,"hi"+4];
 List<String> b=a;b.add(b[0]);a[1]="next"+1;
 Map<String,List<String>> m={};int i=0;
 while(i<8){m["x"+i]=b;i=i+1;}
 Map<String,List<String>> n=m;n.remove("x0");n.put("z",a);
 shared Box<Map<String,List<String>>> box=Box(n);
 return box.value["z"][1]+"!";
 }
 void main(){println(work());}`
	bin := nativeCompile(t, src)
	out, stderr, code, st := nativeRunEnv(t, bin, -1, true)
	if out != "next1!\n" || stderr != "" || code != 0 || st.live != 0 || st.alloc < 18 {
		t.Fatalf("out=%q stderr=%q code=%d stats=%+v", out, stderr, code, st)
	}
	for limit := 0; limit < st.alloc; limit++ {
		out, stderr, code, failSt := nativeRunEnv(t, bin, limit, true)
		if out != "" || code != 1 || !strings.HasSuffix(stderr, ": out of memory\n") || failSt.live != 0 || failSt.alloc != limit {
			t.Fatalf("limit=%d out=%q stderr=%q code=%d stats=%+v", limit, out, stderr, code, failSt)
		}
	}
	nested := `class Item { String label; List<String> tags; }
 String run(){
   List<String> tags=["tag"+1];
   Map<int,Item> m={};
   int i=0;
   while(i<7){ m[i]=Item("item"+i,tags); i=i+1; }
   Map<int,Item> saved=m;
   List<Item> vs=m.values();
   List<Item> copy=vs;
   vs.remove(0);
   vs.set(0,m[0]);
   m.remove(0);
   m[1]=Item("changed"+1,tags);
   tags.clear();m.clear();copy.clear();
   Item original=saved[1];
   saved.clear();
   return vs[0].label+original.label+original.tags[0];
 }
 void main(){println(run());}`
	nbin := nativeCompile(t, nested)
	out, stderr, code, st = nativeRunEnv(t, nbin, -1, true)
	if out != "item0item1tag1\n" || stderr != "" || code != 0 || st.live != 0 {
		t.Fatalf("nested out=%q stderr=%q code=%d stats=%+v", out, stderr, code, st)
	}
	for limit := 0; limit < st.alloc; limit++ {
		out, stderr, code, failSt := nativeRunEnv(t, nbin, limit, true)
		if out != "" || code != 1 || !strings.HasSuffix(stderr, ": out of memory\n") || failSt.live != 0 || failSt.alloc != limit {
			t.Fatalf("nested limit=%d out=%q stderr=%q code=%d stats=%+v", limit, out, stderr, code, failSt)
		}
	}
}

func TestNativeCollectionDifferential(t *testing.T) {
	if testing.Short() {
		t.Skip("differential stress")
	}
	// The same reproducible stream as the C runtime baseline, using a shorter
	// run so both backends can be compared quickly.
	bin := nativeCompile(t, `void main(){
    Map<int,int> m={};
    int seed=73;
    int i=0;
    while(i<5000){
        seed=(seed*48271)%2147483647;
        int key=seed%257-128;
        int op=seed/257%4;
        if(op==0){println(m.remove(key));}
        if(op==1){m[key]=i;}
        if(op==2){println(m.getOrDefault(key,-1));}
        if(op==3){println(m.containsKey(key));}
        println(m.length);
        i=i+1;
    }
 }`)
	var expected strings.Builder
	ref := map[int64]int{}
	seed := int64(73)
	for i := 0; i < 5000; i++ {
		seed = seed * 48271 % 2147483647
		k := seed%257 - 128
		value, ok := ref[k]
		switch seed / 257 % 4 {
		case 0:
			fmt.Fprintln(&expected, ok)
			delete(ref, k)
		case 1:
			ref[k] = i
		case 2:
			if !ok {
				value = -1
			}
			fmt.Fprintln(&expected, value)
		case 3:
			fmt.Fprintln(&expected, ok)
		}
		fmt.Fprintln(&expected, len(ref))
	}
	out, stderr, code, st := nativeRunEnv(t, bin, -1, true)
	if out != expected.String() || stderr != "" || code != 0 || st.live != 0 {
		t.Fatalf("code=%d stderr=%q stats=%+v", code, stderr, st)
	}
}

func TestNativeCollectionReplacement(t *testing.T) {
	bin := nativeCompile(t, `void main(){
    Map<String,String> m={};
    List<String> a=[""];
    int i=0;
    while(i<5000){
        String s="value"+i;
        m["k"+(i%3)]=s;
        a[0]=m.get("k"+(i%3));
        m.put("k"+(i%3),a[0]);
        if(i%5==0){m.remove("k"+(i%3));}
        i=i+1;
    }
    println(a[0]);
 }`)
	out, stderr, code, st := nativeRunEnv(t, bin, -1, true)
	if out != "value4999\n" || stderr != "" || code != 0 || st.live != 0 || st.peak > 16 {
		t.Fatalf("out=%q stderr=%q code=%d stats=%+v", out, stderr, code, st)
	}
	t.Logf("allocations=%d peak=%d", st.alloc, st.peak)
}

func TestNativeAggregateErrors(t *testing.T) {
	for _, tc := range []struct{ name, src, errLine string }{
		{"array negative", `void bad(int[] r){int[] a=new int[1];a[-1]=3;}void main(){int[] o=new int[1];bad(o);}`, "line 1: array index out of bounds\n"},
		{"array high", "void bad(int[] r){\nint[] a=new int[1];\nprintln(a[a.length]);\n}\nvoid main(){int[] o=new int[1];bad(o);}", "line 3: array index out of bounds\n"},
		{"byte high", `void bad(){byte[] b=new byte[1];b.resize(2);b[2]=1;}void main(){bad();}`, "line 1: array index out of bounds\n"},
		{"byte range", `void bad(){byte[] b=new byte[1];b[0]=-1;}void main(){bad();}`, "line 1: byte out of range\n"},
		{"byte literal", `void main(){byte[] x={0,256};}`, "line 1: byte out of range\n"},
		{"negative resize", "void main(){\nbyte[] b=new byte[1];\nb.resize(-1);\n}", "line 3: negative array length\n"},
		{"huge array", `void main(){int[] x=new int[9223372036854775807];}`, "line 1: array too large\n"},
		{"invalid utf8", `void main(){byte[] b=new byte[3];b[0]=255;b[1]=254;b[2]=253;println(String(b));}`, "line 1: invalid UTF-8\n"},
		{"invalid utf8 slice", `void main(){String s="秋"+"浪";println(s.byteSlice(1,2));}`, "line 1: invalid UTF-8 slice\n"},
		{"missing key line", "void boom(Map<String,int> m) {\n    println(m[\"missing\"]);\n}\nvoid main() {\n    Map<String,int> m={};\n    boom(m);\n}", "line 2: missing map key\n"},
		{"string bounds", "void main(){\nString s=\"foo\";\nprintln(s.byteAt(3));\n}", "line 3: array index out of bounds\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin := nativeCompile(t, tc.src)
			out, stderr, code, st := nativeRunEnv(t, bin, -1, true)
			if out != "" || code != 1 || stderr != tc.errLine || st.live != 0 {
				t.Fatalf("out=%q stderr=%q code=%d stats=%+v", out, stderr, code, st)
			}
		})
	}
}

func TestNativeMixedABI(t *testing.T) {
	src := `class P{int x;String s;}
 void grow(mut List<int> l){l.add(9);}
 int mix(int a,int[] arr,String s,mut List<int> l,Map<String,int> m,mut P p,int b,int c,int d){
  grow(l); p.x=p.x+1;
  return a+arr[0]+s.length+l.length+m["k"]+p.x+b+c+d+p.s.length;
 }
 void main(){int[] arr={5};List<int> l=[1,2];Map<String,int> m={"k":7};P p=P(3,"hi");
  println(mix(1,arr,"abc",l,m,p,2,3,4));println(l.length);println(p.x);}`
	bin := nativeCompile(t, src)
	out, stderr, code, st := nativeRunEnv(t, bin, -1, true)
	if out != "34\n3\n4\n" || stderr != "" || code != 0 || st.live != 0 || st.alloc != 2 || st.peak != 2 {
		t.Fatalf("out=%q stderr=%q code=%d stats=%+v", out, stderr, code, st)
	}
}

func TestNativeEmptyAndStringEdges(t *testing.T) {
	src := `void main(){
  int[] none=new int[0];
  byte[] bytes=new byte[0];
  bytes.resize(3);bytes[0]=231;bytes[1]=167;bytes[2]=139;
  String part=String(bytes);
  bytes.resize(6);bytes[3]=230;bytes[4]=181;bytes[5]=170;
  String full=String(bytes);
  println(none.length);
  println(bytes.length);
  println(part.byteLength);
  println(full.length);
  println(full);
  List<int> l=[];Map<String,int> m={};
  println(l.isEmpty());println(m.isEmpty());println(l.contains(1));println(l.indexOf(1));
  Map<String,String> s={"a":"x"+"y"};
  println(s.getOrDefault("z","fallback"));
  s.clear();println(s.isEmpty());
  String t="";
  println(t.length);println(t.isEmpty());println(t=="" && "a"!="b");
  String u="ab"+"cd";
  u=u;println(u);u="";println(u.isEmpty());
  String e="";println(e.isEmpty());
  byte[] raw={65,66};String copied=String(raw);raw[0]=67;println(copied);
 }`
	bin := nativeCompile(t, src)
	out, stderr, code, st := nativeRunEnv(t, bin, -1, true)
	want := "0\n6\n3\n2\n秋浪\ntrue\ntrue\nfalse\n-1\nfallback\ntrue\n0\ntrue\ntrue\nabcd\ntrue\ntrue\nAB\n"
	if out != want || stderr != "" || code != 0 || st.live != 0 {
		t.Fatalf("out=%q stderr=%q code=%d stats=%+v", out, stderr, code, st)
	}
}

func TestNativeListDifferential(t *testing.T) {
	if testing.Short() {
		t.Skip("differential stress")
	}
	bin := nativeCompile(t, `void main(){
 List<int> a=[];List<int> saved=[];
 int seed=91;int i=0;
 while(i<5000){
  seed=seed*48271%2147483647;
  int op=seed%6;
  if(i%31==0){saved=a;}
  if(a.isEmpty() || op<2){a.add(seed%97);}
  else {
   int j=seed%a.length;
   if(op==2){a[j]=seed%97;}
   if(op==3){a.remove(j);}
   if(op==4){println(a.indexOf(seed%97));}
   if(op==5){println(a.contains(seed%97));}
  }
  println(a.length);
  if(!saved.isEmpty()){println(saved[seed%saved.length]);}
  i=i+1;
 }
 }`)
	var want strings.Builder
	var a, saved []int64
	seed := int64(91)
	contains := func(xs []int64, v int64) bool {
		for _, x := range xs {
			if x == v {
				return true
			}
		}
		return false
	}
	indexOf := func(xs []int64, v int64) int {
		for i, x := range xs {
			if x == v {
				return i
			}
		}
		return -1
	}
	for i := 0; i < 5000; i++ {
		seed = seed * 48271 % 2147483647
		op := seed % 6
		if i%31 == 0 {
			saved = append(saved[:0], a...)
		}
		if len(a) == 0 || op < 2 {
			a = append(a, seed%97)
		} else {
			j := seed % int64(len(a))
			switch op {
			case 2:
				a[j] = seed % 97
			case 3:
				a = append(a[:j], a[j+1:]...)
			case 4:
				fmt.Fprintln(&want, indexOf(a, seed%97))
			case 5:
				fmt.Fprintln(&want, contains(a, seed%97))
			}
		}
		fmt.Fprintln(&want, len(a))
		if len(saved) > 0 {
			fmt.Fprintln(&want, saved[seed%int64(len(saved))])
		}
	}
	out, stderr, code, st := nativeRunEnv(t, bin, -1, true)
	if out != want.String() || stderr != "" || code != 0 || st.live != 0 {
		t.Fatalf("code=%d stderr=%q stats=%+v", code, stderr, st)
	}
}
