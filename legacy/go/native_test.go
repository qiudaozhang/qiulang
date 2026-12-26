package main

import (
	"bytes"
	"debug/macho"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func nativeObject(t *testing.T, src string) []byte {
	t.Helper()
	program, err := CheckProgram("test.qiu", src, DefaultBuildContext(), DefaultGlobalResources())
	if err != nil {
		t.Fatal(err)
	}
	object, err := program.Object()
	if err != nil {
		t.Fatal(err)
	}
	return object
}

func nativeExecutable(t *testing.T, src string) []byte {
	t.Helper()
	program, err := CheckProgram("test.qiu", src, DefaultBuildContext(), DefaultGlobalResources())
	if err != nil {
		t.Fatal(err)
	}
	executable, err := program.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return executable
}

func nativeWriteExecutable(t *testing.T, executable []byte) string {
	t.Helper()
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		t.Skip("native executable target is macOS arm64")
	}
	bin := filepath.Join(t.TempDir(), "program")
	if err := os.WriteFile(bin, executable, 0755); err != nil {
		t.Fatal(err)
	}
	return bin
}

func nativeCompile(t *testing.T, src string) string {
	t.Helper()
	if runtime.GOOS == "linux" {
		target := linuxHostTarget(t)
		exe, err := linuxTargetProgram(t, src).ExecutableForTarget(target.String())
		if err != nil {
			t.Fatal(err)
		}
		return writeLinuxExecutable(t, exe)
	}
	return nativeWriteExecutable(t, nativeExecutable(t, src))
}

func nativeRun(t *testing.T, bin string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(bin)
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
	return stdout.String(), stderr.String(), code
}

func TestNativeObjectMachO(t *testing.T) {
	src, err := os.ReadFile("examples/scalar.qiu")
	if err != nil {
		t.Fatal(err)
	}
	object := nativeObject(t, string(src))
	again := nativeObject(t, string(src))
	if !bytes.Equal(object, again) {
		t.Fatal("native object is not deterministic")
	}
	file, err := macho.NewFile(bytes.NewReader(object))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if file.Type != macho.TypeObj || file.Cpu != macho.CpuArm64 {
		t.Fatalf("unexpected header: %v %v", file.Type, file.Cpu)
	}
	text := file.Section("__text")
	cstring := file.Section("__const")
	if text == nil || cstring == nil {
		t.Fatal("missing native sections")
	}
	if text.Flags&0x80000400 != 0x80000400 || cstring.Flags&0xff != 0 {
		t.Fatalf("unexpected section flags: %x %x", text.Flags, cstring.Flags)
	}
	if file.Symtab == nil {
		t.Fatal("missing symbol table")
	}
	names := map[string]bool{}
	for _, sym := range file.Symtab.Syms {
		names[sym.Name] = true
	}
	for _, want := range []string{"_main", "_fn_main", "_fn_gcd"} {
		if !names[want] {
			t.Fatalf("missing symbol %s in %v", want, names)
		}
	}
	if file.Dysymtab == nil || file.Dysymtab.Nundefsym != 0 {
		t.Fatalf("native object has undefined symbols: %+v", file.Dysymtab)
	}
}

func TestNativeObjectUnsupported(t *testing.T) {
	program, err := CheckProgram("bad.qiu", `import std.time; void main(){println(now().ok);}`, DefaultBuildContext(), DefaultGlobalResources())
	if err != nil {
		t.Fatal(err)
	}
	// Reachable native declarations are supported only through the platform
	// adapter whitelist; an unknown native declaration is still rejected.
	program.funcs["now"].name.text = "mystery"
	if _, err := program.Object(); err == nil || !strings.Contains(err.Error(), "native 后端暂不支持原生函数 mystery") {
		t.Fatalf("expected unknown native rejection, got %v", err)
	}
	// Only the reachable part is lowered, matching the C path's trimming.
	src := `int helper(){int[] a={1};return a[0];} void main(){println(7);}`
	bin := nativeCompile(t, src)
	out, errOut, code := nativeRun(t, bin)
	if out != "7\n" || errOut != "" || code != 0 {
		t.Fatalf("got %q %q %d", out, errOut, code)
	}
}

func TestNativeAggregateObjectMachO(t *testing.T) {
	for _, path := range []string{"examples/arrays.qiu", "examples/strings.qiu", "examples/classes.qiu", "examples/collections.qiu", "examples/stdlib.qiu"} {
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		object := nativeObject(t, string(src))
		again := nativeObject(t, string(src))
		if !bytes.Equal(object, again) {
			t.Fatalf("%s: aggregate object is not deterministic", path)
		}
		file, err := macho.NewFile(bytes.NewReader(object))
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		if file.Type != macho.TypeObj || file.Cpu != macho.CpuArm64 {
			t.Fatalf("%s: unexpected header: %v %v", path, file.Type, file.Cpu)
		}
		if file.Section("__text") == nil || file.Section("__const") == nil || file.Symtab == nil {
			t.Fatalf("%s: missing sections or symbol table", path)
		}
		if file.Dysymtab == nil || file.Dysymtab.Nundefsym != 0 {
			t.Fatalf("%s: aggregate object has undefined symbols: %+v", path, file.Dysymtab)
		}
		for _, sym := range file.Symtab.Syms {
			if sym.Name == "" {
				t.Fatalf("%s: empty symbol name", path)
			}
		}
	}
}

func TestNativeObjectRun(t *testing.T) {
	for _, tc := range []struct {
		name, src, out, errOut string
		code                   int
	}{
		{"scalar", `int gcd(int a,int b){while(b!=0){int next=a%b;a=b;b=next;}return a;}
 void main(){int n=gcd(84,30);if(n>0&&84/n==14){println(n);}else{println(0);}}`, "6\n", "", 0},
		{"calls", `int show(int i){println(i);return i;}
 int fact(int n){if(n<=1){return 1;}else{return n*fact(n-1);}}
 void main(){println(fact(6));println(show(1)+show(2));println(-9223372036854775808%-1);}`, "720\n1\n2\n3\n0\n", "", 0},
		{"flow", `int show(int a){println(a);return a;}
 int f(int x,int y){if(x<=0){return y;}else{return f(x-1,y*x);}}
 void main(){int i=0;while(i<5&&i!=3){i=i+1;}println(f(show(i),show(1)));
 println(false&&show(9)==0);println(true||show(8)==0);if(i>=3){println(-i);}else{println(0);}}`, "3\n1\n6\nfalse\ntrue\n-3\n", "", 0},
		{"mutual", `int isEven(int n){if(n==0){return 1;}return isOdd(n-1);}
 int isOdd(int n){if(n==0){return 0;}return isEven(n-1);}
 void main(){println(isEven(10));println(isOdd(7));println(isEven(10)==1);}`, "1\n1\ntrue\n", "", 0},
		{"stack args", `int sum(int a,int b,int c,int d,int e,int f,int g,int h,int i,int j){return a+b+c+d+e+f+g+h+i+j;}
 void main(){println(sum(1,2,3,4,5,6,7,8,9,10));}`, "55\n", "", 0},
		{"min int", `void main(){println(-9223372036854775808);println(-7/3);println(-7%3);println(true);}`, "-9223372036854775808\n-2\n-1\ntrue\n", "", 0},
		{"scope types", `void main(){if(true){int n=7;println(n);}if(true){bool n=true;println(n);}}`, "7\ntrue\n", "", 0},
		{"generic scalar", `T id<T>(T x){return x;} void main(){println(id<int>(3));println(id<bool>(true));}`, "3\ntrue\n", "", 0},
		{"overflow", `void main(){println(9223372036854775807+1);}`, "", "line 1: integer overflow\n", 1},
		{"multiply overflow", `void main(){int a=9223372036854775807;println(a*2);}`, "", "line 1: integer overflow\n", 1},
		{"divide zero", "void main(){\nprintln(1/0);}", "", "line 2: division by zero\n", 1},
		{"divide overflow", `void main(){println(-9223372036854775808 / -1);}`, "", "line 1: integer overflow\n", 1},
		{"rem zero", `void main(){int a=1;int b=0;println(a%b);}`, "", "line 1: division by zero\n", 1},
		{"neg overflow", "void main(){int a=-9223372036854775808;\nprintln(-a);}", "", "line 2: integer overflow\n", 1},
		{"sub overflow", `void main(){println(-9223372036854775808-1);}`, "", "line 1: integer overflow\n", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin := nativeCompile(t, tc.src)
			out, errOut, code := nativeRun(t, bin)
			if out != tc.out || errOut != tc.errOut || code != tc.code {
				t.Fatalf("got out=%q err=%q code=%d, want %q %q %d", out, errOut, code, tc.out, tc.errOut, tc.code)
			}
		})
	}
}

func TestNativeEmitObjectCLI(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "scalar.qiu")
	out := filepath.Join(dir, "scalar.o")
	src, err := os.ReadFile("examples/scalar.qiu")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, src, 0600); err != nil {
		t.Fatal(err)
	}
	if err := cli([]string{"emit-obj", path, "-o", out, "--target", "darwin/arm64"}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := macho.NewFile(bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	if err := cli([]string{"emit-obj", path, "-o", out + ".qiu", "--target", "darwin/arm64"}); err == nil {
		t.Fatal("accepted source suffix as object output")
	}
	cacheDir := filepath.Join(dir, "cache")
	if err := cli([]string{"emit-obj", path, "-o", out, "--target", "darwin/arm64", "--cache-dir", cacheDir}); err != nil {
		t.Fatal(err)
	}
	cached, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, cached) {
		t.Fatal("uncached and cached emit-obj bytes differ")
	}
	if err := cli([]string{"emit-obj", path, "-o", out, "--target", "darwin/arm64", "--cache-dir", cacheDir}); err != nil {
		t.Fatal(err)
	}
	if err := cli([]string{"bad-obj", path}); err == nil {
		t.Fatal("accepted unknown mode")
	}
}
