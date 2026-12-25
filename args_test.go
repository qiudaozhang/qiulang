package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const argumentProgram = `import std.args;
void main(){
    println(argCount());
    List<String> xs=args();
    int i=0;
    while(i<xs.size()){
        println(xs[i]);
        i=i+1;
    }
    if(argCount()>0){
        xs[0]="changed";
        println(arg(0));
    }
}`

func checkProgramArgs(t *testing.T, build func(*testing.T, string) string) {
	t.Helper()
	bin := build(t, argumentProgram)
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"empty", nil, "0\n"},
		{"empty string", []string{""}, "1\n\n\n"},
		{"preserve", []string{"秋 浪😀", "", "--", "--release", "a\tb", "*", "$HOME"}, "7\n秋 浪😀\n\n--\n--release\na\tb\n*\n$HOME\n秋 浪😀\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, stderr, status, stats := nativeRunEnv(t, bin, -1, true, tc.args...)
			if out != tc.want || stderr != "" || status != 0 || stats.live != 0 {
				t.Fatalf("out=%q stderr=%q status=%d stats=%+v", out, stderr, status, stats)
			}
		})
	}
	// A failed lookup must unwind the managed local and preserve the call site.
	for _, tc := range []struct{ index, input, msg string }{
		{"-1", "a", "argument index out of bounds"},
		{"argCount()", "a", "argument index out of bounds"},
		{"0", "\xff", "invalid UTF-8"},
	} {
		src := "import std.args;\nvoid main(){String s=\"x\"+1;\nprintln(arg(" + tc.index + "));}"
		out, stderr, status, stats := nativeRunEnv(t, build(t, src), -1, true, tc.input)
		if out != "" || stderr != "line 3: "+tc.msg+"\n" || status != 1 || stats.live != 0 {
			t.Fatalf("index=%s out=%q stderr=%q status=%d stats=%+v", tc.index, out, stderr, status, stats)
		}
	}
}

func TestProgramArgsNative(t *testing.T) { checkProgramArgs(t, nativeCompile) }
func TestProgramArgsC(t *testing.T)      { checkProgramArgs(t, collectionBinary) }

func TestProgramArgsCLI(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "input.qiu")
	if err := os.WriteFile(path, []byte(argumentProgram), 0600); err != nil {
		t.Fatal(err)
	}
	cache := filepath.Join(dir, "cache")
	for _, tc := range []struct {
		args []string
		want string
		hit  bool
	}{
		{nil, "0\n", false},
		{[]string{"--"}, "0\n", true},
		{[]string{"--", "--cache-stats", "-o", "hello world", "", "--"}, "5\n--cache-stats\n-o\nhello world\n\n--\n--cache-stats\n", true},
	} {
		args := append([]string{"run", path, "--release", "--cache-dir", cache, "--cache-stats"}, tc.args...)
		out, stderr, err := captureCLIOutput(t, func() error { return cli(args) })
		if err != nil || out != tc.want || strings.Contains(stderr, "exact=true") != tc.hit {
			t.Fatalf("args=%q out=%q stderr=%q err=%v", args, out, stderr, err)
		}
	}
	for _, args := range [][]string{{"run", path, "unknown"}, {"build", path, "--", "a"}, {"check", path, "--"}, {"run", path, "--cache-dir", "--", "x"}} {
		if err := cli(args); err == nil || err.Error() != usage {
			t.Fatalf("accepted invalid options %q: %v", args, err)
		}
	}
	if err := os.WriteFile(path, []byte(`import std.args;void main(){println(arg(0));}`), 0600); err != nil {
		t.Fatal(err)
	}
	_, stderr, err := captureCLIOutput(t, func() error { return cli([]string{"run", path, "--"}) })
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 || stderr != "line 1: argument index out of bounds\n" {
		t.Fatalf("stderr=%q err=%v", stderr, err)
	}
}

func TestProgramArgsReachability(t *testing.T) {
	c, err := compile("unused.qiu", `import std.args;void main(){}`)
	if err != nil || strings.Contains(c, "rt_argv") || strings.Contains(c, "fn_arg(") {
		t.Fatalf("unused std.args retained: %v", err)
	}
	c, err = translate("args.qiu", argumentProgram, legacyC)
	if err != nil {
		t.Fatal(err)
	}
	out, stderr, status, _ := nativeRunEnv(t, compileTestC(t, c), -1, true, "legacy")
	if out != "1\nlegacy\nlegacy\n" || stderr != "" || status != 0 {
		t.Fatalf("legacy: %q %q %d", out, stderr, status)
	}
}
