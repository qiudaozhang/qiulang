package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestNativeFrameAndIndex(t *testing.T) {
	for _, tc := range []struct{ name, src, want string }{
		{"offset", "void main(){int n=0;" + strings.Repeat("n=n+1;", 300) + `String s="ok"+n;println(s);}`, "ok300\n"},
		{"large", "void main(){int[] a={" + strings.Repeat("1,", 4200) + "42};println(a[0]);println(a[4200]);}", "1\n42\n"},
		{"index", `class index {String name; int n;}
 index make(){return index("value",1);}
 void main(){index x=make();int[] a={3,42};println(x.name);println(a[x.n]);}`, "value\n42\n"},
		{"bytes", "void main(){byte[] a={" + strings.Repeat("1,", 4096) + "42};println(a[4096]);}", "42\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, stderr, status := nativeRun(t, nativeCompile(t, tc.src))
			if status != 0 || stderr != "" || out != tc.want {
				t.Fatalf("status=%d stdout=%q stderr=%q", status, out, stderr)
			}
		})
	}
}

func TestNativeLinkedStringBytes(t *testing.T) {
	if !nativeHost() {
		t.Skip("requires macOS arm64 linker")
	}
	cc, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("no system linker")
	}
	dir := t.TempDir()
	obj, bin := filepath.Join(dir, "test.o"), filepath.Join(dir, "test")
	src := `void main(){println("a\x00b");println("a");println("b");println("a\x00c");}`
	if err := os.WriteFile(obj, nativeObject(t, src), 0644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(cc, obj, "-o", bin).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if out, stderr, status := nativeRun(t, bin); status != 0 || stderr != "" || out != "a\x00b\na\nb\na\x00c\n" {
		t.Fatalf("status=%d stdout=%q stderr=%q", status, out, stderr)
	}
}

func TestNativeOutputPolicy(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "input.qiu")
	if err := os.WriteFile(src, []byte("void main(){}"), 0644); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"emit-obj", "emit-exe", "build"} {
		t.Run(mode, func(t *testing.T) {
			path := filepath.Join(dir, mode)
			if err := os.Symlink(src, path); err != nil {
				t.Fatal(err)
			}
			if err := cli([]string{mode, src, "-o", path}); err == nil || !strings.Contains(err.Error(), "拒绝覆盖") {
				t.Fatalf("unexpected output result: %v", err)
			}
			if b, err := os.ReadFile(src); err != nil || string(b) != "void main(){}" {
				t.Fatalf("source changed: %v", err)
			}
		})
	}
}
