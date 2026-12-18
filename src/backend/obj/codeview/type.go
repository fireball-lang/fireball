package codeview

import (
	"fireball/backend/obj"
	"fmt"
	"slices"
)

type typeRecordKind uint8

const (
	recordPointer typeRecordKind = iota
	recordArray
	recordFieldList
	recordStructure
	recordEnum
	recordArgList
	recordProcedure
)

type typeRecord struct {
	kind  typeRecordKind
	typ   *obj.Type
	ti    uint32
	auxTI uint32 // Field list or argument list type index
}

type typeEmitter struct {
	sb      sectionBuilder
	indices map[*obj.Type]uint32
	nextTI  uint32
	records []typeRecord
}

func newTypeEmitter() *typeEmitter {
	te := &typeEmitter{
		indices: make(map[*obj.Type]uint32),
		nextTI:  cvFirstTI,
	}

	te.sb.u32(cvSignatureC13)
	return te
}

func (te *typeEmitter) finish(f *obj.File) {
	te.flush()
	te.sb.finish(f, ".debug$T", nil)
}

func (te *typeEmitter) ref(t *obj.Type) uint32 {
	if t == nil {
		return tVoid
	}

	if ti, ok := te.indices[t]; ok {
		return ti
	}

	var ti uint32

	switch t.Kind {
	case obj.TypeVoid:
		ti = tVoid

	case obj.TypeBool:
		ti = tBool08

	case obj.TypeInt:
		switch t.Size {
		case 1:
			ti = tInt1
		case 2:
			ti = tInt2
		case 4:
			ti = tInt4
		default:
			ti = tInt8
		}

	case obj.TypeUInt:
		switch t.Size {
		case 1:
			ti = tUInt1
		case 2:
			ti = tUInt2
		case 4:
			ti = tUInt4
		default:
			ti = tUInt8
		}

	case obj.TypeFloat:
		if t.Size == 4 {
			ti = tReal32
		} else {
			ti = tReal64
		}

	case obj.TypePointer:
		if t.Element == nil || t.Element.Kind == obj.TypeVoid {
			ti = t64PVoid
		} else {
			// Allocate the record first so recursive types do not recurse forever.
			ti = te.queueRecord(recordPointer, t)
			te.ref(t.Element)
			return ti
		}

	case obj.TypeArray:
		ti = te.queueRecord(recordArray, t)
		te.ref(t.Element)
		return ti

	case obj.TypeStruct:
		// A structure needs both a field list and a structure record. Reserve
		// both indices before recursing so self-referential fields resolve.
		flTI := te.allocTI()
		ti = te.allocTI()
		te.indices[t] = ti
		te.records = append(te.records,
			typeRecord{kind: recordFieldList, typ: t, ti: flTI},
			typeRecord{kind: recordStructure, typ: t, ti: ti, auxTI: flTI},
		)

		for _, f := range t.Fields {
			te.ref(f.Type)
		}
		return ti

	case obj.TypeEnum:
		te.ref(t.Element)

		flTI := te.allocTI()
		ti = te.allocTI()
		te.indices[t] = ti
		te.records = append(te.records,
			typeRecord{kind: recordFieldList, typ: t, ti: flTI},
			typeRecord{kind: recordEnum, typ: t, ti: ti, auxTI: flTI},
		)
		return ti

	case obj.TypeFunc:
		argTI := te.allocTI()
		ti = te.allocTI()
		te.indices[t] = ti
		te.records = append(te.records,
			typeRecord{kind: recordArgList, typ: t, ti: argTI},
			typeRecord{kind: recordProcedure, typ: t, ti: ti, auxTI: argTI},
		)

		te.ref(t.Returns)
		for _, p := range t.Params {
			te.ref(p)
		}
		return ti

	default:
		ti = tNotype
	}

	te.indices[t] = ti
	return ti
}

func (te *typeEmitter) queueRecord(kind typeRecordKind, t *obj.Type) uint32 {
	ti := te.allocTI()
	te.indices[t] = ti
	te.records = append(te.records, typeRecord{kind: kind, typ: t, ti: ti})
	return ti
}

func (te *typeEmitter) typeIndex(t *obj.Type) uint32 {
	if t == nil {
		return tVoid
	}
	if ti, ok := te.indices[t]; ok {
		return ti
	}
	return te.ref(t)
}

func (te *typeEmitter) flush() {
	for i := 0; i < len(te.records); i++ {
		rec := te.records[i]

		if want := cvFirstTI + uint32(i); rec.ti != want {
			panic(fmt.Sprintf("backend.obj.codeview.typeEmitter.flush() - Record %d has type index %#x, want %#x", i, rec.ti, want))
		}

		switch rec.kind {
		case recordPointer:
			r := te.sb.beginRecord(lfPointer)
			te.sb.u32(te.typeIndex(rec.typ.Element))
			te.sb.u32(cvPtrAttr64)
			te.sb.endRecord(r)

		case recordArray:
			typ := rec.typ
			elemTI := te.typeIndex(typ.Element)
			byteSize := uint64(0)
			if typ.Element != nil {
				byteSize = typ.Len * uint64(typ.Element.Size)
			}

			r := te.sb.beginRecord(lfArray)
			te.sb.u32(elemTI)
			te.sb.u32(tUInt8) // index type
			te.sb.encodedUint(byteSize)
			te.sb.u8(0) // empty name
			te.sb.endRecord(r)

		case recordFieldList:
			typ := rec.typ
			r := te.sb.beginRecord(lfFieldList)

			switch typ.Kind {
			case obj.TypeStruct:
				for _, f := range typ.Fields {
					te.sb.u16(lfMember)
					te.sb.u16(cvMemberPublic)
					te.sb.u32(te.typeIndex(f.Type))
					te.sb.encodedUint(uint64(f.Offset))
					te.sb.str(f.Name)
					te.sb.align4Pad()
				}

			case obj.TypeEnum:
				for _, e := range typ.Enumerators {
					te.sb.u16(lfEnumerate)
					te.sb.u16(cvMemberPublic)
					te.sb.encodedInt(e.Value)
					te.sb.str(e.Name)
					te.sb.align4Pad()
				}
			default:
				panic("backend.obj.codeview.typeEmitter() - flush - recordFieldList - invalid type kind")
			}

			te.sb.endRecord(r)

		case recordStructure:
			typ := rec.typ
			r := te.sb.beginRecord(lfStructure)
			te.sb.u16(uint16(len(typ.Fields)))
			te.sb.u16(0) // property flags
			te.sb.u32(rec.auxTI)
			te.sb.u32(0) // derived
			te.sb.u32(0) // vshape
			te.sb.encodedUint(uint64(typ.Size))
			te.sb.str(typ.Name)
			te.sb.endRecord(r)

		case recordEnum:
			typ := rec.typ
			r := te.sb.beginRecord(lfEnum)
			te.sb.u16(uint16(len(typ.Enumerators)))
			te.sb.u16(0) // property flags
			te.sb.u32(te.typeIndex(typ.Element))
			te.sb.u32(rec.auxTI)
			te.sb.str(typ.Name)
			te.sb.endRecord(r)

		case recordArgList:
			typ := rec.typ
			r := te.sb.beginRecord(lfArgList)
			te.sb.u32(uint32(len(typ.Params)))

			// CodeView argument lists are stored right-to-left.
			for _, v := range slices.Backward(typ.Params) {
				te.sb.u32(te.typeIndex(v))
			}

			te.sb.endRecord(r)

		case recordProcedure:
			typ := rec.typ
			r := te.sb.beginRecord(lfProcedure)
			te.sb.u32(te.typeIndex(typ.Returns))
			te.sb.u8(0) // CV_CALL_NEAR_C
			te.sb.u8(0) // function attributes
			te.sb.u16(uint16(len(typ.Params)))
			te.sb.u32(rec.auxTI)
			te.sb.endRecord(r)

		default:
			panic("backend.obj.codeview.typeEmitter.flush() - Invalid type record kind")
		}
	}
}

func (te *typeEmitter) allocTI() uint32 {
	ti := te.nextTI
	te.nextTI++
	return ti
}
