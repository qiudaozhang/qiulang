package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestFileTransferFaults(t *testing.T) {
	dir := t.TempDir()
	in, out := filepath.Join(dir, "input"), filepath.Join(dir, "output")
	text := strings.Repeat("秋😀\x00", 100)
	if err := os.WriteFile(in, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	src := fmt.Sprintf(`import std.files;
 void main(){
   Result<String> r=readFile(%q);
   Result<bool> w=writeFile(%q,"abc秋😀");
   Result<bool> a=appendFile(%q,"def\x00浪");
   println(r.ok && r.value==%q);
   println(r.error);
   println(w.ok && w.value);
   println(w.error);
   println(a.ok && a.value);
   println(a.error);
 }`, in, out, out, text)
	bin := collectionBinary(t, src)
	const readOK = "true\n\n"
	const readErr = "false\nread failed\n"
	const writeOK = "true\n\ntrue\n\n"
	const writeErr = "false\nwrite failed\nfalse\nwrite failed\n"
	const complete = "abc秋😀def\x00浪"
	for _, tc := range []struct{ fault, want, content string }{
		{"short", readOK + writeOK, complete},
		{"read", readErr + writeOK, complete},
		{"write", readOK + writeErr, "abcdef"},
		{"zero", readOK + writeErr, ""},
		{"close", readErr + writeErr, complete},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			t.Setenv("QIU_IO_FAULT", tc.fault)
			runCollection(t, bin, tc.want, "", -1)
			got, err := os.ReadFile(out)
			if err != nil || string(got) != tc.content {
				t.Fatalf("output %q, %v", got, err)
			}
		})
	}
	t.Setenv("QIU_IO_FAULT", "fatal")
	runCollection(t, bin, "", "injected read failure", -1)
}

func TestFileGrowthCleanup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "large")
	data := strings.Repeat("秋", 349525) + "😀"
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	// The result must outlive the file scope, the temporary path and its Result.
	src := fmt.Sprintf(`import std.files;
 String load(String p){return readFile(p+"large").value;}
 void main(){
   String s=load(%q);
   println(s.byteLength);
   println(s.byteSlice(s.byteLength-4,s.byteLength));
 }`, strings.TrimSuffix(path, "large"))
	bin := collectionBinary(t, src)
	n, peak := runCollection(t, bin, fmt.Sprintf("%d\n😀\n", len(data)), "", -1)
	if peak > 3 || n > 16 {
		t.Fatalf("growth allocations=%d peak=%d", n, peak)
	}
	for i := 0; i < n; i++ {
		runCollection(t, bin, "", "out of memory", i)
	}
	t.Logf("bytes=%d peak=%d allocation failures=%d", len(data), peak, n)
}

func TestFileUTF8AcrossGrowth(t *testing.T) {
	path := filepath.Join(t.TempDir(), "boundary")
	bin := collectionBinary(t, fmt.Sprintf(`import std.files;
 void main(){Result<String> r=readFile(%q);
 if(r.ok){println(r.value);}else{println(r.error);}}`, path))
	for _, prefix := range []int{253, 254, 255, 256, 511, 4095} {
		for _, suffix := range []string{"", "😀", "秋\x00", "\xf0\x90\x80", "\xed\xa0\x80", "\xe0\xa0\x7f", "\xc2\x80", "\xf5\x80\x80\x80"} {
			s := strings.Repeat("a", prefix) + suffix
			if err := os.WriteFile(path, []byte(s), 0600); err != nil {
				t.Fatal(err)
			}
			want := s
			if !utf8.ValidString(s) {
				want = "invalid UTF-8"
			}
			runCollection(t, bin, want+"\n", "", -1)
		}
	}
}

func TestByteResize(t *testing.T) {
	bin := collectionBinary(t, `String grow(){
 byte[] a=new byte[1];a[0]=65;
 String before=String(a);
 a.resize(a.length+2);a[0]=66;a[1]=67;
 println(before);println(a[2]);
 a.resize(1);a.resize(2);println(a[1]);
 a.resize(0);a.resize(1);a[0]=68;
 return String(a);
 }
 void main(){println(grow());}`)
	runCollection(t, bin, "A\n0\n0\nD\n", "", -1)
	runCollection(t, collectionBinary(t, "void main(){byte[] b=new byte[2];b.resize(-1);}"), "", "negative array length", -1)
	for _, src := range []string{
		"void main(){byte[] a={1};a.resize(2);}",
		"void f(mut byte[] a){a.resize(2);}void main(){}",
		"void main(){int[] a=new int[1];a.resize(2);}",
		"import std.files;void main(){byte[] b={0};_read(0,b,0);}",
	} {
		if _, err := compile("bad.qiu", src); err == nil {
			t.Fatal(src)
		}
	}
}
