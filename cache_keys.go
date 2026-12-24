package main

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"runtime"
	"sort"
	"strings"
)

// CacheKeyFormatVersion identifies the canonical byte encoding and the scope of
// the cache-key input model. Increment it whenever the encoding, encoded
// fields, scope or invalidation semantics change.
const CacheKeyFormatVersion = "qiu-cache-key-format-1"

// CompilerSemanticVersion is the explicit compiler compatibility version for
// checked frontend results and the embedded runtime contract. Increment it
// whenever language semantics, IR, verification rules, ABI or builtin behavior
// changes. It is deliberately not derived from Git, build time or Go's
// runtime/debug version string.
const CompilerSemanticVersion = "qiu-compiler-semantics-1"

// ModuleKey is the content digest of one module's inputs: build context,
// module self/header resources and the complete keys of its direct
// dependencies. Equal module keys do not authorize reusing checked IR,
// specialized instances, type layouts or declarations with absolute token
// indices.
type ModuleKey [sha256.Size]byte

// CheckKey is the content digest of one complete check input: build context,
// entry identity, ordered module IDs, all module keys and global resources.
type CheckKey [sha256.Size]byte

func (k ModuleKey) String() string { return hex.EncodeToString(k[:]) }
func (k CheckKey) String() string  { return hex.EncodeToString(k[:]) }

type keyDigest [sha256.Size]byte

func (d keyDigest) String() string { return hex.EncodeToString(d[:]) }

// BuildContext is the explicit, injectable build context for cache keys.
// BackendOptions only affect the future target/executable pipeline and are
// intentionally excluded from frontend module and check keys.
type BuildContext struct {
	KeyFormatVersion string
	CompilerVersion  string
	GOOS             string
	GOARCH           string
	FrontendOptions  map[string]string
	BackendOptions   map[string]string
}

// DefaultBuildContext returns the production defaults for the current host.
// Callers that need another context provide explicit fields instead of
// modifying process globals or runtime platform values.
func DefaultBuildContext() BuildContext {
	return BuildContext{
		KeyFormatVersion: CacheKeyFormatVersion,
		CompilerVersion:  CompilerSemanticVersion,
		GOOS:             runtime.GOOS,
		GOARCH:           runtime.GOARCH,
		FrontendOptions:  map[string]string{},
		BackendOptions:   map[string]string{},
	}
}

func validateBuildContext(c BuildContext) error {
	switch {
	case strings.TrimSpace(c.KeyFormatVersion) == "":
		return fmt.Errorf("缓存键上下文缺少键格式版本 KeyFormatVersion")
	case strings.TrimSpace(c.CompilerVersion) == "":
		return fmt.Errorf("缓存键上下文缺少编译器语义版本 CompilerVersion")
	case strings.TrimSpace(c.GOOS) == "":
		return fmt.Errorf("缓存键上下文缺少目标系统 GOOS")
	case strings.TrimSpace(c.GOARCH) == "":
		return fmt.Errorf("缓存键上下文缺少目标架构 GOARCH")
	}
	return nil
}

// RuntimeResource is one named embedded runtime resource included in the
// conservative global resource digest.
type RuntimeResource struct {
	Name    string
	Content string
}

// GlobalResources is an injectable copy of the global check inputs. Runtime
// contains the embedded runtime resources and Callbacks contains the complete
// native callback table, conservatively included as a whole because module
// ownership is not recorded in the pre-collection module table.
type GlobalResources struct {
	Runtime   []RuntimeResource
	Callbacks map[string][]string
}

// DefaultGlobalResources returns a deep copy of the production embedded
// resources and native callback rules. Tests may mutate the returned copy
// without changing package globals.
func DefaultGlobalResources() GlobalResources {
	rt := []RuntimeResource{
		{Name: "runtimeC", Content: runtimeC},
		{Name: "stringsC", Content: stringsC},
		{Name: "listC", Content: listC},
		{Name: "mapC", Content: mapC},
	}
	cb := make(map[string][]string, len(nativeCallbacks))
	for source, targets := range nativeCallbacks {
		cb[source] = append([]string(nil), targets...)
	}
	return GlobalResources{Runtime: rt, Callbacks: cb}
}

type canonicalEncoder struct {
	buf []byte
}

func (e *canonicalEncoder) u64(v uint64) {
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], v)
	e.buf = append(e.buf, b[:]...)
}

func (e *canonicalEncoder) count(n int) { e.u64(uint64(n)) }
func (e *canonicalEncoder) boolean(v bool) {
	if v {
		e.buf = append(e.buf, 1)
	} else {
		e.buf = append(e.buf, 0)
	}
}

func (e *canonicalEncoder) str(s string) {
	e.u64(uint64(len(s)))
	e.buf = append(e.buf, s...)
}

func (e *canonicalEncoder) digest(d keyDigest) {
	e.buf = append(e.buf, d[:]...)
}

type keyValue struct {
	Key   string
	Value string
}

type canonicalContext struct {
	formatVersion   string
	compilerVersion string
	goos            string
	goarch          string
	options         []keyValue
}

func canonicalizeContext(c BuildContext) canonicalContext {
	options := make([]keyValue, 0, len(c.FrontendOptions))
	for key, value := range c.FrontendOptions {
		options = append(options, keyValue{Key: key, Value: value})
	}
	sort.Slice(options, func(i, j int) bool {
		if options[i].Key != options[j].Key {
			return options[i].Key < options[j].Key
		}
		return options[i].Value < options[j].Value
	})
	return canonicalContext{
		formatVersion:   c.KeyFormatVersion,
		compilerVersion: c.CompilerVersion,
		goos:            c.GOOS,
		goarch:          c.GOARCH,
		options:         options,
	}
}

func (c canonicalContext) digest() keyDigest {
	e := canonicalEncoder{}
	e.str("qiu.cache.context.v1")
	e.str(c.formatVersion)
	e.str(c.compilerVersion)
	e.str(c.goos)
	e.str(c.goarch)
	e.count(len(c.options))
	for _, opt := range c.options {
		e.str(opt.Key)
		e.str(opt.Value)
	}
	return keyDigest(sha256.Sum256(e.buf))
}

type canonicalResource struct {
	name    string
	content string
}

type canonicalCallback struct {
	source  string
	targets []string
}

type canonicalResources struct {
	digest keyDigest
}

func canonicalizeResources(r GlobalResources) canonicalResources {
	runtime := make([]canonicalResource, 0, len(r.Runtime))
	for _, resource := range r.Runtime {
		runtime = append(runtime, canonicalResource{name: resource.Name, content: resource.Content})
	}
	sort.Slice(runtime, func(i, j int) bool {
		if runtime[i].name != runtime[j].name {
			return runtime[i].name < runtime[j].name
		}
		return runtime[i].content < runtime[j].content
	})

	sources := make([]string, 0, len(r.Callbacks))
	for source := range r.Callbacks {
		sources = append(sources, source)
	}
	sort.Strings(sources)
	callbacks := make([]canonicalCallback, 0, len(sources))
	for _, source := range sources {
		targets := append([]string(nil), r.Callbacks[source]...)
		sort.Strings(targets)
		unique := targets[:0]
		for _, target := range targets {
			if len(unique) == 0 || unique[len(unique)-1] != target {
				unique = append(unique, target)
			}
		}
		callbacks = append(callbacks, canonicalCallback{source: source, targets: unique})
	}

	e := canonicalEncoder{}
	e.str("qiu.cache.resources.v1")
	e.count(len(runtime))
	for _, resource := range runtime {
		e.str(resource.name)
		e.str(resource.content)
	}
	e.count(len(callbacks))
	for _, callback := range callbacks {
		e.str(callback.source)
		e.count(len(callback.targets))
		for _, target := range callback.targets {
			e.str(target)
		}
	}
	return canonicalResources{digest: keyDigest(sha256.Sum256(e.buf))}
}

func moduleSelfDigest(m *moduleInfo) keyDigest {
	e := canonicalEncoder{}
	e.str("qiu.cache.module-self.v1")
	e.str(m.ID)
	e.str(string(m.Kind))
	e.str(m.Path)
	e.str(m.PrivatePrefix)
	e.str(m.Source)
	return keyDigest(sha256.Sum256(e.buf))
}

func moduleHeaderDigest(m *moduleInfo) keyDigest {
	e := canonicalEncoder{}
	e.str("qiu.cache.module-header.v1")
	e.boolean(m.HeaderPath != "" || m.Header != "")
	e.str(m.HeaderPath)
	e.str(m.Header)
	return keyDigest(sha256.Sum256(e.buf))
}

type canonicalEdge struct {
	from      string
	to        string
	kind      moduleDependencyKind
	targetKey ModuleKey
}

type canonicalModule struct {
	selfDigest   keyDigest
	headerDigest keyDigest
	edges        []canonicalEdge
}

func canonicalEdgeLess(a, b canonicalEdge) bool {
	if a.from != b.from {
		return a.from < b.from
	}
	if a.to != b.to {
		return a.to < b.to
	}
	return a.kind < b.kind
}

func computeModuleKey(contextDigest keyDigest, m *canonicalModule) ModuleKey {
	e := canonicalEncoder{}
	e.str("qiu.cache.module-key.v1")
	e.digest(contextDigest)
	e.digest(m.selfDigest)
	e.digest(m.headerDigest)
	e.count(len(m.edges))
	for _, edge := range m.edges {
		e.str(edge.from)
		e.str(edge.to)
		e.str(string(edge.kind))
		e.digest(keyDigest(edge.targetKey))
	}
	return ModuleKey(sha256.Sum256(e.buf))
}

type snapshotEdge struct {
	from      string
	to        string
	kind      moduleDependencyKind
	targetKey ModuleKey
}

type snapshotModule struct {
	key          ModuleKey
	selfDigest   keyDigest
	headerDigest keyDigest
	edges        []snapshotEdge
}

// Snapshot is an immutable input snapshot for one module set and check. It
// owns copies of all data used for comparison; mutating the source module set,
// context options or injected resources later cannot change it.
type Snapshot struct {
	contextDigest   keyDigest
	resourcesDigest keyDigest
	checkKey        CheckKey
	order           []string
	modules         map[string]snapshotModule
}

// CheckKey returns the complete-check input key for this snapshot.
func (s *Snapshot) CheckKey() CheckKey {
	if s == nil {
		return CheckKey{}
	}
	return s.checkKey
}

// ModuleKey returns the stored module input key for id.
func (s *Snapshot) ModuleKey(id string) (ModuleKey, bool) {
	if s == nil {
		return ModuleKey{}, false
	}
	m, ok := s.modules[id]
	return m.key, ok
}

// ModuleKeys returns a copy of all module input keys.
func (s *Snapshot) ModuleKeys() map[string]ModuleKey {
	out := map[string]ModuleKey{}
	if s == nil {
		return out
	}
	for id, m := range s.modules {
		out[id] = m.key
	}
	return out
}

// OrderedModuleIDs returns the actual load order captured by the snapshot.
func (s *Snapshot) OrderedModuleIDs() []string {
	if s == nil {
		return nil
	}
	return append([]string(nil), s.order...)
}

func validModuleKind(kind moduleKind) bool {
	return kind == moduleUser || kind == moduleStandard || kind == moduleRuntime
}

func validDependencyKind(kind moduleDependencyKind) bool {
	return kind == moduleImport || kind == moduleStdSource || kind == moduleCollections || kind == moduleNative
}

// BuildSnapshot computes deterministic module input keys, the complete check
// key and the structured data needed for later invalidation plans. It uses
// only the module table and injected context/resources, never re-reading
// files, generating IR/C or creating generic instances.
func BuildSnapshot(modules *moduleSet, context BuildContext, resources GlobalResources) (*Snapshot, error) {
	if err := validateBuildContext(context); err != nil {
		return nil, err
	}
	if modules == nil {
		return nil, fmt.Errorf("缓存快照缺少模块集合")
	}

	contextCanon := canonicalizeContext(context)
	contextDigest := contextCanon.digest()
	resourcesCanon := canonicalizeResources(resources)

	ordered := modules.OrderedModules()
	byID := make(map[string]*moduleInfo, len(ordered))
	idsInOrder := make([]string, 0, len(ordered))
	for _, m := range ordered {
		if m == nil {
			return nil, fmt.Errorf("模块集合包含空模块")
		}
		if m.ID == "" {
			return nil, fmt.Errorf("模块缺少稳定 ID")
		}
		if !validModuleKind(m.Kind) {
			return nil, fmt.Errorf("模块 %s 来源类别非法: %q", m.ID, m.Kind)
		}
		if _, exists := byID[m.ID]; exists {
			return nil, fmt.Errorf("模块 ID 重复: %s", m.ID)
		}
		byID[m.ID] = m
		idsInOrder = append(idsInOrder, m.ID)
	}
	main := byID["main"]
	if main == nil {
		return nil, fmt.Errorf("缺少入口模块 main")
	}

	modulesCanon := make(map[string]*canonicalModule, len(byID))
	for id, m := range byID {
		modulesCanon[id] = &canonicalModule{
			selfDigest:   moduleSelfDigest(m),
			headerDigest: moduleHeaderDigest(m),
		}
	}

	adjacency := make(map[string][]moduleDependency, len(byID))
	seenEdges := map[moduleDependency]bool{}
	for _, dep := range modules.AllDependencies() {
		if _, ok := byID[dep.From]; !ok {
			return nil, fmt.Errorf("缺少依赖来源模块 %s（边 %s -> %s [%s]）", dep.From, dep.From, dep.To, dep.Kind)
		}
		if _, ok := byID[dep.To]; !ok {
			return nil, fmt.Errorf("缺少依赖目标模块 %s（边 %s -> %s [%s]）", dep.To, dep.From, dep.To, dep.Kind)
		}
		if !validDependencyKind(dep.Kind) {
			return nil, fmt.Errorf("模块 %s -> %s 使用未知依赖类别 %q", dep.From, dep.To, dep.Kind)
		}
		if dep.From == dep.To {
			return nil, fmt.Errorf("模块依赖环: %s -> %s", dep.From, dep.To)
		}
		if seenEdges[dep] {
			continue
		}
		seenEdges[dep] = true
		adjacency[dep.From] = append(adjacency[dep.From], dep)
	}
	for id := range adjacency {
		edges := adjacency[id]
		sort.Slice(edges, func(i, j int) bool {
			if edges[i].To != edges[j].To {
				return edges[i].To < edges[j].To
			}
			return edges[i].Kind < edges[j].Kind
		})
	}

	const (
		unvisited = 0
		visiting  = 1
		done      = 2
	)
	state := make(map[string]int, len(byID))
	keys := make(map[string]ModuleKey, len(byID))
	stack := make([]string, 0, len(byID))

	var compute func(id string) error
	compute = func(id string) error {
		switch state[id] {
		case done:
			return nil
		case visiting:
			start := 0
			for i, name := range stack {
				if name == id {
					start = i
					break
				}
			}
			cycle := append(append([]string(nil), stack[start:]...), id)
			return fmt.Errorf("模块依赖环: %s", strings.Join(cycle, " -> "))
		}
		state[id] = visiting
		stack = append(stack, id)
		cm := modulesCanon[id]
		edges := make([]canonicalEdge, 0, len(adjacency[id]))
		for _, dep := range adjacency[id] {
			if err := compute(dep.To); err != nil {
				return err
			}
			edges = append(edges, canonicalEdge{
				from:      dep.From,
				to:        dep.To,
				kind:      dep.Kind,
				targetKey: keys[dep.To],
			})
		}
		stack = stack[:len(stack)-1]
		sort.Slice(edges, func(i, j int) bool { return canonicalEdgeLess(edges[i], edges[j]) })
		cm.edges = edges
		keys[id] = computeModuleKey(contextDigest, cm)
		state[id] = done
		return nil
	}

	for _, id := range idsInOrder {
		if err := compute(id); err != nil {
			return nil, err
		}
	}

	snapshot := &Snapshot{
		contextDigest:   contextDigest,
		resourcesDigest: resourcesCanon.digest,
		order:           append([]string(nil), idsInOrder...),
		modules:         make(map[string]snapshotModule, len(idsInOrder)),
	}
	for _, id := range idsInOrder {
		cm := modulesCanon[id]
		edges := make([]snapshotEdge, len(cm.edges))
		for i, edge := range cm.edges {
			edges[i] = snapshotEdge{
				from:      edge.from,
				to:        edge.to,
				kind:      edge.kind,
				targetKey: edge.targetKey,
			}
		}
		snapshot.modules[id] = snapshotModule{
			key:          keys[id],
			selfDigest:   cm.selfDigest,
			headerDigest: cm.headerDigest,
			edges:        edges,
		}
	}

	e := canonicalEncoder{}
	e.str("qiu.cache.check-key.v1")
	e.digest(contextDigest)
	e.str("main")
	e.str(main.Path)
	e.count(len(idsInOrder))
	for _, id := range idsInOrder {
		e.str(id)
		e.digest(keyDigest(snapshot.modules[id].key))
	}
	e.digest(resourcesCanon.digest)
	snapshot.checkKey = CheckKey(sha256.Sum256(e.buf))
	return snapshot, nil
}

// translateWithSnapshot is the internal injectable-context entry point used
// by tests and future planning code. It reuses the real loader path and builds
// the snapshot after imports but before declaration collection. Loading
// failures return a nil snapshot. A later type-check failure may return the
// input snapshot together with a non-nil error and empty output; the snapshot
// only describes inputs and never represents a successful check result.
func translateWithSnapshot(path, src string, mode outputMode, context BuildContext, resources GlobalResources) (out string, modules *moduleSet, snapshot *Snapshot, err error) {
	out, modules, err = translateWithFrontendHook(path, src, mode, func(ms *moduleSet) error {
		s, e := BuildSnapshot(ms, context, resources)
		if e != nil {
			return e
		}
		snapshot = s
		return nil
	})
	return out, modules, snapshot, err
}

// ReasonKind identifies the category of an invalidation reason.
type ReasonKind string

const (
	ReasonContext              ReasonKind = "context"
	ReasonGlobalResources      ReasonKind = "global-resources"
	ReasonLoadOrder            ReasonKind = "load-order"
	ReasonColdStart            ReasonKind = "cold-start"
	ReasonModuleAdded          ReasonKind = "module-added"
	ReasonModuleRemoved        ReasonKind = "module-removed"
	ReasonModuleSelf           ReasonKind = "module-self"
	ReasonHeader               ReasonKind = "header"
	ReasonDirectDependencies   ReasonKind = "direct-dependencies"
	ReasonTransitiveDependency ReasonKind = "transitive-dependency"
)

// Reason is one structured invalidation cause. Module is empty for global
// causes. Dependency names a direct dependency target for dependency reasons;
// EdgeKind is set for direct edge-set changes.
type Reason struct {
	Kind       ReasonKind
	Module     string
	Dependency string
	EdgeKind   moduleDependencyKind
}

// Plan is the deterministic invalidation comparison between two snapshots.
// The four module groups are mutually exclusive and together contain every
// module from both snapshots. A true CheckChanged means the complete check
// input differs; it does not claim that cached results are reusable.
type Plan struct {
	Added        []string
	Removed      []string
	Changed      []string
	Unchanged    []string
	CheckChanged bool
	Reasons      []Reason
}

var reasonRank = map[ReasonKind]int{
	ReasonContext:              0,
	ReasonGlobalResources:      1,
	ReasonLoadOrder:            2,
	ReasonColdStart:            3,
	ReasonModuleAdded:          4,
	ReasonModuleRemoved:        5,
	ReasonModuleSelf:           6,
	ReasonHeader:               7,
	ReasonDirectDependencies:   8,
	ReasonTransitiveDependency: 9,
}

func sortReasons(reasons []Reason) {
	sort.Slice(reasons, func(i, j int) bool {
		a, b := reasons[i], reasons[j]
		if a.Module != b.Module {
			return a.Module < b.Module
		}
		if a.Kind != b.Kind {
			return reasonRank[a.Kind] < reasonRank[b.Kind]
		}
		if a.Dependency != b.Dependency {
			return a.Dependency < b.Dependency
		}
		return a.EdgeKind < b.EdgeKind
	})
}

type edgeIdentity struct {
	from string
	to   string
	kind moduleDependencyKind
}

func commonOrderChanged(previous, current []string) bool {
	prevSet := make(map[string]bool, len(previous))
	currSet := make(map[string]bool, len(current))
	for _, id := range previous {
		prevSet[id] = true
	}
	for _, id := range current {
		currSet[id] = true
	}
	var prevCommon, currCommon []string
	for _, id := range previous {
		if currSet[id] {
			prevCommon = append(prevCommon, id)
		}
	}
	for _, id := range current {
		if prevSet[id] {
			currCommon = append(currCommon, id)
		}
	}
	if len(prevCommon) != len(currCommon) {
		return true
	}
	for i := range prevCommon {
		if prevCommon[i] != currCommon[i] {
			return true
		}
	}
	return false
}

// DiffSnapshots compares two immutable snapshots without modifying either.
// A nil previous snapshot describes a cold start: every current module is
// added and the complete check input is invalidated.
func DiffSnapshots(previous, current *Snapshot) Plan {
	var plan Plan
	if current == nil {
		if previous == nil {
			return plan
		}
		plan.Removed = append(plan.Removed, previous.order...)
		sort.Strings(plan.Removed)
		plan.CheckChanged = true
		for _, id := range plan.Removed {
			plan.Reasons = append(plan.Reasons, Reason{Kind: ReasonModuleRemoved, Module: id})
		}
		sortReasons(plan.Reasons)
		return plan
	}
	if previous == nil {
		plan.Added = append(plan.Added, current.order...)
		sort.Strings(plan.Added)
		plan.CheckChanged = true
		plan.Reasons = append(plan.Reasons, Reason{Kind: ReasonColdStart})
		for _, id := range plan.Added {
			plan.Reasons = append(plan.Reasons, Reason{Kind: ReasonModuleAdded, Module: id})
		}
		sortReasons(plan.Reasons)
		return plan
	}

	plan.CheckChanged = previous.checkKey != current.checkKey
	if previous.contextDigest != current.contextDigest {
		plan.Reasons = append(plan.Reasons, Reason{Kind: ReasonContext})
	}
	if previous.resourcesDigest != current.resourcesDigest {
		plan.Reasons = append(plan.Reasons, Reason{Kind: ReasonGlobalResources})
	}
	if commonOrderChanged(previous.order, current.order) {
		plan.Reasons = append(plan.Reasons, Reason{Kind: ReasonLoadOrder})
	}

	ids := make([]string, 0, len(previous.modules)+len(current.modules))
	seen := make(map[string]bool, len(previous.modules)+len(current.modules))
	for id := range previous.modules {
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	for id := range current.modules {
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)

	for _, id := range ids {
		oldModule, hadOld := previous.modules[id]
		newModule, hasNew := current.modules[id]
		switch {
		case !hadOld:
			plan.Added = append(plan.Added, id)
			plan.Reasons = append(plan.Reasons, Reason{Kind: ReasonModuleAdded, Module: id})
		case !hasNew:
			plan.Removed = append(plan.Removed, id)
			plan.Reasons = append(plan.Reasons, Reason{Kind: ReasonModuleRemoved, Module: id})
		case oldModule.key != newModule.key:
			plan.Changed = append(plan.Changed, id)
			if oldModule.selfDigest != newModule.selfDigest {
				plan.Reasons = append(plan.Reasons, Reason{Kind: ReasonModuleSelf, Module: id})
			}
			if oldModule.headerDigest != newModule.headerDigest {
				plan.Reasons = append(plan.Reasons, Reason{Kind: ReasonHeader, Module: id})
			}

			oldEdges := make(map[edgeIdentity]ModuleKey, len(oldModule.edges))
			newEdges := make(map[edgeIdentity]ModuleKey, len(newModule.edges))
			for _, edge := range oldModule.edges {
				oldEdges[edgeIdentity{edge.from, edge.to, edge.kind}] = edge.targetKey
			}
			for _, edge := range newModule.edges {
				newEdges[edgeIdentity{edge.from, edge.to, edge.kind}] = edge.targetKey
			}
			for _, edge := range oldModule.edges {
				idty := edgeIdentity{edge.from, edge.to, edge.kind}
				if _, ok := newEdges[idty]; !ok {
					plan.Reasons = append(plan.Reasons, Reason{
						Kind:       ReasonDirectDependencies,
						Module:     id,
						Dependency: edge.to,
						EdgeKind:   edge.kind,
					})
				}
			}
			for _, edge := range newModule.edges {
				idty := edgeIdentity{edge.from, edge.to, edge.kind}
				if _, ok := oldEdges[idty]; !ok {
					plan.Reasons = append(plan.Reasons, Reason{
						Kind:       ReasonDirectDependencies,
						Module:     id,
						Dependency: edge.to,
						EdgeKind:   edge.kind,
					})
				}
			}
			changedTargets := map[string]bool{}
			for _, edge := range newModule.edges {
				idty := edgeIdentity{edge.from, edge.to, edge.kind}
				if oldKey, ok := oldEdges[idty]; ok && oldKey != edge.targetKey {
					changedTargets[edge.to] = true
				}
			}
			targets := make([]string, 0, len(changedTargets))
			for target := range changedTargets {
				targets = append(targets, target)
			}
			sort.Strings(targets)
			for _, target := range targets {
				plan.Reasons = append(plan.Reasons, Reason{
					Kind:       ReasonTransitiveDependency,
					Module:     id,
					Dependency: target,
				})
			}
		default:
			plan.Unchanged = append(plan.Unchanged, id)
		}
	}
	sortReasons(plan.Reasons)
	return plan
}
