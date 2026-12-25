package main

import (
	"bytes"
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

// platformRun executes either backend with the same test environment and
// splits the optional memory statistics line from the remaining stderr.
func platformRun(t *testing.T, bin, fault string, limit int) (string, string, int, nativeStats) {
	t.Helper()
	cmd := exec.Command(bin)
	env := make([]string, 0, len(os.Environ())+3)
	for _, e := range os.Environ() {
		if strings.HasPrefix(e, "QIU_MEMORY_TEST=") || strings.HasPrefix(e, "QIU_TEST_LIMIT=") || strings.HasPrefix(e, "QIU_IO_FAULT=") {
			continue
		}
		env = append(env, e)
	}
	env = append(env, "QIU_MEMORY_TEST=1")
	if fault != "" {
		env = append(env, "QIU_IO_FAULT="+fault)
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
	line, rest, _ := strings.Cut(stderr.String(), "\n")
	if _, err := fmt.Sscanf(line, "allocations=%d retains=%d live=%d peak=%d", &st.alloc, &st.retains, &st.live, &st.peak); err != nil {
		t.Fatalf("bad stats %q: %v (stdout=%q)", stderr.String(), err, stdout.String())
	}
	return stdout.String(), rest, code, st
}

func compareNativeC(t *testing.T, src string, before func()) (string, string, string, nativeStats) {
	t.Helper()
	nativeBin := nativeCompile(t, src)
	cBin := collectionBinary(t, src)
	if before != nil {
		before()
	}
	nout, nerr, ncode, nst := platformRun(t, nativeBin, "", -1)
	if before != nil {
		before()
	}
	cout, cerr, ccode, cst := platformRun(t, cBin, "", -1)
	if nout != cout || nerr != cerr || ncode != ccode || nst != cst {
		t.Fatalf("native/C mismatch:\n native: out=%q err=%q code=%d stats=%+v\n C:      out=%q err=%q code=%d stats=%+v",
			nout, nerr, ncode, nst, cout, cerr, ccode, cst)
	}
	return nativeBin, cBin, nout, nst
}

func TestNativeTimeProgram(t *testing.T) {
	src := `import std.time;
 void main(){
  Result<int> a = now();
  println(a.ok);
  println(a.error);
  println(a.value > 0);
  println(now().ok && now().value > 0);
  println(formatTime(0).value);
  println(parseTime(formatTime(1234567890).value).value);
  println(formatTime(-1).value);
  int i = 0;
  while (i < 1000) {
   Result<int> t = now();
   if (!t.ok || t.value <= 0) { println("bad"); return; }
   i = i + 1;
  }
  println(i);
 }`
	nb, _, out, st := compareNativeC(t, src, nil)
	want := "true\n\ntrue\ntrue\n1970-01-01T00:00:00Z\n1234567890\n1969-12-31T23:59:59Z\n1000\n"
	if out != want || st.live != 0 {
		t.Fatalf("out=%q stats=%+v want=%q", out, st, want)
	}
	// The second call used to expose missing syscall argument initialization.
	if _, _, code, nowStats := platformRun(t, nb, "", -1); code != 0 || nowStats.alloc != st.alloc {
		t.Fatalf("repeat run code=%d stats=%+v", code, nowStats)
	}
}

func TestNativeFilePrograms(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "文件.txt")
	bad := filepath.Join(dir, "bad")
	missing := filepath.Join(dir, "missing")
	setup := func() {
		_ = os.Remove(path)
		_ = os.Remove(missing)
		if err := os.WriteFile(bad, []byte{0xed, 0xa0, 0x80}, 0600); err != nil {
			t.Fatal(err)
		}
	}
	src := fmt.Sprintf(`import std.files;
 void main(){
  String p = %q;
  println(readFile(p).ok);
  println(writeFile(p, "").ok && readFile(p).value.isEmpty());
  println(writeFile(p, "秋\x00").ok);
  println(appendFile(p, "😀").ok);
  Result<String> r = readFile(p);
  println(r.ok);
  println(r.value == "秋\x00😀");
  println(writeFile(p + "\x00bad", "bad").ok);
  println(writeFile(p + "/nonexistent", "x").ok);
  Result<String> b = readFile(%q);
  println(b.ok);
  println(b.error);
  println(readFile(%q).ok);
 }`, path, bad, missing)
	_, _, out, st := compareNativeC(t, src, setup)
	want := "false\ntrue\ntrue\ntrue\ntrue\ntrue\nfalse\nfalse\nfalse\ninvalid UTF-8\nfalse\n"
	if out != want || st.live != 0 {
		t.Fatalf("out=%q stats=%+v want=%q", out, st, want)
	}
}

func readFileState(path string) (string, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	return string(data), true
}

func TestNativeFileFaults(t *testing.T) {
	dir := t.TempDir()
	in, out := filepath.Join(dir, "input"), filepath.Join(dir, "output")
	setup := func() {
		if err := os.WriteFile(in, []byte("秋😀秋"), 0600); err != nil {
			t.Fatal(err)
		}
		_ = os.Remove(out)
	}
	src := fmt.Sprintf(`import std.files;
 void main(){
  Result<String> r = readFile(%q);
  Result<bool> w = writeFile(%q, "abc秋😀");
  Result<bool> a = appendFile(%q, "def\x00浪");
  println(r.ok && r.value == "秋😀秋");
  println(r.error);
  println(w.ok && w.value);
  println(w.error);
  println(a.ok && a.value);
  println(a.error);
 }`, in, out, out)
	nb := nativeCompile(t, src)
	cb := collectionBinary(t, src)
	for _, fault := range []string{"", "short", "read", "write", "zero", "close", "fatal"} {
		name := fault
		if name == "" {
			name = "normal"
		}
		t.Run(name, func(t *testing.T) {
			setup()
			nout, nerr, ncode, nst := platformRun(t, nb, fault, -1)
			nfile, nexists := readFileState(out)
			setup()
			cout, cerr, ccode, cst := platformRun(t, cb, fault, -1)
			cfile, cexists := readFileState(out)
			if nout != cout || nerr != cerr || ncode != ccode || nst != cst || nfile != cfile || nexists != cexists {
				t.Fatalf("fault %q mismatch:\n native: out=%q err=%q code=%d stats=%+v file=(%q,%t)\n C: out=%q err=%q code=%d stats=%+v file=(%q,%t)",
					fault, nout, nerr, ncode, nst, nfile, nexists, cout, cerr, ccode, cst, cfile, cexists)
			}
			if fault == "fatal" && !strings.Contains(nerr, "injected read failure") {
				t.Fatalf("fatal stderr=%q", nerr)
			}
		})
	}
}

func TestNativeFileOOM(t *testing.T) {
	dir := t.TempDir()
	in, out := filepath.Join(dir, "input"), filepath.Join(dir, "output")
	setup := func() {
		if err := os.WriteFile(in, []byte("秋😀秋"), 0600); err != nil {
			t.Fatal(err)
		}
		_ = os.Remove(out)
	}
	src := fmt.Sprintf(`import std.files;
 void main(){
  Result<String> r = readFile(%q);
  Result<bool> w = writeFile(%q, "abc" + 1);
  Result<bool> a = appendFile(%q, "秋" + 2);
  println(r.ok && r.value == "秋😀秋");
  println(w.ok && a.ok);
  println(readFile(%q).value);
 }`, in, out, out, out)
	nb := nativeCompile(t, src)
	cb := collectionBinary(t, src)
	setup()
	nout, nerr, ncode, nst := platformRun(t, nb, "", -1)
	nfile, nexists := readFileState(out)
	setup()
	cout, cerr, ccode, cst := platformRun(t, cb, "", -1)
	cfile, cexists := readFileState(out)
	if nout != cout || nerr != cerr || ncode != ccode || nst != cst || nfile != cfile || nexists != cexists {
		t.Fatalf("normal mismatch: native=%q/%q/%d/%+v/%q/%t C=%q/%q/%d/%+v/%q/%t",
			nout, nerr, ncode, nst, nfile, nexists, cout, cerr, ccode, cst, cfile, cexists)
	}
	if nout != "true\ntrue\nabc1秋2\n" || nst.live != 0 || nst.alloc == 0 {
		t.Fatalf("unexpected normal out=%q stats=%+v", nout, nst)
	}
	for limit := 0; limit < nst.alloc; limit++ {
		setup()
		nout, nerr, ncode, failN := platformRun(t, nb, "", limit)
		nfile, nexists := readFileState(out)
		setup()
		cout, cerr, ccode, failC := platformRun(t, cb, "", limit)
		cfile, cexists := readFileState(out)
		if nout != cout || nerr != cerr || ncode != ccode || failN != failC || nfile != cfile || nexists != cexists {
			t.Fatalf("limit %d mismatch:\n native: out=%q err=%q code=%d stats=%+v file=(%q,%t)\n C: out=%q err=%q code=%d stats=%+v file=(%q,%t)",
				limit, nout, nerr, ncode, failN, nfile, nexists, cout, cerr, ccode, failC, cfile, cexists)
		}
		if ncode != 1 || !strings.HasSuffix(nerr, ": out of memory\n") || failN.live != 0 || failN.alloc != limit {
			t.Fatalf("limit %d out=%q err=%q code=%d stats=%+v", limit, nout, nerr, ncode, failN)
		}
	}
}

func TestNativeFileUTF8Boundaries(t *testing.T) {
	dir := t.TempDir()
	contents := []string{
		"",
		strings.Repeat("a", 4095) + "😀",
		"\xc0\x80",
		"\xe0\x80\x80",
		"\xf4\x90\x80\x80",
		"\xef\xbf",
		"\x80",
		"\xf0\x90\x80\x80",
		"\xf4\x8f\xbf\xbf",
	}
	paths := make([]string, len(contents))
	for i, content := range contents {
		paths[i] = filepath.Join(dir, strconv.Itoa(i))
		if err := os.WriteFile(paths[i], []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var src, want strings.Builder
	src.WriteString("import std.files;\nvoid main(){\n")
	for _, path := range paths {
		fmt.Fprintf(&src, " println(readFile(%q).ok);\n", path)
	}
	src.WriteString("}\n")
	for _, content := range contents {
		fmt.Fprintln(&want, utf8.ValidString(content))
	}
	_, _, out, st := compareNativeC(t, src.String(), nil)
	if out != want.String() || st.live != 0 {
		t.Fatalf("out=%q stats=%+v want=%q", out, st, want.String())
	}
}

func TestNativeStdModules(t *testing.T) {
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
			_, _, out, st := compareNativeC(t, "import std."+tc.name+";void main(){"+tc.body+"}", nil)
			if out != tc.want || st.live != 0 {
				t.Fatalf("out=%q stats=%+v want=%q", out, st, tc.want)
			}
		})
	}
}

func TestNativeStdDifferential(t *testing.T) {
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
	_, _, out, st := compareNativeC(t, src.String(), nil)
	if out != want.String() || st.live != 0 {
		t.Fatalf("out=%q stats=%+v want=%q", out, st, want.String())
	}
}

func TestNativeStdExample(t *testing.T) {
	src, err := os.ReadFile("examples/stdlib.qiu")
	if err != nil {
		t.Fatal(err)
	}
	nb := nativeCompile(t, string(src))
	cb := collectionBinary(t, string(src))
	nout, nerr, ncode, nst := platformRun(t, nb, "", -1)
	cout, cerr, ccode, cst := platformRun(t, cb, "", -1)
	if nout != cout || nerr != cerr || ncode != ccode || nst != cst {
		t.Fatalf("stdlib example mismatch: native=%q/%q/%d/%+v C=%q/%q/%d/%+v",
			nout, nerr, ncode, nst, cout, cerr, ccode, cst)
	}
	if ncode != 0 || nerr != "" || nst.live != 0 {
		t.Fatalf("code=%d err=%q stats=%+v", ncode, nerr, nst)
	}
	var result struct {
		Name, UTC string
		Root      int
	}
	if err := json.Unmarshal([]byte(nout), &result); err != nil || result.Name != "秋浪" || result.UTC != "2024-02-29T00:00:00Z" || result.Root != 9 {
		t.Fatalf("unexpected output %q: %v", nout, err)
	}
	for limit := 0; limit < nst.alloc; limit++ {
		no, ne, nc, ns := platformRun(t, nb, "", limit)
		co, ce, cc, cs := platformRun(t, cb, "", limit)
		if no != co || ne != ce || nc != cc || ns != cs {
			t.Fatalf("limit %d mismatch: native=%q/%q/%d/%+v C=%q/%q/%d/%+v",
				limit, no, ne, nc, ns, co, ce, cc, cs)
		}
		if nc != 1 || no != "" || !strings.HasSuffix(ne, ": out of memory\n") || ns.live != 0 || ns.alloc != limit {
			t.Fatalf("limit %d out=%q err=%q code=%d stats=%+v", limit, no, ne, nc, ns)
		}
	}
}

func TestNativeStdFaults(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "data")
	jsonPath := path + ".json"
	setup := func() {
		if err := os.WriteFile(path, []byte(strings.Repeat("秋a", 5000)), 0600); err != nil {
			t.Fatal(err)
		}
		_ = os.Remove(jsonPath)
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
	nb := nativeCompile(t, src)
	cb := collectionBinary(t, src)
	setup()
	nout, nerr, ncode, nst := platformRun(t, nb, "", -1)
	_, _ = readFileState(jsonPath)
	setup()
	cout, cerr, ccode, cst := platformRun(t, cb, "", -1)
	if nout != cout || nerr != cerr || ncode != ccode || nst != cst {
		t.Fatalf("std faults normal mismatch: native=%q/%q/%d/%+v C=%q/%q/%d/%+v",
			nout, nerr, ncode, nst, cout, cerr, ccode, cst)
	}
	if nout != "true\n" || ncode != 0 || nst.live != 0 {
		t.Fatalf("out=%q code=%d stats=%+v", nout, ncode, nst)
	}
	for limit := 0; limit < nst.alloc; limit++ {
		setup()
		no, ne, nc, ns := platformRun(t, nb, "", limit)
		setup()
		co, ce, cc, cs := platformRun(t, cb, "", limit)
		if no != co || ne != ce || nc != cc || ns != cs {
			t.Fatalf("limit %d mismatch: native=%q/%q/%d/%+v C=%q/%q/%d/%+v",
				limit, no, ne, nc, ns, co, ce, cc, cs)
		}
		if nc != 1 || no != "" || !strings.HasSuffix(ne, ": out of memory\n") || ns.live != 0 || ns.alloc != limit {
			t.Fatalf("limit %d out=%q err=%q code=%d stats=%+v", limit, no, ne, nc, ns)
		}
	}
}

func TestNativeFileGrowthCleanup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "large")
	data := strings.Repeat("秋", 349525) + "😀"
	setup := func() {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	src := fmt.Sprintf(`import std.files;
 String load(String p){return readFile(p+"large").value;}
 void main(){
   String s=load(%q);
   println(s.byteLength);
   println(s.byteSlice(s.byteLength-4,s.byteLength));
 }`, strings.TrimSuffix(path, "large"))
	nb, cb, nout, nst := compareNativeC(t, src, setup)
	if nout != fmt.Sprintf("%d\n😀\n", len(data)) || nst.live != 0 || nst.alloc > 20 {
		t.Fatalf("out=%q stats=%+v", nout, nst)
	}
	for limit := 0; limit < nst.alloc; limit++ {
		setup()
		no, ne, nc, ns := platformRun(t, nb, "", limit)
		setup()
		co, ce, cc, cs := platformRun(t, cb, "", limit)
		if no != co || ne != ce || nc != cc || ns != cs {
			t.Fatalf("limit %d mismatch: native=%q/%q/%d/%+v C=%q/%q/%d/%+v",
				limit, no, ne, nc, ns, co, ce, cc, cs)
		}
		if nc != 1 || no != "" || !strings.HasSuffix(ne, ": out of memory\n") || ns.live != 0 || ns.alloc != limit {
			t.Fatalf("limit %d out=%q err=%q code=%d stats=%+v", limit, no, ne, nc, ns)
		}
	}
}

func TestNativeExamplesDifferential(t *testing.T) {
	paths, err := filepath.Glob("examples/*.qiu")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		t.Run(filepath.Base(path), func(t *testing.T) {
			src, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			nb := nativeCompile(t, string(src))
			cb := collectionBinary(t, string(src))
			nout, nerr, ncode, nst := platformRun(t, nb, "", -1)
			cout, cerr, ccode, cst := platformRun(t, cb, "", -1)
			if nout != cout || nerr != cerr || ncode != ccode || nst != cst {
				t.Fatalf("example %s differs:\n native: out=%q err=%q code=%d stats=%+v\n C: out=%q err=%q code=%d stats=%+v",
					path, nout, nerr, ncode, nst, cout, cerr, ccode, cst)
			}
			if ncode != 0 || nst.live != 0 {
				t.Fatalf("example %s code=%d stats=%+v err=%q", path, ncode, nst, nerr)
			}
		})
	}
}
