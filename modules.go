package main

// A module is one source unit participating in a compilation. The entry is
// "main", local files are "local.<path>", standard library units are "std.<name>", and the
// embedded collection runtime is "runtime.collections". Module identity is
// independent of the source path supplied for the user input.
type moduleKind string

const (
	moduleUser     moduleKind = "user"
	moduleStandard moduleKind = "std"
	moduleRuntime  moduleKind = "runtime"
)

// Dependencies are directed from the user to the dependency. Source-loading
// dependencies and native C implementation dependencies stay separate.
type moduleDependencyKind string

const (
	moduleImport      moduleDependencyKind = "import"
	moduleStdSource   moduleDependencyKind = "std-source"
	moduleCollections moduleDependencyKind = "runtime-collections"
	moduleNative      moduleDependencyKind = "native"
)

type moduleInfo struct {
	ID            string
	Kind          moduleKind
	Path          string
	Source        string
	PrivatePrefix string
	HeaderPath    string
	Header        string
	TokenStart    int
	TokenEnd      int
	Decls         []*decl
}

type moduleDependency struct {
	From string
	To   string
	Kind moduleDependencyKind
}

// moduleSet is per-compilation state. Ordered modules follow first-load order
// and dependencies preserve insertion order with (from, to, kind) deduplication.
type moduleSet struct {
	order   []*moduleInfo
	index   map[string]*moduleInfo
	deps    []moduleDependency
	direct  map[string][]moduleDependency
	seenDep map[moduleDependency]bool
	decls   map[*decl]*moduleInfo
}

func newModuleSet() *moduleSet {
	return &moduleSet{
		index:   map[string]*moduleInfo{},
		direct:  map[string][]moduleDependency{},
		seenDep: map[moduleDependency]bool{},
		decls:   map[*decl]*moduleInfo{},
	}
}

func (s *moduleSet) add(m *moduleInfo) *moduleInfo {
	if prev := s.index[m.ID]; prev != nil {
		return prev
	}
	s.index[m.ID] = m
	s.order = append(s.order, m)
	return m
}

func (s *moduleSet) addDependency(from, to string, kind moduleDependencyKind) {
	d := moduleDependency{From: from, To: to, Kind: kind}
	if s.seenDep[d] {
		return
	}
	s.seenDep[d] = true
	s.deps = append(s.deps, d)
	s.direct[from] = append(s.direct[from], d)
}

func (s *moduleSet) recordDecl(d *decl, m *moduleInfo) {
	if s == nil || m == nil || d == nil || s.decls[d] != nil {
		return
	}
	s.decls[d] = m
	m.Decls = append(m.Decls, d)
}

// inherit records that a concrete instance belongs to its template's module.
func (s *moduleSet) inherit(instance, template *decl) {
	if s == nil || instance == nil || template == nil {
		return
	}
	if m := s.decls[template]; m != nil {
		s.recordDecl(instance, m)
	}
}

func (s *moduleSet) Module(id string) *moduleInfo { return s.index[id] }

func (s *moduleSet) OrderedModules() []*moduleInfo {
	return append([]*moduleInfo(nil), s.order...)
}

func (s *moduleSet) DirectDependencies(id string) []moduleDependency {
	return append([]moduleDependency(nil), s.direct[id]...)
}

func (s *moduleSet) AllDependencies() []moduleDependency {
	return append([]moduleDependency(nil), s.deps...)
}

func (s *moduleSet) ModuleOf(d *decl) *moduleInfo {
	if s == nil {
		return nil
	}
	return s.decls[d]
}

func (s *moduleSet) moduleAt(tokenIndex int) *moduleInfo {
	for _, m := range s.order {
		if tokenIndex >= m.TokenStart && tokenIndex < m.TokenEnd {
			return m
		}
	}
	return nil
}

func (p *parser) startModules(path, src string) {
	end := len(p.ts) - 1
	if end < 0 {
		end = 0
	}
	p.modules = newModuleSet()
	p.modules.add(&moduleInfo{ID: "main", Kind: moduleUser, Path: path, Source: src, TokenEnd: end})
}

func (p *parser) ensureMainModule() {
	if p.modules != nil {
		return
	}
	p.startModules("", "")
}

// Read-only loading rules shared by all compilations.
var standardSourceDeps = map[string][]string{
	"strings": {"errors"},
	"files":   {"errors"},
	"json":    {"errors"},
	"time":    {"errors"},
	"math":    {"errors"},
	"test":    {"args", "diagnostics"},
}

var standardNativeDeps = map[string][]string{
	"time": {"errors"},
}
