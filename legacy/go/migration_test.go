package main

import (
	"fmt"
	"math/big"
	"sort"
	"strings"
	"testing"
)

// A new native dependency must be an explicit change to the migration budget.
func TestNativeInventory(t *testing.T) {
	files, err := standard.ReadDir("std")
	if err != nil {
		t.Fatal(err)
	}
	var imports strings.Builder
	for _, f := range files {
		if name, ok := strings.CutSuffix(f.Name(), ".qiu"); ok {
			fmt.Fprintf(&imports, "import std.%s;", name)
		}
	}
	p := parser{ts: lex("audit.qiu", imports.String()+"void main(){}"), classes: map[string]*decl{}, funcs: map[string]*decl{}}
	p.imports()
	p.collect()
	var names []string
	for _, d := range p.order {
		if d.start == nativeBody {
			names = append(names, d.name.text)
		}
	}
	sort.Strings(names)
	got := strings.Join(names, " ")
	t.Logf("%d native standard library functions: %s", len(names), got)
	if got != "@diagnostics_report @files_read @files_withBytes @files_withFile @files_write @files_writeBytes @host_fileKind @host_fs @host_info @host_run @host_sameFile @host_string arg argCount now" {
		t.Fatal(got)
	}
}

func TestByteOwnership(t *testing.T) {
	src := `
 String makeText() {
   byte[] a=new byte[3];
   a[0]=231; a[1]=167; a[2]=139;
   return String(a);
 }
 String copyOf(byte[] a) { return String(a); }
 void set(mut byte[] a){a[0]=66;}
 void main(){
   String text=makeText();
   println(text.byteLength);
   println(text.byteAt(2));
   println(text.byteSlice(0,3));
   byte[] a=new byte[1];
   a[0]=65;
   String b=copyOf(a);
   String c=String(a);
   set(a);
   println(b);println(c);println(String(a));
   byte[] zero=new byte[0];println(String(zero).isEmpty());
   byte[] bytes={0,65};println(String(bytes).byteAt(0));
 }`
	n, _ := runCollection(t, collectionBinary(t, src), "3\n139\n秋\nA\nA\nB\ntrue\n0\n", "", -1)
	if n != 6 {
		t.Fatalf("expected 6 allocations, got %d", n)
	}
}

func TestByteFailures(t *testing.T) {
	for _, tc := range []struct{ body, msg string }{
		{"a[0]=256;", "byte out of range"},
		{"byte[] b={-1};", "byte out of range"},
		{"a[1]=1;", "array index out of bounds"},
		{"a[0]=255;println(String(a));", "invalid UTF-8"},
		{`println("秋".byteSlice(0,2));`, "invalid UTF-8 slice"},
		{`println("秋".byteSlice(1,3));`, "invalid UTF-8 slice"},
		{`println("秋".byteAt(-1));`, "array index out of bounds"},
	} {
		runCollection(t, collectionBinary(t, "void main(){byte[] a=new byte[1];"+tc.body+"}"), "", tc.msg, -1)
	}
	for _, src := range []string{
		"void bad(byte[] a){a[0]=1;}void main(){}",
		"void f(mut byte[] a,byte[] b){} void main(){byte[] x={1}; f(x,x);}",
		"void main(){byte[] a=new int[1];}",
		"void main(){byte[] a={1};a=a;}",
		"T id<T>(T x){return x;}void main(){byte[] a={1};id(a);}",
		"import std.strings;void main(){println(_space(32));}",
	} {
		if _, err := compile("bad.qiu", src); err == nil {
			t.Fatal(src)
		}
	}
}

func TestMigratedAlgorithms(t *testing.T) {
	var src, want strings.Builder
	src.WriteString(`import std.math;import std.strings;
 void check(Result<int> n){if(n.ok){println(n.value);}else{println(n.error);}}
 void main(){
 println(startsWith("秋","a") || endsWith("秋","x"));
 println(join(split("秋浪😀秋浪","秋浪"),"|"));
 println(parseInt("-9223372036854775809").error);
 println(parseInt("9223372036854775807").value);
 println(pow(-1,9223372036854775807).value);
 println(abs(-9223372036854775807).value);
 `)
	want.WriteString("false\n|😀|\ninteger overflow\n9223372036854775807\n-1\n9223372036854775807\n")
	for _, base := range []int64{-1 << 63, -3037000500, -3, -2, -1, 0, 1, 2, 3037000499, 1<<63 - 1} {
		for _, exp := range []int64{0, 1, 2, 3, 39, 62, 63, 64} {
			fmt.Fprintf(&src, "check(pow(%d,%d));", base, exp)
			n := new(big.Int).Exp(big.NewInt(base), big.NewInt(exp), nil)
			if n.IsInt64() {
				fmt.Fprintln(&want, n)
			} else {
				fmt.Fprintln(&want, "integer overflow")
			}
		}
	}
	src.WriteString("}")
	runCollection(t, collectionBinary(t, src.String()), want.String(), "", -1)
}

func TestJSONMigration(t *testing.T) {
	src := `import std.json;
 void main(){
 String nested="0";
 int i=0;
 while(i<127){nested="["+nested+"]";i=i+1;}
 List<String> a=[nested];
 Map<String,String> m={"":nested};
 println(jsonValid(jsonArray(a).value) && jsonValid(jsonObject(m).value));
 nested="["+nested+"]";
 a[0]=nested;m[""]=nested;
 println(jsonArray(a).error);
 println(jsonObject(m).error);
 println(jsonValid("["+nested+"]"));
 println(jsonGet("{\"a\":1,\"\\u0061\": [ 2 ] }","a").value);
 println(jsonGet("{\"a\":1,\"b\":0.}","a").error);
 println(jsonAt("[true]",-1).error);
 println(jsonDecodeString(" \"\\u007f\\u0080\\u07ff\\u0800\\ud800\\udc00\\udbff\\udfff\" ").value);
 println(jsonDecodeString("\"\\ud800\\u0041\"").error);
 println(jsonQuote("\x00\x1f\n/"));
 String doc="{\"\\ud83d\\ude00\\u0000\":\"秋\"}"+i;
 String slice=jsonGet(doc.byteSlice(0,doc.byteLength-3),"😀\x00").value;
 doc="";
 String decoded=jsonDecodeString(slice).value;
 slice="";
 println(decoded);
 }`
	want := "true\ninvalid JSON value\ninvalid JSON value\nfalse\n[ 2 ]\ninvalid JSON\nJSON item not found\n" +
		"\u007f\u0080\u07ff\u0800\U00010000\U0010ffff\nexpected JSON string\n\"\\u0000\\u001f\\u000a/\"\n秋\n"
	runCollection(t, collectionBinary(t, src), want, "", -1)
}

func TestJSONNoAllocation(t *testing.T) {
	src := `import std.json;
 void main(){
 String text="{\"\\u79cb\\ud83d\\ude00\":\"value\"}";
 int i=0;
 while(i<1000){
   if(!jsonValid(text) || jsonDecodeString(jsonGet(text,"秋😀").value).value!="value"){return;}
   if(jsonDecodeString("\"\\ud800\"").ok){return;}
   i=i+1;
 }
 println(i);
 }`
	runCollection(t, collectionBinary(t, src), "1000\n", "", 0)
}
