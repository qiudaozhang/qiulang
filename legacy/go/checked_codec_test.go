package main

import (
	"bytes"
	"encoding/binary"
	"slices"
	"strings"
	"testing"
)

func checkedCodecBase(t *testing.T, path, src string) (*CheckedProgram, []byte) {
	t.Helper()
	p, err := CheckProgram(path, src, DefaultBuildContext(), DefaultGlobalResources())
	if err != nil {
		t.Fatal(err)
	}
	data, err := p.Encode()
	if err != nil {
		t.Fatal(err)
	}
	return p, data
}

func checkedExpectRestoreError(t *testing.T, name string, data []byte, path, src string, context BuildContext, resources GlobalResources, want string) {
	t.Helper()
	p, err := RestoreCheckedProgram(data, path, src, context, resources)
	if err == nil {
		t.Fatalf("%s: restore unexpectedly succeeded:\n%s", name, func() string {
			ir, _ := p.IR()
			return ir
		}())
	}
	if p != nil {
		t.Fatalf("%s: failed restore returned non-nil program", name)
	}
	if want != "" && !strings.Contains(err.Error(), want) {
		t.Fatalf("%s: error %q does not contain %q", name, err, want)
	}
}

func TestCheckedCodecKeyMismatch(t *testing.T) {
	path := "k13.qiu"
	src := `void main() { println(42); }`
	_, data := checkedCodecBase(t, path, src)

	base, err := RestoreCheckedProgram(data, path, src, DefaultBuildContext(), DefaultGlobalResources())
	if err != nil {
		t.Fatalf("baseline restore failed: %v", err)
	}
	baseIR, _ := base.IR()
	baseC, _ := base.C()

	checkedExpectRestoreError(t, "changed source", data, path, `void main() { println(43); }`, DefaultBuildContext(), DefaultGlobalResources(), "检查键")
	checkedExpectRestoreError(t, "changed path", data, "other/k13.qiu", src, DefaultBuildContext(), DefaultGlobalResources(), "检查键")

	ctx := DefaultBuildContext()
	ctx.KeyFormatVersion += "-modified"
	checkedExpectRestoreError(t, "format version", data, path, src, ctx, DefaultGlobalResources(), "检查键")
	ctx = DefaultBuildContext()
	ctx.CompilerVersion += "-modified"
	checkedExpectRestoreError(t, "compiler version", data, path, src, ctx, DefaultGlobalResources(), "检查键")
	ctx = DefaultBuildContext()
	ctx.GOOS += "-modified"
	checkedExpectRestoreError(t, "GOOS", data, path, src, ctx, DefaultGlobalResources(), "检查键")
	ctx = DefaultBuildContext()
	ctx.GOARCH += "-modified"
	checkedExpectRestoreError(t, "GOARCH", data, path, src, ctx, DefaultGlobalResources(), "检查键")
	ctx = DefaultBuildContext()
	ctx.FrontendOptions = map[string]string{"future": "v2"}
	checkedExpectRestoreError(t, "frontend option", data, path, src, ctx, DefaultGlobalResources(), "检查键")

	res := DefaultGlobalResources()
	res.Runtime[0].Content += "\n// changed"
	checkedExpectRestoreError(t, "global resources", data, path, src, DefaultBuildContext(), res, "检查键")

	backendCtx := DefaultBuildContext()
	backendCtx.BackendOptions = map[string]string{"release": "true"}
	restored, err := RestoreCheckedProgram(data, path, src, backendCtx, DefaultGlobalResources())
	if err != nil {
		t.Fatalf("backend-only option change rejected: %v", err)
	}
	ir, err := restored.IR()
	if err != nil {
		t.Fatal(err)
	}
	c, err := restored.C()
	if err != nil {
		t.Fatal(err)
	}
	if ir != baseIR || c != baseC {
		t.Fatal("backend-only option change altered output")
	}
	again, err := restored.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(again, data) {
		t.Fatal("backend-only restore changed encoding")
	}
}

func TestCheckedCodecEnvelopeErrors(t *testing.T) {
	path := "envelope.qiu"
	src := `int unused() { return 7; }
void main() { println(42); }`
	_, data := checkedCodecBase(t, path, src)

	versionOffset := bytes.Index(data, []byte(CheckedProgramFormatVersion))
	if versionOffset < 0 {
		t.Fatal("format version not found in encoded data")
	}
	badVersion := append([]byte(nil), data...)
	badVersion[versionOffset+len(CheckedProgramFormatVersion)-1] = '2'
	checkedExpectRestoreError(t, "format version mismatch", badVersion, path, src, DefaultBuildContext(), DefaultGlobalResources(), "版本")

	cuts := map[int]bool{0: true, 1: true, 4: true, 8: true, versionOffset: true, versionOffset + len(CheckedProgramFormatVersion): true, len(data) - 1: true}
	step := len(data) / 24
	if step < 1 {
		step = 1
	}
	for i := 0; i < len(data); i += step {
		cuts[i] = true
	}
	for cut := range cuts {
		if cut >= len(data) {
			continue
		}
		p, err := RestoreCheckedProgram(data[:cut], path, src, DefaultBuildContext(), DefaultGlobalResources())
		if err == nil || p != nil {
			t.Fatalf("truncated length %d was accepted", cut)
		}
	}

	// Corrupt a byte strictly inside the payload while leaving the header intact.
	prefix := 8 + len(CheckedProgramFormatVersion) + 32 + 8
	payloadLen := int(binary.BigEndian.Uint64(data[8+len(CheckedProgramFormatVersion)+32 : prefix]))
	if payloadLen <= 2 {
		t.Fatalf("unexpected payload length %d", payloadLen)
	}
	corrupt := append([]byte(nil), data...)
	corrupt[prefix+payloadLen/2] ^= 0x40
	checkedExpectRestoreError(t, "payload corruption", corrupt, path, src, DefaultBuildContext(), DefaultGlobalResources(), "内容校验")

	trailing := append(append([]byte(nil), data...), 0, 1, 2)
	checkedExpectRestoreError(t, "trailing bytes", trailing, path, src, DefaultBuildContext(), DefaultGlobalResources(), "尾随")
}

func TestCheckedCodecSemanticErrors(t *testing.T) {
	path := "semantic.qiu"
	src := `import std.errors;
import std.time;
class Inner { int x; }
class Outer { Inner inner; }
int unused() { return 7; }
void main() { println(42); }`
	_, data := checkedCodecBase(t, path, src)

	baseline := checkedTestRestore(t, data, path, src)
	if baseline.funcs["now"] == nil || baseline.funcs["now"].category != declCategoryNative {
		t.Fatal("test baseline lacks native declaration now")
	}

	fresh := func(t *testing.T) *CheckedProgram {
		t.Helper()
		return checkedTestRestore(t, data, path, src)
	}
	checkMutated := func(t *testing.T, p *CheckedProgram, want string) {
		t.Helper()
		mutated, err := p.Encode()
		if err != nil {
			t.Fatalf("encoding mutated program failed: %v", err)
		}
		checkedExpectRestoreError(t, t.Name(), mutated, path, src, DefaultBuildContext(), DefaultGlobalResources(), want)
	}

	t.Run("duplicate declaration order", func(t *testing.T) {
		p := fresh(t)
		p.order = append(p.order, p.order[0])
		checkMutated(t, p, "重复")
	})
	t.Run("duplicate prototype order", func(t *testing.T) {
		p := fresh(t)
		p.declared = append(p.declared, p.declared[0])
		checkMutated(t, p, "重复")
	})
	t.Run("duplicate function body", func(t *testing.T) {
		p := fresh(t)
		p.irList = append(p.irList, p.irList[0])
		checkMutated(t, p, "重复")
	})
	t.Run("duplicate class index", func(t *testing.T) {
		p := fresh(t)
		p.classes["OuterAlias"] = p.classes["Outer"]
		checkMutated(t, p, "类型索引")
	})
	t.Run("mismatched function index", func(t *testing.T) {
		p := fresh(t)
		p.funcs["ghost"] = p.funcs["unused"]
		checkMutated(t, p, "函数索引")
	})
	t.Run("unknown callee", func(t *testing.T) {
		p := fresh(t)
		f := p.irs["main"]
		pos := p.funcs["main"].name.pos
		if len(f.code) > 0 {
			pos = f.code[0].pos
		}
		f.code = append(f.code, instruction{pos: pos, op: "call", typ: "void", callee: "missing"})
		checkMutated(t, p, "未知函数")
	})
	t.Run("unknown type", func(t *testing.T) {
		p := fresh(t)
		p.classes["Inner"].fields[0].typ.text = "Missing"
		checkMutated(t, p, "未知类型")
	})
	t.Run("unknown module", func(t *testing.T) {
		p := fresh(t)
		p.modules.Module("std.errors").ID = "std.ghost"
		checkMutated(t, p, "模块")
	})
	t.Run("wrong module ownership", func(t *testing.T) {
		p := fresh(t)
		d := p.funcs["unused"]
		from := p.modules.Module("main")
		to := p.modules.Module("std.errors")
		next := from.Decls[:0]
		for _, x := range from.Decls {
			if x != d {
				next = append(next, x)
			}
		}
		from.Decls = next
		to.Decls = append(to.Decls, d)
		p.modules.decls[d] = to
		checkMutated(t, p, "不属于模块")
	})
	t.Run("missing type definition", func(t *testing.T) {
		p := fresh(t)
		next := p.definedOrder[:0]
		for _, name := range p.definedOrder {
			if name != "Outer" {
				next = append(next, name)
			}
		}
		p.definedOrder = next
		checkMutated(t, p, "缺少类型定义记录")
	})
	t.Run("wrong type order", func(t *testing.T) {
		p := fresh(t)
		inner := slices.Index(p.definedOrder, "Inner")
		outer := slices.Index(p.definedOrder, "Outer")
		if inner < 0 || outer < 0 {
			t.Fatalf("baseline type order missing classes: %v", p.definedOrder)
		}
		p.definedOrder[inner], p.definedOrder[outer] = p.definedOrder[outer], p.definedOrder[inner]
		checkMutated(t, p, "类型定义顺序错误")
	})
	t.Run("wrong managed attribute", func(t *testing.T) {
		p := fresh(t)
		p.managed["Inner"] = true
		checkMutated(t, p, "托管属性")
	})
	t.Run("missing function body", func(t *testing.T) {
		p := fresh(t)
		next := p.irList[:0]
		for _, f := range p.irList {
			if f.decl.name.text != "unused" {
				next = append(next, f)
			}
		}
		p.irList = next
		checkMutated(t, p, "缺少 IR 函数体")
	})
	t.Run("native declaration with body", func(t *testing.T) {
		p := fresh(t)
		p.irList = append(p.irList, &functionIR{decl: p.funcs["now"], classes: p.classes, managed: p.managed})
		checkMutated(t, p, "原生声明 now 不应带函数体")
	})
	t.Run("wrong main entry signature", func(t *testing.T) {
		p := fresh(t)
		p.funcs["main"].ret.text = "int"
		checkMutated(t, p, "入口 main 签名错误")
	})
}

func TestCheckedCodecIRVerification(t *testing.T) {
	path := "verify.qiu"
	src := `int unused() { return 7; }
void main() { println(42); }`
	_, data := checkedCodecBase(t, path, src)
	baseline := checkedTestRestore(t, data, path, src)
	if _, err := baseline.IR(); err != nil {
		t.Fatal(err)
	}

	changed := checkedTestRestore(t, data, path, src)
	var unusedFn *functionIR
	for _, f := range changed.irList {
		if f.decl.name.text == "unused" {
			unusedFn = f
			break
		}
	}
	if unusedFn == nil {
		t.Fatal("unreachable function unused missing from restored IR")
	}
	found := false
	for i := range unusedFn.code {
		x := &unusedFn.code[i]
		if x.op == "const" && len(x.args) == 1 && x.args[0] == "7" {
			x.args[0] = "07"
			found = true
		}
	}
	if !found {
		t.Fatal("did not find unreachable function constant")
	}
	mutated, err := changed.Encode()
	if err != nil {
		t.Fatal(err)
	}
	p, err := RestoreCheckedProgram(mutated, path, src, DefaultBuildContext(), DefaultGlobalResources())
	if err == nil || p != nil {
		t.Fatalf("invalid unreachable IR accepted: %v", p)
	}
	if !strings.Contains(err.Error(), "invalid IR") || !strings.Contains(err.Error(), "unused") {
		t.Fatalf("unexpected verifier error: %v", err)
	}
	// The valid baseline must remain usable and unchanged.
	if _, err := RestoreCheckedProgram(data, path, src, DefaultBuildContext(), DefaultGlobalResources()); err != nil {
		t.Fatalf("baseline became invalid: %v", err)
	}
}

func TestCheckedCodecPositiveMutation(t *testing.T) {
	path := "positive.qiu"
	src := `void main() { println(42); }`
	base, data := checkedCodecBase(t, path, src)
	baseIR, err := base.IR()
	if err != nil {
		t.Fatal(err)
	}
	baseC, err := base.C()
	if err != nil {
		t.Fatal(err)
	}

	changed := checkedTestRestore(t, data, path, src)
	var mainFn *functionIR
	for _, f := range changed.irList {
		if f.decl.name.text == "main" {
			mainFn = f
			break
		}
	}
	if mainFn == nil {
		t.Fatal("missing main IR body")
	}
	found := false
	for i := range mainFn.code {
		x := &mainFn.code[i]
		if x.op == "const" && len(x.args) == 1 && x.args[0] == "42" {
			x.args[0] = "43"
			found = true
		}
	}
	if !found {
		t.Fatal("did not find legal integer constant 42")
	}
	mutated, err := changed.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if slices.Equal(mutated, data) {
		t.Fatal("mutation did not change encoded bytes")
	}
	restored, err := RestoreCheckedProgram(mutated, path, src, DefaultBuildContext(), DefaultGlobalResources())
	if err != nil {
		t.Fatalf("valid mutated program rejected: %v", err)
	}
	ir, err := restored.IR()
	if err != nil {
		t.Fatal(err)
	}
	c, err := restored.C()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ir, "const 43") || strings.Contains(ir, "const 42") {
		t.Fatal("restored IR did not reflect changed constant")
	}
	if !strings.Contains(c, "INT64_C(43)") || strings.Contains(c, "INT64_C(42)") {
		t.Fatal("restored C did not reflect changed constant")
	}
	if ir == baseIR || c == baseC {
		t.Fatal("positive mutation output did not differ from baseline")
	}
	again, err := restored.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(again, mutated) {
		t.Fatal("re-encoding mutated result is not canonical")
	}
	// Original baseline object must remain unchanged.
	if ir, _ := base.IR(); ir != baseIR {
		t.Fatal("baseline object IR changed")
	}
	if c, _ := base.C(); c != baseC {
		t.Fatal("baseline object C changed")
	}
}

func TestCheckedCodecFailedInputs(t *testing.T) {
	cases := []struct {
		name, path, src, want string
		hasSnapshot           bool
	}{
		{
			name: "loading error",
			path: "missing.qiu",
			src:  `import std.missing; void main() {}`,
			want: "未知标准库",
		},
		{
			name: "unreachable type error",
			path: "C.qiu",
			src: `import std.errors;
int unused() { return "invalid"; }
void main() { println(42); }`,
			want:        `C.qiu:2:16: 需要 int，得到 String`,
			hasSnapshot: true,
		},
		{
			name: "illegal borrow",
			path: "borrow.qiu",
			src: `class P { int x; }
void touch(mut P a, P b) {}
void main() { P p = P(1); touch(p, p); }`,
			want:        "借用冲突",
			hasSnapshot: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			baselineErr := func() error {
				_, err := translate(tc.path, tc.src, outputC)
				return err
			}()
			if baselineErr == nil || !strings.Contains(baselineErr.Error(), tc.want) {
				t.Fatalf("baseline diagnostic = %v, want %s", baselineErr, tc.want)
			}
			p, err := CheckProgram(tc.path, tc.src, DefaultBuildContext(), DefaultGlobalResources())
			if err == nil || p != nil {
				t.Fatalf("CheckProgram returned success: p=%v err=%v", p, err)
			}
			if err.Error() != baselineErr.Error() {
				t.Fatalf("CheckProgram diagnostic changed:\nbaseline %q\nchecked  %q", baselineErr, err)
			}
			out, modules, snapshot, err := translateWithSnapshot(tc.path, tc.src, outputC, DefaultBuildContext(), DefaultGlobalResources())
			if err == nil || err.Error() != baselineErr.Error() || out != "" {
				t.Fatalf("snapshot path diagnostic/out changed: out=%q err=%v modules=%v", out, err, modules)
			}
			if tc.hasSnapshot && snapshot == nil {
				t.Fatal("expected input snapshot to remain available after later check failure")
			}
			if !tc.hasSnapshot && snapshot != nil {
				t.Fatal("unexpected snapshot for loading failure")
			}
		})
	}
}

func TestCheckedCodecRegressionUninstantiatedTemplates(t *testing.T) {
	cases := []struct{ name, path, src string }{
		{
			name: "template mut primitive parameter",
			path: "template-param.qiu",
			src: `void unused<T>(mut int x) {}
void main() {}`,
		},
		{
			name: "template map class key",
			path: "template-map.qiu",
			src: `class P { int x; }
class Unused<T> { Map<P,T> m; }
void main() {}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, data := checkedTestProgram(t, tc.path, tc.src)
			restored := checkedTestRestore(t, data, tc.path, tc.src)
			checkedAssertEquivalent(t, p, restored)
			normalIR := checkedNormalOutput(t, tc.path, tc.src, outputIR)
			normalC := checkedNormalOutput(t, tc.path, tc.src, outputC)
			ir, err := restored.IR()
			if err != nil {
				t.Fatal(err)
			}
			c, err := restored.C()
			if err != nil {
				t.Fatal(err)
			}
			if ir != normalIR || c != normalC {
				t.Fatal("uninstantiated template round trip changed output")
			}
			again, err := restored.Encode()
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(again, data) {
				t.Fatal("uninstantiated template re-encoding differs")
			}
		})
	}

	t.Run("concrete instance still rejects mut primitive", func(t *testing.T) {
		src := `void bad<T>(mut int x) {}
void main() { bad<int>(1); }`
		path := "template-concrete.qiu"
		baselineErr := func() error {
			_, err := translate(path, src, outputC)
			return err
		}()
		if baselineErr == nil || !strings.Contains(baselineErr.Error(), "mut") {
			t.Fatalf("baseline error = %v, want mut diagnostic", baselineErr)
		}
		p, err := CheckProgram(path, src, DefaultBuildContext(), DefaultGlobalResources())
		if err == nil || p != nil || err.Error() != baselineErr.Error() {
			t.Fatalf("CheckProgram = (%v, %v), want baseline %v", p, err, baselineErr)
		}
	})
}

func TestCheckedCodecRegressionModuleOwnershipCollision(t *testing.T) {
	stdBytes, err := standard.ReadFile("std/arrays.qiu")
	if err != nil {
		t.Fatal(err)
	}
	stdSrc := string(stdBytes)
	var sumPos token
	foundSum := false
	for _, tok := range lex("std/arrays.qiu", stdSrc) {
		if tok.text == "sum" {
			sumPos = tok
			foundSum = true
			break
		}
	}
	if !foundSum {
		t.Fatal("std/arrays.qiu sum token not found")
	}
	prefix := stdSrc[:sumPos.pos.Offset]
	line1Len := len(prefix) - len("int ")
	importLine := "import std.arrays;"
	if len(importLine)+1 > line1Len {
		t.Fatalf("import line too long for collision offset: %d > %d", len(importLine)+1, line1Len)
	}
	line1 := importLine + strings.Repeat(" ", line1Len-len(importLine)-1) + "\n"
	src := line1 + `int foo() { return 1; }
class G<T> { T v; }
void main() {
    G<int> g = G(1);
    println(g.v);
}`
	path := "std/arrays.qiu"
	var fooPos token
	foundFoo := false
	for _, tok := range lex(path, src) {
		if tok.text == "foo" {
			fooPos = tok
			foundFoo = true
			break
		}
	}
	if !foundFoo {
		t.Fatal("user foo token not found")
	}
	if fooPos.pos.Filename != sumPos.pos.Filename || fooPos.pos.Offset != sumPos.pos.Offset ||
		fooPos.pos.Line != sumPos.pos.Line || fooPos.pos.Column != sumPos.pos.Column {
		t.Fatalf("collision not constructed: foo=%+v sum=%+v", fooPos.pos, sumPos.pos)
	}

	p, data := checkedTestProgram(t, path, src)
	restored := checkedTestRestore(t, data, path, src)
	checkedAssertEquivalent(t, p, restored)
	if restored.modules.ModuleOf(restored.funcs["foo"]) != restored.modules.Module("main") {
		t.Fatal("legal control foo should belong to main")
	}
	if restored.modules.ModuleOf(restored.classes["G<int>"]) != restored.modules.Module("main") {
		t.Fatal("concrete generic instance should inherit main")
	}
	normalC := checkedNormalOutput(t, path, src, outputC)
	c, err := restored.C()
	if err != nil {
		t.Fatal(err)
	}
	if c != normalC {
		t.Fatal("collision legal control C differs from normal path")
	}
	runCollection(t, compileTestC(t, c), "1\n", "", -1)

	bad := checkedTestRestore(t, data, path, src)
	d := bad.funcs["foo"]
	from := bad.modules.Module("main")
	to := bad.modules.Module("std.arrays")
	next := from.Decls[:0]
	for _, x := range from.Decls {
		if x != d {
			next = append(next, x)
		}
	}
	from.Decls = next
	to.Decls = append(to.Decls, d)
	bad.modules.decls[d] = to
	mutated, err := bad.Encode()
	if err != nil {
		t.Fatalf("encoding forged ownership failed: %v", err)
	}
	checkedExpectRestoreError(t, "colliding module ownership", mutated, path, src, DefaultBuildContext(), DefaultGlobalResources(), "foo")
}

func TestCheckedCodecRegressionUninstantiatedClassInIR(t *testing.T) {
	path := "unconcrete.qiu"
	src := `class Box<T> { int x; }
void main() { println(1); }`
	p, data := checkedTestProgram(t, path, src)
	restored := checkedTestRestore(t, data, path, src)
	checkedAssertEquivalent(t, p, restored)
	if restored.classes["Box"] == nil || len(restored.classes["Box"].params) != 1 {
		t.Fatal("legal template metadata missing")
	}
	if slices.Contains(restored.definedOrder, "Box") {
		t.Fatal("uninstantiated template should not be in concrete type definition order")
	}
	c, err := restored.C()
	if err != nil {
		t.Fatal(err)
	}
	if c != checkedNormalOutput(t, path, src, outputC) {
		t.Fatal("legal control C differs from normal path")
	}

	bad := checkedTestRestore(t, data, path, src)
	var mainIR *functionIR
	for _, f := range bad.irList {
		if f.decl.name.text == "main" {
			mainIR = f
			break
		}
	}
	if mainIR == nil {
		t.Fatal("main IR missing")
	}
	constIndex := -1
	constDst := ""
	for i, x := range mainIR.code {
		if x.op == "const" && x.typ == "int" && len(x.args) == 1 && x.args[0] == "1" {
			constIndex = i
			constDst = x.dst
			break
		}
	}
	if constIndex < 0 || constDst == "" {
		t.Fatalf("did not find int constant to feed class.new: %+v", mainIR.code)
	}
	pos := mainIR.code[constIndex].pos
	ins := instruction{pos: pos, op: "class.new", dst: "tBadBox", typ: "Box", args: []string{constDst}}
	mainIR.code = append(mainIR.code, instruction{})
	copy(mainIR.code[constIndex+2:], mainIR.code[constIndex+1:])
	mainIR.code[constIndex+1] = ins
	mutated, err := bad.Encode()
	if err != nil {
		t.Fatalf("encoding invalid IR payload failed: %v", err)
	}
	checkedExpectRestoreError(t, "class.new uninstantiated template", mutated, path, src, DefaultBuildContext(), DefaultGlobalResources(), "具体")
}

func TestCheckedCodecRegressionNativeModuleConstraints(t *testing.T) {
	t.Run("legal native control", func(t *testing.T) {
		path := "native-legal.qiu"
		src := `import std.time;
void main() { println(now().ok); }`
		p, data := checkedTestProgram(t, path, src)
		restored := checkedTestRestore(t, data, path, src)
		checkedAssertEquivalent(t, p, restored)
		c, err := restored.C()
		if err != nil {
			t.Fatal(err)
		}
		if c != checkedNormalOutput(t, path, src, outputC) {
			t.Fatal("legal native restore changed C")
		}
		if !strings.Contains(c, "fn_now(") {
			t.Fatal("legal native call missing")
		}
	})

	t.Run("user module reachable native", func(t *testing.T) {
		path := "native-user.qiu"
		src := `void f() {}
void main() { f(); }`
		_, data := checkedTestProgram(t, path, src)
		bad := checkedTestRestore(t, data, path, src)
		f := bad.funcs["f"]
		f.category = declCategoryNative
		next := bad.irList[:0]
		for _, fn := range bad.irList {
			if fn.decl != f {
				next = append(next, fn)
			}
		}
		bad.irList = next
		mutated, err := bad.Encode()
		if err != nil {
			t.Fatalf("encoding forged native payload failed: %v", err)
		}
		checkedExpectRestoreError(t, "user reached native", mutated, path, src, DefaultBuildContext(), DefaultGlobalResources(), "原生声明")
	})

	t.Run("user module unreachable native", func(t *testing.T) {
		path := "native-unreachable.qiu"
		src := `void unused() {}
void main() {}`
		_, data := checkedTestProgram(t, path, src)
		bad := checkedTestRestore(t, data, path, src)
		d := bad.funcs["unused"]
		d.category = declCategoryNative
		next := bad.irList[:0]
		for _, fn := range bad.irList {
			if fn.decl != d {
				next = append(next, fn)
			}
		}
		bad.irList = next
		mutated, err := bad.Encode()
		if err != nil {
			t.Fatalf("encoding forged native payload failed: %v", err)
		}
		checkedExpectRestoreError(t, "user unreachable native", mutated, path, src, DefaultBuildContext(), DefaultGlobalResources(), "原生声明")
	})

	t.Run("standard module without native header", func(t *testing.T) {
		path := "native-no-header.qiu"
		src := `import std.arrays;
void main() {}`
		_, data := checkedTestProgram(t, path, src)
		bad := checkedTestRestore(t, data, path, src)
		d := bad.funcs["indexOf"]
		if d == nil {
			t.Fatal("std.arrays indexOf declaration missing")
		}
		d.category = declCategoryNative
		next := bad.irList[:0]
		for _, fn := range bad.irList {
			if fn.decl != d {
				next = append(next, fn)
			}
		}
		bad.irList = next
		mutated, err := bad.Encode()
		if err != nil {
			t.Fatalf("encoding forged native payload failed: %v", err)
		}
		checkedExpectRestoreError(t, "missing native header", mutated, path, src, DefaultBuildContext(), DefaultGlobalResources(), "原生头文件")
	})

	t.Run("runtime collections native", func(t *testing.T) {
		path := "native-runtime.qiu"
		src := `void main() {
    List<int> a = [1];
    println(a[0]);
}`
		_, data := checkedTestProgram(t, path, src)
		bad := checkedTestRestore(t, data, path, src)
		var d *decl
		for name, candidate := range bad.funcs {
			if strings.HasPrefix(name, "@runtime_add<") {
				d = candidate
				break
			}
		}
		if d == nil {
			t.Fatal("runtime concrete instance not found")
		}
		d.category = declCategoryNative
		next := bad.irList[:0]
		for _, fn := range bad.irList {
			if fn.decl != d {
				next = append(next, fn)
			}
		}
		bad.irList = next
		mutated, err := bad.Encode()
		if err != nil {
			t.Fatalf("encoding forged runtime native payload failed: %v", err)
		}
		checkedExpectRestoreError(t, "runtime native", mutated, path, src, DefaultBuildContext(), DefaultGlobalResources(), "原生声明")
	})
}

func TestCheckedCodecNativeSignatures(t *testing.T) {
	const path = "native-signatures.qiu"
	const imports = "import std.time; import std.files; "
	for _, tc := range []struct {
		name, function string
		change         func(*decl)
	}{
		{"return type", "now", func(d *decl) { d.ret.text = "Result<String>" }},
		{"parameter count", "@files_read", func(d *decl) { d.fields = d.fields[:2] }},
		{"array type", "@files_read", func(d *decl) { d.fields[1].typ.text = "int[]" }},
		{"array mut", "@files_read", func(d *decl) { d.fields[1].mut = false }},
		{"class mut", "@files_withFile", func(d *decl) { d.fields[3].mut = false }},
		{"parameter order", "@files_write", func(d *decl) { d.fields[0], d.fields[2] = d.fields[2], d.fields[0] }},
		{"parameter type", "@files_write", func(d *decl) { d.fields[1].typ.text = "bool" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// All four declarations must be checked even when none is reachable.
			src := imports + "void main() {}"
			_, data := checkedTestProgram(t, path, src)
			p := checkedTestRestore(t, data, path, src)
			tc.change(p.funcs[tc.function])
			bad, err := p.Encode()
			if err != nil {
				t.Fatal(err)
			}
			checkedExpectRestoreError(t, tc.name, bad, path, src, DefaultBuildContext(), DefaultGlobalResources(), "原生声明 "+tc.function+" 的签名")
		})
	}

	t.Run("missing unused declaration", func(t *testing.T) {
		const src = "import std.time; void main() {}"
		_, data := checkedTestProgram(t, path, src)
		p := checkedTestRestore(t, data, path, src)
		now := p.funcs["now"]
		remove := func(d *decl) bool { return d == now }
		p.order = slices.DeleteFunc(p.order, remove)
		p.declared = slices.DeleteFunc(p.declared, remove)
		m := p.modules.ModuleOf(now)
		m.Decls = slices.DeleteFunc(m.Decls, remove)
		delete(p.modules.decls, now)
		delete(p.funcs, "now")
		bad, err := p.Encode()
		if err != nil {
			t.Fatal(err)
		}
		checkedExpectRestoreError(t, t.Name(), bad, path, src, DefaultBuildContext(), DefaultGlobalResources(), "缺少原生声明 now")
	})

	t.Run("matching call with incorrect native result", func(t *testing.T) {
		const src = "import std.time; void main() { println(now().ok); }"
		_, data := checkedTestProgram(t, path, src)
		p := checkedTestRestore(t, data, path, src)
		// Both Result types have an ok field. The modified IR is internally
		// consistent, but its return type no longer matches the native ABI.
		p.funcs["now"].ret.text = "Result<String>"
		f := p.irs["main"]
		for i, x := range f.code {
			if x.callee == "now" {
				f.code[i].typ = "Result<String>"
			}
		}
		if err := f.verify(p.funcs); err != nil {
			t.Fatal(err)
		}
		bad, err := p.Encode()
		if err != nil {
			t.Fatal(err)
		}
		checkedExpectRestoreError(t, t.Name(), bad, path, src, DefaultBuildContext(), DefaultGlobalResources(), "原生声明 now 的签名")
	})
}

func TestCheckedCodecTemplateDefinitionOrder(t *testing.T) {
	const path = "box.qiu"
	const src = "class Box<T> { int x; } class P { int x; } void main() { Box<int> b = Box<int>(1); println(b.x); }"
	original, data := checkedTestProgram(t, path, src)
	p := checkedTestRestore(t, data, path, src)
	checkedAssertEquivalent(t, original, p)
	if !slices.Contains(p.definedOrder, "P") || !slices.Contains(p.definedOrder, "Box<int>") || slices.Contains(p.definedOrder, "Box") {
		t.Fatalf("unexpected definitions: %v", p.definedOrder)
	}
	p.definedOrder = append(p.definedOrder, "Box")
	bad, err := p.Encode()
	if err != nil {
		t.Fatal(err)
	}
	checkedExpectRestoreError(t, t.Name(), bad, path, src, DefaultBuildContext(), DefaultGlobalResources(), "未实例化泛型模板 Box")
}
