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
	seen, loaded := map[string]bool{}, map[string]bool{}
	p.nativeModules = map[string]string{}
	var modules []token
	load := func(n token, name string) {
		if loaded[name] {
			return
		}
		loaded[name] = true
		path := "std/" + name + ".qiu"
		src, err := standard.ReadFile(path)
		if err != nil {
			n.fail("未知标准库 std.%s", name)
		}
		modules = append(modules, embeddedTokens(path, name, string(src))...)
		if h, err := standard.ReadFile("std/" + name + ".h"); err == nil {
			p.nativeOrder = append(p.nativeOrder, name)
			p.nativeModules[name] = string(h) + "\n"
		}
	}
	for p.eat("import") {
		p.need("std")
		p.need(".")
		n := p.name()
		p.need(";")
		if seen[n.text] {
			n.fail("重复导入 std.%s", n.text)
		}
		seen[n.text] = true
		switch n.text {
		case "strings", "files", "json", "time", "math":
			load(n, "errors")
		}
		load(n, n.text)
	}
	// Storage methods are unspellable outside the embedded runtime module.
	if usesCollections(p.ts) || usesCollections(modules) {
		modules = append(modules, collectionTokens()...)
	}
	p.libraryStart = len(p.ts) - 1
	if len(modules) > 0 {
		eof := p.ts[p.libraryStart]
		p.ts = append(p.ts[:p.libraryStart], modules...)
		p.ts = append(p.ts, eof)
	}
}

// nativeCallbacks records synchronous C-to-Qiu calls that are invisible in IR.
var nativeCallbacks = map[string][]string{
	"@files_withFile": {"@files_transfer"},
}

// Native C modules that must be emitted when a reachable native function from
// another module needs that module's declarations or macros.
var nativeModuleDeps = map[string][]string{
	"time": {"errors"},
}

func (p *parser) nativeCode(reachable map[string]bool) (string, error) {
	needed := map[string]bool{}
	if reachable == nil {
		for _, name := range p.nativeOrder {
			needed[name] = true
		}
	} else {
		for _, d := range p.declared {
			if d.start != nativeBody || !reachable[d.name.text] {
				continue
			}
			module := nativeModule(d)
			if _, ok := p.nativeModules[module]; !ok {
				return "", fmt.Errorf("可达性错误：原生函数 %s 缺少模块 %s 的实现", d.name.text, module)
			}
			needed[module] = true
		}
		var work []string
		for _, name := range p.nativeOrder {
			if needed[name] {
				work = append(work, name)
			}
		}
		for i := 0; i < len(work); i++ {
			for _, dep := range nativeModuleDeps[work[i]] {
				if needed[dep] {
					continue
				}
				if _, ok := p.nativeModules[dep]; !ok {
					return "", fmt.Errorf("可达性错误：原生模块 %s 缺少依赖模块 %s 的实现", work[i], dep)
				}
				needed[dep] = true
				work = append(work, dep)
			}
		}
	}
	var out strings.Builder
	for _, name := range p.nativeOrder {
		if needed[name] {
			out.WriteString(p.nativeModules[name])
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

// Embedded native declarations and implementations live in std/<module>.qiu.
func nativeModule(d *decl) string {
	name := d.name.pos.Filename
	if i := strings.LastIndexAny(name, "/\\"); i >= 0 {
		name = name[i+1:]
	}
	return strings.TrimSuffix(name, ".qiu")
}
