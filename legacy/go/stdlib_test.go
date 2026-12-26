package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestStdModules(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"strings", `
 println(toUpper(trim("\t 秋ab\n")));
 println(toLower("ABC中文"));
 println(startsWith("a\x00b","a\x00") && endsWith("a\x00b","b"));
 println(join(split(",a,,秋,",","),"|"));
 println(join(split("😀a秋",""),"-"));
 println(replace("abcabc","ab","x"));
 println(parseInt("-9223372036854775808").value);
 println(parseInt("9223372036854775808").ok || parseInt("+").ok || parseInt(" 3").ok);
 println(parseInt("+123").value);
 `, "秋AB\nabc中文\ntrue\n|a||秋|\n😀-a-秋\nxcxc\n-9223372036854775808\nfalse\n123\n"},
		{"math", `
 println(pow(-2,63).value);
 println(pow(2,63).ok || pow(2,-1).ok || abs(-9223372036854775808).ok);
 println(pow(0,0).value);
 println(sqrt(9223372036854775807).value);
 println(clamp(10,2,6).value);
 println(sqrt(-1).ok || clamp(1,5,3).ok);
 `, "-9223372036854775808\nfalse\n1\n3037000499\n6\nfalse\n"},
		{"time", `
 println(now().ok);
 println(parseTime("1900-02-29").ok || parseTime("2001-04-31").ok || parseTime("0000-01-01").ok);
 println(parseTime("2024-02-29T24:00:00Z").ok || formatTime(-9223372036854775808).ok);
 println(formatTime(-1).value);
 println(parseTime("2000-02-29").value);
 `, "true\nfalse\nfalse\n1969-12-31T23:59:59Z\n951782400\n"},
		{"errors", `
 List<String> a=["a"+1];
 Result<List<String>> b=success(a);
 a.clear();
 println(orElse(b,a)[0]);
 Result<String> bad=failure("","bad"+2);
 println(bad.error);
 println(orElse(bad,"fallback"));
 `, "a1\nbad2\nfallback\n"},
		{"json", `
 String s="秋😀\n\x00\"\\";
 List<String> values=[jsonQuote(s),"false","null","-1.3e+3"];
 Map<String,String> m={"a\"":jsonArray(values).value,"x":"true"};
 String doc=jsonObject(m).value;
 println(jsonDecodeString(jsonAt(jsonGet(doc,"a\"").value,0).value).value==s);
 println(jsonGet("{\"\\u0061\":1,\"a\":2}","a").value);
 println(jsonDecodeString("\"\\uD83D\\uDE00\"").value);
 println(jsonAt("[]",-1).ok || jsonGet("{\"x\":0,}","x").ok);
 values.add("1,2");println(jsonArray(values).ok);
 m["key"]="]";println(jsonObject(m).ok);
 println(jsonDecodeString("\"x\"junk").ok);
 `, "true\n2\n😀\nfalse\nfalse\nfalse\nfalse\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin := collectionBinary(t, "import std."+tc.name+";void main(){"+tc.body+"}")
			runCollection(t, bin, tc.want, "", -1)
		})
	}
}

func TestStdFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "秋.txt")
	invalid := filepath.Join(dir, "invalid")
	if err := os.WriteFile(invalid, []byte{0xed, 0xa0, 0x80}, 0600); err != nil {
		t.Fatal(err)
	}
	src := fmt.Sprintf(`import std.files;
 void main(){
 String p=%q;
 println(readFile(p).ok);
 println(writeFile(p,"").ok && readFile(p).value.isEmpty());
 println(writeFile(p,"秋\x00").ok && appendFile(p,"😀").ok);
 println(writeFile(p+"\x00bad","bad").ok);
 println(readFile(p).value);
 println(readFile(%q).error);
 println(writeFile(p+"/nonexistent","x").ok);
 int i=0;
 while(i<2000){
  if(!readFile(p).ok || readFile(%q).ok){println("unexpected");return;}
  i=i+1;
 }
 }`, path, invalid, invalid)
	_, peak := runCollection(t, collectionBinary(t, src), "false\ntrue\ntrue\nfalse\n秋\x00😀\ninvalid UTF-8\nfalse\n", "", -1)
	if peak > 6 {
		t.Fatal(peak)
	}
}

func TestStdDifferential(t *testing.T) {
	var src, want strings.Builder
	src.WriteString("import std.json;import std.time;void main(){")
	for _, s := range []string{`{}`, ` [1, null, true, {"秋":-1.2e-30}] `, `"\u0000"`, `"\"\\\/\n\t\r\b\f"`, `""`, `[]`, `[1,]`, `{1:1}`, `1e+`, `1.`, `+0`, `01`, `tru`, `nullx`, `{"x":}`, `"\x11"`, "", "\x00", `--1`, `[`, `[,]`, `[1 2]`, `false`, `"😀"`} {
		fmt.Fprintf(&src, "println(jsonValid(%q));", s)
		fmt.Fprintln(&want, json.Valid([]byte(s)))
	}
	for _, s := range []string{`"\uD800"`, `"\uDC00"`, strings.Repeat("[", 129) + strings.Repeat("]", 129)} {
		fmt.Fprintf(&src, "println(jsonValid(%q));", s)
		fmt.Fprintln(&want, false)
	}
	for _, n := range []int64{-62135596800, -2203891200, -86401, -86400, -1, 0, 1, 951782400, 1709175001, 253402300799} {
		fmt.Fprintf(&src, "println(formatTime(%d).value);println(parseTime(formatTime(%d).value).value);", n, n)
		fmt.Fprintln(&want, time.Unix(n, 0).UTC().Format(time.RFC3339))
		fmt.Fprintln(&want, n)
	}
	src.WriteString("}")
	runCollection(t, collectionBinary(t, src.String()), want.String(), "", -1)
}

func TestStdFaults(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "data")
	if err := os.WriteFile(path, []byte(strings.Repeat("秋a", 5000)), 0600); err != nil {
		t.Fatal(err)
	}
	src := `import std.strings;import std.json;import std.files;import std.time;import std.errors;
 void main(){
 String path=` + strconv.Quote(path) + `;
 String text=readFile(path).value;
 List<String> a=split(text.substring(0,24),"a");
 String s=join(a,"\\n");
 Map<String,String> m={"a":jsonQuote(s),"b":jsonQuote(formatTime(-1).value)};
 String encoded=jsonObject(m).value;
 String file=path+".json";
 if(!writeFile(file,encoded).ok || !appendFile(file,"\n").ok){return;}
 println(jsonDecodeString(jsonGet(readFile(file).value,"a").value).value==s);
 }`
	bin := collectionBinary(t, src)
	n, _ := runCollection(t, bin, "true\n", "", -1)
	if n < 15 {
		t.Fatal(n)
	}
	for i := 0; i < n; i++ {
		got, _ := runCollection(t, bin, "", "out of memory", i)
		if got != i {
			t.Fatalf("got %d, want %d", got, i)
		}
	}
	t.Logf("covered %d allocation failures", n)
}

func TestStdLoop(t *testing.T) {
	bin := collectionBinary(t, `import std.json;import std.strings;import std.time;import std.math;
 void main(){
 int i=0;
 while(i<20000){
   String name="秋"+i;
   String doc="{\"v\":"+jsonQuote(name)+"}";
   Result<String> item=jsonGet(doc,"v");
   doc="";
   if(jsonDecodeString(item.value).value!=name){return;}
   if(join(split(name,""),"")!=name || parseTime(formatTime(i-10000).value).value!=i-10000){return;}
   if(jsonDecodeString("bad").ok || parseInt("x").ok || pow(2,63).ok){return;}
   i=i+1;
 }
 println(i);
 }`)
	n, peak := runCollection(t, bin, "20000\n", "", -1)
	if peak > 8 {
		t.Fatal(peak)
	}
	t.Logf("%d allocations, peak %d", n, peak)
}

func TestStdReject(t *testing.T) {
	for _, src := range []string{
		"void main(){} int fake();",
		"import std.files;void main(){String s=readFile(\"x\");}",
		"import std.math;void main(){println(abs(true));}",
		"import std.json;void main(){println(jsonAt(\"[]\",\"0\"));}",
		"import std.time;void main(){println(trim(\"a\"));}",
		"import std.errors;void main(){println(orElse(success(1),false));}",
	} {
		if _, err := compile("reject.qiu", src); err == nil {
			t.Errorf("accepted %s", src)
		}
	}
}

func TestStdExample(t *testing.T) {
	src, err := os.ReadFile("examples/stdlib.qiu")
	if err != nil {
		t.Fatal(err)
	}
	bin := collectionBinary(t, string(src))
	cmd := exec.Command(bin)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil || !strings.Contains(stderr.String(), "live=0 ") {
		t.Fatalf("%v %s", err, stderr.String())
	}
	var result struct {
		Name, UTC string
		Root      int
	}
	if err = json.Unmarshal(out, &result); err != nil || result.Name != "秋浪" || result.UTC != "2024-02-29T00:00:00Z" || result.Root != 9 {
		t.Fatalf("got %s, %v", out, err)
	}
}

func TestStdFileBoundaries(t *testing.T) {
	dir := t.TempDir()
	var src, want strings.Builder
	src.WriteString("import std.files;void main(){")
	for i, s := range []string{"", strings.Repeat("a", 4095) + "😀", "\xc0\x80", "\xe0\x80\x80", "\xf4\x90\x80\x80", "\xef\xbf", "\x80", "\xf0\x90\x80\x80", "\xf4\x8f\xbf\xbf"} {
		path := filepath.Join(dir, strconv.Itoa(i))
		if err := os.WriteFile(path, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&src, "println(readFile(%q).ok);", path)
		fmt.Fprintln(&want, utf8.ValidString(s))
	}
	src.WriteString("}")
	runCollection(t, collectionBinary(t, src.String()), want.String(), "", -1)
}
