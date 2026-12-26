package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"text/scanner"
	"unicode"
	"unicode/utf8"
)

type testRunnerOptions struct {
	cacheDir string
	stats    bool
	release  bool
	forceC   bool // Differential tests compare the C transition path.
}

// isQiuTestName applies the Go-style test naming rule: the name starts with
// "test" and the next rune, when present, is not a lowercase letter.
func isQiuTestName(name string) bool {
	if !strings.HasPrefix(name, "test") {
		return false
	}
	if len(name) == len("test") {
		return true
	}
	r, _ := utf8.DecodeRuneInString(name[len("test"):])
	return !unicode.IsLower(r)
}

// discoverQiuTests loads the module graph and collects declarations without
// checking function bodies. Test files do not define main, so this stops at
// declaration collection; the real check runs on the source with an appended
// dispatch main after discovery.
func discoverQiuTests(path, src string) (tests []string, err error) {
	var p *parser
	defer func() {
		if x := recover(); x != nil {
			if e, ok := x.(diagnostic); ok {
				if p != nil {
					e.attach(p.modules)
				}
				tests, err = nil, e
				return
			}
			panic(x)
		}
	}()
	p = &parser{ts: lex(path, src), classes: map[string]*decl{}, funcs: map[string]*decl{}}
	p.startModules(path, src)
	p.imports()
	p.collect()
	if p.modules.Module("std.test") == nil {
		d := diagnostic{pos: scanner.Position{Filename: path, Line: 1, Column: 1}, message: "测试文件需要 import std.test;"}
		d.capture(src)
		return nil, d
	}
	for _, d := range p.order {
		if d.category == declCategoryClass {
			continue
		}
		owner := p.modules.ModuleOf(d)
		if owner == nil || owner.Kind != moduleUser {
			continue
		}
		name := d.name.text
		if name == "main" {
			d.name.fail("测试文件不能定义 main()")
		}
		if !isQiuTestName(name) {
			continue
		}
		if d.ret.text != "void" || len(d.fields) != 0 || len(d.params) != 0 {
			d.name.fail("测试函数 %s 必须是无参数、非泛型的 void 函数", name)
		}
		tests = append(tests, name)
	}
	if len(tests) == 0 {
		return nil, fmt.Errorf("%s: 没有找到测试函数", path)
	}
	return tests, nil
}

// buildTestSource appends the dispatch main after the original source so all
// existing line and column positions remain unchanged. std.test implicitly
// loads std.args and std.diagnostics, giving the harness arg()/argCount() and
// fail() without an extra import at the top of the file.
func buildTestSource(src string, tests []string) string {
	var b strings.Builder
	b.WriteString(src)
	if !strings.HasSuffix(src, "\n") {
		b.WriteByte('\n')
	}
	b.WriteString("void main() {\n")
	b.WriteString("\tif (argCount() != 1) { fail(\"ql test: missing test selector\"); }\n")
	b.WriteString("\tString selector = arg(0);\n")
	for _, name := range tests {
		fmt.Fprintf(&b, "\tif (selector == %s) { %s(); return; }\n", strconv.Quote(name), name)
	}
	b.WriteString("\tfail(\"ql test: unknown test \" + selector);\n")
	b.WriteString("}\n")
	return b.String()
}

// runQiuTests compiles the test file once and runs each discovered test in a
// separate process so a runtime failure or early exit only fails that test.
// Test results go to out; a failing run returns an exit-status error carrying
// code 1 without an extra diagnostic line.
func runQiuTests(path, src string, opt testRunnerOptions, out io.Writer) error {
	tests, err := discoverQiuTests(path, src)
	if err != nil {
		return err
	}
	harness := buildTestSource(src, tests)
	ctx := DefaultBuildContext()
	if target, ok := hostNativeTarget(); ok && !opt.forceC {
		ctx.GOOS, ctx.GOARCH = target.GOOS, target.GOARCH
	}
	program, err := checkedProgramCLI(path, harness, opt.cacheDir, opt.stats, ctx)
	if err != nil {
		return err
	}
	bin, cleanup, err := qiuTestExecutable(program, opt)
	if err != nil {
		return err
	}
	defer cleanup()
	return executeQiuTests(bin, tests, out)
}

// qiuTestExecutable writes the host executable for the checked test program.
// On supported native hosts it calls the same direct backend as build, without
// external tools. Other hosts, and the Linux x86-64 transition fallback, use
// the C backend and the configured C compiler.
func qiuTestExecutable(program *CheckedProgram, opt testRunnerOptions) (string, func(), error) {
	dir, err := os.MkdirTemp("", ".qiu-test-*")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { os.RemoveAll(dir) }
	bin := filepath.Join(dir, "program")
	if !opt.forceC {
		if target, ok := hostNativeTarget(); ok {
			executable, nativeErr := program.ExecutableForTarget(target.String())
			if nativeErr == nil {
				if err := os.WriteFile(bin, executable, 0755); err != nil {
					cleanup()
					return "", nil, err
				}
				return bin, cleanup, nil
			}
			if target != targetLinuxAMD64 || !isNativeUnsupported(nativeErr) {
				cleanup()
				return "", nil, nativeErr
			}
		}
	}
	cText, err := program.C()
	if err != nil {
		cleanup()
		return "", nil, err
	}
	cc := os.Getenv("CC")
	if cc == "" {
		cc = "cc"
	}
	level := "-O0"
	if opt.release {
		level = "-O2"
	}
	cmd := exec.Command(cc, "-std=c11", level, "-x", "c", "-", "-o", bin)
	cmd.Stdin = strings.NewReader(cText)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		cleanup()
		if detail := strings.TrimSpace(stderr.String()); detail != "" {
			return "", nil, fmt.Errorf("C 编译失败 (%v)\n%s", err, detail)
		}
		return "", nil, fmt.Errorf("C 编译失败 (%v)", err)
	}
	return bin, cleanup, nil
}

func executeQiuTests(bin string, tests []string, out io.Writer) error {
	report := bufio.NewWriter(out)
	failed := 0
	for _, name := range tests {
		pass, err := executeQiuTest(bin, name, report)
		if err != nil {
			return err
		}
		if err := report.Flush(); err != nil {
			return err
		}
		if !pass {
			failed++
		}
	}
	fmt.Fprintf(report, "%d passed, %d failed\n", len(tests)-failed, failed)
	if err := report.Flush(); err != nil {
		return err
	}
	if failed > 0 {
		return exitCodeError(1)
	}
	return nil
}

func executeQiuTest(bin, name string, report *bufio.Writer) (bool, error) {
	// The executable lives in a private temporary directory. Keep only one
	// test's logs there and read them back only when the test fails.
	var logs [2]*os.File
	for i := range logs {
		f, err := os.CreateTemp(filepath.Dir(bin), "output-*")
		if err != nil {
			return false, err
		}
		defer os.Remove(f.Name())
		defer f.Close()
		logs[i] = f
	}
	cmd := exec.Command(bin, name)
	cmd.Stdout, cmd.Stderr = logs[0], logs[1]
	err := cmd.Run()
	if err == nil {
		fmt.Fprintf(report, "PASS %s\n", name)
		return true, nil
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return false, err
	}
	fmt.Fprintf(report, "FAIL %s\n", name)
	wrote := false
	for _, f := range logs {
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return false, err
		}
		printed, err := writeTestLog(report, f)
		if err != nil {
			return false, err
		}
		wrote = wrote || printed
	}
	if !wrote {
		fmt.Fprintf(report, "  exit status %d\n", exit.ExitCode())
	}
	return false, nil
}

// Delay blank lines until the next nonempty line to omit trailing newlines.
// ReadSlice also bounds memory for a single very long line.
func writeTestLog(out *bufio.Writer, src io.Reader) (bool, error) {
	r := bufio.NewReader(src)
	blank := 0
	start, wrote := true, false
	for {
		part, err := r.ReadSlice('\n')
		if start && len(part) == 1 && part[0] == '\n' {
			blank++
			continue
		}
		if len(part) > 0 {
			if start {
				for ; blank > 0; blank-- {
					if _, e := out.WriteString("  \n"); e != nil {
						return wrote, e
					}
				}
				out.WriteString("  ")
			}
			if _, e := out.Write(part); e != nil {
				return wrote, e
			}
			wrote = true
			start = part[len(part)-1] == '\n'
		}
		if err == io.EOF {
			if !start {
				return wrote, out.WriteByte('\n')
			}
			return wrote, nil
		}
		if err != nil && err != bufio.ErrBufferFull {
			return wrote, err
		}
	}
}
