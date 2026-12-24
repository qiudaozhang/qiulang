package main

import (
	"embed"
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
			p.native += string(h) + "\n"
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

func (p *parser) nativeCode() string {
	if p.native == "" {
		return ""
	}
	return strings.NewReplacer(
		"@Text", ctype("Result<String>"),
		"@Number", ctype("Result<int>"),
	).Replace(p.native)
}
