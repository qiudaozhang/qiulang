package main

import (
	"fmt"
	"slices"
	"strings"
)

func buildRestoredProgram(raw *decodedCheckedPayload, env *checkedEnvironment) (*CheckedProgram, error) {
	if raw == nil || env == nil || env.modules == nil {
		return nil, fmt.Errorf("恢复缺少模块环境或载荷")
	}
	envModules := env.modules.OrderedModules()
	if len(raw.modules) != len(envModules) {
		return nil, fmt.Errorf("模块归属表数量 %d 与当前环境 %d 不一致", len(raw.modules), len(envModules))
	}
	envByID := make(map[string]*moduleInfo, len(envModules))
	for i, m := range envModules {
		if m == nil {
			return nil, fmt.Errorf("当前模块环境包含空模块")
		}
		if raw.modules[i].id != m.ID {
			return nil, fmt.Errorf("模块归属顺序错误：载荷 %s，当前 %s", raw.modules[i].id, m.ID)
		}
		envByID[m.ID] = m
	}
	if len(raw.decls) != len(raw.declModuleID) {
		return nil, fmt.Errorf("声明表与模块归属数量不一致")
	}

	owner := make(map[*decl]string, len(raw.decls))
	seenDecl := make([]bool, len(raw.decls))
	for _, rec := range raw.modules {
		m := envByID[rec.id]
		if m == nil {
			return nil, fmt.Errorf("未知模块 %s", rec.id)
		}
		if m.TokenStart < 0 || m.TokenEnd < m.TokenStart || m.TokenEnd > len(env.tokens) {
			return nil, fmt.Errorf("模块 %s 的当前 token 范围无效", m.ID)
		}
		for _, id := range rec.declID {
			if id < 0 || id >= len(raw.decls) {
				return nil, fmt.Errorf("模块 %s 引用未知声明 ID %d", rec.id, id)
			}
			if seenDecl[id] {
				return nil, fmt.Errorf("声明 ID %d 被重复归属", id)
			}
			seenDecl[id] = true
			if raw.declModuleID[id] != rec.id {
				return nil, fmt.Errorf("声明 %s 的模块归属与模块表不一致", raw.decls[id].name.text)
			}
			d := raw.decls[id]
			if d == nil {
				return nil, fmt.Errorf("声明 ID %d 为空", id)
			}
			found := false
			for i := m.TokenStart; i < m.TokenEnd; i++ {
				if env.tokens[i].pos == d.name.pos {
					found = true
					break
				}
			}
			if !found {
				return nil, fmt.Errorf("声明 %s 的位置 %s 不属于模块 %s", d.name.text, d.name.pos, rec.id)
			}
			owner[d] = rec.id
		}
	}
	for id, ok := range seenDecl {
		if !ok {
			return nil, fmt.Errorf("声明 ID %d 缺少模块归属", id)
		}
	}

	p := &CheckedProgram{
		classes:      raw.classes,
		funcs:        raw.funcs,
		instances:    raw.instances,
		managed:      raw.managed,
		definedOrder: append([]string(nil), raw.definedOrder...),
	}
	if p.classes == nil || p.funcs == nil || p.instances == nil || p.managed == nil {
		return nil, fmt.Errorf("检查结果缺少必要索引")
	}
	if len(raw.order) > 0 {
		p.order = make([]*decl, len(raw.order))
	}
	for i, id := range raw.order {
		p.order[i] = raw.decls[id]
	}
	if len(raw.declared) > 0 {
		p.declared = make([]*decl, len(raw.declared))
	}
	for i, id := range raw.declared {
		p.declared[i] = raw.decls[id]
	}

	classDecls := make(map[*decl]string, len(p.classes))
	for name, d := range p.classes {
		if name == "" || d == nil {
			return nil, fmt.Errorf("类型索引包含空项")
		}
		if d.name.text != name {
			return nil, fmt.Errorf("类型索引 %s 指向声明 %s", name, d.name.text)
		}
		if d.category != declCategoryClass {
			return nil, fmt.Errorf("类型索引 %s 不是类声明", name)
		}
		if other, dup := classDecls[d]; dup {
			return nil, fmt.Errorf("声明 %s 在类型索引中重复出现为 %s 和 %s", d.name.text, other, name)
		}
		classDecls[d] = name
	}
	funcDecls := make(map[*decl]string, len(p.funcs))
	for name, d := range p.funcs {
		if name == "" || d == nil {
			return nil, fmt.Errorf("函数索引包含空项")
		}
		if d.name.text != name {
			return nil, fmt.Errorf("函数索引 %s 指向声明 %s", name, d.name.text)
		}
		if d.category != declCategoryFunction && d.category != declCategoryNative {
			return nil, fmt.Errorf("函数索引 %s 不是可调用声明", name)
		}
		if other, dup := funcDecls[d]; dup {
			return nil, fmt.Errorf("声明 %s 在函数索引中重复出现为 %s 和 %s", d.name.text, other, name)
		}
		funcDecls[d] = name
	}
	instanceDecls := make(map[*decl]string, len(p.instances))
	for name, d := range p.instances {
		if name == "" || d == nil {
			return nil, fmt.Errorf("实例索引包含空项")
		}
		if d.name.text != name {
			return nil, fmt.Errorf("实例索引 %s 指向声明 %s", name, d.name.text)
		}
		if d.category == declCategoryClass || len(d.env) == 0 {
			return nil, fmt.Errorf("实例索引 %s 不是具体泛型函数实例", name)
		}
		if p.funcs[name] != d {
			return nil, fmt.Errorf("实例索引 %s 与函数索引不一致", name)
		}
		if other, dup := instanceDecls[d]; dup {
			return nil, fmt.Errorf("声明 %s 在实例索引中重复出现为 %s 和 %s", d.name.text, other, name)
		}
		instanceDecls[d] = name
	}

	declaredSet := make([]bool, len(raw.decls))
	declaredID := make(map[*decl]int, len(raw.declared))
	for i, id := range raw.declared {
		if declaredSet[id] {
			return nil, fmt.Errorf("声明 %s 在原型顺序中重复出现", raw.decls[id].name.text)
		}
		d := raw.decls[id]
		if d.category == declCategoryClass {
			return nil, fmt.Errorf("类声明 %s 不能出现在函数原型顺序中", d.name.text)
		}
		if len(d.params) > 0 && len(d.env) == 0 {
			return nil, fmt.Errorf("泛型模板 %s 不能出现在函数原型顺序中", d.name.text)
		}
		declaredSet[id] = true
		declaredID[d] = i
	}
	orderSet := make([]bool, len(raw.decls))
	for _, id := range raw.order {
		if orderSet[id] {
			return nil, fmt.Errorf("声明 %s 在声明顺序中重复出现", raw.decls[id].name.text)
		}
		orderSet[id] = true
	}
	irByID := make(map[int]*checkedIRRecord, len(raw.irs))
	for i := range raw.irs {
		rec := &raw.irs[i]
		id := rec.declID
		if _, exists := irByID[id]; exists {
			return nil, fmt.Errorf("声明 %s 存在重复函数体", raw.decls[id].name.text)
		}
		d := raw.decls[id]
		if d.category == declCategoryNative {
			return nil, fmt.Errorf("原生声明 %s 不应带函数体", d.name.text)
		}
		if d.category != declCategoryFunction {
			return nil, fmt.Errorf("非函数声明 %s 不应带函数体", d.name.text)
		}
		if !declaredSet[id] {
			return nil, fmt.Errorf("IR 函数 %s 不在原型顺序中", d.name.text)
		}
		irByID[id] = rec
	}

	for id, d := range raw.decls {
		if d == nil {
			return nil, fmt.Errorf("声明 ID %d 为空", id)
		}
		if err := validateCheckedDecl(d, p, owner); err != nil {
			return nil, err
		}
		if d.category == declCategoryClass {
			if classDecls[d] == "" {
				return nil, fmt.Errorf("类声明 %s 缺少类型索引", d.name.text)
			}
			if declaredSet[id] {
				return nil, fmt.Errorf("类声明 %s 不应出现在函数原型顺序中", d.name.text)
			}
			if _, ok := irByID[id]; ok {
				return nil, fmt.Errorf("类声明 %s 不应带函数体", d.name.text)
			}
			if (len(d.env) == 0) != orderSet[id] {
				return nil, fmt.Errorf("类声明 %s 的声明顺序归属错误", d.name.text)
			}
			continue
		}
		if funcDecls[d] == "" {
			return nil, fmt.Errorf("函数声明 %s 缺少函数索引", d.name.text)
		}
		isTemplate := len(d.params) > 0 && len(d.env) == 0
		if isTemplate {
			if declaredSet[id] {
				return nil, fmt.Errorf("泛型模板 %s 不应出现在原型顺序中", d.name.text)
			}
			if _, ok := irByID[id]; ok {
				return nil, fmt.Errorf("泛型模板 %s 不应带函数体", d.name.text)
			}
		} else if !declaredSet[id] {
			return nil, fmt.Errorf("函数声明 %s 缺少原型顺序", d.name.text)
		}
		if len(d.env) > 0 {
			if instanceDecls[d] != d.name.text {
				return nil, fmt.Errorf("泛型实例 %s 缺少实例索引", d.name.text)
			}
		} else if _, ok := instanceDecls[d]; ok {
			return nil, fmt.Errorf("非实例声明 %s 出现在实例索引中", d.name.text)
		}
		if (len(d.env) == 0) != orderSet[id] {
			return nil, fmt.Errorf("函数声明 %s 的声明顺序归属错误", d.name.text)
		}
		if isTemplate {
			continue
		}
		if d.category == declCategoryNative {
			if _, ok := irByID[id]; ok {
				return nil, fmt.Errorf("原生声明 %s 不应带函数体", d.name.text)
			}
			continue
		}
		if _, ok := irByID[id]; !ok {
			return nil, fmt.Errorf("函数 %s 缺少 IR 函数体", d.name.text)
		}
	}

	if err := validateCheckedTypes(p); err != nil {
		return nil, err
	}
	main := p.funcs["main"]
	if main == nil {
		return nil, fmt.Errorf("检查结果缺少入口 main")
	}
	if main.category != declCategoryFunction || main.ret.text != "void" || len(main.fields) != 0 || len(main.params) != 0 || len(main.env) != 0 {
		return nil, fmt.Errorf("检查结果入口 main 签名错误")
	}
	if owner[main] != "main" {
		return nil, fmt.Errorf("入口 main 归属模块错误: %s", owner[main])
	}

	for i := range raw.irs {
		d := raw.decls[raw.irs[i].declID]
		for _, x := range raw.irs[i].code {
			switch x.op {
			case "call":
				if x.callee == "" || p.funcs[x.callee] == nil {
					return nil, fmt.Errorf("IR 函数 %s 调用未知函数 %q", d.name.text, x.callee)
				}
			case "class.new":
				if p.classes[x.typ] == nil {
					return nil, fmt.Errorf("IR 函数 %s 构造未知类 %q", d.name.text, x.typ)
				}
			}
		}
	}
	p.irList = make([]*functionIR, 0, len(raw.irs))
	p.irs = make(map[string]*functionIR, len(raw.irs))
	for i := range raw.irs {
		rec := &raw.irs[i]
		d := raw.decls[rec.declID]
		f := &functionIR{decl: d, classes: p.classes, managed: p.managed, code: rec.code}
		if _, dup := p.irs[d.name.text]; dup {
			return nil, fmt.Errorf("函数查找表重复 %s", d.name.text)
		}
		p.irs[d.name.text] = f
		p.irList = append(p.irList, f)
	}

	modules := cloneModuleEnvironment(env.modules)
	p.modules = modules
	for _, rec := range raw.modules {
		m := modules.Module(rec.id)
		if m == nil {
			return nil, fmt.Errorf("恢复模块 %s 失败", rec.id)
		}
		for _, id := range rec.declID {
			modules.recordDecl(raw.decls[id], m)
		}
	}

	for _, f := range p.irList {
		if err := f.verify(p.funcs); err != nil {
			return nil, fmt.Errorf("恢复 IR 验证失败: %w", err)
		}
	}
	if _, err := reachableIR("main", p.funcs, p.irs, nativeCallbacks); err != nil {
		return nil, err
	}
	return p, nil
}

func validateCheckedDecl(d *decl, p *CheckedProgram, owner map[*decl]string) error {
	if d.name.text == "" {
		return fmt.Errorf("声明缺少名称")
	}
	params := make(map[string]bool, len(d.params))
	for _, param := range d.params {
		if param == "" || params[param] {
			return fmt.Errorf("声明 %s 的模板参数无效或重复: %q", d.name.text, param)
		}
		params[param] = true
	}
	fieldNames := make(map[string]bool, len(d.fields))
	for _, b := range d.fields {
		if b.typ.text == "" || b.name.text == "" {
			return fmt.Errorf("声明 %s 包含空字段名或类型", d.name.text)
		}
		if fieldNames[b.name.text] {
			return fmt.Errorf("声明 %s 字段 %s 重复", d.name.text, b.name.text)
		}
		fieldNames[b.name.text] = true
	}
	isTemplate := len(d.params) > 0 && len(d.env) == 0
	concrete := len(d.env) > 0
	if concrete {
		if len(d.params) == 0 || len(d.env) != len(d.params) {
			return fmt.Errorf("声明 %s 的具体替换环境与模板参数不匹配", d.name.text)
		}
		for _, param := range d.params {
			if val, ok := d.env[param]; !ok || val == "" {
				return fmt.Errorf("声明 %s 缺少模板参数 %s 的具体替换", d.name.text, param)
			}
		}
	} else if len(d.params) > 0 && !isTemplate {
		return fmt.Errorf("声明 %s 的替换环境为空", d.name.text)
	}
	if (isTemplate || !concrete) && strings.Contains(d.name.text, "<") {
		return fmt.Errorf("非具体实例声明 %s 不应包含泛型实参", d.name.text)
	}

	switch d.category {
	case declCategoryClass:
		if d.ret.text != "" {
			return fmt.Errorf("类声明 %s 不应有返回类型", d.name.text)
		}
		if len(d.fields) == 0 {
			return fmt.Errorf("类声明 %s 缺少字段", d.name.text)
		}
		for _, b := range d.fields {
			if b.mut {
				return fmt.Errorf("类声明 %s 的字段 %s 不应为 mut", d.name.text, b.name.text)
			}
		}
	case declCategoryFunction, declCategoryNative:
		if d.ret.text == "" {
			return fmt.Errorf("函数声明 %s 缺少返回类型", d.name.text)
		}
		for _, b := range d.fields {
			if b.mut && primitive(b.typ.text) {
				return fmt.Errorf("函数声明 %s 的 mut 用于基本类型字段 %s", d.name.text, b.name.text)
			}
		}
	default:
		return fmt.Errorf("声明 %s 类别非法", d.name.text)
	}

	var template *decl
	if concrete {
		base, args := splitType(d.name.text)
		if base == "" || len(args) == 0 || joinType(base, args) != d.name.text {
			return fmt.Errorf("具体实例 %s 的名称非法", d.name.text)
		}
		if d.category == declCategoryClass {
			template = p.classes[base]
		} else {
			template = p.funcs[base]
		}
		if template == nil || template == d || template.category != d.category || len(template.env) != 0 || len(template.params) == 0 {
			return fmt.Errorf("具体实例 %s 缺少对应模板", d.name.text)
		}
		if owner[template] != owner[d] {
			return fmt.Errorf("具体实例 %s 未继承定义模块", d.name.text)
		}
		if !slices.Equal(template.params, d.params) {
			return fmt.Errorf("具体实例 %s 的模板参数与定义不一致", d.name.text)
		}
		values := make([]string, len(template.params))
		for i, param := range template.params {
			values[i] = d.env[param]
		}
		if joinType(base, values) != d.name.text {
			return fmt.Errorf("具体实例 %s 与替换环境不一致", d.name.text)
		}
		if d.category != declCategoryClass && d.ret.text != substitute(template.ret.text, d.env) {
			return fmt.Errorf("具体实例 %s 的返回类型替换错误", d.name.text)
		}
		if len(d.fields) != len(template.fields) {
			return fmt.Errorf("具体实例 %s 的字段数量与模板不一致", d.name.text)
		}
		for i, b := range d.fields {
			tb := template.fields[i]
			if b.name.text != tb.name.text || b.mut != tb.mut || b.typ.text != substitute(tb.typ.text, d.env) {
				return fmt.Errorf("具体实例 %s 的字段 %s 替换错误", d.name.text, b.name.text)
			}
		}
	}

	var templateParams map[string]bool
	if isTemplate {
		templateParams = params
	}
	if d.category != declCategoryClass && d.ret.text != "void" {
		if err := validateTypePattern(d.ret.text, templateParams, p.classes); err != nil {
			return fmt.Errorf("声明 %s 返回类型无效: %w", d.name.text, err)
		}
	}
	for _, b := range d.fields {
		if err := validateTypePattern(b.typ.text, templateParams, p.classes); err != nil {
			return fmt.Errorf("声明 %s 字段 %s 类型无效: %w", d.name.text, b.name.text, err)
		}
	}
	for _, val := range d.env {
		if err := validateTypePattern(val, nil, p.classes); err != nil {
			return fmt.Errorf("声明 %s 的替换类型无效: %w", d.name.text, err)
		}
	}
	return nil
}

func validateTypePattern(t string, params map[string]bool, classes map[string]*decl) error {
	if t == "" {
		return fmt.Errorf("空类型名")
	}
	if params[t] {
		return nil
	}
	if primitive(t) || arrayType(t) {
		return nil
	}
	base, args := splitType(t)
	if base == "" || strings.Contains(base, "<") || joinType(base, args) != t {
		return fmt.Errorf("无效类型名 %q", t)
	}
	if len(args) == 0 {
		if c := classes[base]; c != nil && len(c.params) == 0 {
			return nil
		}
		return fmt.Errorf("未知类型 %s", t)
	}
	switch base {
	case "List":
		if len(args) != 1 {
			return fmt.Errorf("List 类型参数数量错误")
		}
		return validateTypePattern(args[0], params, classes)
	case "Map":
		if len(args) != 2 {
			return fmt.Errorf("Map 类型参数数量错误")
		}
		if !primitive(args[0]) && !params[args[0]] {
			return fmt.Errorf("Map 键类型无效 %s", args[0])
		}
		if err := validateTypePattern(args[0], params, classes); err != nil {
			return err
		}
		return validateTypePattern(args[1], params, classes)
	default:
		c := classes[base]
		if c == nil {
			return fmt.Errorf("未知类型 %s", t)
		}
		if len(c.params) != len(args) {
			return fmt.Errorf("类型 %s 参数数量错误", t)
		}
		for _, arg := range args {
			if err := validateTypePattern(arg, params, classes); err != nil {
				return err
			}
		}
		return nil
	}
}

func validateCheckedTypes(p *CheckedProgram) error {
	if !p.managed["String"] {
		return fmt.Errorf("托管属性缺少 String")
	}
	definedIndex := make(map[string]int, len(p.definedOrder))
	for i, name := range p.definedOrder {
		if name == "" {
			return fmt.Errorf("类型定义顺序包含空名称")
		}
		if _, dup := definedIndex[name]; dup {
			return fmt.Errorf("类型定义顺序重复 %s", name)
		}
		definedIndex[name] = i
	}
	for name, v := range p.managed {
		if !v {
			return fmt.Errorf("类型 %s 的托管属性出现 false 项", name)
		}
		if name == "String" {
			continue
		}
		if _, ok := definedIndex[name]; !ok {
			return fmt.Errorf("托管属性引用未定义类型 %s", name)
		}
	}
	for name, d := range p.classes {
		if container(name) {
			return fmt.Errorf("类索引包含容器类型 %s", name)
		}
		if _, ok := definedIndex[name]; ok {
			continue
		}
		if len(d.params) == 0 || len(d.env) != 0 {
			return fmt.Errorf("类 %s 缺少类型定义记录", name)
		}
	}
	for i, name := range p.definedOrder {
		if container(name) {
			if err := validateTypePattern(name, nil, p.classes); err != nil {
				return fmt.Errorf("容器类型 %s 无效: %w", name, err)
			}
			if !p.managed[name] {
				return fmt.Errorf("容器类型 %s 应为托管类型", name)
			}
			_, args := splitType(name)
			for _, arg := range args {
				if err := validateTypeDependency(arg, i, definedIndex); err != nil {
					return err
				}
			}
			continue
		}
		d := p.classes[name]
		if d == nil || d.category != declCategoryClass {
			return fmt.Errorf("类型定义 %s 缺少类声明", name)
		}
		expectedManaged := false
		for _, b := range d.fields {
			if p.managed[b.typ.text] {
				expectedManaged = true
			}
			if err := validateTypeDependency(b.typ.text, i, definedIndex); err != nil {
				return err
			}
		}
		if p.managed[name] != expectedManaged {
			return fmt.Errorf("类 %s 的托管属性与字段不一致", name)
		}
	}
	return nil
}

func validateTypeDependency(t string, index int, definedIndex map[string]int) error {
	if primitive(t) || arrayType(t) {
		return nil
	}
	j, ok := definedIndex[t]
	if !ok {
		return fmt.Errorf("类型依赖 %s 缺少定义", t)
	}
	if j >= index {
		return fmt.Errorf("类型定义顺序错误：%s 必须先于依赖它的类型定义", t)
	}
	return nil
}
