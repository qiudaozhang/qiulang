package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func checkBinaryFiles(t *testing.T, build func(*testing.T, string) string) {
	t.Helper()
	dir := t.TempDir()
	in, out := filepath.Join(dir, "input"), filepath.Join(dir, "output")
	src := fmt.Sprintf(`import std.files;
 Result<bool> save(String path, byte[] data){return writeBytes(path,data);}
 void main(){
    byte[] data=new byte[0];
    Result<int> r=readBytes(%q,data);
    if(!r.ok && r.error=="buffer too small"){
        data.resize(r.value);
        r=readBytes(%q,data);
    }
    println(r.ok);
    println(r.value);
    println(save(%q,data).ok);
    byte[] tail={0,255,128};
    println(appendBytes(%q,tail).ok);
 }`, in, in, out, out)
	bin := build(t, src)
	for _, size := range []int{0, 1, 256, 16384, 32771, 1048576} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			data := make([]byte, size)
			for i := range data {
				data[i] = byte(i)
			}
			if err := os.WriteFile(in, data, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(out, []byte("old contents to truncate"), 0600); err != nil {
				t.Fatal(err)
			}
			stdout, stderr, status, stats := nativeRunEnv(t, bin, -1, true)
			if status != 0 || stdout != fmt.Sprintf("true\n%d\ntrue\ntrue\n", size) || stderr != "" || stats.live != 0 {
				t.Fatalf("out=%q err=%q status=%d stats=%+v", stdout, stderr, status, stats)
			}
			got, err := os.ReadFile(out)
			if err != nil || !bytes.Equal(got, append(data, 0, 255, 128)) {
				t.Fatalf("binary mismatch, length=%d err=%v", len(got), err)
			}
		})
	}
	// A larger destination retains its unused tail. Text reading must still validate UTF-8.
	if err := os.WriteFile(in, []byte{255, 0}, 0600); err != nil {
		t.Fatal(err)
	}
	bin = build(t, fmt.Sprintf(`import std.files;
 void main(){
    String p=%q;
    byte[] a={1,2,3};
    println(readBytes(p,a).value);
    println(a[0]); println(a[1]); println(a[2]);
    println(readFile(p).error);
    println(readBytes(p+".missing",a).error);
    println(writeBytes(p+"\x00bad",a).error);
    println(appendBytes("",a).error);
 }`, in))
	stdout, stderr, status, stats := nativeRunEnv(t, bin, -1, true)
	if status != 0 || stderr != "" || stats.live != 0 || stdout != "2\n255\n0\n3\ninvalid UTF-8\ncannot open file\ncannot open file\ncannot open file\n" {
		t.Fatalf("out=%q err=%q status=%d stats=%+v", stdout, stderr, status, stats)
	}
	if got, err := os.ReadFile(in); err != nil || !bytes.Equal(got, []byte{255, 0}) {
		t.Fatal("invalid path altered input")
	}
}

func TestBinaryFilesNative(t *testing.T) { checkBinaryFiles(t, nativeCompile) }
func TestBinaryFilesC(t *testing.T)      { checkBinaryFiles(t, collectionBinary) }

func TestBinaryFilesFaults(t *testing.T) {
	dir := t.TempDir()
	in, out := filepath.Join(dir, "in"), filepath.Join(dir, "out")
	data := []byte{0, 1, 254, 255, 0, 128, 17}
	if err := os.WriteFile(in, data, 0600); err != nil {
		t.Fatal(err)
	}
	src := fmt.Sprintf(`import std.files;
 void main(){
    byte[] a=new byte[7];
    Result<int> r=readBytes(%q,a);
    Result<bool> w=writeBytes(%q,a);
    println(r.error);println(w.error);
 }`, in, out)
	native, baseline := nativeCompile(t, src), collectionBinary(t, src)
	for _, tc := range []struct {
		fault, want string
		size        int
	}{
		{"short", "\n\n", 7},
		{"zero", "\nwrite failed\n", 0},
		{"write", "\nwrite failed\n", 3},
		{"read", "read failed\n\n", 7},
		{"close", "read failed\nwrite failed\n", 7},
		{"fatal", "", -1},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			reset := func() {
				if err := os.WriteFile(out, []byte("original"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			reset()
			no, ne, nc, ns := platformRun(t, native, tc.fault, -1)
			nb, nok := readFileState(out)
			reset()
			co, ce, cc, cs := platformRun(t, baseline, tc.fault, -1)
			cb, cok := readFileState(out)
			if no != co || ne != ce || nc != cc || ns != cs || nb != cb || nok != cok || ns.live != 0 {
				t.Fatalf("native=%q %q %d %+v %q C=%q %q %d %+v %q", no, ne, nc, ns, nb, co, ce, cc, cs, cb)
			}
			if tc.fault == "fatal" {
				if nc != 1 || no != "" || nb != "original" || !strings.HasSuffix(ne, "injected read failure\n") {
					t.Fatalf("fatal: %q %q %d", no, ne, nc)
				}
			} else if nc != 0 || ne != "" || no != tc.want || !nok || nb != string(data[:tc.size]) {
				t.Fatalf("out=%q err=%q status=%d data=%q", no, ne, nc, nb)
			}
		})
	}
}

func TestBinaryFilesCleanup(t *testing.T) {
	in := filepath.Join(t.TempDir(), "input")
	if err := os.WriteFile(in, []byte{128, 255, 0}, 0600); err != nil {
		t.Fatal(err)
	}
	src := fmt.Sprintf(`import std.files;void main(){
 byte[] b=new byte[1];
 Result<int> r=readBytes(%q,b);
 println(r.error);println(r.value);println(b[0]);
 }`, in)
	native, baseline, stdout, stats := compareNativeC(t, src, nil)
	if stdout != "buffer too small\n3\n128\n" || stats.live != 0 || stats.alloc < 3 {
		t.Fatalf("out=%q stats=%+v", stdout, stats)
	}
	for limit := 0; limit < stats.alloc; limit++ {
		no, ne, nc, ns := platformRun(t, native, "", limit)
		co, ce, cc, cs := platformRun(t, baseline, "", limit)
		if no != co || ne != ce || nc != cc || ns != cs || nc != 1 || ns.live != 0 || !strings.HasSuffix(ne, "out of memory\n") {
			t.Fatalf("limit %d native=%q %q %d %+v C=%q %q %d %+v", limit, no, ne, nc, ns, co, ce, cc, cs)
		}
	}
}

func TestBinaryFilesBorrowAndCache(t *testing.T) {
	for _, src := range []string{
		`import std.files;void f(byte[] b){readBytes("in",b);}void main(){}`,
		`import std.files;void main(){byte[] b={1};_writeBytes(0,b,0);}`,
	} {
		if _, err := compile("invalid.qiu", src); err == nil {
			t.Fatal("accepted", src)
		}
	}
	const src = `import std.files;void main(){byte[] b={0,255};println(writeBytes("out",b).ok);}`
	cacheRoundTrip(t, ModuleCache{Dir: t.TempDir()}, "binary.qiu", src)
	c, err := compile("binary.qiu", src)
	if err != nil || !hasDef(c, "internal_files_transferBytes") || hasDef(c, "internal_files_transfer") {
		t.Fatalf("callback selection: %v", err)
	}
}
