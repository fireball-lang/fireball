package amd64

import (
	"cmp"
	"fireball/backend/amd64/asm"
	"fireball/backend/obj"
	"fireball/ir"
	"slices"
)

func (b *backend) GetType(ref ir.MetaRef) *obj.Type {
	if !ref.Valid() {
		return nil
	}

	if typ, ok := b.types[ref]; ok {
		return typ
	}

	switch typ := b.module.GetMeta(ref).(type) {
	case *ir.BasicTypeMeta:
		t := &obj.Type{
			Name:  typ.Name,
			Size:  typ.Size / 8,
			Align: typ.Align / 8,
		}

		b.types[ref] = t

		switch typ.Encoding {
		case ir.MetaAddress:
			t.Kind = obj.TypePointer
		case ir.MetaBoolean:
			t.Kind = obj.TypeBool
		case ir.MetaFloat:
			t.Kind = obj.TypeFloat
		case ir.MetaSigned, ir.MetaSignedChar:
			t.Kind = obj.TypeInt
		case ir.MetaUnsigned, ir.MetaUnsignedChar:
			t.Kind = obj.TypeUInt
		default:
			panic("backend.amd64.backend.GetType() - ir.BasicTypeMeta - Invalid encoding")
		}

		return t

	case *ir.SubroutineTypeMeta:
		t := &obj.Type{
			Kind:   obj.TypeFunc,
			Params: make([]*obj.Type, len(typ.Params)),
		}

		b.types[ref] = t

		for i, param := range typ.Params {
			t.Params[i] = b.GetType(param)
		}

		t.Returns = b.GetType(typ.Returns)

		return t

	case *ir.DerivedTypeMeta:
		t := &obj.Type{
			Name:  typ.Name,
			Size:  typ.Size / 8,
			Align: typ.Align / 8,
		}

		b.types[ref] = t

		switch typ.Kind {
		case ir.MetaPointerType, ir.MetaReferenceType:
			t.Kind = obj.TypePointer
			t.Element = b.GetType(typ.Base)

		default:
			panic("backend.amd64.backend.GetType() - ir.DerivedTypeMeta - Invalid kind")
		}

		return t

	case *ir.CompositeTypeMeta:
		t := &obj.Type{
			Name:  typ.Name,
			Size:  typ.Size / 8,
			Align: typ.Align / 8,
		}

		b.types[ref] = t

		switch typ.Kind {
		case ir.MetaArrayType:
			t.Kind = obj.TypeArray
			t.Element = b.GetType(typ.BaseType)
			t.Len = uint64(b.module.GetMeta(typ.Elements[0]).(*ir.SubrangeMeta).Count)

		case ir.MetaEnumerationType:
			t.Kind = obj.TypeEnum
			t.Element = b.GetType(typ.BaseType)
			t.Enumerators = make([]obj.Enumerator, len(typ.Elements))

			for i, element := range typ.Elements {
				enumerator := b.module.GetMeta(element).(*ir.EnumeratorMeta)

				t.Enumerators[i] = obj.Enumerator{
					Name:  enumerator.Name,
					Value: enumerator.Value.Signed(),
				}
			}

		case ir.MetaStructureType:
			t.Kind = obj.TypeStruct
			t.Fields = make([]obj.Field, len(typ.Elements))

			for i, element := range typ.Elements {
				field := b.module.GetMeta(element).(*ir.DerivedTypeMeta)

				t.Fields[i] = obj.Field{
					Name:   field.Name,
					Type:   b.GetType(field.Base),
					Offset: field.Offset / 8,
				}
			}

		default:
			panic("backend.amd64.backend.GetType() - ir.CompositeTypeMeta - Invalid kind")
		}

		return t

	default:
		panic("backend.amd64.backend.GetType() - Invalid meta node")
	}
}

func (b *backend) CollectFunctionDebug(fun *ir.Function, symbol *obj.Symbol, layout frameLayout, scopes []asm.ScopeNode, ranges []asm.ScopeRange, scopeIDs map[ir.MetaRef]uint32, declOffsets map[uint32]uint64) {
	ref := fun.Meta()
	if !ref.Valid() || fun.Flags&ir.Declare != 0 || b.file.Unit == nil {
		return
	}

	meta := fun.Module.GetMeta(ref).(*ir.SubprogramMeta)
	file := fun.Module.GetMeta(meta.File).(*ir.FileMeta)

	dbgFunc := obj.Function{
		Symbol: symbol,
		Name:   meta.Name,
		File:   file.Path,
		Line:   meta.Line,
	}

	if subType, ok := fun.Module.GetMeta(meta.Type).(*ir.SubroutineTypeMeta); ok {
		dbgFunc.ReturnType = b.GetType(subType.Returns)
	}

	funcScopeID := scopeIDs[ref]
	localScopes := make(map[uint32]uint32)

	var mapScopeID func(globalID uint32) uint32
	mapScopeID = func(globalID uint32) uint32 {
		if globalID == 0 || globalID == funcScopeID {
			return 0
		}

		if id, ok := localScopes[globalID]; ok {
			return id
		}

		if int(globalID-1) >= len(scopes) {
			return 0
		}

		parentLocal := mapScopeID(scopes[globalID-1].Parent)

		var r asm.ScopeRange
		if int(globalID-1) < len(ranges) {
			r = ranges[globalID-1]
		}

		dbgFunc.Scopes = append(dbgFunc.Scopes, obj.Scope{
			Parent: parentLocal,
			Start:  r.Start,
			End:    r.End,
		})

		id := uint32(len(dbgFunc.Scopes))
		localScopes[globalID] = id
		return id
	}

	type indexedParam struct {
		arg uint32
		v   obj.Variable
	}
	var params []indexedParam

	for _, block := range fun.Blocks {
		for inst := range block.Instructions() {
			decl, ok := inst.(*ir.DbgDeclare)
			if !ok {
				continue
			}

			off, ok := layout.offsets[decl.Pointer]
			if !ok {
				continue
			}

			varMeta := fun.Module.GetMeta(decl.VariableRef).(*ir.LocalVariableMeta)
			varFile := fun.Module.GetMeta(varMeta.File).(*ir.FileMeta)

			var scopeID uint32
			if _, isBlock := fun.Module.GetMeta(varMeta.Scope).(*ir.LexicalBlockMeta); isBlock {
				if id, ok := scopeIDs[varMeta.Scope]; ok && id > 0 && id != funcScopeID && int(id-1) < len(ranges) {
					r := ranges[id-1]
					if r.Start != 0 || r.End != 0 {
						scopeID = mapScopeID(id)
					}
				}
			}

			locStart := declOffsets[decl.VariableRef.Value()]
			locEnd := symbol.Size
			if scopeID > 0 {
				if end := dbgFunc.Scopes[scopeID-1].End; end != 0 {
					locEnd = end
				}
			}

			v := obj.Variable{
				Name:    varMeta.Name,
				Type:    b.GetType(varMeta.Type),
				File:    varFile.Path,
				Line:    varMeta.Line,
				ScopeID: scopeID,
				Locations: []obj.Location{
					{
						Kind:   obj.LocFrameOff,
						Offset: int64(off),
						Start:  locStart,
						End:    locEnd,
					},
				},
			}

			if varMeta.Arg > 0 {
				params = append(params, indexedParam{arg: varMeta.Arg, v: v})
			} else {
				dbgFunc.Locals = append(dbgFunc.Locals, v)
			}
		}
	}

	slices.SortFunc(params, func(a, b indexedParam) int {
		return cmp.Compare(a.arg, b.arg)
	})

	dbgFunc.Params = make([]obj.Variable, len(params))
	for i, p := range params {
		dbgFunc.Params[i] = p.v
	}

	b.file.Unit.Functions = append(b.file.Unit.Functions, dbgFunc)
}

func (b *backend) getScopeID(module *ir.Module, ref ir.MetaRef) uint32 {
	if !ref.Valid() {
		return 0
	}
	if id, ok := b.scopeIDs[ref]; ok {
		return id
	}

	var parentID uint32
	if block, ok := module.GetMeta(ref).(*ir.LexicalBlockMeta); ok {
		parentID = b.getScopeID(module, block.Scope)
	}

	id := b.asm.RegisterScope(parentID)
	b.scopeIDs[ref] = id
	return id
}
