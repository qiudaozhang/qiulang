package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const usage = "用法: ql check|emit-ir|emit-c|run|build 文件.qiu [ -o 输出路径 ] [ --release ]\n      ql cache store|verify 缓存目录 文件.qiu\n      ql cache clean 缓存目录"

func main() {
	if err := cli(os.Args[1:]); err != nil {
		var e *exec.ExitError
		if errors.As(err, &e) && e.ExitCode() > 0 {
			os.Exit(e.ExitCode())
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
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
		p, err := CheckProgram(path, string(src), ctx, r)
		if err != nil {
			return err
		}
		return cache.Store(p, ctx, r)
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
	out := strings.TrimSuffix(filepath.Base(path), ".qiu")
	opt := "-O0"
	for i := 2; i < len(args); i++ {
		switch {
		case args[i] == "--release" && (mode == "build" || mode == "run"):
			opt = "-O2"
		case args[i] == "-o" && mode == "build" && i+1 < len(args):
			i++
			out = args[i]
		default:
			return errors.New(usage)
		}
	}
	src, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	output := outputC
	if mode == "emit-ir" {
		output = outputIR
	}
	c, err := translate(path, string(src), output)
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
		if out == "" || strings.HasSuffix(out, ".qiu") {
			return fmt.Errorf("无效输出路径 %q", out)
		}
		self, _ := os.Executable()
		compiler, _ := os.Stat(self)
		if f, e := os.Lstat(out); e == nil && (!f.Mode().IsRegular() || f.Mode()&0111 == 0 || os.SameFile(f, compiler)) {
			return fmt.Errorf("拒绝覆盖 %s", out)
		}
		dir = filepath.Dir(out)
	case "run":
	default:
		return errors.New(usage)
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
	cmd = exec.Command(bin)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}
