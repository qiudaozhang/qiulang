package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func cacheFiles(t *testing.T, c ModuleCache, pattern string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(c.Dir, moduleCacheVersion, pattern))
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func cacheRoundTrip(t *testing.T, c ModuleCache, path, src string) {
	t.Helper()
	ctx, r := DefaultBuildContext(), DefaultGlobalResources()
	want, data := checkedTestProgram(t, path, src)
	if err := c.Store(want, ctx, r); err != nil {
		t.Fatal(err)
	}
	got, hit, err := (ModuleCache{Dir: c.Dir}).Load(path, src, ctx, r)
	if err != nil || !hit {
		t.Fatalf("hit=%v err=%v", hit, err)
	}
	checkedAssertEquivalent(t, want, got)
	enc, err := got.Encode()
	if err != nil || !bytes.Equal(data, enc) {
		t.Fatalf("changed payload %v", err)
	}
	for _, emit := range []func(*CheckedProgram) (string, error){(*CheckedProgram).IR, (*CheckedProgram).C} {
		a, err := emit(want)
		if err != nil {
			t.Fatal(err)
		}
		b, err := emit(got)
		if err != nil || a != b {
			t.Fatalf("output mismatch %v", err)
		}
	}
}

func TestModuleCacheExamples(t *testing.T) {
	c := ModuleCache{Dir: t.TempDir()}
	files, err := filepath.Glob("examples/*.qiu")
	if err != nil || len(files) == 0 {
		t.Fatal("missing examples", err)
	}
	for _, path := range files {
		t.Run(path, func(t *testing.T) {
			src, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			cacheRoundTrip(t, c, path, string(src))
		})
	}
	cacheRoundTrip(t, c, "cross.qiu", symbolSource)
}

func TestModuleCacheSharing(t *testing.T) {
	c := ModuleCache{Dir: t.TempDir()}
	const path = "main.qiu"
	const src = `import std.errors; void main(){println(success(42).ok);}`
	ctx, r := DefaultBuildContext(), DefaultGlobalResources()
	miss := func(path, src string) {
		t.Helper()
		if p, hit, err := c.Load(path, src, ctx, r); err != nil || hit || p != nil {
			t.Fatalf("expected miss, got %v %v", hit, err)
		}
	}
	miss(path, src)
	cacheRoundTrip(t, c, path, src)
	miss("other.qiu", src)
	miss(path, src+" ")
	ctx.GOOS += "-other"
	miss(path, src)
	ctx = DefaultBuildContext()
	r.Runtime[0].Content += "!"
	miss(path, src)
	p, _ := checkedTestProgram(t, path, src)
	if err := c.Store(p, ctx, r); err == nil {
		t.Fatal("accepted unrelated resources")
	}
	r = DefaultGlobalResources()
	ctx.BackendOptions = map[string]string{"opt": "-O2"}
	if _, hit, err := c.Load(path, src, ctx, r); err != nil || !hit {
		t.Fatal(hit, err)
	}
	// Adding a global declaration shifts IDs, but the library records are identical.
	cacheRoundTrip(t, c, path, strings.Replace(src, "void main", "void other(){} void main", 1))
	if n := len(cacheFiles(t, c, "*.module")); n != 3 {
		t.Fatalf("got %d objects, want two mains and one shared library", n)
	}
	// A different specialization needs a different object for the same ModuleKey.
	cacheRoundTrip(t, c, path, strings.Replace(src, "42", "true", 1))
	if n := len(cacheFiles(t, c, "*.module")); n != 5 {
		t.Fatalf("got %d objects, want five", n)
	}
	cacheRoundTrip(t, c, path, src)
	if n := len(cacheFiles(t, c, "*.manifest")); n != 3 {
		t.Fatalf("got %d manifests", n)
	}
}

func TestModuleCacheDamage(t *testing.T) {
	c := ModuleCache{Dir: t.TempDir()}
	ctx, r := DefaultBuildContext(), DefaultGlobalResources()
	const path = "test.qiu"
	p, _ := checkedTestProgram(t, path, symbolSource)
	store := func() {
		t.Helper()
		if err := c.Store(p, ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	reject := func() {
		t.Helper()
		if got, hit, err := c.Load(path, symbolSource, ctx, r); err == nil || hit || got != nil {
			t.Fatalf("expected damaged cache, hit=%v err=%v", hit, err)
		}
		store()
		if _, hit, err := c.Load(path, symbolSource, ctx, r); !hit || err != nil {
			t.Fatal("repair failed", err)
		}
	}
	store()
	for _, pattern := range []string{"*.manifest", "*.module"} {
		files := cacheFiles(t, c, pattern)
		if len(files) == 0 {
			t.Fatalf("missing %s", pattern)
		}
		file := files[0]
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, pos := range []int{8, len(data) - 1} {
			data[pos] ^= 1
			if err := os.WriteFile(file, data, 0600); err != nil {
				t.Fatal(err)
			}
			reject()
			data[pos] ^= 1
		}
		if err := os.Truncate(file, 2); err != nil {
			t.Fatal(err)
		}
		reject()
		if pattern == "*.module" {
			if err := os.Remove(file); err != nil {
				t.Fatal(err)
			}
			reject()
		}
	}
}

func TestModuleCacheConcurrent(t *testing.T) {
	c := ModuleCache{Dir: t.TempDir()}
	ctx, r := DefaultBuildContext(), DefaultGlobalResources()
	for _, src := range []string{symbolSource, symbolSource + " "} {
		p, _ := checkedTestProgram(t, "c.qiu", src)
		for i := 0; i < 5; i++ {
			t.Run("publish", func(t *testing.T) {
				t.Parallel()
				if err := c.Store(p, ctx, r); err != nil {
					t.Fatal(err)
				}
				if _, hit, err := c.Load("c.qiu", src, ctx, r); !hit || err != nil {
					t.Fatal(hit, err)
				}
			})
		}
	}
}

func TestModuleCacheCLI(t *testing.T) {
	c := ModuleCache{Dir: t.TempDir()}
	run := func(action string) error { return cli([]string{"cache", action, c.Dir, "examples/stdlib.qiu"}) }
	if err := run("verify"); err == nil {
		t.Fatal("expected miss")
	}
	if err := run("store"); err != nil {
		t.Fatal(err)
	}
	if err := run("verify"); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(c.Dir, moduleCacheVersion)
	keep := filepath.Join(dir, "keep.module")
	if err := os.WriteFile(keep, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, strings.Repeat("a", 64)+".module")
	if err := os.Symlink(keep, link); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := cli([]string{"cache", "clean", c.Dir}); err != nil {
			t.Fatal(err)
		}
	}
	if err := run("verify"); err == nil {
		t.Fatal("hit after clean")
	}
	if b, err := os.ReadFile(link); err != nil || string(b) != "keep" {
		t.Fatal("unrelated files changed", err)
	}
	if files := cacheFiles(t, c, "*"); len(files) != 2 {
		t.Fatalf("unexpected leftovers %v", files)
	}
}

func TestModuleCachePublication(t *testing.T) {
	c := ModuleCache{Dir: t.TempDir()}
	ctx, r := DefaultBuildContext(), DefaultGlobalResources()
	const path = "test.qiu"
	p, _ := checkedTestProgram(t, path, symbolSource)
	if err := c.Store(p, ctx, r); err != nil {
		t.Fatal(err)
	}
	// Simulate a previous version, then block publication of the last object.
	dir := filepath.Join(c.Dir, moduleCacheVersion)
	old := filepath.Join(c.Dir, "qiu-modules-0")
	if err := os.Rename(dir, old); err != nil {
		t.Fatal(err)
	}
	if got, hit, err := c.Load(path, symbolSource, ctx, r); err != nil || hit || got != nil {
		t.Fatal("old version loaded", err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(old)
	if err != nil {
		t.Fatal(err)
	}
	var blocked string
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".module") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(old, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(data, []byte("runtime.collections")) {
			blocked = filepath.Join(dir, entry.Name())
			break
		}
	}
	if blocked == "" {
		t.Fatal("missing runtime object")
	}
	if err := os.Mkdir(blocked, 0700); err != nil {
		t.Fatal(err)
	}
	if err := c.Store(p, ctx, r); err == nil {
		t.Fatal("unexpected successful publication")
	}
	if len(cacheFiles(t, c, "*.manifest")) != 0 || len(cacheFiles(t, c, ".pending-*")) != 0 {
		t.Fatal("incomplete publication")
	}
	if got, hit, err := c.Load(path, symbolSource, ctx, r); err != nil || hit || got != nil {
		t.Fatal("partial cache hit", err)
	}
	if err := os.Remove(blocked); err != nil {
		t.Fatal(err)
	}
	cacheRoundTrip(t, c, path, symbolSource)
	if err := c.Clean(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(old, p.CheckKey().String()+".manifest")); err != nil {
		t.Fatal("old version removed", err)
	}
}
