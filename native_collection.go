package main

// keepRawTo copies/retains the value at srcReg into the address already held
// in x0. It is used for collection element reads.
func (l *nativeLowerer) keepRawTo(typ string, srcReg uint32) error {
	a := l.a
	switch {
	case !l.t.isAggregate(typ) || typ == "index" || typ == "byte":
		a.ldrImm(14, srcReg, 0)
		a.strImm(14, 0, 0)
	case typ == "String":
		if srcReg != 1 {
			a.movReg(1, srcReg)
		}
		a.bl(l.rt.keepString)
	case typ == "int[]" || typ == "byte[]":
		sz, err := l.t.layout(typ)
		if err != nil {
			return err
		}
		a.copyWords(0, srcReg, sz)
	case container(typ):
		a.movReg(12, 0)
		a.ldrImm(13, srcReg, 0)
		skip := a.newLabel()
		a.cbz(13, skip)
		a.movReg(0, 13)
		a.movImm(1, 0)
		a.bl(l.rt.retain)
		a.bind(skip)
		a.strImm(13, 12, 0)
	case l.t.isClass(typ):
		if srcReg != 1 {
			a.movReg(1, srcReg)
		}
		a.bl(l.t.keepLabel[typ])
	default:
		return errUnsupportedNativeType(typ)
	}
	return nil
}

func errUnsupportedNativeType(typ string) error {
	return &nativeTypeError{typ: typ}
}

type nativeTypeError struct{ typ string }

func (e *nativeTypeError) Error() string {
	return "native 后端暂不支持类型 " + e.typ
}

func (l *nativeLowerer) loadStorageField(sl *nativeSlot, reg uint32) {
	tmp := uint32(16)
	if reg == 16 {
		tmp = 17
	}
	l.slotAddr(sl, tmp)
	l.a.ldrImm(reg, tmp, 0)
}

func (l *nativeLowerer) dynLineStub(sl *nativeSlot, msg string) int {
	return l.dynStub(sl, msg)
}

func (l *nativeLowerer) lowerCollection(pi *nativePlannedInstr) error {
	a := l.a
	x := pi.x
	op := ""
	if len(x.op) > len("collection.") {
		op = x.op[len("collection."):]
	}
	arg := func(i int) *nativeSlot {
		if i >= len(pi.args) {
			return nil
		}
		return pi.args[i]
	}
	line := l.lineOf(x)
	tableTyp := arg(0).typ
	isList := len(tableTyp) >= 5 && tableTyp[:5] == "List<"
	elem := nativeElementType(tableTyp)
	keyTyp, valTyp := nativeMapTypes(tableTyp)
	elemSize, _ := l.t.layout(elem)
	keySize, _ := l.t.layout(keyTyp)
	valSize, _ := l.t.layout(valTyp)
	entrySize := 8 + keySize + valSize

	listItemAddr := func(storageReg, indexReg, outReg uint32) {
		a.movReg(outReg, indexReg)
		a.movImm(14, uint64(elemSize))
		a.mulReg(outReg, outReg, 14)
		a.addReg(outReg, storageReg, outReg)
		a.addImm(outReg, outReg, 24)
	}
	mapEntryAddr := func(storageReg, indexReg, outReg uint32) {
		a.movReg(outReg, indexReg)
		a.movImm(14, uint64(entrySize))
		a.mulReg(outReg, outReg, 14)
		a.addReg(outReg, storageReg, outReg)
		a.addImm(outReg, outReg, 32)
	}

	// Validate an index against a capacity/length held in reg.
	checkBounds := func(indexReg, limitReg uint32, failLabel int, allowEqual bool) {
		a.cmpImm(indexReg, 0)
		a.bCond(condLT, failLabel)
		a.cmpReg(indexReg, limitReg)
		if allowEqual {
			a.bCond(condGT, failLabel)
		} else {
			a.bCond(condGE, failLabel)
		}
	}

	switch op {
	case "size", "isEmpty":
		zeroS := a.newLabel()
		doneS := a.newLabel()
		l.loadStorageField(arg(0), 1)
		a.cbz(1, zeroS)
		a.ldrImm(0, 1, 8)
		a.b(doneS)
		a.bind(zeroS)
		a.movImm(0, 0)
		a.bind(doneS)
		if op == "isEmpty" {
			a.cmpImm(0, 0)
			a.cset(0, condEQ)
		}
		l.storeScalar(pi.dst, 0)
	case "capacity":
		zero := a.newLabel()
		done := a.newLabel()
		l.loadStorageField(arg(0), 1)
		a.cbz(1, zero)
		a.ldrImm(0, 1, 16)
		a.b(done)
		a.bind(zero)
		a.movImm(0, 0)
		a.bind(done)
		l.storeScalar(pi.dst, 0)
	case "used":
		zero := a.newLabel()
		done := a.newLabel()
		l.loadStorageField(arg(0), 1)
		a.cbz(1, zero)
		a.ldrImm(0, 1, 24)
		a.b(done)
		a.bind(zero)
		a.movImm(0, 0)
		a.bind(done)
		l.storeScalar(pi.dst, 0)
	case "unique":
		zero := a.newLabel()
		done := a.newLabel()
		l.loadStorageField(arg(0), 1)
		a.cbz(1, zero)
		a.ldrImm(0, 1, 0)
		a.cmpImm(0, 1)
		a.cset(0, condEQ)
		a.b(done)
		a.bind(zero)
		a.movImm(0, 0)
		a.bind(done)
		l.storeScalar(pi.dst, 0)
	case "get":
		if !isList {
			return &nativeUnsupportedOp{x.op, x.pos.Line, l.f.decl.name.text}
		}
		fail := l.stub(line, "array index out of bounds")
		l.loadStorageField(arg(0), 1)
		l.loadScalar(arg(1), 2)
		zero := a.newLabel()
		after := a.newLabel()
		a.cbz(1, zero)
		a.ldrImm(3, 1, 8)
		a.b(after)
		a.bind(zero)
		a.movImm(3, 0)
		a.bind(after)
		checkBounds(2, 3, fail, false)
		listItemAddr(1, 2, 15)
		addrFromSP(a, 0, pi.dst.off)
		if err := l.keepRawTo(elem, 15); err != nil {
			return err
		}
	case "check":
		fail := l.dynLineStub(arg(2), "array index out of bounds")
		l.loadScalar(arg(1), 2)
		l.loadStorageField(arg(0), 1)
		zero := a.newLabel()
		after := a.newLabel()
		a.cbz(1, zero)
		a.ldrImm(3, 1, 8)
		a.b(after)
		a.bind(zero)
		a.movImm(3, 0)
		a.bind(after)
		checkBounds(2, 3, fail, false)
	case "append":
		fail := l.stub(line, "invalid list append")
		l.loadStorageField(arg(0), 1)
		a.cbz(1, fail)
		a.ldrImm(2, 1, 0)
		a.cmpImm(2, 1)
		a.bCond(condNE, fail)
		a.ldrImm(2, 1, 8)
		a.ldrImm(3, 1, 16)
		a.cmpReg(2, 3)
		a.bCond(condHS, fail)
		listItemAddr(1, 2, 15)
		a.movReg(0, 15)
		if err := l.keepTo(arg(1), elem); err != nil {
			return err
		}
		l.loadStorageField(arg(0), 1)
		a.ldrImm(2, 1, 8)
		a.addImm(2, 2, 1)
		a.strImm(2, 1, 8)
	case "replace":
		if !isList {
			return &nativeUnsupportedOp{x.op, x.pos.Line, l.f.decl.name.text}
		}
		boundsFail := l.stub(line, "array index out of bounds")
		sharedFail := l.stub(line, "shared list write")
		l.loadStorageField(arg(0), 1)
		l.loadScalar(arg(1), 2)
		zero := a.newLabel()
		after := a.newLabel()
		a.cbz(1, zero)
		a.ldrImm(3, 1, 8)
		a.b(after)
		a.bind(zero)
		a.movImm(3, 0)
		a.bind(after)
		checkBounds(2, 3, boundsFail, false)
		a.ldrImm(3, 1, 0)
		a.cmpImm(3, 1)
		a.bCond(condNE, sharedFail)
		addrFromSP(a, 0, pi.scratchOff)
		if err := l.keepTo(arg(2), elem); err != nil {
			return err
		}
		l.loadStorageField(arg(0), 1)
		l.loadScalar(arg(1), 2)
		listItemAddr(1, 2, 15)
		if err := l.dropAt(15, elem); err != nil {
			return err
		}
		l.loadStorageField(arg(0), 1)
		l.loadScalar(arg(1), 2)
		listItemAddr(1, 2, 15)
		addrFromSP(a, 16, pi.scratchOff)
		a.copyWords(15, 16, elemSize)
	case "erase":
		if isList {
			boundsFail := l.stub(line, "array index out of bounds")
			sharedFail := l.stub(line, "shared list write")
			l.loadStorageField(arg(0), 1)
			l.loadScalar(arg(1), 2)
			zero := a.newLabel()
			after := a.newLabel()
			a.cbz(1, zero)
			a.ldrImm(3, 1, 8)
			a.b(after)
			a.bind(zero)
			a.movImm(3, 0)
			a.bind(after)
			checkBounds(2, 3, boundsFail, false)
			a.ldrImm(3, 1, 0)
			a.cmpImm(3, 1)
			a.bCond(condNE, sharedFail)
			listItemAddr(1, 2, 15)
			if err := l.dropAt(15, elem); err != nil {
				return err
			}
			// Reload storage/index, shorten, then compact via forward copies.
			l.loadStorageField(arg(0), 4)
			l.loadScalar(arg(1), 5)
			a.ldrImm(6, 4, 8)
			a.subImm(6, 6, 1)
			a.strImm(6, 4, 8)
			a.movReg(7, 5)
			a.movImm(8, uint64(elemSize))
			shiftLoop := a.newLabel()
			shiftDone := a.newLabel()
			a.bind(shiftLoop)
			a.cmpReg(7, 6)
			a.bCond(condHS, shiftDone)
			// src = a + 24 + (j+1)*elemSize
			a.addImm(9, 7, 1)
			a.mulReg(9, 9, 8)
			a.addReg(9, 9, 4)
			a.addImm(9, 9, 24)
			// dst = a + 24 + j*elemSize
			a.mulReg(10, 7, 8)
			a.addReg(10, 10, 4)
			a.addImm(10, 10, 24)
			for off := 0; off < elemSize; off += 8 {
				a.ldrImm(11, 9, uint32(off))
				a.strImm(11, 10, uint32(off))
			}
			a.addImm(7, 7, 1)
			a.b(shiftLoop)
			a.bind(shiftDone)
		} else {
			sharedFail := l.stub(line, "shared map write")
			boundsFail := l.stub(line, "array index out of bounds")
			emptyFail := l.stub(line, "empty map slot")
			l.loadStorageField(arg(0), 1)
			a.cbz(1, sharedFail)
			a.ldrImm(2, 1, 0)
			a.cmpImm(2, 1)
			a.bCond(condNE, sharedFail)
			l.loadScalar(arg(1), 2)
			a.ldrImm(3, 1, 16)
			checkBounds(2, 3, boundsFail, false)
			mapEntryAddr(1, 2, 15)
			a.ldrbImm(4, 15, 0)
			a.cmpImm(4, 1)
			a.bCond(condNE, emptyFail)
			a.addImm(0, 15, 8)
			if err := l.dropAt(0, keyTyp); err != nil {
				return err
			}
			l.loadStorageField(arg(0), 1)
			l.loadScalar(arg(1), 2)
			mapEntryAddr(1, 2, 15)
			a.addImm(0, 15, uint32(8+keySize))
			if err := l.dropAt(0, valTyp); err != nil {
				return err
			}
			l.loadStorageField(arg(0), 1)
			l.loadScalar(arg(1), 2)
			mapEntryAddr(1, 2, 15)
			a.movImm(4, 2)
			a.strbImm(4, 15, 0)
			l.loadStorageField(arg(0), 1)
			a.ldrImm(2, 1, 8)
			a.subImm(2, 2, 1)
			a.strImm(2, 1, 8)
		}
	case "clear":
		l.slotAddr(arg(0), 0)
		a.bl(l.t.dropLabel[tableTyp])
		l.slotAddr(arg(0), 16)
		a.strImm(31, 16, 0)
	case "allocate":
		// args: slot address, cap, source line variable
		tooLarge := l.dynLineStub(arg(2), map[bool]string{true: "list too large", false: "map too large"}[isList])
		header := 24
		itemSize := elemSize
		if !isList {
			header = 32
			itemSize = entrySize
		}
		l.loadScalar(arg(1), 1)
		l.slotAddr(arg(0), 15)
		a.ldrImm(4, 15, 0)
		a.cbnz(4, tooLarge)
		a.cmpImm(1, 0)
		a.bCond(condLE, tooLarge)
		if !isList {
			a.subImm(4, 1, 1)
			a.andReg(4, 1, 4)
			a.cbnz(4, tooLarge)
		}
		maxCap := (nativePointerLimit - uint64(header)) / uint64(itemSize)
		a.movImm(3, maxCap)
		a.cmpReg(1, 3)
		a.bCond(condHI, tooLarge)
		a.movReg(5, 1)
		a.movImm(6, uint64(itemSize))
		a.mulReg(5, 5, 6)
		a.addImm(5, 5, uint32(header))
		a.movImm(0, 1)
		a.movReg(1, 5)
		l.loadScalar(arg(2), 2)
		a.bl(l.rt.alloc)
		a.movReg(14, 0)
		a.movImm(1, 1)
		a.strImm(1, 14, 0)
		l.loadScalar(arg(1), 1)
		a.strImm(1, 14, 16)
		l.slotAddr(arg(0), 15)
		a.strImm(14, 15, 0)
	case "state":
		fail := l.stub(line, "array index out of bounds")
		l.loadStorageField(arg(0), 1)
		l.loadScalar(arg(1), 2)
		zero := a.newLabel()
		after := a.newLabel()
		a.cbz(1, zero)
		a.ldrImm(3, 1, 16)
		a.b(after)
		a.bind(zero)
		a.movImm(3, 0)
		a.bind(after)
		checkBounds(2, 3, fail, false)
		mapEntryAddr(1, 2, 15)
		a.ldrbImm(0, 15, 0)
		l.storeScalar(pi.dst, 0)
	case "bucket":
		empty := l.stub(line, "empty map storage")
		l.loadStorageField(arg(0), 1)
		a.cbz(1, empty)
		switch keyTyp {
		case "int":
			l.loadScalar(arg(1), 0)
			a.bl(l.rt.hashInt)
		case "bool":
			l.loadScalar(arg(1), 0)
			a.bl(l.rt.hashBool)
		case "String":
			l.slotAddr(arg(1), 0)
			a.bl(l.rt.hashString)
		default:
			return &nativeUnsupportedOp{x.op, x.pos.Line, l.f.decl.name.text}
		}
		l.loadStorageField(arg(0), 1)
		a.ldrImm(2, 1, 16)
		a.subImm(2, 2, 1)
		a.andReg(0, 0, 2)
		l.storeScalar(pi.dst, 0)
	case "key", "value":
		if isList {
			return &nativeUnsupportedOp{x.op, x.pos.Line, l.f.decl.name.text}
		}
		boundsFail := l.stub(line, "array index out of bounds")
		emptyFail := l.stub(line, "empty map slot")
		l.loadStorageField(arg(0), 1)
		l.loadScalar(arg(1), 2)
		zero := a.newLabel()
		after := a.newLabel()
		a.cbz(1, zero)
		a.ldrImm(3, 1, 16)
		a.b(after)
		a.bind(zero)
		a.movImm(3, 0)
		a.bind(after)
		checkBounds(2, 3, boundsFail, false)
		mapEntryAddr(1, 2, 15)
		a.ldrbImm(4, 15, 0)
		a.cmpImm(4, 1)
		a.bCond(condNE, emptyFail)
		fieldOff := uint32(8)
		typ := keyTyp
		if op == "value" {
			fieldOff = uint32(8 + keySize)
			typ = valTyp
		}
		a.addImmWide(15, 15, fieldOff)
		addrFromSP(a, 0, pi.dst.off)
		if err := l.keepRawTo(typ, 15); err != nil {
			return err
		}
	case "require":
		missing := l.dynLineStub(arg(2), "missing map key")
		boundsFail := l.stub(line, "array index out of bounds")
		l.loadScalar(arg(1), 2)
		a.cmpImm(2, 0)
		a.bCond(condLT, missing)
		l.loadStorageField(arg(0), 1)
		zero := a.newLabel()
		after := a.newLabel()
		a.cbz(1, zero)
		a.ldrImm(3, 1, 16)
		a.b(after)
		a.bind(zero)
		a.movImm(3, 0)
		a.bind(after)
		a.cmpReg(2, 3)
		a.bCond(condHS, boundsFail)
		mapEntryAddr(1, 2, 15)
		a.ldrbImm(4, 15, 0)
		a.cmpImm(4, 1)
		a.bCond(condNE, missing)
		l.storeScalar(pi.dst, 2)
	case "store":
		sharedFail := l.stub(line, "shared map write")
		boundsFail := l.stub(line, "array index out of bounds")
		l.loadStorageField(arg(0), 1)
		a.cbz(1, sharedFail)
		a.ldrImm(2, 1, 0)
		a.cmpImm(2, 1)
		a.bCond(condNE, sharedFail)
		l.loadScalar(arg(1), 2)
		a.ldrImm(3, 1, 16)
		checkBounds(2, 3, boundsFail, false)
		valScratch := pi.scratchOff + keySize
		addrFromSP(a, 0, valScratch)
		if err := l.keepTo(arg(3), valTyp); err != nil {
			return err
		}
		// Reload entry and inspect its state.
		l.loadStorageField(arg(0), 1)
		l.loadScalar(arg(1), 2)
		mapEntryAddr(1, 2, 15)
		a.ldrbImm(4, 15, 0)
		occupied := a.newLabel()
		afterStore := a.newLabel()
		a.cmpImm(4, 1)
		a.bCond(condEQ, occupied)
		// Empty or tombstone slot.
		state0 := a.newLabel()
		a.cbnz(4, state0)
		l.loadStorageField(arg(0), 1)
		a.ldrImm(4, 1, 24)
		a.addImm(4, 4, 1)
		a.strImm(4, 1, 24)
		a.bind(state0)
		l.loadStorageField(arg(0), 1)
		l.loadScalar(arg(1), 2)
		mapEntryAddr(1, 2, 15)
		a.addImm(0, 15, 8)
		if err := l.keepTo(arg(2), keyTyp); err != nil {
			return err
		}
		l.loadStorageField(arg(0), 1)
		l.loadScalar(arg(1), 2)
		mapEntryAddr(1, 2, 15)
		a.movImm(4, 1)
		a.strbImm(4, 15, 0)
		l.loadStorageField(arg(0), 1)
		a.ldrImm(4, 1, 8)
		a.addImm(4, 4, 1)
		a.strImm(4, 1, 8)
		a.b(afterStore)
		a.bind(occupied)
		// Overwrite existing live value.
		l.loadStorageField(arg(0), 1)
		l.loadScalar(arg(1), 2)
		mapEntryAddr(1, 2, 15)
		a.addImm(15, 15, uint32(8+keySize))
		if err := l.dropAt(15, valTyp); err != nil {
			return err
		}
		a.bind(afterStore)
		l.loadStorageField(arg(0), 1)
		l.loadScalar(arg(1), 2)
		mapEntryAddr(1, 2, 15)
		a.addImm(15, 15, uint32(8+keySize))
		addrFromSP(a, 16, valScratch)
		a.copyWords(15, 16, valSize)
	default:
		return &nativeUnsupportedOp{x.op, x.pos.Line, l.f.decl.name.text}
	}
	return nil
}

type nativeUnsupportedOp struct {
	op     string
	line   int
	funcID string
}

func (e *nativeUnsupportedOp) Error() string {
	return "native 后端暂不支持指令 " + e.op
}
