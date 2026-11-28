package sema

import (
	"fireball/ast"
	"fireball/types"
)

func (a *analyzer) CheckIntrinsic(f *ast.Func) {
	intrinsic := ast.GetAttribute[*ast.Intrinsic](f)
	kind := intrinsic.Kind

	if f.VarArgs {
		a.Error(intrinsic, "intrinsic '%s' does not take variable arguments", kind)
	}

	switch kind {
	case ast.Syscall:
		if a.sema.NodeTypes[f.Returns] != types.NeverType {
			a.IntrinsicExpectPrimitiveClass(kind, f.Returns, "64-bit integer", is64Bit)
		}

		if len(f.Params) == 0 {
			a.Error(intrinsic, "intrinsic 'syscall' needs to have at least 1 parameter")
		}
		if len(f.Params) > 7 {
			a.Error(intrinsic, "intrinsic 'syscall' can have at most 7 parameters")
		}

		for _, param := range f.Params {
			a.IntrinsicExpectPrimitiveClass(kind, param.Type, "64-bit integer", is64Bit)
		}

	case ast.Memcpy, ast.Memmove:
		a.IntrinsicExpectPrimitiveKind(kind, f.Returns, types.Void)

		if a.IntrinsicExpectParamCount(f, 3) {
			return
		}

		a.IntrinsicExpectPointer(kind, f.Params[0].Type)
		a.IntrinsicExpectPointer(kind, f.Params[1].Type)
		a.IntrinsicExpectPrimitiveKind(kind, f.Params[2].Type, types.U64)

	case ast.Memset:
		a.IntrinsicExpectPrimitiveKind(kind, f.Returns, types.Void)

		if a.IntrinsicExpectParamCount(f, 3) {
			return
		}

		a.IntrinsicExpectPointer(kind, f.Params[0].Type)
		a.IntrinsicExpectPrimitiveKind(kind, f.Params[1].Type, types.U8)
		a.IntrinsicExpectPrimitiveKind(kind, f.Params[2].Type, types.U64)

	case ast.VolatileRead:
		a.IntrinsicExpectPrimitivePointerOrReference(kind, f.Returns, false)

		if a.IntrinsicExpectParamCount(f, 1) {
			return
		}

		a.IntrinsicExpectPointerOrReferenceToVoid(kind, f.Params[0].Type, false)

	case ast.VolatileWrite:
		a.IntrinsicExpectPrimitiveKind(kind, f.Returns, types.Void)

		if a.IntrinsicExpectParamCount(f, 2) {
			return
		}

		a.IntrinsicExpectPointerOrReferenceToVoid(kind, f.Params[0].Type, true)
		a.IntrinsicExpectPrimitivePointerOrReference(kind, f.Params[1].Type, true)

	default:
		panic("sema.analyzer.CheckIntrinsic() - Invalid intrinsic")
	}
}

func is64Bit(p types.PrimitiveKind) bool {
	return p == types.U64 || p == types.I64
}

func (a *analyzer) IntrinsicExpectParamCount(f *ast.Func, expected int) bool {
	if len(f.Params) != expected {
		intrinsic := ast.GetAttribute[*ast.Intrinsic](f)
		a.Error(intrinsic, "intrinsic '%s' expected %d parameters, got %d", intrinsic.Kind, expected, len(f.Params))

		return true
	}

	return false
}

func (a *analyzer) IntrinsicExpectPrimitiveKind(kind ast.IntrinsicKind, t ast.Type, primKind types.PrimitiveKind) {
	typ := a.sema.NodeTypes[t]

	if typ, ok := typ.(*types.Primitive); ok && typ.Kind == primKind {
		return
	}

	a.Error(t, "intrinsic '%s' expected '%s', got '%s'", kind, primKind, typ)
}

func (a *analyzer) IntrinsicExpectPrimitiveClass(kind ast.IntrinsicKind, t ast.Type, name string, predicate func(types.PrimitiveKind) bool) {
	typ := a.sema.NodeTypes[t]

	if typ, ok := typ.(*types.Primitive); ok && predicate(typ.Kind) {
		return
	}

	a.Error(t, "intrinsic '%s' expected %s type, got '%s'", kind, name, typ)
}

func (a *analyzer) IntrinsicExpectPointer(kind ast.IntrinsicKind, t ast.Type) {
	typ := a.sema.NodeTypes[t]

	if _, ok := typ.(*types.Pointer); ok {
		return
	}

	a.Error(t, "intrinsic '%s' expected pointer type, got '%s'", kind, typ)
}

func (a *analyzer) IntrinsicExpectPointerOrReferenceToVoid(kind ast.IntrinsicKind, t ast.Type, needsMutable bool) {
	switch typ := a.sema.NodeTypes[t].(type) {
	case *types.Pointer:
		if needsMutable && !typ.Mutable {
			a.Error(t, "intrinsic '%s' needs a mutable pointer", kind)
		} else if typ.Pointee != types.PrimitiveVoid {
			a.Error(t, "intrinsic '%s' needs a pointer to void, got a pointer to '%s'", kind, typ.Pointee)
		}

	case *types.Reference:
		if needsMutable && !typ.Mutable {
			a.Error(t, "intrinsic '%s' needs a mutable reference", kind)
		} else if typ.Pointee != types.PrimitiveVoid {
			a.Error(t, "intrinsic '%s' needs a reference to void, got a reference to '%s'", kind, typ.Pointee)
		}

	default:
		a.Error(t, "intrinsic '%s' expected pointer or reference to void, got '%s'", kind, typ)
	}
}

func (a *analyzer) IntrinsicExpectPrimitivePointerOrReference(kind ast.IntrinsicKind, t ast.Type, allowVoid bool) {
	switch typ := a.sema.NodeTypes[t].(type) {
	case *types.Primitive:
		if !allowVoid && typ.Kind == types.Void {
			a.Error(t, "intrinsic '%s' doesn't allow void type", kind)
		}

	case *types.Pointer, *types.Reference:
		// NOP

	default:
		a.Error(t, "intrinsic '%s' expected a primitive, pointer or reference type, got '%s'", kind, typ)
	}
}
