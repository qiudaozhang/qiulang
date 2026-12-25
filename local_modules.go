package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// A local module ID is rooted at the entry directory, independent of the
// importer. Thus two branches of a diamond always name the same module.
func (p *parser) readImports(owner *moduleInfo, visit func(token, string)) {
	seen := map[string]bool{}
	for p.eat("import") {
		local := p.eat("local")
		if !local {
			p.need("std")
		}
		p.need(".")
		n := p.name()
		id := "std." + n.text
		if local {
			parts := []string{"local", n.text}
			for p.eat(".") {
				parts = append(parts, p.name().text)
			}
			id = strings.Join(parts, ".")
		}
		p.need(";")
		if seen[id] {
			n.fail("重复导入 %s", id)
		}
		seen[id] = true
		visit(n, id)
		p.modules.addDependency(owner.ID, id, moduleImport)
	}
}

// Qualify underscore names consistently in every user file of a multi-file
// program, including main. The hex component cannot contain the '_' delimiter.
// Keep names valid in C as well as in the IR (including locals and fields).
func qualifyPrivate(m *moduleInfo, ts []token) {
	m.PrivatePrefix = fmt.Sprintf("_local%x", m.ID)
	for i, t := range ts {
		if strings.HasPrefix(t.text, "_") {
			ts[i].text = m.PrivatePrefix + t.text
		}
	}
}

func (p *parser) loadImports(loadStd func(token, string), pending map[*moduleInfo][]token) bool {
	main := p.modules.Module("main")
	root := filepath.Dir(main.Path)
	multi := false
	active := map[string]bool{}
	var stack []string
	var visit func(token, string)
	visit = func(n token, id string) {
		if name, ok := strings.CutPrefix(id, "std."); ok {
			loadStd(n, name)
			return
		}
		if active[id] {
			n.fail("模块依赖环: %s", strings.Join(append(stack, id), " -> "))
		}
		if p.modules.Module(id) != nil {
			return
		}
		multi = true
		rel := strings.ReplaceAll(strings.TrimPrefix(id, "local."), ".", "/") + ".qiu"
		path := filepath.Join(root, filepath.FromSlash(rel))
		if path == filepath.Clean(main.Path) {
			n.fail("不能导入入口文件 %s", path)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			n.fail("读取模块 %s 失败: %v", id, err)
		}
		m := p.modules.add(&moduleInfo{ID: id, Kind: moduleUser, Path: path, Source: string(data)})
		q := &parser{ts: lex(path, m.Source), modules: p.modules}
		active[id] = true
		stack = append(stack, id)
		q.readImports(m, visit)
		stack = stack[:len(stack)-1]
		delete(active, id)
		body := q.ts[q.i:]
		qualifyPrivate(m, body)
		pending[m] = body
	}
	p.readImports(main, visit)
	if multi {
		qualifyPrivate(main, p.ts[p.i:])
	}
	return multi
}
