package main

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

type parserDumpNode struct {
	kind     string
	line     int
	column   int
	offset   int
	flag     bool
	text     string
	children []int
}

func runQiuParserDump(t *testing.T, bin, path string, standard bool) (string, string, int) {
	t.Helper()
	args := []string{path}
	if standard {
		args = append(args, "std")
	}
	cmd := exec.Command(bin, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	code := 0
	if err != nil {
		exit, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("run parser dump: %v", err)
		}
		code = exit.ExitCode()
	}
	return stdout.String(), stderr.String(), code
}

func parseParserDump(t *testing.T, out string) ([]parserDumpNode, int) {
	t.Helper()
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) < 2 {
		t.Fatalf("short parser dump: %q", out)
	}
	root := -1
	var nodes []parserDumpNode
	for _, line := range lines {
		fields := strings.Split(line, "\t")
		if fields[0] == "R" && len(fields) == 2 {
			n, err := strconv.Atoi(fields[1])
			if err != nil {
				t.Fatalf("bad root line %q: %v", line, err)
			}
			root = n
			continue
		}
		if fields[0] != "N" || len(fields) != 9 {
			t.Fatalf("bad node line %q", line)
		}
		index, err := strconv.Atoi(fields[1])
		if err != nil || index != len(nodes) {
			t.Fatalf("bad node index in %q", line)
		}
		lineNo, err1 := strconv.Atoi(fields[3])
		column, err2 := strconv.Atoi(fields[4])
		offset, err3 := strconv.Atoi(fields[5])
		if err1 != nil || err2 != nil || err3 != nil {
			t.Fatalf("bad node position in %q", line)
		}
		if fields[6] != "0" && fields[6] != "1" {
			t.Fatalf("bad node flag in %q", line)
		}
		text, err := hex.DecodeString(fields[7])
		if err != nil {
			t.Fatalf("bad node text in %q: %v", line, err)
		}
		var children []int
		if fields[8] != "" {
			for _, part := range strings.Split(fields[8], ",") {
				child, err := strconv.Atoi(part)
				if err != nil {
					t.Fatalf("bad child in %q: %v", line, err)
				}
				children = append(children, child)
			}
		}
		nodes = append(nodes, parserDumpNode{
			kind:     fields[2],
			line:     lineNo,
			column:   column,
			offset:   offset,
			flag:     fields[6] == "1",
			text:     string(text),
			children: children,
		})
	}
	if root < 0 || root >= len(nodes) {
		t.Fatalf("bad root %d for %d nodes", root, len(nodes))
	}
	if nodes[root].kind != "Program" {
		t.Fatalf("root kind %q", nodes[root].kind)
	}
	seen := make([]bool, len(nodes))
	var visit func(int)
	visit = func(index int) {
		if index < 0 || index >= len(nodes) {
			t.Fatalf("child index %d out of range", index)
		}
		if seen[index] {
			t.Fatalf("node %d reached more than once", index)
		}
		seen[index] = true
		node := nodes[index]
		if node.line < 1 || node.column < 1 || node.offset < 0 {
			t.Fatalf("invalid position for %s: %d:%d@%d", node.kind, node.line, node.column, node.offset)
		}
		for _, child := range node.children {
			visit(child)
		}
	}
	visit(root)
	for i, ok := range seen {
		if !ok {
			t.Fatalf("node %d (%s) is unreachable from root", i, nodes[i].kind)
		}
	}
	for _, child := range nodes[root].children {
		switch nodes[child].kind {
		case "Import", "ClassDecl", "FuncDecl":
		default:
			t.Fatalf("unexpected top-level node kind %q", nodes[child].kind)
		}
	}
	return nodes, root
}

func TestParserRewriteRepository(t *testing.T) {
	if _, ok := hostNativeTarget(); !ok {
		t.Skip("requires native host")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "parser-dump")
	if err := cli([]string{"build", "compiler/parser_dump.qiu", "-o", bin}); err != nil {
		t.Fatal(err)
	}
	var files []string
	err := filepath.WalkDir(".", func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(path, ".qiu") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no Qiu sources found")
	}
	for _, file := range files {
		t.Run(filepath.ToSlash(file), func(t *testing.T) {
			standard := strings.HasPrefix(filepath.ToSlash(file), "std/")
			out, stderr, status := runQiuParserDump(t, bin, file, standard)
			if status != 0 || stderr != "" {
				t.Fatalf("status=%d stderr=%q stdout=%q", status, stderr, out)
			}
			nodes, root := parseParserDump(t, out)
			if nodes[root].kind != "Program" {
				t.Fatalf("root kind %q", nodes[root].kind)
			}
		})
	}
}

func TestParserRewriteSyntaxErrors(t *testing.T) {
	if _, ok := hostNativeTarget(); !ok {
		t.Skip("requires native host")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "parser-dump")
	if err := cli([]string{"build", "compiler/parser_dump.qiu", "-o", bin}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "bad.qiu")
	cases := []struct {
		name string
		src  string
	}{
		{"missing semicolon", "void main() { int x = 1 }"},
		{"unterminated string", "void main(){println(\"ab);}"},
		{"unterminated comment", "void main(){ /* open"},
		{"import missing dot", "import std;"},
		{"import missing name", "import local.a.;"},
		{"import missing semicolon", "import std.files"},
		{"import trailing dot", "import std.files.;"},
		{"import reserved name", "import std.if;"},
		{"import numeric name", "import std.123;"},
		{"import duplicate", "import std.files; import std.files; void main(){}"},
		{"import after declaration", "import std.files; void main(){} import std.files;"},
		{"class empty", "class A {}"},
		{"class missing field semicolon", "class A { int x }"},
		{"class duplicate field", "class A { int x; int x; }"},
		{"class duplicate type parameter", "class A<T, T> { int x; }"},
		{"class empty type parameters", "class A<> { int x; }"},
		{"class reserved field name", "class A { int if; }"},
		{"function duplicate parameter", "void f(int x, int x){}"},
		{"function duplicate type/value parameter", "void f<T>(int T){}"},
		{"function duplicate declaration", "void f(){} void f(){}"},
		{"class function duplicate declaration", "class A { int x; } void A(){}"},
		{"function missing body", "int f();"},
		{"function missing parameter list", "void f {}"},
		{"function trailing parameter comma", "void f(int x,){}"},
		{"function missing parameter name", "void f(int){}"},
		{"function reserved parameter name", "void f(int if){}"},
		{"function missing return type", "f(){}"},
		{"function missing name", "void (){}"},
		{"function missing brace", "void main() {"},
		{"function missing close brace", "void main(){ println(1);"},
		{"local duplicate", "void main(){ int x = 1; int x = 2; }"},
		{"local byte scalar", "void main(){ byte x = 1; }"},
		{"local missing initializer", "void main(){ int x = ; }"},
		{"local missing semicolon", "void main(){ int x = 1 }"},
		{"array empty literal", "void main(){ int[] a = {}; }"},
		{"array trailing comma", "void main(){ int[] a = {1,}; }"},
		{"array missing comma", "void main(){ int[] a = {1 2}; }"},
		{"array wrong new element", "void main(){ int[] a = new byte[1]; }"},
		{"byte array wrong new element", "void main(){ byte[] a = new int[1]; }"},
		{"array missing size", "void main(){ int[] a = new int[]; }"},
		{"array missing close bracket", "void main(){ int[] a = new int[1; }"},
		{"array missing semicolon", "void main(){ int[] a = new int[1] }"},
		{"array list literal", "void main(){ int[] a = [1]; }"},
		{"return value in void", "void main(){ return 1; }"},
		{"empty return in nonvoid", "int f(){ return; } void main(){}"},
		{"unreachable statement", "void main(){ return; println(1); }"},
		{"unreachable after if", "void main(){ if(true){return;} else {return;} println(1); }"},
		{"if missing brace", "void main(){ if (true) println(1); }"},
		{"else if", "void main(){ if (true) {} else if (true) {} }"},
		{"while missing paren", "void main(){ while true {} }"},
		{"println missing semicolon", "void main(){ println(1) }"},
		{"println missing argument", "void main(){ println(); }"},
		{"println missing close paren", "void main(){ println(1 + 2; }"},
		{"println extra token", "void main(){ println(1 2); }"},
		{"println bad operator", "void main(){ println(1 +); }"},
		{"println double operator", "void main(){ println(1 == == 2); }"},
		{"println unexpected token", "void main(){ println(1 @ 2); }"},
		{"println open paren", "void main(){ println((1); }"},
		{"println unary not missing operand", "void main(){ println(!); }"},
		{"println unary minus missing operand", "void main(){ println(-); }"},
		{"println string conversion missing argument", "void main(){ println(String()); }"},
		{"println string conversion missing close paren", "void main(){ println(String(1); }"},
		{"println list type missing call", "void main(){ println(List<int>); }"},
		{"println map type missing call", "void main(){ println(Map<String,int>); }"},
		{"call trailing comma", "void f(int x, int y){} void main(){ println(f(1,)); }"},
		{"call leading comma", "void f(int x){} void main(){ println(f(,1)); }"},
		{"field missing name", "class A { int x; } void main(){ A a = A(1); println(a.); }"},
		{"index missing close bracket", "void main(){ int[] a = {1}; println(a[1); }"},
		{"index missing expression", "void main(){ int[] a = {1}; println(a[); }"},
		{"assignment missing value", "void main(){ int x = 1; x = ; }"},
		{"assignment missing semicolon", "void main(){ int x = 1; x = 2 }"},
		{"expression statement number", "void main(){ 1 + 2; }"},
		{"empty statement", "void main(){ ; }"},
		{"block statement", "void main(){ { } }"},
		{"class in statement", "void main(){ class A { int x; } }"},
		{"reserved local type", "void main(){ void x = 1; }"},
		{"type missing argument", "void main(){ List<int x = []; }"},
		{"type empty argument", "void main(){ List<> x = []; }"},
		{"generic parameter trailing comma", "void f<T,>(){}"},
		{"generic type argument trailing comma", "T id<T>(T x){return x;} void main(){ println(id<int,>(1)); }"},
		{"generic parameter missing type", "void f<T>{}"},
		{"nested type missing close angle", "void main(){ List<List<int> x = []; }"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(path, []byte(tc.src), 0644); err != nil {
				t.Fatal(err)
			}
			_, goErr := compile(path, tc.src)
			if goErr == nil {
				t.Fatalf("Go compiler accepted invalid source %q", tc.src)
			}
			var d diagnostic
			if !errors.As(goErr, &d) {
				t.Fatalf("Go error is not a diagnostic: %v", goErr)
			}
			wantOut := fmt.Sprintf("E\t%d\t%d\t%d\t%s\n", d.pos.Line, d.pos.Column, d.pos.Offset, d.message)
			wantDiag := d.pos.String() + ": " + d.message + "\n"
			gotOut, gotDiag, status := runQiuParserDump(t, bin, path, false)
			if status != 1 || gotOut != wantOut || gotDiag != wantDiag {
				t.Fatalf("parser mismatch for %q\nwant status=1 stdout=%q stderr=%q\ngot  status=%d stdout=%q stderr=%q", tc.src, wantOut, wantDiag, status, gotOut, gotDiag)
			}
		})
	}
}

func TestParserRewriteValidSources(t *testing.T) {
	if _, ok := hostNativeTarget(); !ok {
		t.Skip("requires native host")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "parser-dump")
	if err := cli([]string{"build", "compiler/parser_dump.qiu", "-o", bin}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "ok.qiu")
	cases := []struct {
		name      string
		src       string
		goCompile bool
	}{
		{"bom", "\ufeffvoid main(){}", true},
		{"comparison with parentheses", "void main(){ println(1 < 2 && 2 > (1)); }", true},
		{"comparison lookahead", "void main(){ println(a < b && c > (d)); }", false},
		{"generic call lookahead", "void main(){ println(id<int>(9)); }", false},
		{"list literal expression", "void main(){ println([1, 2]); }", false},
		{"map literal expression", "void main(){ println({\"a\": [1]}); }", false},
		{"empty brace expression", "void main(){ println({}); }", false},
		{"typed empty collection expression", "void main(){ println(List<int>()); }", false},
		{"bare empty collection expression", "void main(){ println(List()); }", false},
		{"new array expression", "void main(){ println(new int[1]); }", false},
		{"string conversion", "void main(){ println(String(1)); }", true},
		{"array literal", "void main(){ int[] a = {1, 2}; println(a.length); }", true},
		{"byte resize", "void main(){ byte[] b = new byte[2]; b.resize(1); }", true},
		{"list methods", "void main(){ List<int> a = [1]; a.add(2); println(a[0]); }", true},
		{"nested map list", "void main(){ Map<String,List<int>> m = {\"a\": [1]}; println(m[\"a\"][0]); }", true},
		{"shared class", "class P{int x;} void main(){ P p=P(1); shared P s=p; println(s.x); }", true},
		{"generic function", "T id<T>(T x){return x;} void main(){ println(id<int>(1)); }", true},
		{"generic return literal", "List<T> singleton<T>(T a){return [a];} void main(){ List<int> xs=singleton(1); println(xs[0]); }", true},
		{"empty collection initializers", "void main(){ List<int> a = List(); Map<String,int> m = Map(); }", true},
		{"control flow", "void main(){ int x = 1; if (x > 0) { x = 2; } else { x = 3; } while (x > 0) { x = x - 1; } println(x); }", true},
		{"array assignment", "void main(){ int[] a = {1,2}; a[0] = a[1]; println(a[0]); }", true},
		{"generic class", "class Box<T>{T value;} void main(){ Box<String> b=Box(\"x\"); println(b.value); }", true},
		{"precedence", "void main(){ println(1 + 2 * 3 == 7 && !false || true); }", true},
		{"unicode string", "void main(){ println(\"秋浪\"); }", true},
		{"unicode identifier", "void main(){ int 中文 = 1; println(中文); }", true},
		{"min int", "void main(){ println(-9223372036854775808); }", true},
		{"operators", "void main(){ println(1 <= 2 && 2 >= 1 && 1 != 2); println(1 / 2 % 3); }", true},
		{"bool and string equality", "void main(){ println(true == false); println(\"a\" == \"b\"); }", true},
		{"unary and parentheses", "void main(){ println(!true); println((1 + 2) * 3); }", true},
		{"comparison chain", "void main(){ println(1 < 2 == true); println(1 < 2 && 3 > 2 || false); }", true},
		{"import standard", "import std.files; void main(){}", true},
		{"import standard local declaration", "import std.files; void main(){ Result<String> r = readFile(\"x\"); }", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(path, []byte(tc.src), 0644); err != nil {
				t.Fatal(err)
			}
			if tc.goCompile {
				if _, err := compile(path, tc.src); err != nil {
					t.Fatalf("Go compiler rejected valid source %q: %v", tc.src, err)
				}
			}
			out, stderr, status := runQiuParserDump(t, bin, path, false)
			if status != 0 || stderr != "" {
				t.Fatalf("parser rejected valid source %q: status=%d stdout=%q stderr=%q", tc.src, status, out, stderr)
			}
			parseParserDump(t, out)
		})
	}
}

func TestParserRewriteLexErrorPropagation(t *testing.T) {
	if _, ok := hostNativeTarget(); !ok {
		t.Skip("requires native host")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "parser-dump")
	if err := cli([]string{"build", "compiler/parser_dump.qiu", "-o", bin}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "bad.qiu")
	src := []byte{0xff}
	if err := os.WriteFile(path, src, 0644); err != nil {
		t.Fatal(err)
	}
	_, goErr := compile(path, string(src))
	if goErr == nil {
		t.Fatal("Go compiler accepted invalid UTF-8")
	}
	var d diagnostic
	if !errors.As(goErr, &d) {
		t.Fatalf("Go error is not a diagnostic: %v", goErr)
	}
	wantOut := fmt.Sprintf("E\t%d\t%d\t%d\t%s\n", d.pos.Line, d.pos.Column, d.pos.Offset, d.message)
	wantDiag := d.pos.String() + ": " + d.message + "\n"
	gotOut, gotDiag, status := runQiuParserDump(t, bin, path, false)
	if status != 1 || gotOut != wantOut || gotDiag != wantDiag {
		t.Fatalf("lex error propagation mismatch: want status=1 stdout=%q stderr=%q got status=%d stdout=%q stderr=%q", wantOut, wantDiag, status, gotOut, gotDiag)
	}
}

func TestParserRewriteQiuTests(t *testing.T) {
	if _, ok := hostNativeTarget(); !ok {
		t.Skip("requires native host")
	}
	var status int
	out, stderr, _ := captureCLIOutput(t, func() error {
		status = runCLI([]string{"test", "compiler/parser_test.qiu"})
		return nil
	})
	if status != 0 || stderr != "" || !strings.HasSuffix(out, "8 passed, 0 failed\n") {
		t.Fatalf("status=%d stdout=%q stderr=%q", status, out, stderr)
	}
}
