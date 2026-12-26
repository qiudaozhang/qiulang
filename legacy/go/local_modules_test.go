package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func writeModuleSource(t *testing.T, root, name, src string) string {
	t.Helper()
	path := filepath.Join(root, name+".qiu")
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(src), 0644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLocalModuleGraph(t *testing.T) {
	dir := t.TempDir()
	src := `import local.left; import local.right;
 int _n(){return 10;}
 void main(){println(_n()+left()+right());}`
	path := writeModuleSource(t, dir, "main", src)
	writeModuleSource(t, dir, "left", `import local.lib.common;
 int _n(){return 20;}
 int left(){return id(_n());}`)
	writeModuleSource(t, dir, "right", `import local.lib.common; import std.math;
 int _n(){return 12;}
 int right(){List<int> _xs=[_n()];return abs(id(_xs[0])).value;}`)
	writeModuleSource(t, dir, "lib/common", `T id<T>(T value){return value;}`)
	ir, modules := mustTranslateModules(t, path, src, outputIR)
	assertModuleIDs(t, modules, "main", "local.left", "local.lib.common", "local.right", "std.errors", "std.math", "runtime.collections")
	assertDependencies(t, modules, "main -> local.left [import]", "main -> local.right [import]", "local.left -> local.lib.common [import]", "local.right -> local.lib.common [import]", "local.right -> std.math [import]", "std.math -> std.errors [std-source]", "local.right -> runtime.collections [runtime-collections]")
	assertDeclOwner(t, modules, "id<int>", "local.lib.common")
	if !strings.Contains(ir, filepath.Join(dir, "lib/common.qiu")+":1:") {
		t.Fatal("lost module source position")
	}
	c, _ := mustTranslateModules(t, path, src, outputC)
	if out, stderr, status := nativeRun(t, compileTestC(t, c)); out != "42\n" || status != 0 || !strings.Contains(stderr, "live=0") {
		t.Fatalf("C %q %q %d", out, stderr, status)
	}
}

func TestLocalModuleCLI(t *testing.T) {
	if _, ok := hostNativeTarget(); !ok {
		t.Skip("requires native host")
	}
	dir := t.TempDir()
	path := "examples/modules/main.qiu"
	cache := filepath.Join(dir, "cache")
	bin := filepath.Join(dir, "report")
	for _, args := range [][]string{{"check", path}, {"cache", "store", cache, path}, {"cache", "verify", cache, path}, {"build", path, "-o", bin, "--cache-dir", cache}} {
		if err := cli(args); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	if out, stderr, status := nativeRun(t, bin); out != "课程：秋浪，最高分：96\n" || stderr != "" || status != 0 {
		t.Fatalf("native %q %q %d", out, stderr, status)
	}
}

func TestLocalModuleCache(t *testing.T) {
	dir := t.TempDir()
	const src = `import local.wrapper;void main(){println(result());}`
	path := writeModuleSource(t, dir, "input", src)
	writeModuleSource(t, dir, "wrapper", `import local.value; int result(){return value();}`)
	writeModuleSource(t, dir, "value", `int value(){return 1;}`)
	cache := ModuleCache{Dir: t.TempDir()}
	ctx, r := DefaultBuildContext(), DefaultGlobalResources()
	check := func() (*CheckedProgram, CacheStats) {
		t.Helper()
		p, stats, err := cache.Check(path, src, ctx, r)
		if err != nil {
			t.Fatal(err)
		}
		return p, stats
	}
	first, _ := check()
	hit, stats := check()
	if !stats.Exact || hit.CheckKey() != first.CheckKey() {
		t.Fatal("expected exact hit")
	}
	writeModuleSource(t, dir, "value", `int value(){return 24;}`)
	changed, stats := check()
	if stats.Exact || changed.CheckKey() == first.CheckKey() || !slices.Contains(stats.Checked, "value") || !slices.Contains(stats.Reused, "result") {
		t.Fatalf("stale body or lost reuse: %+v", stats)
	}
	clean, err := CheckProgram(path, src, ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	a, err := clean.Encode()
	if err != nil {
		t.Fatal(err)
	}
	b, err := changed.Encode()
	if err != nil || !bytes.Equal(a, b) {
		t.Fatalf("incremental and clean checks differ: %v", err)
	}
	writeModuleSource(t, dir, "value", `String value(){return "bad";}`)
	if _, _, err := cache.Check(path, src, ctx, r); err == nil || !strings.Contains(err.Error(), "wrapper.qiu:1:") {
		t.Fatalf("stale signature: %v", err)
	}
}

func TestLocalModuleDiagnostics(t *testing.T) {
	for _, tc := range []struct{ name, src, lib, want string }{
		{"cycle", `import local.lib;void main(){}`, `import local.other;`, "local.lib -> local.other -> local.lib"},
		{"duplicate", `import local.lib;import local.lib;void main(){}`, "", "重复导入 local.lib"},
		{"missing", `import local.missing;void main(){}`, "", "读取模块 local.missing 失败"},
		{"entry", `import local.app;void main(){}`, "", "不能导入入口文件"},
		{"second main", `import local.lib;void main(){}`, `void main(){}`, "入口 main 只能定义在入口文件中"},
		{"private", `import local.lib;void main(){_hidden();}`, `void _hidden(){}`, "未知函数或类"},
		{"native", `import local.lib;void main(){}`, `int fake();`, "lib.qiu:1:"},
		{"unused", `import local.lib;void main(){}`, "int bad(){\nreturn true;}", "lib.qiu:2:"},
		{"boundary", `import local.lib;void main(){`, `int n(){return 1;}`, "app.qiu:1:"},
		{"duplicate name", `import local.lib;void main(){} void f(){}`, `void f(){}`, "重复定义 f"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeModuleSource(t, dir, "lib", tc.lib)
			writeModuleSource(t, dir, "other", `import local.lib;`)
			_, err := CheckProgram(filepath.Join(dir, "app.qiu"), tc.src, DefaultBuildContext(), DefaultGlobalResources())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %q, got %v", tc.want, err)
			}
		})
	}
}
