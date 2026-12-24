package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestCollectionReject(t *testing.T) {
	for _, src := range []string{
		"void main(){List<int> a=[true];}",
		"void main(){List<int> a=[];a.add(\"x\");}",
		"void main(){Map<String,int> a={};a[2]=1;}",
		"void main(){Map<List<int>,int> a={};}",
		"void main(){List<int,String> a=[];}",
		"void main(){List<Bad> a=[];}",
		"void main(){List<int> a=[];a[0]=true;}",
		"void main(){Map<int,int> a={};a.getOrDefault(1,false);}",
		"void main(){Map<int,int> a={};println(a.put(0,1));}",
		"void main(){int i=\"a\".substring(0,true);}",
		"void bad(List<int> x){x.add(1);}void main(){}",
		"void bad(Map<int,int> x){x[0]=1;}void main(){}",
		"void bad(Map<int,int> x){println(x.remove(1));}void main(){}",
		"void bad(List<int> a,mut List<int> b){}void main(){List<int> a=[];bad(a,a);}",
		"class P {List<int> x;} void main(){shared P p=P(List<int>());p.x.add(1);}",
		"T pick<T>(T a,T b){return a;}void main(){pick(1,true);}",
		"T id<T>(T x){return x;}void main(){id<bool>(1);}",
		"T id<T>(T x){return x;}void main(){int[] a={1};id(a);}",
		"class Bad<T>{Bad<T> x;}void main(){Bad<int> x=Bad(1);}",
		"class Box<T>{T x;}void main(){Box<int> x=Box(true);}",
		"void main(){List<List<int>> x=[[1]];x[0].add(2);}",
	} {
		if _, err := compile("reject.qiu", src); err == nil {
			t.Errorf("accepted %s", src)
		}
	}
}

func collectionBinary(t *testing.T, src string) string {
	t.Helper()
	c, err := compile("test.qiu", src)
	if err != nil {
		t.Fatal(err)
	}
	return compileTestC(t, c)
}

func compileTestC(t *testing.T, c string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "collections")
	args := []string{"-std=c11", "-DQIU_MEMORY_TEST", "-DQIU_INJECT", "-O2", "-x", "c", "-", "-o", bin}
	if os.Getenv("QIU_SANITIZE") == "1" {
		args = append(args, "-fsanitize=address,undefined", "-fno-sanitize-recover=all", "-fno-omit-frame-pointer")
	}
	cc := os.Getenv("CC")
	if cc == "" {
		cc = "cc"
	}
	cmd := exec.Command(cc, args...)
	cmd.Stdin = strings.NewReader(c)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	return bin
}

func runCollection(t *testing.T, bin, want, failure string, limit int) (int, int) {
	t.Helper()
	cmd := exec.Command(bin)
	if limit >= 0 {
		cmd.Env = append(os.Environ(), "QIU_TEST_LIMIT="+strconv.Itoa(limit))
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if cmd.ProcessState == nil {
		t.Fatal(err)
	}
	first, rest, _ := strings.Cut(stderr.String(), "\n")
	var alloc, refs, live, peak int
	count, _ := fmt.Sscanf(first, "allocations=%d retains=%d live=%d peak=%d", &alloc, &refs, &live, &peak)
	if count != 4 || live != 0 || string(out) != want || failure == "" && (err != nil || rest != "") || failure != "" && (cmd.ProcessState.ExitCode() != 1 || !strings.HasSuffix(rest, ": "+failure+"\n")) {
		t.Fatalf("limit %d, got %q, %s %v, expected %q %s", limit, out, stderr.String(), err, want, failure)
	}
	return alloc, peak
}
func TestCollections(t *testing.T) {
	for _, tc := range []struct{ name, src, want, failure string }{
		{"utf8", `String suffix(String s){s=s+"😀";return s.substring(1,s.length);}
 void main(){String a="甲"+"乙\x00";String b=suffix(a);a="";println(b);println(b.length);println(b.contains("乙\x00"));println("值="+(-9223372036854775808)+true);println(a.isEmpty());}`, "乙\x00😀\n3\ntrue\n值=-9223372036854775808true\ntrue\n", ""},
		{"generics", `class Pair<K,V>{K key;V value;}
 T id<T>(T x){return x;}
 V lookup<K,V>(Map<K,V> m,K k){return m[k];}
 void append<T>(mut List<T> a,T x){a.add(x);}
 List<T> singleton<T>(T a){return [a];}
 void main(){Pair<int,String> a=Pair(2,"a"+"b");List<Pair<int,String>> b=singleton(a);append(b,a);a.value="z";println(b[1].value);
 Map<int,List<String>> m={1:["x"+"a","y"]};List<String> c=lookup(m,1);c.clear();println(m[1][0]);println(id<int>(9));println(id(false));}`, "ab\nxa\n9\nfalse\n", ""},
		{"copy", `class Item<T>{T v;}
 void main(){List<String> a=["a"+"b","cd","ef","g"];a.add(a.get(0));List<String> b=a;a[1]=a[0];a.remove(0);a.set(0,"x");println(b[1]);println(a[3]);println(a.contains("x"));println(a.indexOf("ef"));
 shared Item<List<String>> s=Item(a);shared Item<List<String>> t=s;a.clear();println(t.v[0]);
 Map<bool,String> m={true:"v"+1};Map<bool,String> n=m;m.put(true,m.get(true)+"!");println(n[true]);println(m[true]);println(m.remove(true));println(m.remove(true));println(m.isEmpty());}`, "cd\nab\ntrue\n1\nx\nv1\nv1!\ntrue\nfalse\ntrue\n", ""},
		{"shortCircuit", `String grow(String x){return x+"x";} void main(){String s="";while(grow(s).length<6 && ("a"+s).contains("a")){s=grow(s);}println(s);println(true||"x".substring(0,2)=="");println(false&&grow(s)=="");}`, "xxxxx\ntrue\nfalse\n", ""},
		{"keys", `void main(){Map<String,String> m={"a\x00"+"b":"v"+1,"a\x00c":"v"+2};List<String> keys=m.keys();List<String> values=m.values();m.clear();println(keys.contains("a\x00b"));println(values.contains("v2"));println(keys.size());}`, "true\ntrue\n2\n", ""},
		{"missing", `void main(){Map<String,String> m={"foo":"a"+"b"};println(m["foo"+2]);}`, "", "missing map key"},
		{"bounds", `void main(){List<String> a=["foo"+1];a.remove(-1);}`, "", "array index out of bounds"},
		{"substring", `void main(){String a="foo"+1;println(a.substring(0,5));}`, "", "invalid substring range"},
	} {
		t.Run(tc.name, func(t *testing.T) { runCollection(t, collectionBinary(t, tc.src), tc.want, tc.failure, -1) })
	}
}
func TestCollectionFaults(t *testing.T) {
	bin := collectionBinary(t, `class Box<T>{T value;}
 String work(){
 List<String> a=["hi"+1,"hi"+2,"hi"+3,"hi"+4];
 List<String> b=a;b.add(b[0]);a[1]="next"+1;
 Map<String,List<String>> m={};int i=0;
 while(i<8){m["x"+i]=b;i=i+1;}
 Map<String,List<String>> n=m;n.remove("x0");n.put("z",a);
 shared Box<Map<String,List<String>>> box=Box(n);
 return box.value["z"][1]+"!";
 }
 void main(){println(work());}`)
	alloc, _ := runCollection(t, bin, "next1!\n", "", -1)
	if alloc < 18 {
		t.Fatalf("unexpected allocation count %d", alloc)
	}
	for i := 0; i < alloc; i++ {
		n, _ := runCollection(t, bin, "", "out of memory", i)
		if n != i {
			t.Fatalf("failed after %d allocations, expected %d", n, i)
		}
	}
	t.Logf("covered all %d allocation failures", alloc)
}
func TestCollectionStress(t *testing.T) {
	bin := collectionBinary(t, `void main(){
 Map<String,int> m={};List<String> words=[];int i=0;
 while(i<10000){String k="第"+i;m[k]=i;words.add(k);i=i+1;}
 Map<String,int> old=m;
 i=0;while(i<10000){m.remove(words[i]);i=i+2;}
 i=0;while(i<10000){m[words[i]]=i+1;i=i+1;}
 int total=0;i=0;
 while(i<10000){total=total+m["第"+i]+old[words[i]];i=i+1;}
 println(total);println(m.size());println(words.length);
 old.clear();m.clear();words.clear();
 }`)
	n, peak := runCollection(t, bin, "100000000\n10000\n10000\n", "", -1)
	if peak > 10010 {
		t.Fatalf("unexpected peak %d", peak)
	}
	t.Logf("allocations %d peak %d", n, peak)
}

// Drive both runtimes with the same reproducible stream. Check every result,
// including misses and the size after a delete, not only the final checksum.
func TestCollectionDifferential(t *testing.T) {
	bin := collectionBinary(t, `void main(){
    Map<int,int> m={};
    int seed=73;
    int i=0;
    while(i<20000){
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
	for i := 0; i < 20000; i++ {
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
	runCollection(t, bin, expected.String(), "", -1)
}

func TestCollectionReplacement(t *testing.T) {
	bin := collectionBinary(t, `void main(){
    Map<String,String> m={};
    List<String> a=[""];
    int i=0;
    while(i<50000){
        String s="value"+i;
        m["k"+(i%3)]=s;
        a[0]=m.get("k"+(i%3));
        m.put("k"+(i%3),a[0]);
        if(i%5==0){m.remove("k"+(i%3));}
        i=i+1;
    }
    println(a[0]);
 }`)
	n, peak := runCollection(t, bin, "value49999\n", "", -1)
	if n > 220002 {
		t.Fatalf("unexpected intermediate allocations: %d", n)
	}
	if peak > 16 {
		t.Fatalf("unexpected peak %d", peak)
	}
	t.Logf("%d allocations, peak %d", n, peak)
}

// All these one-byte keys start in slot 7 of an eight-slot FNV table.
// Search must wrap around, pass tombstones, and find an existing key before
// reusing a deleted slot. A missing delete must not detach a snapshot.
func TestMapCollisionAndCompaction(t *testing.T) {
	bin := collectionBinary(t, `void main(){
 Map<String,int> m={"f":1,"n":2,"v":3,"~":4,"F":5,"N":6};
 Map<String,int> saved=m;
 println(m.remove("V"));
 m.remove("f");
 m["N"]=60;
 println(m.length);
 println(m["N"]);
 m.remove("n");m.remove("v");m.remove("~");
 m["V"]=7;
 println(m.length);println(m["F"]+m["N"]+m["V"]);
 println(saved.length);println(saved["f"]+saved["N"]);
 m.clear();println(saved["~"]);
 }`)
	n, peak := runCollection(t, bin, "false\n5\n60\n3\n72\n6\n7\n4\n", "", -1)
	if n != 3 || peak != 3 {
		t.Fatalf("initial storage, detach and compact: %d allocations, peak %d", n, peak)
	}
}

func TestCollectionStorageIsolation(t *testing.T) {
	for _, body := range []string{
		"List<int> a=[];a._allocate(4,1);",
		"List<int> a=[1];a._append(2);",
		"Map<int,int> m={};m._store(0,1,1);",
		"Map<int,int> m={};println(m._state(0));",
		"Map<int,int> m={};println(_probe(m,1));",
	} {
		if _, err := compile("runtime/collections.qiu", "void main(){"+body+"}"); err == nil {
			t.Fatal(body)
		}
	}
	// A user's helper with the same spelling must not shadow a runtime hook.
	runCollection(t, collectionBinary(t, `int _probe(){return 42;}
 void main(){Map<int,int> m={1:2};println(m[1]+_probe());}`), "44\n", "", -1)
}

func TestCollectionNestedCleanup(t *testing.T) {
	bin := collectionBinary(t, `class Item { String label; List<String> tags; }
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
 void main(){println(run());}`)
	n, peak := runCollection(t, bin, "item0item1tag1\n", "", -1)
	for limit := 0; limit < n; limit++ {
		runCollection(t, bin, "", "out of memory", limit)
	}
	t.Logf("%d allocation failures, peak %d", n, peak)
}

func TestListDifferential(t *testing.T) {
	bin := collectionBinary(t, `void main(){
 List<int> a=[];List<int> saved=[];
 int seed=91;int i=0;
 while(i<10000){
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
	for i := 0; i < 10000; i++ {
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
				fmt.Fprintln(&want, slices.Index(a, seed%97))
			case 5:
				fmt.Fprintln(&want, slices.Contains(a, seed%97))
			}
		}
		fmt.Fprintln(&want, len(a))
		if len(saved) > 0 {
			fmt.Fprintln(&want, saved[seed%int64(len(saved))])
		}
	}
	runCollection(t, bin, want.String(), "", -1)
}

func TestCollectionSpecialization(t *testing.T) {
	c, err := compile("minimal.qiu", "void main(){List<int> a=[1];println(a[0]);}")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c, functionName("@runtime_add<int>")) || strings.Contains(c, functionName("@runtime_removeList<int>")) {
		t.Fatal("expected only the used List operations to be specialized")
	}
	runCollection(t, collectionBinary(t, `class Point{int x;}
 void main(){
   Map<int,List<int>> m={0:List()};
   m[1]=List();
   m.put(2,[42]);
   List<int> saved=m.getOrDefault(2,List());
   m.clear();
   println(saved[0]);
   println(m.getOrDefault(0,List()).isEmpty());
   List<Point> pts=[Point(3)];
   pts.add(Point(4));
   pts[0]=pts[1];
   println(pts[0].x);
   Map<bool,Point> ps={true:Point(1)};
   println(ps.getOrDefault(false,Point(5)).x);
 }`), "42\ntrue\n4\n5\n", "", -1)
}
