package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func compareIncremental(t *testing.T, c ModuleCache, src string) CacheStats {
	t.Helper()
	ctx, r := DefaultBuildContext(), DefaultGlobalResources()
	const path = "edit.qiu"
	got, stats, err := c.Check(path, src, ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	want, data := checkedTestProgram(t, path, src)
	enc, err := got.Encode()
	if err != nil || !bytes.Equal(enc, data) {
		t.Fatalf("incremental payload differs: %+v %v", stats, err)
	}
	for _, emit := range []func(*CheckedProgram) (string, error){(*CheckedProgram).IR, (*CheckedProgram).C} {
		a, err := emit(want)
		if err != nil {
			t.Fatal(err)
		}
		b, err := emit(got)
		if err != nil || a != b {
			t.Fatalf("incremental output differs: %+v %v", stats, err)
		}
	}
	if !stats.Exact && len(stats.Reused)+len(stats.Checked) != len(want.irList) {
		t.Fatalf("incorrect accounting %+v", stats)
	}
	return stats
}

func TestIncrementalEdits(t *testing.T) {
	c := ModuleCache{Dir: t.TempDir()}
	const src = `int f(int x){return x+1;}
int g(){return f(2);}
void main(){println(g());}`
	if st := compareIncremental(t, c, src); st.Exact || !slices.Equal(st.Checked, []string{"f", "g", "main"}) {
		t.Fatal(st)
	}
	if st := compareIncremental(t, c, src); !st.Exact || len(st.Checked) != 0 {
		t.Fatal(st)
	}
	edit := strings.Replace(src, "x+1", "x+2", 1)
	if st := compareIncremental(t, c, edit); !slices.Equal(st.Checked, []string{"f"}) || !slices.Equal(st.Reused, []string{"g", "main"}) {
		t.Fatal(st)
	}
	// Changing the signature reaches g but not its caller.
	rename := strings.NewReplacer("int x", "int y", "x+1", "y+1").Replace(src)
	if st := compareIncremental(t, c, rename); !slices.Equal(st.Checked, []string{"f", "g"}) || !slices.Equal(st.Reused, []string{"main"}) {
		t.Fatal(st)
	}
	if st := compareIncremental(t, c, "\n"+src); len(st.Reused) != 0 {
		t.Fatal("positions were reused", st)
	}
	if st := compareIncremental(t, c, src); !st.Exact {
		t.Fatal("lost old manifest", st)
	}
}

func TestIncrementalLayouts(t *testing.T) {
	c := ModuleCache{Dir: t.TempDir()}
	compareIncremental(t, c, symbolSource)
	changed := strings.Replace(symbolSource, "int x; int y;", "int y; int x;", 1)
	st := compareIncremental(t, c, changed)
	for _, name := range []string{"dead", "main", "success<Box>", "@runtime_add<P>"} {
		if !slices.Contains(st.Checked, name) {
			t.Errorf("layout missed %s: %+v", name, st)
		}
	}
	if !slices.Contains(st.Reused, "success<int>") {
		t.Fatal(st)
	}
	if st := compareIncremental(t, c, changed+" void unused(){}"); !slices.Equal(st.Checked, []string{"unused"}) {
		t.Fatal(st)
	}
}

func TestIncrementalReplay(t *testing.T) {
	c := ModuleCache{Dir: t.TempDir()}
	const src = `import std.errors;
void first(){List<int> xs=[1];println(success(xs[0]).ok);}
void main(){List<int> ys=[2];println(success(ys[0]).ok);}`
	compareIncremental(t, c, src)
	// main now has to instantiate both types and functions first requested
	// by a different function in the original build.
	body := "List<int> xs=[1];println(success(xs[0]).ok);"
	edited := strings.Replace(src, body, strings.Repeat(" ", len(body)), 1)
	st := compareIncremental(t, c, edited)
	if !slices.Equal(st.Checked, []string{"first"}) || !slices.Contains(st.Reused, "@runtime_add<int>") || !slices.Contains(st.Reused, "success<int>") {
		t.Fatal(st)
	}
	if st := compareIncremental(t, c, edited); !st.Exact {
		t.Fatal(st)
	}
}

func TestIncrementalDiagnostics(t *testing.T) {
	for _, tc := range [][2]string{
		{`void main(){f(1);}void f(int x){}`, `void main(){f(1);}void f(String x){}`},
		{`void main(){f(1);}void f(int x){}`, `void main(){f(1);}`},
		{`void main(){println(P(42).x);}class P{int x;}`, `void main(){println(P(42).x);}class P{int y;}`},
		{`void main(){} int f(){return 1;}`, `void main(){} int f(){return true;}`},
		{`void main(){println(id(1));} T id<T>(T x){return x;}`, `void main(){println(id(1));} T id<T>(T x){return false;}`},
	} {
		c := ModuleCache{Dir: t.TempDir()}
		compareIncremental(t, c, tc[0])
		ctx, r := DefaultBuildContext(), DefaultGlobalResources()
		_, want := CheckProgram("edit.qiu", tc[1], ctx, r)
		got, _, err := c.Check("edit.qiu", tc[1], ctx, r)
		if got != nil || want == nil || err == nil || err.Error() != want.Error() {
			t.Fatalf("%s got %v want %v", tc[1], err, want)
		}
		if n := len(cacheFiles(t, c, "*.manifest")); n != 1 {
			t.Fatal("published failed check", n)
		}
	}
}

func TestIncrementalContextAndDamage(t *testing.T) {
	const src = `void main(){println(42);}`
	c := ModuleCache{Dir: t.TempDir()}
	compareIncremental(t, c, src)
	ctx, r := DefaultBuildContext(), DefaultGlobalResources()
	ctx.BackendOptions = map[string]string{"opt": "-O2"}
	if _, st, err := c.Check("edit.qiu", src, ctx, r); err != nil || !st.Exact {
		t.Fatal(st, err)
	}
	for _, pattern := range []string{"*.functions", "*.module", "*.manifest"} {
		files := cacheFiles(t, c, pattern)
		if len(files) != 1 {
			t.Fatal(files)
		}
		if err := os.Truncate(files[0], 1); err != nil {
			t.Fatal(err)
		}
	}
	if st := compareIncremental(t, c, src); st.Exact || len(st.Checked) != 1 {
		t.Fatal(st)
	}
	if st := compareIncremental(t, c, src); !st.Exact {
		t.Fatal(st)
	}
	r.Runtime[0].Content += "!"
	if _, st, err := c.Check("edit.qiu", src, ctx, r); err != nil || st.Exact || len(st.Reused) != 1 {
		t.Fatal(st, err)
	}
	ctx.GOARCH += "-changed"
	if _, st, err := c.Check("edit.qiu", src, ctx, r); err != nil || st.Exact || len(st.Checked) != 1 {
		t.Fatal(st, err)
	}
}

func TestIncrementalExamples(t *testing.T) {
	files, err := filepath.Glob("examples/*.qiu")
	if err != nil || len(files) == 0 {
		t.Fatal(err)
	}
	for _, file := range files {
		t.Run(file, func(t *testing.T) {
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			c := ModuleCache{Dir: t.TempDir()}
			compareIncremental(t, c, string(data))
			st := compareIncremental(t, c, string(data)+"\nvoid extra(){}")
			if !slices.Equal(st.Checked, []string{"extra"}) || len(st.Reused) == 0 {
				t.Fatal(st)
			}
		})
	}
}

func TestIncrementalParallel(t *testing.T) {
	c := ModuleCache{Dir: t.TempDir()}
	compareIncremental(t, c, symbolSource)
	for i := 0; i < 5; i++ {
		t.Run("reader", func(t *testing.T) {
			t.Parallel()
			st := compareIncremental(t, c, symbolSource+strings.Repeat(" ", i+1))
			if len(st.Checked) != 0 || st.Exact {
				t.Fatal(st)
			}
		})
	}
}

func TestIncrementalCLI(t *testing.T) {
	c := ModuleCache{Dir: t.TempDir()}
	path := filepath.Join(c.Dir, "input.qiu")
	write := func(src string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const src = "int f(){return 1;} void main(){println(f());}"
	write(src)
	for _, args := range [][]string{{"check", path, "--cache-stats"}, {"check", path, "--cache-dir"}, {"bad", path, "--cache-dir", c.Dir}} {
		if err := cli(args); err == nil {
			t.Fatal("accepted invalid options", args)
		}
	}
	if err := cli([]string{"check", path}); err != nil {
		t.Fatal(err)
	}
	if len(cacheFiles(t, c, "*")) != 0 {
		t.Fatal("unexpected cache write")
	}
	if err := cli([]string{"cache", "store", c.Dir, path}); err != nil {
		t.Fatal(err)
	}
	if len(cacheFiles(t, c, "*.functions")) != 1 {
		t.Fatal("store did not prime indexes")
	}
	write(strings.Replace(src, "1", "2", 1))
	if err := cli([]string{"check", path, "--cache-dir", c.Dir, "--cache-stats"}); err != nil {
		t.Fatal(err)
	}
	if err := cli([]string{"cache", "verify", c.Dir, path}); err != nil {
		t.Fatal(err)
	}
	if err := cli([]string{"cache", "clean", c.Dir}); err != nil {
		t.Fatal(err)
	}
	if len(cacheFiles(t, c, "*")) != 0 {
		t.Fatal("cache files left after clean")
	}
}

func TestIncrementalIndexBatch(t *testing.T) {
	c := ModuleCache{Dir: t.TempDir()}
	compareIncremental(t, c, symbolSource)
	files := cacheFiles(t, c, "*.functions")
	if len(files) != 3 || len(cacheFiles(t, c, "*.function")) != 0 {
		t.Fatalf("expected one batch per IR module, got %v", files)
	}
	previous := make(map[string]os.FileInfo)
	for _, path := range files {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		previous[path] = info
	}
	edit := strings.Replace(symbolSource, "success(42)", "success(43)", 1)
	if st := compareIncremental(t, c, edit); !slices.Equal(st.Checked, []string{"main"}) {
		t.Fatal(st)
	}
	if !slices.Equal(files, cacheFiles(t, c, "*.functions")) {
		t.Fatal("index paths changed")
	}
	var changed []string
	for _, path := range files {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if !os.SameFile(previous[path], info) {
			changed = append(changed, path)
		}
	}
	if len(changed) != 1 {
		t.Fatalf("expected just the main index to be replaced, got %v", changed)
	}
	// Losing one optional batch must not invalidate unrelated modules or
	// previously published exact snapshots.
	if err := os.Truncate(changed[0], 8); err != nil {
		t.Fatal(err)
	}
	if st := compareIncremental(t, c, symbolSource); !st.Exact {
		t.Fatal(st)
	}
	if st := compareIncremental(t, c, edit+" "); !slices.Equal(st.Checked, []string{"dead", "main"}) || !slices.Contains(st.Reused, "success<int>") {
		t.Fatal(st)
	}
	if st := compareIncremental(t, c, edit+"  "); len(st.Checked) != 0 {
		t.Fatal("index repair failed", st)
	}
}

func TestIncrementalIndexPublication(t *testing.T) {
	c := ModuleCache{Dir: t.TempDir()}
	const src = "void main(){println(1);}"
	compareIncremental(t, c, src)
	indexes := cacheFiles(t, c, "*.functions")
	if len(indexes) != 1 {
		t.Fatal(indexes)
	}
	// A directory in the way makes the final index rename fail.
	path := indexes[0]
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	ctx, r := DefaultBuildContext(), DefaultGlobalResources()
	edit := strings.Replace(src, "1", "2", 1)
	p, _, err := c.Check("edit.qiu", edit, ctx, r)
	if p == nil || err == nil {
		t.Fatalf("expected usable program and cache warning, got %v", err)
	}
	if len(cacheFiles(t, c, ".pending-*")) != 0 {
		t.Fatal("temporary index left behind")
	}
	if _, hit, err := c.Load("edit.qiu", edit, ctx, r); hit || err != nil {
		t.Fatal("partial publication", hit, err)
	}
	if st := compareIncremental(t, c, src); !st.Exact {
		t.Fatal(st)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	compareIncremental(t, c, edit)
	legacy := filepath.Join(filepath.Dir(path), strings.Repeat("a", 64)+".function")
	if err := os.WriteFile(legacy, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := c.Clean(); err != nil {
		t.Fatal(err)
	}
	if left := cacheFiles(t, c, "*"); len(left) != 0 {
		t.Fatal(left)
	}
}

func TestIncrementalIndexScope(t *testing.T) {
	c := ModuleCache{Dir: t.TempDir()}
	ctx, r := DefaultBuildContext(), DefaultGlobalResources()
	for _, path := range []string{"a.qiu", "b.qiu"} {
		if _, _, err := c.Check(path, symbolSource, ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(cacheFiles(t, c, "*.functions")); n != 6 {
		t.Fatalf("index count %d", n)
	}
	for _, path := range []string{"a.qiu", "b.qiu"} {
		if _, st, err := c.Check(path, symbolSource+" ", ctx, r); err != nil || st.Exact || len(st.Checked) != 0 {
			t.Fatal(st, err)
		}
	}
}
