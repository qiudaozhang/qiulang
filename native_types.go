package main

import (
	"fmt"
	"sort"
)

// nativeTypes owns layout, keep/drop helper generation and type metadata for
// aggregate values in the native backend.
type nativeTypes struct {
	a        *arm64Asm
	rt       nativeRuntime
	classes  map[string]*decl
	managed  map[string]bool
	layouts  map[string]int
	classSet map[string]bool
	collSet  map[string]bool

	dropLabel    map[string]int
	keepLabel    map[string]int
	retainLabel  map[string]int
	releaseLabel map[string]int
}

func newNativeTypes(a *arm64Asm, rt nativeRuntime, funcs []*functionIR) *nativeTypes {
	t := &nativeTypes{
		a:            a,
		rt:           rt,
		classes:      map[string]*decl{},
		managed:      map[string]bool{"String": true},
		layouts:      map[string]int{},
		classSet:     map[string]bool{},
		collSet:      map[string]bool{},
		dropLabel:    map[string]int{},
		keepLabel:    map[string]int{},
		retainLabel:  map[string]int{},
		releaseLabel: map[string]int{},
	}
	for _, f := range funcs {
		for name, d := range f.classes {
			if d != nil {
				if _, ok := t.classes[name]; !ok {
					t.classes[name] = d
				}
			}
		}
		for name, v := range f.managed {
			t.managed[name] = v
		}
	}
	for _, f := range funcs {
		if f.decl == nil {
			continue
		}
		t.addType(f.decl.ret.text)
		for _, b := range f.decl.fields {
			t.addType(b.typ.text)
		}
		for _, x := range f.code {
			t.addType(x.typ)
		}
	}
	return t
}

func (t *nativeTypes) addType(typ string) {
	if typ == "" || typ == "void" {
		return
	}
	if base, args := splitType(typ); base == "List" || base == "Map" {
		if !t.managed[typ] {
			return
		}
		if t.collSet[typ] {
			return
		}
		t.collSet[typ] = true
		for _, arg := range args {
			t.addType(arg)
		}
		return
	}
	if t.classes[typ] != nil && !t.classSet[typ] {
		t.classSet[typ] = true
		for _, b := range t.classes[typ].fields {
			t.addType(b.typ.text)
		}
	}
}

func (t *nativeTypes) layout(typ string) (int, error) {
	if typ == "" || typ == "void" {
		return 0, nil
	}
	if n, ok := t.layouts[typ]; ok {
		return n, nil
	}
	var n int
	switch typ {
	case "int", "bool", "byte", "index":
		n = 8
	case "String", "byte[]":
		n = 24
	case "int[]":
		n = 16
	default:
		if container(typ) {
			n = 8
		} else if d := t.classes[typ]; d != nil {
			for _, b := range d.fields {
				sz, err := t.layout(b.typ.text)
				if err != nil {
					return 0, err
				}
				n += sz
			}
			if n == 0 {
				n = 0
			}
		} else {
			return 0, fmt.Errorf("native 未知类型 %s", typ)
		}
	}
	t.layouts[typ] = n
	return n, nil
}

func (t *nativeTypes) field(typ, field string) (int, string, bool) {
	d := t.classes[typ]
	if d == nil {
		return 0, "", false
	}
	off := 0
	for _, b := range d.fields {
		sz, err := t.layout(b.typ.text)
		if err != nil {
			return 0, "", false
		}
		if b.name.text == field {
			return off, b.typ.text, true
		}
		off += sz
	}
	return 0, "", false
}

func (t *nativeTypes) isClass(typ string) bool { return t.classes[typ] != nil }

// passIndirect reports parameters passed as a pointer to the caller's value
// storage: class values and the List/Map reference containers.
func (t *nativeTypes) passIndirect(typ string) bool {
	return t.isClass(typ) || container(typ)
}

func (t *nativeTypes) isAggregate(typ string) bool {
	return typ == "String" || typ == "int[]" || typ == "byte[]" || t.isClass(typ) || container(typ)
}

func (t *nativeTypes) needsDrop(typ string) bool {
	if typ == "String" {
		return true
	}
	if container(typ) {
		return t.managed[typ]
	}
	return t.isClass(typ) && t.managed[typ]
}

func (t *nativeTypes) tag(typ string) string {
	return fmt.Sprintf("%x", []byte(typ))
}

func (t *nativeTypes) allocLabels(typ string) {
	if t.dropLabel[typ] == 0 && (t.isClass(typ) || container(typ)) {
		t.dropLabel[typ] = t.a.newLabel()
	}
	if t.isClass(typ) {
		if t.keepLabel[typ] == 0 {
			t.keepLabel[typ] = t.a.newLabel()
		}
		if t.retainLabel[typ] == 0 {
			t.retainLabel[typ] = t.a.newLabel()
		}
		if t.releaseLabel[typ] == 0 {
			t.releaseLabel[typ] = t.a.newLabel()
		}
	}
}

func (t *nativeTypes) prepare() {
	for name := range t.classSet {
		t.allocLabels(name)
	}
	for name := range t.collSet {
		t.allocLabels(name)
	}
}

// emit generates every type helper in deterministic order before user code.
func (t *nativeTypes) emit() error {
	var classNames, collNames []string
	for name := range t.classSet {
		classNames = append(classNames, name)
	}
	for name := range t.collSet {
		collNames = append(collNames, name)
	}
	sort.Strings(classNames)
	sort.Strings(collNames)
	for _, name := range classNames {
		if err := t.emitClass(name); err != nil {
			return err
		}
	}
	for _, name := range collNames {
		if err := t.emitCollectionDrop(name); err != nil {
			return err
		}
	}
	return nil
}

func (t *nativeTypes) emitValueKeep(dst, src uint32, typ string) error {
	a := t.a
	switch {
	case !t.isAggregate(typ) || typ == "index" || typ == "byte":
		a.ldrImm(14, src, 0)
		a.strImm(14, dst, 0)
	case typ == "String":
		a.bl(t.rt.keepString)
	case typ == "int[]" || typ == "byte[]":
		sz, err := t.layout(typ)
		if err != nil {
			return err
		}
		a.copyWords(dst, src, sz)
	case container(typ):
		a.ldrImm(14, src, 0)
		skip := a.newLabel()
		a.cbz(14, skip)
		// keep pointer: retain(storage, 0)
		a.movReg(0, 14)
		a.movImm(1, 0)
		a.bl(t.rt.retain)
		a.bind(skip)
		a.ldrImm(14, src, 0)
		a.strImm(14, dst, 0)
	case t.isClass(typ):
		label := t.keepLabel[typ]
		a.bl(label)
	default:
		return fmt.Errorf("native 无法保留类型 %s", typ)
	}
	return nil
}

func (t *nativeTypes) emitValueDrop(addr uint32, typ string) error {
	if !t.needsDrop(typ) {
		return nil
	}
	switch {
	case typ == "String":
		t.a.movReg(0, addr)
		t.a.bl(t.rt.dropString)
	case container(typ):
		t.a.movReg(0, addr)
		t.a.bl(t.dropLabel[typ])
	case t.isClass(typ):
		t.a.movReg(0, addr)
		t.a.bl(t.dropLabel[typ])
	}
	return nil
}

func (t *nativeTypes) emitRetainManaged(addrReg uint32, typ string) {
	a := t.a
	d := t.classes[typ]
	for _, b := range d.fields {
		off := 0
		for _, prior := range d.fields {
			if prior.name.text == b.name.text {
				break
			}
			sz, _ := t.layout(prior.typ.text)
			off += sz
		}
		ftyp := b.typ.text
		if !t.managed[ftyp] {
			continue
		}
		switch {
		case ftyp == "String":
			a.addImmWide(0, addrReg, uint32(off))
			a.ldrImm(0, 0, 16)
			skip := a.newLabel()
			a.cbz(0, skip)
			a.movImm(1, 0)
			a.bl(t.rt.retain)
			a.bind(skip)
		case container(ftyp):
			a.addImmWide(0, addrReg, uint32(off))
			a.ldrImm(0, 0, 0)
			skip := a.newLabel()
			a.cbz(0, skip)
			a.movImm(1, 0)
			a.bl(t.rt.retain)
			a.bind(skip)
		case t.isClass(ftyp):
			a.addImmWide(0, addrReg, uint32(off))
			a.bl(t.retainLabel[ftyp])
		}
	}
}

func (t *nativeTypes) emitClass(name string) error {
	a := t.a
	size, err := t.layout(name)
	if err != nil {
		return err
	}
	d := t.classes[name]
	// keep_Class(dst, src): copy then retain managed fields in place.
	a.bind(t.keepLabel[name])
	a.copyWords(0, 1, size)
	a.b(t.retainLabel[name])

	// retain_Class(addr): retain managed fields without copying.
	a.bind(t.retainLabel[name])
	needsRetain := false
	for _, b := range d.fields {
		if t.managed[b.typ.text] {
			needsRetain = true
			break
		}
	}
	if needsRetain {
		a.subImm(regSP, regSP, 16)
		a.strImm(30, regSP, 8)
		a.strImm(19, regSP, 0)
		a.movReg(19, 0)
		t.emitRetainManaged(19, name)
		a.ldrImm(19, regSP, 0)
		a.ldrImm(30, regSP, 8)
		a.addImm(regSP, regSP, 16)
	}
	a.ret()

	// drop_Class(addr): drop managed fields.
	a.bind(t.dropLabel[name])
	needsDrop := false
	for _, b := range d.fields {
		if t.needsDrop(b.typ.text) {
			needsDrop = true
			break
		}
	}
	if needsDrop {
		a.subImm(regSP, regSP, 16)
		a.strImm(30, regSP, 8)
		a.strImm(19, regSP, 0)
		a.movReg(19, 0)
		off := 0
		for _, b := range d.fields {
			ftyp := b.typ.text
			if t.needsDrop(ftyp) {
				a.addImmWide(0, 19, uint32(off))
				if ftyp == "String" {
					a.bl(t.rt.dropString)
				} else {
					a.bl(t.dropLabel[ftyp])
				}
			}
			sz, _ := t.layout(ftyp)
			off += sz
		}
		a.ldrImm(19, regSP, 0)
		a.ldrImm(30, regSP, 8)
		a.addImm(regSP, regSP, 16)
	}
	a.ret()

	// release_Class(box): drop the item stored after the refcount word.
	a.bind(t.releaseLabel[name])
	a.addImm(0, 0, 8)
	a.b(t.dropLabel[name])
	return nil
}

func (t *nativeTypes) emitCollectionDrop(name string) error {
	a := t.a
	base, args := splitType(name)
	elemSize := 0
	keySize := 0
	valSize := 0
	if base == "List" {
		var err error
		elemSize, err = t.layout(args[0])
		if err != nil {
			return err
		}
	} else {
		var err error
		keySize, err = t.layout(args[0])
		if err != nil {
			return err
		}
		valSize, err = t.layout(args[1])
		if err != nil {
			return err
		}
	}
	a.bind(t.dropLabel[name])
	if base == "List" && !t.needsDrop(args[0]) || base == "Map" && !t.needsDrop(args[0]) && !t.needsDrop(args[1]) {
		// Even without managed elements the storage block must be released.
		frame := 32
		regs := []nativeSavedReg{{19, 16}}
		a.saveFrame(frame, regs, 24)
		done := a.newLabel()
		a.ldrImm(19, 0, 0)
		a.cbz(19, done)
		a.ldrImm(1, 19, 0)
		a.subImm(1, 1, 1)
		a.strImm(1, 19, 0)
		a.cbnz(1, done)
		a.movReg(0, 19)
		a.bl(t.rt.dealloc)
		a.bind(done)
		a.restoreFrame(frame, regs, 24)
		a.ret()
		return nil
	}
	frame := 48
	regs := []nativeSavedReg{{19, 32}, {20, 24}, {21, 16}, {22, 8}}
	a.saveFrame(frame, regs, 40)
	done := a.newLabel()
	a.ldrImm(19, 0, 0)
	a.cbz(19, done)
	a.ldrImm(1, 19, 0)
	a.subImm(1, 1, 1)
	a.strImm(1, 19, 0)
	a.cbnz(1, done)
	if base == "List" {
		a.ldrImm(20, 19, 8) // len
		a.movImm(21, 0)     // i
		loop := a.newLabel()
		loopDone := a.newLabel()
		a.bind(loop)
		a.cmpReg(21, 20)
		a.bCond(condHS, loopDone)
		// element address = storage + 24 + i*elemSize
		a.movReg(0, 21)
		if elemSize == 1 {
			a.addImm(0, 19, 24)
			a.addReg(0, 0, 21)
		} else {
			a.movImm(2, uint64(elemSize))
			a.mulReg(0, 0, 2)
			a.addImm(0, 0, 24)
			a.addReg(0, 0, 19)
		}
		if err := t.emitValueDrop(0, args[0]); err != nil {
			return err
		}
		a.addImm(21, 21, 1)
		a.b(loop)
		a.bind(loopDone)
	} else {
		a.ldrImm(20, 19, 16) // cap
		a.movImm(21, 0)      // i
		entrySize := 8 + keySize + valSize
		loop := a.newLabel()
		loopDone := a.newLabel()
		skip := a.newLabel()
		a.bind(loop)
		a.cmpReg(21, 20)
		a.bCond(condHS, loopDone)
		a.movReg(22, 21)
		a.movImm(2, uint64(entrySize))
		a.mulReg(22, 22, 2)
		a.addImm(22, 22, 32)
		a.addReg(22, 22, 19) // entry address
		a.ldrbImm(0, 22, 0)
		a.cmpImm(0, 1)
		a.bCond(condNE, skip)
		if t.needsDrop(args[0]) {
			a.addImm(0, 22, 8)
			if err := t.emitValueDrop(0, args[0]); err != nil {
				return err
			}
		}
		if t.needsDrop(args[1]) {
			a.addImm(0, 22, uint32(8+keySize))
			if err := t.emitValueDrop(0, args[1]); err != nil {
				return err
			}
		}
		a.bind(skip)
		a.addImm(21, 21, 1)
		a.b(loop)
		a.bind(loopDone)
	}
	a.movReg(0, 19)
	a.bl(t.rt.dealloc)
	a.bind(done)
	a.restoreFrame(frame, regs, 40)
	a.ret()
	return nil
}

func (a *arm64Asm) copyWords(dst, src uint32, size int) {
	for off := 0; off < size; off += 8 {
		a.ldrImm(14, src, uint32(off))
		a.strImm(14, dst, uint32(off))
	}
}

func nativeElementType(typ string) string {
	base, args := splitType(typ)
	if base == "List" && len(args) == 1 {
		return args[0]
	}
	return ""
}

func nativeMapTypes(typ string) (string, string) {
	base, args := splitType(typ)
	if base == "Map" && len(args) == 2 {
		return args[0], args[1]
	}
	return "", ""
}
