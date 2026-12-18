package dwarf

import "fireball/backend/obj"

type typeFixup struct {
	off int
	typ *obj.Type
}

type typeEmitter struct {
	sb      *sectionBuilder
	offsets map[*obj.Type]uint32
	fixups  []typeFixup
	queue   []*obj.Type
}

func isVoid(t *obj.Type) bool {
	return t == nil || t.Kind == obj.TypeVoid
}

func (te *typeEmitter) ref(t *obj.Type) {
	if isVoid(t) {
		te.sb.u32(0)
		return
	}

	if _, seen := te.offsets[t]; !seen {
		te.offsets[t] = 0
		te.queue = append(te.queue, t)
	}

	te.fixups = append(te.fixups, typeFixup{off: te.sb.offset(), typ: t})
	te.sb.u32(0)
}

func (te *typeEmitter) flush() {
	for i := 0; i < len(te.queue); i++ {
		t := te.queue[i]
		te.offsets[t] = uint32(te.sb.offset())

		switch t.Kind {
		case obj.TypeVoid:
			// TypeVoid references are written as 0 and are never queued.
			continue

		case obj.TypeBool:
			te.sb.uleb(abbrevBaseType)
			te.sb.str(t.Name)
			te.sb.u8(ateBoolean)
			te.sb.u32(t.Size)

		case obj.TypeInt:
			te.sb.uleb(abbrevBaseType)
			te.sb.str(t.Name)
			te.sb.u8(ateSigned)
			te.sb.u32(t.Size)

		case obj.TypeUInt:
			te.sb.uleb(abbrevBaseType)
			te.sb.str(t.Name)
			te.sb.u8(ateUnsigned)
			te.sb.u32(t.Size)

		case obj.TypeFloat:
			te.sb.uleb(abbrevBaseType)
			te.sb.str(t.Name)
			te.sb.u8(ateFloat)
			te.sb.u32(t.Size)

		case obj.TypePointer:
			if !isVoid(t.Element) {
				te.sb.uleb(abbrevPointerType)
				te.sb.u32(t.Size)
				te.ref(t.Element)
			} else {
				te.sb.uleb(abbrevPointerTypeVoid)
				te.sb.u32(t.Size)
			}

		case obj.TypeArray:
			te.sb.uleb(abbrevArrayType)
			te.ref(t.Element)

			te.sb.uleb(abbrevSubrange)
			if t.Len > 0 {
				te.sb.u64(t.Len - 1)
			} else {
				te.sb.u64(0)
			}

			te.sb.u8(0)

		case obj.TypeStruct:
			te.sb.uleb(abbrevStructType)
			te.sb.str(t.Name)
			te.sb.u32(t.Size)

			for _, f := range t.Fields {
				te.sb.uleb(abbrevMember)
				te.sb.str(f.Name)
				te.ref(f.Type)
				te.sb.u32(f.Offset)
			}

			te.sb.u8(0)

		case obj.TypeEnum:
			te.sb.uleb(abbrevEnumType)
			te.sb.str(t.Name)
			te.sb.u32(t.Size)
			te.ref(t.Element)

			for _, e := range t.Enumerators {
				te.sb.uleb(abbrevEnumerator)
				te.sb.str(e.Name)
				te.sb.sleb(e.Value)
			}

			te.sb.u8(0)

		case obj.TypeFunc:
			if !isVoid(t.Returns) {
				te.sb.uleb(abbrevSubroutineRet)
				te.ref(t.Returns)
			} else {
				te.sb.uleb(abbrevSubroutineType)
			}

			for _, p := range t.Params {
				te.sb.uleb(abbrevSubroutineParam)
				te.ref(p)
			}

			te.sb.u8(0)

		default:
			panic("backend.obj.dwarf.typeEmitter.flush() - Invalid type kind")
		}
	}

	for _, fx := range te.fixups {
		te.sb.patchU32(fx.off, te.offsets[fx.typ])
	}
}
