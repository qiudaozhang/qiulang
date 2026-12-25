package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

const usage = "用法: ql check|emit-ir|emit-c|emit-obj|emit-exe|run|build 文件.qiu [ -o 输出路径 ] [ --target darwin/arm64|linux/amd64|linux/arm64 ] [ --release ] [ --cache-dir 目录 [ --cache-stats ] ]\n      ql test 文件.qiu [ --release ] [ --cache-dir 目录 [ --cache-stats ] ]\n      ql run 文件.qiu [ 编译选项 ] [ -- 程序参数... ]\n      ql cache store|verify 缓存目录 文件.qiu\n      ql cache clean 缓存目录"

// exitCodeError carries a nonzero program status without a diagnostic line,
// like an executed program returning a failing exit status.
type exitCodeError int

func (e exitCodeError) Error() string { return fmt.Sprintf("exit status %d", int(e)) }
func (e exitCodeError) ExitCode() int { return int(e) }

func main() {
	os.Exit(runCLI(os.Args[1:]))
}
func runCLI(args []string) int {
	if err := cli(args); err != nil {
		var e interface{ ExitCode() int }
		if errors.As(err, &e) && e.ExitCode() > 0 {
			return e.ExitCode()
		}
		writeDiagnostic(os.Stderr, err)
		return 1
	}
	return 0
}
func cacheCLI(args []string) error {
	if len(args) == 2 && args[0] == "clean" {
		return (ModuleCache{Dir: args[1]}).Clean()
	}
	if len(args) != 3 || (args[0] != "store" && args[0] != "verify") || !strings.HasSuffix(args[2], ".qiu") {
		return errors.New(usage)
	}
	cache, path := ModuleCache{Dir: args[1]}, args[2]
	src, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	ctx, r := DefaultBuildContext(), DefaultGlobalResources()
	if args[0] == "store" {
		_, _, err := cache.build(path, string(src), ctx, r, "")
		return err
	}
	_, hit, err := cache.Load(path, string(src), ctx, r)
	if err != nil {
		return err
	}
	if !hit {
		return fmt.Errorf("未找到匹配的检查缓存 %s", path)
	}
	return nil
}

// checkedProgramCLI runs the common complete frontend check used by all
// native build outputs. Cache write failures are reported like the C path and
// never discard the checked program.
func checkedProgramCLI(path, src, cacheDir string, stats bool, ctx BuildContext) (*CheckedProgram, error) {
	if cacheDir == "" {
		return CheckProgram(path, src, ctx, DefaultGlobalResources())
	}
	program, counts, checkErr := (ModuleCache{Dir: cacheDir}).Check(path, src, ctx, DefaultGlobalResources())
	if program == nil {
		return nil, checkErr
	}
	if checkErr != nil {
		fmt.Fprintln(os.Stderr, checkErr)
	}
	if stats {
		fmt.Fprintf(os.Stderr, "cache exact=%t reused=%d checked=%d\n", counts.Exact, len(counts.Reused), len(counts.Checked))
	}
	return program, nil
}

func checkOutput(out string, executable bool) error {
	if out == "" || strings.HasSuffix(strings.ToLower(out), ".qiu") {
		return fmt.Errorf("无效输出路径 %q", out)
	}
	f, err := os.Lstat(out)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !f.Mode().IsRegular() || (f.Mode()&0111 != 0) != executable {
		return fmt.Errorf("拒绝覆盖 %s", out)
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	compiler, err := os.Stat(self)
	if err != nil {
		return err
	}
	if os.SameFile(f, compiler) {
		return fmt.Errorf("拒绝覆盖 %s", out)
	}
	return nil
}

// Stage in the destination directory. Never write or chmod through the output path.
func writeFileMode(out string, data []byte, mode os.FileMode) error {
	if err := checkOutput(out, mode&0111 != 0); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(out), ".qiu-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	bin := filepath.Join(tmp, "program")
	if err := os.WriteFile(bin, data, 0600); err != nil {
		return err
	}
	if err := os.Chmod(bin, mode); err != nil {
		return err
	}
	return os.Rename(bin, out)
}

func nativeHost() bool { return runtime.GOOS == "darwin" && runtime.GOARCH == "arm64" }

func writeNativeExecutable(mode, out string, executable []byte, programArgs []string) error {
	if mode == "build" {
		return writeFileMode(out, executable, 0755)
	}
	tmp, err := os.MkdirTemp("", ".qiu-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	bin := filepath.Join(tmp, "program")
	if err := os.WriteFile(bin, executable, 0755); err != nil {
		return err
	}
	cmd := exec.Command(bin, programArgs...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func cli(args []string) error {
	if len(args) > 0 && args[0] == "cache" {
		return cacheCLI(args[1:])
	}
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Println(usage)
		return nil
	}
	if len(args) < 2 || !strings.HasSuffix(args[1], ".qiu") {
		return errors.New(usage)
	}
	mode, path := args[0], args[1]
	switch mode {
	case "check", "emit-ir", "emit-c", "emit-obj", "emit-exe", "build", "run", "test":
	default:
		return errors.New(usage)
	}
	out := strings.TrimSuffix(filepath.Base(path), ".qiu")
	if mode == "emit-obj" {
		out += ".o"
	}
	var programArgs []string
	if mode == "run" {
		if i := slices.Index(args[2:], "--"); i >= 0 {
			programArgs = args[i+3:]
			args = args[:i+2]
		}
	}
	opt := "-O0"
	var cacheDir, targetName string
	var stats bool
	for i := 2; i < len(args); i++ {
		switch {
		case args[i] == "--cache-dir" && i+1 < len(args) && args[i+1] != "" && cacheDir == "":
			i++
			cacheDir = args[i]
		case args[i] == "--cache-stats":
			stats = true
		case args[i] == "--target" && (mode == "emit-obj" || mode == "emit-exe") && i+1 < len(args) && targetName == "":
			i++
			targetName = args[i]
		case args[i] == "--release" && (mode == "build" || mode == "run" || mode == "emit-exe" || mode == "test"):
			opt = "-O2"
		case args[i] == "-o" && (mode == "build" || mode == "emit-obj" || mode == "emit-exe") && i+1 < len(args):
			i++
			out = args[i]
		default:
			return errors.New(usage)
		}
	}
	if stats && cacheDir == "" {
		return errors.New(usage)
	}
	var emitTarget nativeTarget
	if mode == "emit-obj" || mode == "emit-exe" {
		if targetName == "" {
			targetName = defaultOutputTarget().String()
		}
		target, err := parseNativeTarget(targetName)
		if err != nil {
			return err
		}
		emitTarget = target
	}
	src, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if mode == "test" {
		return runQiuTests(path, string(src), testRunnerOptions{cacheDir: cacheDir, stats: stats, release: opt == "-O2"}, os.Stdout)
	}
	if mode == "emit-obj" || mode == "emit-exe" {
		ctx := DefaultBuildContext()
		ctx.GOOS, ctx.GOARCH = emitTarget.GOOS, emitTarget.GOARCH
		program, err := checkedProgramCLI(path, string(src), cacheDir, stats, ctx)
		if err != nil {
			return err
		}
		if mode == "emit-obj" {
			object, err := program.ObjectForTarget(targetName)
			if err != nil {
				return err
			}
			return writeFileMode(out, object, 0644)
		}
		executable, err := program.ExecutableForTarget(targetName)
		if err != nil {
			return err
		}
		return writeFileMode(out, executable, 0755)
	}
	precheckedC := ""
	if mode == "build" || mode == "run" {
		if target, ok := hostNativeTarget(); ok {
			ctx := DefaultBuildContext()
			ctx.GOOS, ctx.GOARCH = target.GOOS, target.GOARCH
			program, err := checkedProgramCLI(path, string(src), cacheDir, stats, ctx)
			if err != nil {
				return err
			}
			executable, nativeErr := program.ExecutableForTarget(target.String())
			if nativeErr == nil {
				return writeNativeExecutable(mode, out, executable, programArgs)
			}
			// Native backends currently cover every checked language feature
			// and platform declaration. Keep the explicit error unless a
			// future target gap reports a typed unsupported-feature error on
			// Linux, in which case the C transition path still applies;
			// explicit emit commands always report the native error.
			if target != targetLinuxAMD64 || !isNativeUnsupported(nativeErr) {
				return nativeErr
			}
			cText, cErr := program.C()
			if cErr != nil {
				return cErr
			}
			precheckedC = cText
		}
	}
	output := outputC
	if mode == "emit-ir" {
		output = outputIR
	}
	var c string
	if precheckedC != "" {
		c = precheckedC
	} else if cacheDir == "" {
		c, err = translate(path, string(src), output)
	} else {
		program, counts, checkErr := (ModuleCache{Dir: cacheDir}).Check(path, string(src), DefaultBuildContext(), DefaultGlobalResources())
		if program == nil {
			return checkErr
		}
		if checkErr != nil {
			fmt.Fprintln(os.Stderr, checkErr)
		}
		if stats {
			fmt.Fprintf(os.Stderr, "cache exact=%t reused=%d checked=%d\n", counts.Exact, len(counts.Reused), len(counts.Checked))
		}
		if output == outputIR {
			c, err = program.IR()
		} else {
			c, err = program.C()
		}
	}
	if err != nil {
		return err
	}
	dir := ""
	switch mode {
	case "check":
		return nil
	case "emit-c", "emit-ir":
		_, err = fmt.Print(c)
		return err
	case "build":
		if err := checkOutput(out, true); err != nil {
			return err
		}
		dir = filepath.Dir(out)
	case "run":
	}
	tmp, err := os.MkdirTemp(dir, ".qiu-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	bin := filepath.Join(tmp, "program")
	cc := os.Getenv("CC")
	if cc == "" {
		cc = "cc"
	}
	cmd := exec.Command(cc, "-std=c11", opt, "-x", "c", "-", "-o", bin)
	cmd.Stdin = strings.NewReader(c)
	cmd.Stderr = os.Stderr
	if err = cmd.Run(); err != nil {
		return fmt.Errorf("C 编译失败 (%v)", err)
	}
	if mode == "build" {
		return os.Rename(bin, out)
	}
	cmd = exec.Command(bin, programArgs...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}
