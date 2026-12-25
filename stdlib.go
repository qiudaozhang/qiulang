package main

import (
	"embed"
	"fmt"
	"strings"
	"sync"
)

//go:embed std/*.qiu std/*.h
var standard embed.FS

//go:embed runtime/collections.qiu
var collectionSource string

// Leading underscores in embedded code are private to the owning module.
// The internal name cannot be spelled by a source identifier.
func embeddedTokens(path, name, src string) []token {
	ts := lex(path, src)
	for i := range ts {
		if strings.HasPrefix(ts[i].text, "_") {
			ts[i].text = "@" + name + ts[i].text
		}
	}
	return ts[:len(ts)-1]
}

var collectionTokens = sync.OnceValue(func() []token {
	return embeddedTokens("runtime/collections.qiu", "runtime", collectionSource)
})

func usesCollections(ts []token) bool {
	for _, t := range ts {
		if t.text == "List" || t.text == "Map" {
			return true
		}
	}
	return false
}

// Only declarations in embedded modules may refer to native implementations.
func (p *parser) imports() {
	p.ensureMainModule()
	loaded := map[string]bool{}

	pending := make(map[*moduleInfo][]token)
	var load func(token, string)
	load = func(n token, name string) {
		if loaded[name] {
			return
		}
		loaded[name] = true
		path := "std/" + name + ".qiu"
		src, err := standard.ReadFile(path)
		if err != nil {
			n.fail("未知标准库 std.%s", name)
		}
		for _, dep := range standardSourceDeps[name] {
			load(n, dep)
			p.modules.addDependency("std."+name, "std."+dep, moduleStdSource)
		}
		toks := embeddedTokens(path, name, string(src))
		m := &moduleInfo{
			ID:            "std." + name,
			Kind:          moduleStandard,
			Path:          path,
			Source:        string(src),
			PrivatePrefix: "@" + name,
		}
		if h, err := standard.ReadFile("std/" + name + ".h"); err == nil {
			m.HeaderPath = "std/" + name + ".h"
			m.Header = string(h)
		}
		p.modules.add(m)
		if m.HeaderPath != "" {
			for _, dep := range standardNativeDeps[name] {
				p.modules.addDependency(m.ID, "std."+dep, moduleNative)
			}
		}
		pending[m] = toks
	}
	multi := p.loadImports(load, pending)
	if len(pending) == 0 && !p.mainUsesCollections() {
		return
	}
	// Retain each user EOF as a hard boundary so an unfinished declaration
	// cannot consume the first tokens of the following file.
	eof := p.ts[len(p.ts)-1]
	if !multi {
		p.ts = p.ts[:len(p.ts)-1]
	}
	for _, m := range p.modules.order[1:] {
		m.TokenStart = len(p.ts)
		p.ts = append(p.ts, pending[m]...)
		m.TokenEnd = len(p.ts)
		if m.Kind == moduleUser {
			m.TokenEnd--
		}
	}
	p.ts = append(p.ts, eof)
	var collectors []string
	for _, m := range p.modules.OrderedModules() {
		if usesCollections(p.ts[m.TokenStart:m.TokenEnd]) {
			collectors = append(collectors, m.ID)
		}
	}
	if len(collectors) == 0 {
		return
	}
	for _, id := range collectors {
		p.modules.addDependency(id, "runtime.collections", moduleCollections)
	}
	rtTokens := collectionTokens()
	rt := &moduleInfo{
		ID:            "runtime.collections",
		Kind:          moduleRuntime,
		Path:          "runtime/collections.qiu",
		Source:        collectionSource,
		PrivatePrefix: "@runtime",
	}
	p.modules.add(rt)
	rtStart := len(p.ts) - 1
	rt.TokenStart = rtStart
	rt.TokenEnd = rtStart + len(rtTokens)
	eof = p.ts[rtStart]
	p.ts = append(p.ts[:rtStart], rtTokens...)
	p.ts = append(p.ts, eof)
}

// mainUsesCollections checks the user tokens before any embedded module loads.
func (p *parser) mainUsesCollections() bool {
	m := p.modules.Module("main")
	return m != nil && usesCollections(p.ts[m.TokenStart:m.TokenEnd])
}

// nativeCallbacks records synchronous C-to-Qiu calls that are invisible in IR.
var nativeCallbacks = map[string][]string{
	"@files_withFile":  {"@files_transfer"},
	"@files_withBytes": {"@files_transferBytes"},
}

func (p *parser) nativeCode(reachable map[string]bool) (string, error) {
	return emitNativeCode(p.modules, p.declared, reachable)
}

func neededNativeModules(modules *moduleSet, declared []*decl, reachable map[string]bool) (map[string]bool, error) {
	needed := map[string]bool{}
	if reachable == nil {
		for _, m := range modules.OrderedModules() {
			if m.HeaderPath != "" {
				needed[m.ID] = true
			}
		}
	} else {
		for _, d := range declared {
			if d.start != nativeBody || !reachable[d.name.text] {
				continue
			}
			m := modules.ModuleOf(d)
			if m == nil || m.HeaderPath == "" {
				id := "?"
				if m != nil {
					id = m.ID
				}
				return nil, fmt.Errorf("可达性错误：原生函数 %s 缺少模块 %s 的实现", d.name.text, id)
			}
			needed[m.ID] = true
		}
		var work []string
		for _, m := range modules.OrderedModules() {
			if needed[m.ID] {
				work = append(work, m.ID)
			}
		}
		for i := 0; i < len(work); i++ {
			for _, dep := range modules.DirectDependencies(work[i]) {
				if dep.Kind != moduleNative {
					continue
				}
				if needed[dep.To] {
					continue
				}
				target := modules.Module(dep.To)
				if target == nil || target.HeaderPath == "" {
					return nil, fmt.Errorf("可达性错误：原生模块 %s 缺少依赖模块 %s 的实现", work[i], dep.To)
				}
				needed[dep.To] = true
				work = append(work, dep.To)
			}
		}
	}
	return needed, nil
}

// Only reference state from platform headers selected by reachability.
func cEntry(modules *moduleSet, reachable map[string]bool) string {
	start := "int main(void){"
	if modules.Module("std.args") != nil && (reachable == nil || reachable["arg"] || reachable["argCount"]) {
		start = "int main(int argc,char **argv){ if(argc>0){rt_argc=argc-1; rt_argv=argv+1;}"
	}
	status := "0"
	if modules.Module("std.diagnostics") != nil && (reachable == nil || reachable["@diagnostics_report"]) {
		status = "rt_reported_error"
	}
	return start + " fn_main(); verify_empty(); return " + status + "; }\n"
}

func emitNativeCode(modules *moduleSet, declared []*decl, reachable map[string]bool) (string, error) {
	needed, err := neededNativeModules(modules, declared, reachable)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	for _, m := range modules.OrderedModules() {
		if needed[m.ID] {
			// Each file adapter calls a distinct Qiu function. Only reference
			// callbacks that survived reachability trimming.
			if m.ID == "std.files" {
				if reachable == nil || reachable["@files_withFile"] {
					out.WriteString("#define QIU_FILE_TEXT\n")
				}
				if reachable == nil || reachable["@files_withBytes"] {
					out.WriteString("#define QIU_FILE_BYTES\n")
				}
			}
			out.WriteString(m.Header)
			out.WriteString("\n")
		}
	}
	if out.Len() == 0 {
		return "", nil
	}
	return strings.NewReplacer(
		"@Text", ctype("Result<String>"),
		"@Number", ctype("Result<int>"),
	).Replace(out.String()), nil
}
