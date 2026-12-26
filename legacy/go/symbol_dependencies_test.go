package main

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

func symbolFixture(t *testing.T, src string, ctx BuildContext, r GlobalResources) (*CheckedProgram, *SymbolSnapshot) {
	t.Helper()
	p, err := CheckProgram("symbols.qiu", src, ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	s, err := BuildSymbolSnapshot(p, ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	for _, edge := range s.Dependencies() {
		if _, ok := s.symbols[edge.To]; !ok {
			t.Fatalf("missing target %+v", edge)
		}
	}
	return p, s
}

func checkedSymbols(t *testing.T, src string) *SymbolSnapshot {
	t.Helper()
	_, s := symbolFixture(t, src, DefaultBuildContext(), DefaultGlobalResources())
	return s
}

const symbolSource = `import std.errors;
class P { int x; int y; }
class Box { P item; }
void dead() { Map<String,List<P>> m = {}; }
void main() {
  List<P> xs = [P(1,2),P(3,4)];
  Result<Box> r = success(Box(xs[0]));
  println(r.ok);
  println(success(42).ok);
}`

func TestSymbolLayouts(t *testing.T) {
	before := checkedSymbols(t, symbolSource)
	after := checkedSymbols(t, strings.Replace(symbolSource, "int x; int y;", "int y; int x;", 1))
	m := SymbolID{"main", "main"}
	p := SymbolID{"main", "P"}
	box := SymbolID{"main", "Box"}
	result := SymbolID{"std.errors", "Result<Box>"}
	success := SymbolID{"std.errors", "success<Box>"}
	list := SymbolID{"runtime.collections", "List<P>"}
	dict := SymbolID{"runtime.collections", "Map<String,List<P>>"}
	add := SymbolID{"runtime.collections", "@runtime_add<P>"}
	edges := before.Dependencies()
	for _, e := range []SymbolDependency{
		{m, success, symbolCall}, {success, result, symbolLayout}, {result, box, symbolLayout}, {box, p, symbolLayout},
		{success, SymbolID{"std.errors", "success"}, symbolTemplate}, {result, SymbolID{"std.errors", "Result"}, symbolTemplate},
		{m, add, symbolCall}, {add, list, symbolLayout}, {list, p, symbolLayout}, {dict, list, symbolLayout},
		{SymbolID{"main", "dead"}, dict, symbolValue},
	} {
		if !slices.Contains(edges, e) {
			t.Fatalf("missing edge %+v", e)
		}
	}
	plan := DiffSymbols(before, after)
	if !slices.Equal(plan.Changed, []SymbolID{p}) || !slices.Equal(plan.Modules, []string{"main", "runtime.collections", "std.errors"}) {
		t.Fatalf("%+v", plan)
	}
	for _, id := range []SymbolID{m, p, box, result, success, list, dict, add, {"main", "dead"}} {
		if !slices.Contains(plan.Affected, id) {
			t.Errorf("%v missing from %v", id, plan.Affected)
		}
	}
	for _, name := range []string{"success<int>", "Result<int>", "success", "Result"} {
		if slices.Contains(plan.Affected, SymbolID{"std.errors", name}) {
			t.Errorf("unexpected propagation to %s", name)
		}
	}
}

func TestSymbolPropagation(t *testing.T) {
	const src = `int f(int n){if(n==0){return 1;}return f(n-1);}
int g(){return f(2)+f(3);}
void main(){println(g());}`
	s := checkedSymbols(t, src)
	f := SymbolID{"main", "f"}
	g := SymbolID{"main", "g"}
	plan := DiffSymbols(s, checkedSymbols(t, strings.Replace(src, "return 1", "return 2", 1)))
	if !slices.Equal(plan.Affected, []SymbolID{f}) {
		t.Fatalf("body change: %+v", plan)
	}
	plan = DiffSymbols(s, checkedSymbols(t, "// comment\n"+src))
	if !reflect.DeepEqual(plan, SymbolPlan{}) {
		t.Fatal(plan)
	}
	changed := strings.NewReplacer("int n", "int x", "n==", "x==", "n-1", "x-1").Replace(src)
	plan = DiffSymbols(s, checkedSymbols(t, changed))
	if !slices.Equal(plan.Affected, []SymbolID{f, g}) {
		t.Fatalf("signature change: %+v", plan)
	}
	plus := checkedSymbols(t, src+" void unused(){}")
	want := []SymbolID{{"main", "unused"}}
	if !slices.Equal(DiffSymbols(s, plus).Added, want) || !slices.Equal(DiffSymbols(plus, s).Removed, want) {
		t.Fatal("missing added or removed function")
	}
	if len(DiffSymbols(nil, s).Added) != 3 {
		t.Fatal("cold start")
	}
}

func TestSymbolResources(t *testing.T) {
	ctx := DefaultBuildContext()
	for _, tc := range []struct {
		src  string
		want []string
	}{
		{`import std.files; void main(){}`, []string{"runtimeC", "stringsC"}},
		{`void dead(){List<int> x=[];}void main(){}`, []string{"listC", "runtimeC", "stringsC"}},
		{`void main(){Map<String,int> x={};}`, []string{"mapC", "runtimeC", "stringsC"}},
	} {
		r := DefaultGlobalResources()
		p, before := symbolFixture(t, tc.src, ctx, r)
		for i := range r.Runtime {
			r.Runtime[i].Content += "!"
		}
		r.Callbacks["@files_withFile"] = []string{"missing"}
		if _, err := BuildSymbolSnapshot(p, ctx, r); err == nil {
			t.Fatal("accepted mismatched resources")
		}
		_, after := symbolFixture(t, tc.src, ctx, r)
		plan := DiffSymbols(before, after)
		if len(plan.Affected) != 0 || !slices.Equal(plan.ChangedResources, tc.want) {
			t.Fatalf("%s: %+v", tc.src, plan)
		}
	}
}

func TestSymbolNative(t *testing.T) {
	const src = `import std.time; import std.files; void main(){println(now().ok);}`
	before := checkedSymbols(t, src)
	ctx, r := DefaultBuildContext(), DefaultGlobalResources()
	p, input, _, err := runFrontend("symbols.qiu", src, ctx, r, func(ms *moduleSet) error {
		for _, id := range []string{"std.errors", "std.files", "std.time"} {
			ms.Module(id).Header += "\n"
		}
		return nil
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	checked, err := captureCheckedProgram(p, input.CheckKey())
	if err != nil {
		t.Fatal(err)
	}
	after, err := BuildSymbolSnapshot(checked, ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	plan := DiffSymbols(before, after)
	if len(plan.Affected) != 0 || !slices.Equal(plan.ChangedResources, []string{"header:std.errors", "header:std.time"}) {
		t.Fatal(plan)
	}
	const files = `import std.files;void main(){println(readFile("x").ok);}`
	_, a := symbolFixture(t, files, ctx, r)
	source := SymbolID{"std.files", "@files_withFile"}
	if !slices.Contains(a.Dependencies(), SymbolDependency{source, SymbolID{"std.files", "@files_transfer"}, symbolCallback}) {
		t.Fatal("missing callback")
	}
	r.Callbacks = nil
	_, b := symbolFixture(t, files, ctx, r)
	if plan := DiffSymbols(a, b); !slices.Equal(plan.Affected, []SymbolID{source}) {
		t.Fatalf("callback change: %+v", plan)
	}
}

func TestSymbolRestored(t *testing.T) {
	ctx, r := DefaultBuildContext(), DefaultGlobalResources()
	p, want := symbolFixture(t, symbolSource, ctx, r)
	data, err := p.Encode()
	if err != nil {
		t.Fatal(err)
	}
	restored, err := RestoreCheckedProgram(data, "symbols.qiu", symbolSource, ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	edges := want.Dependencies()
	for i, e := range edges {
		if i > 0 && (compareSymbol(edges[i-1].From, e.From) > 0 || edges[i-1] == e) {
			t.Fatal("unordered or duplicate edge", e)
		}
	}
	edges[0] = SymbolDependency{}
	for i := 0; i < 4; i++ {
		t.Run("independent", func(t *testing.T) {
			t.Parallel()
			got, err := BuildSymbolSnapshot(restored, ctx, r)
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("restored snapshot differs: %v", err)
			}
		})
	}
}

func TestSymbolTypeNames(t *testing.T) {
	const src = `import std.errors;
class index { int x; }
class P { int value; }
Result<P> wrap<P>(P x) { return success(x); }
void main(){int[] a={1};println(a[0]);println(wrap(42).ok);}`
	s := checkedSymbols(t, src)
	for _, edge := range s.Dependencies() {
		if edge.To == (SymbolID{"main", "index"}) || edge.To == (SymbolID{"main", "P"}) {
			t.Errorf("spurious layout dependency %+v", edge)
		}
	}
	if !slices.Contains(s.Dependencies(), SymbolDependency{SymbolID{"main", "wrap"}, SymbolID{"std.errors", "Result"}, symbolLayout}) {
		t.Fatal("lost the generic return pattern")
	}
}

func TestSymbolContext(t *testing.T) {
	ctx, r := DefaultBuildContext(), DefaultGlobalResources()
	p, s := symbolFixture(t, symbolSource, ctx, r)
	ctx.GOARCH += "-modified"
	if _, err := BuildSymbolSnapshot(p, ctx, r); err == nil {
		t.Fatal("accepted stale context")
	}
	_, other := symbolFixture(t, symbolSource, ctx, r)
	if plan := DiffSymbols(s, other); len(plan.Changed) != len(s.symbols) {
		t.Fatalf("context change: %+v", plan)
	}
}
