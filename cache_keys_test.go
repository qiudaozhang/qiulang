package main

import (
	"fmt"
	"os"
	"os/exec"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
)

func cacheSnapshotFromSource(t *testing.T, path, src string) (*moduleSet, *Snapshot) {
	t.Helper()
	_, modules, snapshot, err := translateWithSnapshot(path, src, outputIR, DefaultBuildContext(), DefaultGlobalResources())
	if err != nil {
		t.Fatalf("translateWithSnapshot(%s): %v", path, err)
	}
	if snapshot == nil {
		t.Fatal("missing snapshot")
	}
	return modules, snapshot
}

func cacheSnapshotWithContext(t *testing.T, modules *moduleSet, context BuildContext, resources GlobalResources) *Snapshot {
	t.Helper()
	snapshot, err := BuildSnapshot(modules, context, resources)
	if err != nil {
		t.Fatalf("BuildSnapshot: %v", err)
	}
	if snapshot == nil {
		t.Fatal("missing snapshot")
	}
	return snapshot
}

func sortedStrings(in []string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	return out
}

func assertCacheStringSet(t *testing.T, label string, got, want []string) {
	t.Helper()
	g, w := sortedStrings(got), sortedStrings(want)
	if strings.Join(g, "\n") != strings.Join(w, "\n") {
		t.Fatalf("%s = %v, want %v", label, got, want)
	}
}

func assertCachePlan(t *testing.T, plan Plan, added, removed, changed, unchanged []string) {
	t.Helper()
	assertCacheStringSet(t, "Added", plan.Added, added)
	assertCacheStringSet(t, "Removed", plan.Removed, removed)
	assertCacheStringSet(t, "Changed", plan.Changed, changed)
	assertCacheStringSet(t, "Unchanged", plan.Unchanged, unchanged)
}

func hasCacheReason(plan Plan, want Reason) bool {
	for _, reason := range plan.Reasons {
		if reason == want {
			return true
		}
	}
	return false
}

func cacheReasonsFor(plan Plan, module string) []Reason {
	var out []Reason
	for _, reason := range plan.Reasons {
		if reason.Module == module {
			out = append(out, reason)
		}
	}
	return out
}

func assertHasCacheReason(t *testing.T, plan Plan, want Reason) {
	t.Helper()
	if !hasCacheReason(plan, want) {
		t.Fatalf("missing reason %+v in %+v", want, plan.Reasons)
	}
}

func assertReasonsEqual(t *testing.T, got, want []Reason) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("reasons = %+v, want %+v", got, want)
	}
}

func cacheKeyFingerprint(snapshot *Snapshot) string {
	var b strings.Builder
	fmt.Fprintf(&b, "check=%s\n", snapshot.CheckKey())
	keys := snapshot.ModuleKeys()
	for _, id := range snapshot.OrderedModuleIDs() {
		fmt.Fprintf(&b, "module:%s=%s\n", id, keys[id])
	}
	return strings.TrimSpace(b.String())
}

func manualModule(id string, kind moduleKind, path, source string) *moduleInfo {
	return &moduleInfo{ID: id, Kind: kind, Path: path, Source: source}
}

func manualModuleSet(modules []*moduleInfo, deps []moduleDependency) *moduleSet {
	s := newModuleSet()
	for _, m := range modules {
		s.add(m)
	}
	for _, dep := range deps {
		s.addDependency(dep.From, dep.To, dep.Kind)
	}
	return s
}

func cloneModuleSetWithDeps(ms *moduleSet, deps []moduleDependency) *moduleSet {
	out := newModuleSet()
	for _, m := range ms.OrderedModules() {
		cp := *m
		out.add(&cp)
	}
	for _, dep := range deps {
		out.addDependency(dep.From, dep.To, dep.Kind)
	}
	return out
}

func cloneModuleSet(ms *moduleSet) *moduleSet {
	return cloneModuleSetWithDeps(ms, ms.AllDependencies())
}

func cloneAndMutateModule(t *testing.T, ms *moduleSet, id string, mutate func(*moduleInfo)) *moduleSet {
	t.Helper()
	out := cloneModuleSet(ms)
	for _, m := range out.OrderedModules() {
		if m.ID == id {
			mutate(m)
			return out
		}
	}
	t.Fatalf("module %s not found", id)
	return nil
}

func cloneWithoutDependency(t *testing.T, ms *moduleSet, from, to string, kind moduleDependencyKind) *moduleSet {
	t.Helper()
	deps := ms.AllDependencies()
	kept := make([]moduleDependency, 0, len(deps))
	removed := false
	for _, dep := range deps {
		if dep.From == from && dep.To == to && dep.Kind == kind {
			removed = true
			continue
		}
		kept = append(kept, dep)
	}
	if !removed {
		t.Fatalf("dependency %s -> %s [%s] not found", from, to, kind)
	}
	return cloneModuleSetWithDeps(ms, kept)
}

func reverseModuleDependencies(ms *moduleSet) []moduleDependency {
	deps := ms.AllDependencies()
	for i, j := 0, len(deps)-1; i < j; i, j = i+1, j-1 {
		deps[i], deps[j] = deps[j], deps[i]
	}
	return deps
}

func assertCacheModuleKeysEqual(t *testing.T, label string, a, b *Snapshot, ids ...string) {
	t.Helper()
	ak, bk := a.ModuleKeys(), b.ModuleKeys()
	for _, id := range ids {
		if ak[id] != bk[id] {
			t.Fatalf("%s: module %s key changed: %s vs %s", label, id, ak[id], bk[id])
		}
	}
}

func assertCacheModuleKeysDiffer(t *testing.T, label string, a, b *Snapshot, ids ...string) {
	t.Helper()
	ak, bk := a.ModuleKeys(), b.ModuleKeys()
	for _, id := range ids {
		if ak[id] == bk[id] {
			t.Fatalf("%s: module %s key did not change: %s", label, id, ak[id])
		}
	}
}

func TestCacheKeyColdStartRepeatedAndRestore(t *testing.T) {
	srcA := `import std.time;
void main() { println(42); }`
	srcB := `import std.time;
void main() { println(43); }`
	_, snapshotA := cacheSnapshotFromSource(t, "k01.qiu", srcA)

	cold := DiffSnapshots(nil, snapshotA)
	assertCachePlan(t, cold, []string{"main", "std.errors", "std.time"}, nil, nil, nil)
	if !cold.CheckChanged {
		t.Fatal("cold start did not invalidate check")
	}
	assertHasCacheReason(t, cold, Reason{Kind: ReasonColdStart})
	for _, id := range []string{"main", "std.errors", "std.time"} {
		assertHasCacheReason(t, cold, Reason{Kind: ReasonModuleAdded, Module: id})
	}

	repeated := DiffSnapshots(snapshotA, snapshotA)
	assertCachePlan(t, repeated, nil, nil, nil, []string{"main", "std.errors", "std.time"})
	if repeated.CheckChanged || len(repeated.Reasons) != 0 {
		t.Fatalf("repeated comparison invalidated: %+v", repeated)
	}

	_, snapshotB := cacheSnapshotFromSource(t, "k01.qiu", srcB)
	changed := DiffSnapshots(snapshotA, snapshotB)
	assertCachePlan(t, changed, nil, nil, []string{"main"}, []string{"std.errors", "std.time"})
	if !changed.CheckChanged {
		t.Fatal("source change did not invalidate check")
	}
	assertHasCacheReason(t, changed, Reason{Kind: ReasonModuleSelf, Module: "main"})
	assertCacheModuleKeysEqual(t, "B", snapshotA, snapshotB, "std.errors", "std.time")

	_, restored := cacheSnapshotFromSource(t, "k01.qiu", srcA)
	if restored.CheckKey() != snapshotA.CheckKey() {
		t.Fatal("restoring input did not restore check key")
	}
	assertCacheModuleKeysEqual(t, "restore", snapshotA, restored, "main", "std.errors", "std.time")
	restoredPlan := DiffSnapshots(snapshotA, restored)
	assertCachePlan(t, restoredPlan, nil, nil, nil, []string{"main", "std.errors", "std.time"})
	if restoredPlan.CheckChanged || len(restoredPlan.Reasons) != 0 {
		t.Fatalf("restored comparison invalidated: %+v", restoredPlan)
	}
	backPlan := DiffSnapshots(snapshotB, restored)
	assertCachePlan(t, backPlan, nil, nil, []string{"main"}, []string{"std.errors", "std.time"})
	if !backPlan.CheckChanged {
		t.Fatal("B -> A did not invalidate check")
	}
}

func TestCacheKeyConcurrentAndProcesses(t *testing.T) {
	const source = `import std.strings;
import std.json;
import std.arrays;
class Box<T> { T value; }
void main() {
    List<String> xs = split("a,b", ",");
    Result<String> r = success(xs[0]);
    println(r.value);
}`
	if os.Getenv("QIU_CACHE_KEY_CHILD") == "1" {
		_, _, snapshot, err := translateWithSnapshot("process.qiu", source, outputIR, DefaultBuildContext(), DefaultGlobalResources())
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(cacheKeyFingerprint(snapshot), "\n") {
			fmt.Println("CACHEKEY " + line)
		}
		return
	}

	_, _, baselineSnapshot, err := translateWithSnapshot("process.qiu", source, outputIR, DefaultBuildContext(), DefaultGlobalResources())
	if err != nil {
		t.Fatal(err)
	}
	baseline := cacheKeyFingerprint(baselineSnapshot)

	runChild := func() string {
		cmd := exec.Command(os.Args[0], "-test.run=^TestCacheKeyConcurrentAndProcesses$", "-test.count=1")
		cmd.Env = append(os.Environ(), "QIU_CACHE_KEY_CHILD=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("child process failed: %v\n%s", err, out)
		}
		var lines []string
		for _, line := range strings.Split(string(out), "\n") {
			if strings.HasPrefix(line, "CACHEKEY ") {
				lines = append(lines, strings.TrimPrefix(line, "CACHEKEY "))
			}
		}
		return strings.Join(lines, "\n")
	}
	for i := 0; i < 2; i++ {
		if got := runChild(); got != baseline {
			t.Fatalf("child process %d fingerprint differs:\n%s\nwant:\n%s", i+1, got, baseline)
		}
	}

	const workers = 8
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for worker := 0; worker < workers; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for round := 0; round < 5; round++ {
				_, modules, snapshot, err := translateWithSnapshot("process.qiu", source, outputIR, DefaultBuildContext(), DefaultGlobalResources())
				if err != nil {
					errs <- fmt.Errorf("worker %d round %d: %v", worker, round, err)
					return
				}
				if got := cacheKeyFingerprint(snapshot); got != baseline {
					errs <- fmt.Errorf("worker %d round %d fingerprint differs:\n%s", worker, round, got)
					return
				}
				again, err := BuildSnapshot(modules, DefaultBuildContext(), DefaultGlobalResources())
				if err != nil || cacheKeyFingerprint(again) != baseline {
					errs <- fmt.Errorf("worker %d round %d direct build differs: %v", worker, round, err)
					return
				}
			}
		}(worker)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}

func TestCacheKeyContextDimensions(t *testing.T) {
	src := `import std.strings;
import std.json;
void main() { println(42); }`
	modules, _ := cacheSnapshotFromSource(t, "k03.qiu", src)
	resources := DefaultGlobalResources()
	baseCtx := DefaultBuildContext()
	if baseCtx.KeyFormatVersion != CacheKeyFormatVersion || baseCtx.CompilerVersion != CompilerSemanticVersion ||
		baseCtx.GOOS != runtime.GOOS || baseCtx.GOARCH != runtime.GOARCH {
		t.Fatalf("unexpected default context: %+v", baseCtx)
	}
	baseCtx.FrontendOptions["future"] = "v1"
	if fresh := DefaultBuildContext(); len(fresh.FrontendOptions) != 0 {
		t.Fatal("default context options map is shared")
	}
	baseline := cacheSnapshotWithContext(t, modules, baseCtx, resources)
	allIDs := baseline.OrderedModuleIDs()

	mutations := []struct {
		name   string
		mutate func(*BuildContext)
	}{
		{"key format version", func(c *BuildContext) { c.KeyFormatVersion = "qiu-cache-key-format-2" }},
		{"compiler version", func(c *BuildContext) { c.CompilerVersion = "qiu-compiler-semantics-2" }},
		{"GOOS", func(c *BuildContext) { c.GOOS = "plan9" }},
		{"GOARCH", func(c *BuildContext) { c.GOARCH = "riscv64" }},
		{"frontend option", func(c *BuildContext) { c.FrontendOptions["future"] = "v2" }},
	}
	for _, tc := range mutations {
		t.Run(tc.name, func(t *testing.T) {
			ctx := baseCtx
			ctx.FrontendOptions = map[string]string{}
			for k, v := range baseCtx.FrontendOptions {
				ctx.FrontendOptions[k] = v
			}
			ctx.BackendOptions = map[string]string{"release": "true"}
			tc.mutate(&ctx)
			snapshot := cacheSnapshotWithContext(t, modules, ctx, resources)
			if snapshot.CheckKey() == baseline.CheckKey() {
				t.Fatal("check key did not change")
			}
			assertCacheModuleKeysDiffer(t, tc.name, baseline, snapshot, allIDs...)
			plan := DiffSnapshots(baseline, snapshot)
			if !plan.CheckChanged {
				t.Fatal("plan did not record check change")
			}
			assertHasCacheReason(t, plan, Reason{Kind: ReasonContext})
		})
	}

	for _, field := range []string{"KeyFormatVersion", "CompilerVersion", "GOOS", "GOARCH"} {
		t.Run("missing "+field, func(t *testing.T) {
			ctx := baseCtx
			ctx.FrontendOptions = map[string]string{}
			for k, v := range baseCtx.FrontendOptions {
				ctx.FrontendOptions[k] = v
			}
			switch field {
			case "KeyFormatVersion":
				ctx.KeyFormatVersion = ""
			case "CompilerVersion":
				ctx.CompilerVersion = "   "
			case "GOOS":
				ctx.GOOS = ""
			case "GOARCH":
				ctx.GOARCH = ""
			}
			snapshot, err := BuildSnapshot(modules, ctx, resources)
			if err == nil || snapshot != nil {
				t.Fatalf("missing %s accepted: snapshot=%v err=%v", field, snapshot, err)
			}
			if !strings.Contains(err.Error(), field) {
				t.Fatalf("error does not name %s: %v", field, err)
			}
		})
	}
}

func TestCacheKeyOptionsCanonicalization(t *testing.T) {
	modules, _ := cacheSnapshotFromSource(t, "k04.qiu", `import std.time;
void main() { println(42); }`)
	resources := DefaultGlobalResources()

	baseCtx := DefaultBuildContext()
	opts1 := map[string]string{}
	opts1["alpha"] = "1"
	opts1["beta"] = "2"
	baseCtx.FrontendOptions = opts1
	base := cacheSnapshotWithContext(t, modules, baseCtx, resources)

	opts2 := map[string]string{}
	opts2["beta"] = "2"
	opts2["alpha"] = "1"
	ctx2 := baseCtx
	ctx2.FrontendOptions = opts2
	reordered := cacheSnapshotWithContext(t, modules, ctx2, resources)
	if reordered.CheckKey() != base.CheckKey() {
		t.Fatal("option insertion order changed check key")
	}
	assertCacheModuleKeysEqual(t, "option order", base, reordered, base.OrderedModuleIDs()...)

	ctxNil := baseCtx
	ctxNil.FrontendOptions = nil
	ctxEmpty := baseCtx
	ctxEmpty.FrontendOptions = map[string]string{}
	nilSnap := cacheSnapshotWithContext(t, modules, ctxNil, resources)
	emptySnap := cacheSnapshotWithContext(t, modules, ctxEmpty, resources)
	if nilSnap.CheckKey() != emptySnap.CheckKey() {
		t.Fatal("nil and empty frontend options differ")
	}

	ctxEmptyValue := baseCtx
	ctxEmptyValue.FrontendOptions = map[string]string{"alpha": ""}
	emptyValueSnap := cacheSnapshotWithContext(t, modules, ctxEmptyValue, resources)
	if emptyValueSnap.CheckKey() == nilSnap.CheckKey() {
		t.Fatal("empty option value was confused with absent option")
	}

	ctxBackend := baseCtx
	ctxBackend.BackendOptions = map[string]string{
		"release": "true",
		"cc":      "other-cc",
		"output":  "/tmp/ignored",
		"opt":     "-O2",
	}
	backendSnap := cacheSnapshotWithContext(t, modules, ctxBackend, resources)
	if backendSnap.CheckKey() != base.CheckKey() {
		t.Fatal("backend options polluted check key")
	}
	assertCacheModuleKeysEqual(t, "backend options", base, backendSnap, base.OrderedModuleIDs()...)
	plan := DiffSnapshots(base, backendSnap)
	assertCachePlan(t, plan, nil, nil, nil, base.OrderedModuleIDs())
	if plan.CheckChanged || len(plan.Reasons) != 0 {
		t.Fatalf("backend-only change invalidated: %+v", plan)
	}
}

func TestCacheKeyEncodingBoundaries(t *testing.T) {
	ctx := DefaultBuildContext()
	emptyRes := GlobalResources{}
	mainModule := func(path, prefix, source, headerPath, header string) *moduleSet {
		return manualModuleSet([]*moduleInfo{{
			ID:            "main",
			Kind:          moduleUser,
			Path:          path,
			PrivatePrefix: prefix,
			Source:        source,
			HeaderPath:    headerPath,
			Header:        header,
		}}, nil)
	}
	keyOf := func(ms *moduleSet, resources GlobalResources) (ModuleKey, CheckKey) {
		t.Helper()
		snapshot, err := BuildSnapshot(ms, ctx, resources)
		if err != nil {
			t.Fatal(err)
		}
		moduleKey, ok := snapshot.ModuleKey("main")
		if !ok {
			t.Fatal("missing main module key")
		}
		return moduleKey, snapshot.CheckKey()
	}

	baseModuleKey, baseCheckKey := keyOf(mainModule("a", "bc", "x", "", ""), emptyRes)

	fieldSplits := []struct {
		name string
		ms   *moduleSet
	}{
		{"path/prefix split", mainModule("ab", "c", "x", "", "")},
		{"prefix/source split", mainModule("a", "bcx", "", "", "")},
		{"source non-ascii", mainModule("a", "bc", "秋", "", "")},
		{"source delimiter", mainModule("a", "bc", "x|y", "", "")},
		{"source NUL", mainModule("a", "bc", "x\x00y", "", "")},
		{"source empty", mainModule("a", "bc", "", "", "")},
		{"header present empty", mainModule("a", "bc", "x", "h", "")},
		{"header path/content split", mainModule("a", "bc", "x", "h", "ij")},
		{"header non-ascii", mainModule("a", "bc", "x", "h", "秋")},
	}
	for _, tc := range fieldSplits {
		moduleKey, _ := keyOf(tc.ms, emptyRes)
		if moduleKey == baseModuleKey {
			t.Fatalf("%s collided with baseline module key", tc.name)
		}
	}
	// Explicitly compare adjacent field boundary splits.
	_, keyA := keyOf(mainModule("a", "bc", "x", "h", "ij"), emptyRes)
	_, keyB := keyOf(mainModule("ab", "c", "x", "h", "ij"), emptyRes)
	_, keyC := keyOf(mainModule("a", "bc", "xh", "i", "j"), emptyRes)
	if keyA == keyB || keyA == keyC || keyB == keyC {
		t.Fatal("different field splits produced the same key")
	}
	_, absentHeader := keyOf(mainModule("a", "bc", "x", "", ""), emptyRes)
	_, presentHeader := keyOf(mainModule("a", "bc", "x", "h", ""), emptyRes)
	if absentHeader == presentHeader {
		t.Fatal("optional header presence was not encoded")
	}
	_, headerContentA := keyOf(mainModule("a", "bc", "x", "h", "same"), emptyRes)
	_, headerContentB := keyOf(mainModule("a", "bc", "x", "h", "same\u0000"), emptyRes)
	if headerContentA == headerContentB {
		t.Fatal("zero byte header content change was not detected")
	}

	resourcesA := GlobalResources{Runtime: []RuntimeResource{{Name: "a", Content: "bc"}}}
	resourcesB := GlobalResources{Runtime: []RuntimeResource{{Name: "ab", Content: "c"}}}
	resourcesNUL := GlobalResources{Runtime: []RuntimeResource{{Name: "a", Content: "bc\x00"}}}
	resourcesDelimiter := GlobalResources{Runtime: []RuntimeResource{{Name: "a", Content: "b|c:d"}}}
	moduleKeyA, checkA := keyOf(mainModule("a", "bc", "x", "", ""), resourcesA)
	moduleKeyB, checkB := keyOf(mainModule("a", "bc", "x", "", ""), resourcesB)
	moduleKeyNUL, checkNUL := keyOf(mainModule("a", "bc", "x", "", ""), resourcesNUL)
	moduleKeyDelimiter, checkDelimiter := keyOf(mainModule("a", "bc", "x", "", ""), resourcesDelimiter)
	if moduleKeyA != baseModuleKey || moduleKeyB != baseModuleKey || moduleKeyNUL != baseModuleKey || moduleKeyDelimiter != baseModuleKey {
		t.Fatal("global resource changed a module key")
	}
	seenChecks := map[CheckKey]bool{baseCheckKey: true}
	for _, key := range []CheckKey{checkA, checkB, checkNUL, checkDelimiter} {
		if seenChecks[key] {
			t.Fatal("resource boundary content collided")
		}
		seenChecks[key] = true
	}

	callbacksA := GlobalResources{Callbacks: map[string][]string{"a": {"b|c"}}}
	callbacksB := GlobalResources{Callbacks: map[string][]string{"a|b": {"c"}}}
	_, callbackCheckA := keyOf(mainModule("a", "bc", "x", "", ""), callbacksA)
	_, callbackCheckB := keyOf(mainModule("a", "bc", "x", "", ""), callbacksB)
	if callbackCheckA == callbackCheckB {
		t.Fatal("callback field boundary collision")
	}
}

func TestCacheKeySourcePathComments(t *testing.T) {
	base := "import std.files;\nvoid main() { println(42); }"
	modules, baseSnap := cacheSnapshotFromSource(t, "k06.qiu", base)
	ids := modules.OrderedModules()

	changed := "import std.files;\nvoid main() { println(43); }"
	if len(changed) != len(base) {
		t.Fatal("test setup: source lengths differ")
	}
	_, changedSnap := cacheSnapshotFromSource(t, "k06.qiu", changed)
	assertCacheModuleKeysDiffer(t, "same length source", baseSnap, changedSnap, "main")
	assertCacheModuleKeysEqual(t, "same length source", baseSnap, changedSnap, "std.errors", "std.files")
	plan := DiffSnapshots(baseSnap, changedSnap)
	assertCachePlan(t, plan, nil, nil, []string{"main"}, []string{"std.errors", "std.files"})
	if !plan.CheckChanged {
		t.Fatal("source change did not invalidate check")
	}
	assertHasCacheReason(t, plan, Reason{Kind: ReasonModuleSelf, Module: "main"})

	variants := []string{
		base + "\n",
		"// leading comment\n" + base,
		"\ufeff" + base,
		base + " /* trailing */",
		"import std.files;\nvoid main() {  println(42); }",
	}
	for _, variant := range variants {
		_, snap := cacheSnapshotFromSource(t, "k06.qiu", variant)
		assertCacheModuleKeysDiffer(t, "variant", baseSnap, snap, "main")
		assertCacheModuleKeysEqual(t, "variant", baseSnap, snap, "std.errors", "std.files")
		diff := DiffSnapshots(baseSnap, snap)
		if !diff.CheckChanged {
			t.Fatal("variant change did not invalidate check")
		}
		assertCachePlan(t, diff, nil, nil, []string{"main"}, []string{"std.errors", "std.files"})
	}

	_, pathSnap := cacheSnapshotFromSource(t, "other/k06.qiu", base)
	assertCacheModuleKeysDiffer(t, "path", baseSnap, pathSnap, "main")
	assertCacheModuleKeysEqual(t, "path", baseSnap, pathSnap, "std.errors", "std.files")
	pathPlan := DiffSnapshots(baseSnap, pathSnap)
	assertHasCacheReason(t, pathPlan, Reason{Kind: ReasonModuleSelf, Module: "main"})

	collidingSrc := `import std.arrays;
void main() { println(42); }`
	collidingModules, collidingSnap := cacheSnapshotFromSource(t, "std/arrays.qiu", collidingSrc)
	main := collidingModules.Module("main")
	arrays := collidingModules.Module("std.arrays")
	if main == nil || arrays == nil || main.Path != arrays.Path || main.ID == arrays.ID {
		t.Fatalf("user path collided with embedded path metadata: main=%+v arrays=%+v", main, arrays)
	}
	mainKey, _ := collidingSnap.ModuleKey("main")
	arraysKey, _ := collidingSnap.ModuleKey("std.arrays")
	if mainKey == arraysKey {
		t.Fatal("user module collided with embedded module at same path")
	}
	_ = ids
}

func TestCacheInvalidationReferenceA(t *testing.T) {
	src := `import std.time;
import std.files;
import std.arrays;
void main() { println(42); }`
	modules, base := cacheSnapshotFromSource(t, "A.qiu", src)
	assertModuleIDs(t, modules, "main", "std.errors", "std.time", "std.files", "std.arrays")
	cases := []struct {
		name      string
		module    string
		mutate    func(*moduleInfo)
		changed   []string
		unchanged []string
		reasons   []Reason
	}{
		{
			name:      "main output",
			module:    "main",
			mutate:    func(m *moduleInfo) { m.Source = strings.Replace(m.Source, "42", "43", 1) },
			changed:   []string{"main"},
			unchanged: []string{"std.arrays", "std.errors", "std.files", "std.time"},
			reasons:   []Reason{{Kind: ReasonModuleSelf, Module: "main"}},
		},
		{
			name:      "errors source",
			module:    "std.errors",
			mutate:    func(m *moduleInfo) { m.Source += "\n// changed errors source" },
			changed:   []string{"main", "std.errors", "std.files", "std.time"},
			unchanged: []string{"std.arrays"},
			reasons: []Reason{
				{Kind: ReasonTransitiveDependency, Module: "main", Dependency: "std.files"},
				{Kind: ReasonTransitiveDependency, Module: "main", Dependency: "std.time"},
				{Kind: ReasonModuleSelf, Module: "std.errors"},
				{Kind: ReasonTransitiveDependency, Module: "std.files", Dependency: "std.errors"},
				{Kind: ReasonTransitiveDependency, Module: "std.time", Dependency: "std.errors"},
			},
		},
		{
			name:      "files header",
			module:    "std.files",
			mutate:    func(m *moduleInfo) { m.Header += "\n// changed files header" },
			changed:   []string{"main", "std.files"},
			unchanged: []string{"std.arrays", "std.errors", "std.time"},
			reasons: []Reason{
				{Kind: ReasonTransitiveDependency, Module: "main", Dependency: "std.files"},
				{Kind: ReasonHeader, Module: "std.files"},
			},
		},
		{
			name:      "time header",
			module:    "std.time",
			mutate:    func(m *moduleInfo) { m.Header += "\n// changed time header" },
			changed:   []string{"main", "std.time"},
			unchanged: []string{"std.arrays", "std.errors", "std.files"},
			reasons: []Reason{
				{Kind: ReasonTransitiveDependency, Module: "main", Dependency: "std.time"},
				{Kind: ReasonHeader, Module: "std.time"},
			},
		},
		{
			name:      "errors header",
			module:    "std.errors",
			mutate:    func(m *moduleInfo) { m.Header += "\n// changed errors header" },
			changed:   []string{"main", "std.errors", "std.files", "std.time"},
			unchanged: []string{"std.arrays"},
			reasons: []Reason{
				{Kind: ReasonTransitiveDependency, Module: "main", Dependency: "std.files"},
				{Kind: ReasonTransitiveDependency, Module: "main", Dependency: "std.time"},
				{Kind: ReasonHeader, Module: "std.errors"},
				{Kind: ReasonTransitiveDependency, Module: "std.files", Dependency: "std.errors"},
				{Kind: ReasonTransitiveDependency, Module: "std.time", Dependency: "std.errors"},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			variant := cloneAndMutateModule(t, modules, tc.module, tc.mutate)
			snap := cacheSnapshotWithContext(t, variant, DefaultBuildContext(), DefaultGlobalResources())
			plan := DiffSnapshots(base, snap)
			assertCachePlan(t, plan, nil, nil, tc.changed, tc.unchanged)
			if !plan.CheckChanged {
				t.Fatal("check did not change")
			}
			assertReasonsEqual(t, plan.Reasons, tc.reasons)
			assertCacheModuleKeysEqual(t, tc.name, base, snap, tc.unchanged...)
			assertCacheModuleKeysDiffer(t, tc.name, base, snap, tc.changed...)
			for _, reason := range plan.Reasons {
				if reason.Module == "std.arrays" {
					t.Fatal("unrelated std.arrays received a reason")
				}
			}
		})
	}
}

func TestCacheInvalidationReferenceB(t *testing.T) {
	src := `import std.strings;
import std.json;
import std.arrays;
void main() { println(42); }`
	modules, base := cacheSnapshotFromSource(t, "B.qiu", src)
	assertModuleIDs(t, modules, "main", "std.errors", "std.strings", "std.json", "std.arrays", "runtime.collections")
	assertDependencies(t, modules,
		"main -> std.strings [import]",
		"main -> std.json [import]",
		"main -> std.arrays [import]",
		"std.strings -> std.errors [std-source]",
		"std.json -> std.errors [std-source]",
		"std.strings -> runtime.collections [runtime-collections]",
		"std.json -> runtime.collections [runtime-collections]",
	)

	runtimeChanged := cloneAndMutateModule(t, modules, "runtime.collections", func(m *moduleInfo) {
		m.Source += "\n// changed runtime copy"
	})
	runtimeSnap := cacheSnapshotWithContext(t, runtimeChanged, DefaultBuildContext(), DefaultGlobalResources())
	runtimePlan := DiffSnapshots(base, runtimeSnap)
	assertCachePlan(t, runtimePlan,
		nil, nil,
		[]string{"main", "runtime.collections", "std.json", "std.strings"},
		[]string{"std.arrays", "std.errors"},
	)
	if !runtimePlan.CheckChanged {
		t.Fatal("runtime source change did not invalidate check")
	}
	assertReasonsEqual(t, runtimePlan.Reasons, []Reason{
		{Kind: ReasonTransitiveDependency, Module: "main", Dependency: "std.json"},
		{Kind: ReasonTransitiveDependency, Module: "main", Dependency: "std.strings"},
		{Kind: ReasonModuleSelf, Module: "runtime.collections"},
		{Kind: ReasonTransitiveDependency, Module: "std.json", Dependency: "runtime.collections"},
		{Kind: ReasonTransitiveDependency, Module: "std.strings", Dependency: "runtime.collections"},
	})
	if n := len(cloneModuleSet(modules).DirectDependencies("std.strings")); n != 2 {
		t.Fatalf("std.strings direct edges=%d want 2", n)
	}

	errorsChanged := cloneAndMutateModule(t, modules, "std.errors", func(m *moduleInfo) {
		m.Source += "\n// changed shared errors copy"
	})
	errorsSnap := cacheSnapshotWithContext(t, errorsChanged, DefaultBuildContext(), DefaultGlobalResources())
	errorsPlan := DiffSnapshots(base, errorsSnap)
	assertCachePlan(t, errorsPlan,
		nil, nil,
		[]string{"main", "std.errors", "std.json", "std.strings"},
		[]string{"runtime.collections", "std.arrays"},
	)
	if !errorsPlan.CheckChanged {
		t.Fatal("shared errors change did not invalidate check")
	}
	assertReasonsEqual(t, errorsPlan.Reasons, []Reason{
		{Kind: ReasonTransitiveDependency, Module: "main", Dependency: "std.json"},
		{Kind: ReasonTransitiveDependency, Module: "main", Dependency: "std.strings"},
		{Kind: ReasonModuleSelf, Module: "std.errors"},
		{Kind: ReasonTransitiveDependency, Module: "std.json", Dependency: "std.errors"},
		{Kind: ReasonTransitiveDependency, Module: "std.strings", Dependency: "std.errors"},
	})
}

func TestCacheKeyReferenceCGenericOwnership(t *testing.T) {
	first := `import std.errors;
class P { int x; }
void main() {
    Result<P> r = success(P(42));
    println(r.value.x);
}`
	second := `import std.errors;
class P { int x; String tag; }
void main() {
    Result<P> r = success(P(42, "changed"));
    println(r.value.x);
}`
	run := func(name, src string) (*moduleSet, *Snapshot) {
		t.Helper()
		c, modules, snapshot, err := translateWithSnapshot(name, src, outputC, DefaultBuildContext(), DefaultGlobalResources())
		if err != nil {
			t.Fatal(err)
		}
		if snapshot == nil {
			t.Fatal("missing snapshot")
		}
		runCollection(t, compileTestC(t, c), "42\n", "", -1)
		for _, declName := range []string{"success", "success<P>", "Result", "Result<P>"} {
			assertDeclOwner(t, modules, declName, "std.errors")
		}
		assertDeclOwner(t, modules, "P", "main")
		return modules, snapshot
	}
	modules1, snap1 := run("C1.qiu", first)
	_, snap2 := run("C2.qiu", second)
	assertModuleIDs(t, modules1, "main", "std.errors")
	assertCacheModuleKeysEqual(t, "C", snap1, snap2, "std.errors")
	assertCacheModuleKeysDiffer(t, "C", snap1, snap2, "main")
	if snap1.CheckKey() == snap2.CheckKey() {
		t.Fatal("user type layout change did not change check key")
	}
	plan := DiffSnapshots(snap1, snap2)
	assertCachePlan(t, plan, nil, nil, []string{"main"}, []string{"std.errors"})
	assertHasCacheReason(t, plan, Reason{Kind: ReasonModuleSelf, Module: "main"})
}

func TestCacheInvalidationReferenceDErrors(t *testing.T) {
	legal := `import std.errors;
int unused() { return 1; }
void main() { println(42); }`
	illegal := `import std.errors;
int unused() { return "invalid"; }
void main() { println(42); }`
	path := "D.qiu"
	_, legalModules, legalSnap, err := translateWithSnapshot(path, legal, outputIR, DefaultBuildContext(), DefaultGlobalResources())
	if err != nil {
		t.Fatal(err)
	}
	if legalSnap == nil {
		t.Fatal("missing legal snapshot")
	}
	_ = legalModules

	_, _, illegalSnap, firstErr := translateWithSnapshot(path, illegal, outputIR, DefaultBuildContext(), DefaultGlobalResources())
	want := path + `:2:16: 需要 int，得到 String`
	if firstErr == nil || firstErr.Error() != want {
		t.Fatalf("illegal diagnosis=%v want %s", firstErr, want)
	}
	if illegalSnap == nil {
		t.Fatal("input snapshot missing for type error case")
	}
	assertCacheModuleKeysEqual(t, "D", legalSnap, illegalSnap, "std.errors")
	assertCacheModuleKeysDiffer(t, "D", legalSnap, illegalSnap, "main")
	plan := DiffSnapshots(legalSnap, illegalSnap)
	assertCachePlan(t, plan, nil, nil, []string{"main"}, []string{"std.errors"})
	if !plan.CheckChanged {
		t.Fatal("illegal source did not change check key")
	}

	out, modules, repeatedSnap, repeatErr := translateWithSnapshot(path, illegal, outputIR, DefaultBuildContext(), DefaultGlobalResources())
	if repeatErr == nil || repeatErr.Error() != want {
		t.Fatalf("repeated illegal diagnosis=%v want %s", repeatErr, want)
	}
	if out != "" || modules == nil || repeatedSnap == nil {
		t.Fatalf("repeated illegal result out=%q modules=%v snapshot=%v", out, modules, repeatedSnap)
	}
	if repeatedSnap.CheckKey() != illegalSnap.CheckKey() {
		t.Fatal("repeated illegal check key changed")
	}
	repeatDiff := DiffSnapshots(illegalSnap, repeatedSnap)
	assertCachePlan(t, repeatDiff, nil, nil, nil, []string{"main", "std.errors"})
	if repeatDiff.CheckChanged || repeatErr == nil {
		t.Fatal("identical illegal input was not fully checked again")
	}
}

func TestCacheInvalidationImportsAddRemove(t *testing.T) {
	baseSrc := `import std.time;
import std.files;
void main() { println(42); }`
	baseModules, baseSnap := cacheSnapshotFromSource(t, "k11.qiu", baseSrc)
	assertModuleIDs(t, baseModules, "main", "std.errors", "std.time", "std.files")

	removedSrc := `import std.files;
void main() { println(42); }`
	removedModules, removedSnap := cacheSnapshotFromSource(t, "k11.qiu", removedSrc)
	assertModuleIDs(t, removedModules, "main", "std.errors", "std.files")
	removedPlan := DiffSnapshots(baseSnap, removedSnap)
	assertCachePlan(t, removedPlan, nil, []string{"std.time"}, []string{"main"}, []string{"std.errors", "std.files"})
	if !removedPlan.CheckChanged {
		t.Fatal("removing import did not invalidate check")
	}
	assertHasCacheReason(t, removedPlan, Reason{Kind: ReasonModuleRemoved, Module: "std.time"})
	assertHasCacheReason(t, removedPlan, Reason{Kind: ReasonModuleSelf, Module: "main"})
	assertHasCacheReason(t, removedPlan, Reason{Kind: ReasonDirectDependencies, Module: "main", Dependency: "std.time", EdgeKind: moduleImport})

	addedSrc := `import std.time;
import std.files;
import std.arrays;
void main() { println(42); }`
	addedModules, addedSnap := cacheSnapshotFromSource(t, "k11.qiu", addedSrc)
	assertModuleIDs(t, addedModules, "main", "std.errors", "std.time", "std.files", "std.arrays")
	addedPlan := DiffSnapshots(baseSnap, addedSnap)
	assertCachePlan(t, addedPlan, []string{"std.arrays"}, nil, []string{"main"}, []string{"std.errors", "std.files", "std.time"})
	if !addedPlan.CheckChanged {
		t.Fatal("adding import did not invalidate check")
	}
	assertHasCacheReason(t, addedPlan, Reason{Kind: ReasonModuleAdded, Module: "std.arrays"})
	assertHasCacheReason(t, addedPlan, Reason{Kind: ReasonModuleSelf, Module: "main"})
	assertHasCacheReason(t, addedPlan, Reason{Kind: ReasonDirectDependencies, Module: "main", Dependency: "std.arrays", EdgeKind: moduleImport})
}

func TestCacheInvalidationTimeNativeAndSourceEdges(t *testing.T) {
	src := `import std.time;
void main() { println(42); }`
	modules, base := cacheSnapshotFromSource(t, "k12.qiu", src)
	assertModuleIDs(t, modules, "main", "std.errors", "std.time")
	assertDependencies(t, modules,
		"main -> std.time [import]",
		"std.time -> std.errors [std-source]",
		"std.time -> std.errors [native]",
	)
	for _, kind := range []moduleDependencyKind{moduleNative, moduleStdSource} {
		t.Run(string(kind), func(t *testing.T) {
			variant := cloneWithoutDependency(t, modules, "std.time", "std.errors", kind)
			snap := cacheSnapshotWithContext(t, variant, DefaultBuildContext(), DefaultGlobalResources())
			plan := DiffSnapshots(base, snap)
			assertCachePlan(t, plan, nil, nil, []string{"main", "std.time"}, []string{"std.errors"})
			if !plan.CheckChanged {
				t.Fatal("edge removal did not invalidate check")
			}
			assertReasonsEqual(t, plan.Reasons, []Reason{
				{Kind: ReasonTransitiveDependency, Module: "main", Dependency: "std.time"},
				{Kind: ReasonDirectDependencies, Module: "std.time", Dependency: "std.errors", EdgeKind: kind},
			})
		})
	}
}

func TestCacheKeyOrderingTokensAndImportOrder(t *testing.T) {
	// Dependency table insertion order is not part of a module key.
	src := `import std.strings;
import std.json;
void main() { println(42); }`
	modules, base := cacheSnapshotFromSource(t, "k13.qiu", src)
	reversed := cloneModuleSetWithDeps(modules, reverseModuleDependencies(modules))
	reversedSnap := cacheSnapshotWithContext(t, reversed, DefaultBuildContext(), DefaultGlobalResources())
	if reversedSnap.CheckKey() != base.CheckKey() {
		t.Fatal("dependency insertion order changed check key")
	}
	assertCacheModuleKeysEqual(t, "dependency order", base, reversedSnap, base.OrderedModuleIDs()...)
	if diff := DiffSnapshots(base, reversedSnap); diff.CheckChanged || len(diff.Reasons) != 0 {
		t.Fatalf("dependency insertion order invalidated: %+v", diff)
	}

	// Only the actual module order changes the check key, not module keys.
	arrayModule := manualModule("std.arrays", moduleStandard, "std/arrays.qiu", "void f() {}")
	arrayModule.PrivatePrefix = "@arrays"
	mainModule := manualModule("main", moduleUser, "order.qiu", "import std.arrays;\nvoid main() {}")
	deps := []moduleDependency{{From: "main", To: "std.arrays", Kind: moduleImport}}
	orderA := manualModuleSet([]*moduleInfo{mainModule, arrayModule}, deps)
	orderB := manualModuleSet([]*moduleInfo{arrayModule, mainModule}, deps)
	ctx := DefaultBuildContext()
	resources := DefaultGlobalResources()
	snapA := cacheSnapshotWithContext(t, orderA, ctx, resources)
	snapB := cacheSnapshotWithContext(t, orderB, ctx, resources)
	if snapA.CheckKey() == snapB.CheckKey() {
		t.Fatal("module order change did not change check key")
	}
	assertCacheModuleKeysEqual(t, "module order", snapA, snapB, "main", "std.arrays")
	plan := DiffSnapshots(snapA, snapB)
	assertCachePlan(t, plan, nil, nil, nil, []string{"main", "std.arrays"})
	if !plan.CheckChanged {
		t.Fatal("module order change did not invalidate check")
	}
	assertReasonsEqual(t, plan.Reasons, []Reason{{Kind: ReasonLoadOrder}})
	if got := moduleIDs(orderA); strings.Join(got, ",") != "main,std.arrays" {
		t.Fatalf("BuildSnapshot rewrote original module order: %v", got)
	}
	if got := moduleIDs(orderB); strings.Join(got, ",") != "std.arrays,main" {
		t.Fatalf("BuildSnapshot rewrote alternate module order: %v", got)
	}

	// Token ranges, decl starts and Decls counts are not inputs.
	tokenVariant := cloneModuleSet(modules)
	for _, m := range tokenVariant.OrderedModules() {
		m.TokenStart += 1000
		m.TokenEnd += 2000
		m.Decls = append(m.Decls, &decl{start: 123})
	}
	tokenSnap := cacheSnapshotWithContext(t, tokenVariant, ctx, resources)
	if tokenSnap.CheckKey() != base.CheckKey() {
		t.Fatal("token/decl metadata changed check key")
	}
	assertCacheModuleKeysEqual(t, "tokens", base, tokenSnap, base.OrderedModuleIDs()...)

	// Changing real import order changes user source bytes and entry key.
	swapped := `import std.json;
import std.strings;
void main() { println(42); }`
	_, swappedSnap := cacheSnapshotFromSource(t, "k13.qiu", swapped)
	assertCacheModuleKeysDiffer(t, "import order", base, swappedSnap, "main")
	assertCacheModuleKeysEqual(t, "import order", base, swappedSnap, "std.errors", "std.strings", "std.json", "runtime.collections")
	importPlan := DiffSnapshots(base, swappedSnap)
	assertCachePlan(t, importPlan, nil, nil, []string{"main"}, []string{"std.errors", "std.strings", "std.json", "runtime.collections"})
	assertHasCacheReason(t, importPlan, Reason{Kind: ReasonModuleSelf, Module: "main"})
	assertHasCacheReason(t, importPlan, Reason{Kind: ReasonLoadOrder})
}

func TestCacheInvalidationResourcesCallbacksHeaders(t *testing.T) {
	src := `import std.files;
import std.arrays;
void main() { println(42); }`
	modules, base := cacheSnapshotFromSource(t, "k14.qiu", src)
	assertModuleIDs(t, modules, "main", "std.errors", "std.files", "std.arrays")
	ctx := DefaultBuildContext()
	all := base.OrderedModuleIDs()
	assertResourcesOnly := func(t *testing.T, snap *Snapshot) {
		t.Helper()
		if snap.CheckKey() == base.CheckKey() {
			t.Fatal("global resource change did not change check key")
		}
		assertCacheModuleKeysEqual(t, "global resource", base, snap, all...)
		plan := DiffSnapshots(base, snap)
		assertCachePlan(t, plan, nil, nil, nil, all)
		if !plan.CheckChanged {
			t.Fatal("global resource change did not invalidate check")
		}
		assertReasonsEqual(t, plan.Reasons, []Reason{{Kind: ReasonGlobalResources}})
	}

	for _, name := range []string{"runtimeC", "stringsC", "listC", "mapC"} {
		t.Run("runtime "+name, func(t *testing.T) {
			resources := DefaultGlobalResources()
			found := false
			for i := range resources.Runtime {
				if resources.Runtime[i].Name == name {
					resources.Runtime[i].Content += "\n// injected change for " + name
					found = true
				}
			}
			if !found {
				t.Fatalf("runtime resource %s missing", name)
			}
			snap := cacheSnapshotWithContext(t, modules, ctx, resources)
			assertResourcesOnly(t, snap)
		})
	}
	t.Run("runtime name", func(t *testing.T) {
		resources := DefaultGlobalResources()
		resources.Runtime[0].Name += "-renamed"
		assertResourcesOnly(t, cacheSnapshotWithContext(t, modules, ctx, resources))
	})
	t.Run("resource order and copy", func(t *testing.T) {
		resources := DefaultGlobalResources()
		for i, j := 0, len(resources.Runtime)-1; i < j; i, j = i+1, j-1 {
			resources.Runtime[i], resources.Runtime[j] = resources.Runtime[j], resources.Runtime[i]
		}
		snap := cacheSnapshotWithContext(t, modules, ctx, resources)
		if snap.CheckKey() != base.CheckKey() {
			t.Fatal("runtime resource slice order changed check key")
		}
		fresh1 := DefaultGlobalResources()
		fresh1.Runtime[0].Content = "mutated copy"
		fresh1.Callbacks["@mutated"] = []string{"@target"}
		fresh2 := DefaultGlobalResources()
		if fresh2.Runtime[0].Content == "mutated copy" {
			t.Fatal("default runtime resources share mutable backing data")
		}
		if _, ok := fresh2.Callbacks["@mutated"]; ok {
			t.Fatal("default callback table shares mutable map")
		}
	})

	t.Run("callback target", func(t *testing.T) {
		resources := DefaultGlobalResources()
		resources.Callbacks["@files_withFile"][0] = "@files_changed_target"
		snap := cacheSnapshotWithContext(t, modules, ctx, resources)
		assertResourcesOnly(t, snap)
		if nativeCallbacks["@files_withFile"][0] != "@files_transfer" {
			t.Fatal("injected callback copy mutated official callback table")
		}
	})
	t.Run("callback source", func(t *testing.T) {
		resources := DefaultGlobalResources()
		resources.Callbacks["@files_newCallback"] = []string{"@files_transfer"}
		assertResourcesOnly(t, cacheSnapshotWithContext(t, modules, ctx, resources))
	})
	t.Run("callback deterministic order", func(t *testing.T) {
		res1 := DefaultGlobalResources()
		res1.Callbacks = map[string][]string{
			"@a": {"@x", "@y"},
			"@b": {"@z"},
		}
		res2 := DefaultGlobalResources()
		res2.Callbacks = map[string][]string{
			"@b": {"@z"},
			"@a": {"@y", "@x", "@y"},
		}
		snap1 := cacheSnapshotWithContext(t, modules, ctx, res1)
		snap2 := cacheSnapshotWithContext(t, modules, ctx, res2)
		if snap1.CheckKey() != snap2.CheckKey() {
			t.Fatal("callback insertion/target order changed check key")
		}
	})

	headerCases := []struct {
		name      string
		module    string
		mutate    func(*moduleInfo)
		changed   []string
		unchanged []string
	}{
		{
			name:      "header path",
			module:    "std.files",
			mutate:    func(m *moduleInfo) { m.HeaderPath = "std/files-alt.h" },
			changed:   []string{"main", "std.files"},
			unchanged: []string{"std.arrays", "std.errors"},
		},
		{
			name:      "header content",
			module:    "std.files",
			mutate:    func(m *moduleInfo) { m.Header += "\n// header change" },
			changed:   []string{"main", "std.files"},
			unchanged: []string{"std.arrays", "std.errors"},
		},
		{
			name:      "header absent",
			module:    "std.files",
			mutate:    func(m *moduleInfo) { m.HeaderPath = ""; m.Header = "" },
			changed:   []string{"main", "std.files"},
			unchanged: []string{"std.arrays", "std.errors"},
		},
		{
			name:      "header added empty content",
			module:    "std.arrays",
			mutate:    func(m *moduleInfo) { m.HeaderPath = "std/arrays.h"; m.Header = "" },
			changed:   []string{"main", "std.arrays"},
			unchanged: []string{"std.errors", "std.files"},
		},
	}
	for _, tc := range headerCases {
		t.Run(tc.name, func(t *testing.T) {
			variant := cloneAndMutateModule(t, modules, tc.module, tc.mutate)
			snap := cacheSnapshotWithContext(t, variant, ctx, DefaultGlobalResources())
			plan := DiffSnapshots(base, snap)
			assertCachePlan(t, plan, nil, nil, tc.changed, tc.unchanged)
			if !plan.CheckChanged {
				t.Fatal("header change did not invalidate check")
			}
			assertHasCacheReason(t, plan, Reason{Kind: ReasonHeader, Module: tc.module})
			assertHasCacheReason(t, plan, Reason{Kind: ReasonTransitiveDependency, Module: "main", Dependency: tc.module})
			assertCacheModuleKeysEqual(t, tc.name, base, snap, tc.unchanged...)
			assertCacheModuleKeysDiffer(t, tc.name, base, snap, tc.changed...)
		})
	}
}

func TestCacheKeyGraphErrors(t *testing.T) {
	main := manualModule("main", moduleUser, "main.qiu", "void main() {}")
	stdA := manualModule("std.a", moduleStandard, "std/a.qiu", "void a() {}")
	stdB := manualModule("std.b", moduleStandard, "std/b.qiu", "void b() {}")
	stdC := manualModule("std.c", moduleStandard, "std/c.qiu", "void c() {}")
	ctx := DefaultBuildContext()
	resources := DefaultGlobalResources()

	cases := []struct {
		name  string
		ms    *moduleSet
		terms []string
	}{
		{
			name:  "missing entry",
			ms:    manualModuleSet([]*moduleInfo{stdA}, nil),
			terms: []string{"main", "入口"},
		},
		{
			name:  "missing dependency source",
			ms:    manualModuleSet([]*moduleInfo{main, stdA}, []moduleDependency{{From: "std.missing", To: "std.a", Kind: moduleImport}}),
			terms: []string{"std.missing", "std.a"},
		},
		{
			name:  "missing dependency target",
			ms:    manualModuleSet([]*moduleInfo{main, stdA}, []moduleDependency{{From: "main", To: "std.missing", Kind: moduleImport}}),
			terms: []string{"main", "std.missing"},
		},
		{
			name:  "unknown dependency kind",
			ms:    manualModuleSet([]*moduleInfo{main, stdA}, []moduleDependency{{From: "main", To: "std.a", Kind: moduleDependencyKind("weird")}}),
			terms: []string{"main", "std.a", "weird"},
		},
		{
			name:  "invalid module kind",
			ms:    manualModuleSet([]*moduleInfo{main, manualModule("bad", moduleKind("other"), "bad.qiu", "")}, nil),
			terms: []string{"bad", "other"},
		},
		{
			name:  "self loop",
			ms:    manualModuleSet([]*moduleInfo{main}, []moduleDependency{{From: "main", To: "main", Kind: moduleImport}}),
			terms: []string{"main", "环"},
		},
		{
			name: "multi node cycle",
			ms: manualModuleSet([]*moduleInfo{main, stdA, stdB}, []moduleDependency{
				{From: "main", To: "std.a", Kind: moduleImport},
				{From: "std.a", To: "std.b", Kind: moduleStdSource},
				{From: "std.b", To: "std.a", Kind: moduleStdSource},
			}),
			terms: []string{"std.a", "std.b", "环"},
		},
		{
			name:  "nil module set",
			ms:    nil,
			terms: []string{"模块集合"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			snapshot, err := BuildSnapshot(tc.ms, ctx, resources)
			if err == nil || snapshot != nil {
				t.Fatalf("expected error with nil snapshot, got snapshot=%v err=%v", snapshot, err)
			}
			for _, term := range tc.terms {
				if !strings.Contains(err.Error(), term) {
					t.Fatalf("error %q missing %q", err, term)
				}
			}
		})
	}

	t.Run("diamond", func(t *testing.T) {
		deps := []moduleDependency{
			{From: "main", To: "std.a", Kind: moduleImport},
			{From: "main", To: "std.b", Kind: moduleImport},
			{From: "std.a", To: "std.c", Kind: moduleStdSource},
			{From: "std.b", To: "std.c", Kind: moduleStdSource},
			{From: "main", To: "std.a", Kind: moduleImport},
		}
		ms := manualModuleSet([]*moduleInfo{main, stdA, stdB, stdC}, deps)
		snap := cacheSnapshotWithContext(t, ms, ctx, resources)
		if snap.CheckKey() == (CheckKey{}) {
			t.Fatal("diamond produced zero check key")
		}
		for _, id := range []string{"main", "std.a", "std.b", "std.c"} {
			key, ok := snap.ModuleKey(id)
			if !ok || key == (ModuleKey{}) {
				t.Fatalf("diamond missing key for %s", id)
			}
		}
		reverse := cloneModuleSetWithDeps(ms, reverseModuleDependencies(ms))
		reverseSnap := cacheSnapshotWithContext(t, reverse, ctx, resources)
		if reverseSnap.CheckKey() != snap.CheckKey() {
			t.Fatal("diamond edge insertion order changed check key")
		}
		assertCacheModuleKeysEqual(t, "diamond", snap, reverseSnap, "main", "std.a", "std.b", "std.c")
	})

	t.Run("loader failure has no snapshot", func(t *testing.T) {
		_, _, snapshot, err := translateWithSnapshot("bad.qiu", "import std.missing;void main(){}", outputIR, ctx, resources)
		if err == nil || snapshot != nil {
			t.Fatalf("loader failure snapshot=%v err=%v", snapshot, err)
		}
	})
}

func TestCacheKeySnapshotIsolation(t *testing.T) {
	src := `import std.files;
import std.arrays;
void main() { println(42); }`
	ctx := DefaultBuildContext()
	ctx.FrontendOptions["future"] = "on"
	resources := DefaultGlobalResources()
	_, modules, oldSnap, err := translateWithSnapshot("k16.qiu", src, outputIR, ctx, resources)
	if err != nil || oldSnap == nil {
		t.Fatalf("baseline: snapshot=%v err=%v", oldSnap, err)
	}
	oldFingerprint := cacheKeyFingerprint(oldSnap)
	orderBefore := moduleIDs(modules)
	depsBefore := modules.AllDependencies()
	stateBefore := moduleState(modules)

	// BuildSnapshot must not sort or mutate the loaded module set.
	againCtx := DefaultBuildContext()
	againCtx.FrontendOptions["future"] = "on"
	againSnap := cacheSnapshotWithContext(t, modules, againCtx, DefaultGlobalResources())
	if againSnap.CheckKey() != oldSnap.CheckKey() {
		t.Fatal("repeated build on the same modules changed check key")
	}
	if strings.Join(moduleIDs(modules), ",") != strings.Join(orderBefore, ",") ||
		!reflect.DeepEqual(modules.AllDependencies(), depsBefore) || moduleState(modules) != stateBefore {
		t.Fatal("BuildSnapshot mutated loaded module state")
	}

	// Mutate the original context, resources and module set objects.
	ctx.FrontendOptions["future"] = "changed"
	ctx.KeyFormatVersion = "mutated"
	resources.Runtime[0].Content += "mutated"
	resources.Callbacks["@files_withFile"][0] = "mutated-target"
	resources.Callbacks["added"] = []string{"target"}
	modules.Module("main").Source = "mutated source"
	modules.Module("main").Path = "mutated.qiu"
	modules.Module("std.files").Header += "\n// mutated header"
	modules.Module("std.files").Source += "\n// mutated source"
	modules.addDependency("main", "std.files", moduleNative)

	if got := cacheKeyFingerprint(oldSnap); got != oldFingerprint {
		t.Fatalf("old snapshot changed after input mutation:\n%s\nwant:\n%s", got, oldFingerprint)
	}

	freshCtx := DefaultBuildContext()
	freshCtx.FrontendOptions["future"] = "on"
	freshResources := DefaultGlobalResources()
	_, freshModules, freshSnap, err := translateWithSnapshot("k16.qiu", src, outputIR, freshCtx, freshResources)
	if err != nil || freshSnap == nil {
		t.Fatalf("fresh baseline: snapshot=%v err=%v", freshSnap, err)
	}
	if cacheKeyFingerprint(freshSnap) != oldFingerprint {
		t.Fatal("fresh baseline differs from untouched old snapshot")
	}
	assertCacheModuleKeysEqual(t, "fresh", oldSnap, freshSnap, oldSnap.OrderedModuleIDs()...)

	// Reuse a different module set and repeatedly compare immutable snapshots.
	_, otherSnap := cacheSnapshotFromSource(t, "k16-other.qiu", `void main() { println(7); }`)
	_ = otherSnap
	for i := 0; i < 3; i++ {
		diff := DiffSnapshots(oldSnap, freshSnap)
		assertCachePlan(t, diff, nil, nil, nil, freshSnap.OrderedModuleIDs())
		if diff.CheckChanged || len(diff.Reasons) != 0 {
			t.Fatalf("repeated comparison changed: %+v", diff)
		}
		if got := cacheKeyFingerprint(oldSnap); got != oldFingerprint {
			t.Fatal("comparison mutated old snapshot")
		}
	}
	firstPlan := DiffSnapshots(oldSnap, freshSnap)
	secondPlan := DiffSnapshots(oldSnap, freshSnap)
	if !reflect.DeepEqual(firstPlan, secondPlan) {
		t.Fatal("repeated comparison result is not stable")
	}

	freshOrder := moduleIDs(freshModules)
	freshState := moduleState(freshModules)
	reversed := cloneModuleSetWithDeps(freshModules, reverseModuleDependencies(freshModules))
	reversedOrder := moduleIDs(reversed)
	reversedDeps := reversed.AllDependencies()
	_ = cacheSnapshotWithContext(t, reversed, freshCtx, freshResources)
	if strings.Join(moduleIDs(freshModules), ",") != strings.Join(freshOrder, ",") || moduleState(freshModules) != freshState {
		t.Fatal("fresh module set changed during other snapshot")
	}
	if strings.Join(moduleIDs(reversed), ",") != strings.Join(reversedOrder, ",") || !reflect.DeepEqual(reversed.AllDependencies(), reversedDeps) {
		t.Fatal("reversed module set was reordered by BuildSnapshot")
	}

	mutatedSnap := cacheSnapshotWithContext(t, modules, freshCtx, freshResources)
	mutatedPlan := DiffSnapshots(oldSnap, mutatedSnap)
	if !mutatedPlan.CheckChanged {
		t.Fatal("mutated module set did not produce invalidated plan")
	}
	assertHasCacheReason(t, mutatedPlan, Reason{Kind: ReasonModuleSelf, Module: "main"})
	assertHasCacheReason(t, mutatedPlan, Reason{Kind: ReasonModuleSelf, Module: "std.files"})
	assertHasCacheReason(t, mutatedPlan, Reason{Kind: ReasonHeader, Module: "std.files"})
	if got := cacheKeyFingerprint(oldSnap); got != oldFingerprint {
		t.Fatal("old snapshot changed after comparing mutated snapshot")
	}
}
