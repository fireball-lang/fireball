package sema

import (
	"fireball/ast"
	"fireball/core"
	"fireball/lexer"
	"fireball/symbols"
	"fireball/types"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Visitor

func (a *analyzer) VisitBool(_ *ast.Bool) ExprInfo {
	return ExprInfo{
		Type:     types.PrimitiveBool,
		CompTime: true,
	}
}

func (a *analyzer) VisitNumber(n *ast.Number) ExprInfo {
	switch n.Token.Kind {
	case lexer.BinaryInteger, lexer.HexInteger, lexer.UnsignedInteger:
		value, err := lexer.ParseIntegerChecked(n.Token)
		if err != nil {
			a.Error(n, "integer literal is out of range")
			value = core.Unsigned(false, 0)
		}

		return ExprInfo{
			Type: &types.Integer{
				Negative: false,
				Unsigned: true,
				Value:    value.Raw(),
			},
			CompTime: true,
		}

	case lexer.SignedInteger:
		value, err := lexer.ParseIntegerChecked(n.Token)
		if err != nil {
			a.Error(n, "integer literal is out of range")
			value = core.Unsigned(false, 0)
		}

		return ExprInfo{
			Type: &types.Integer{
				Negative: false,
				Unsigned: false,
				Value:    value.Raw(),
			},
			CompTime: true,
		}

	case lexer.Decimal, lexer.Decimal32bit:
		if _, err := lexer.ParseDecimal(n.Token); err != nil {
			a.Error(n, "float literal is out of range")
		}

		if n.Token.Kind == lexer.Decimal32bit {
			return ExprInfo{
				Type:     types.PrimitiveF32,
				CompTime: true,
			}
		}

		return ExprInfo{
			Type:     types.PrimitiveF64,
			CompTime: true,
		}

	default:
		panic("sema.analyzer.VisitNumber() - Invalid token kind")
	}
}

func (a *analyzer) VisitCharacter(c *ast.Character) ExprInfo {
	return ExprInfo{
		Type: &types.Integer{
			Negative: false,
			Unsigned: true,
			Value:    uint64(c.Rune),
		},
		CompTime: true,
	}
}

func (a *analyzer) VisitString(_ *ast.String) ExprInfo {
	return ExprInfo{
		Type:     a.stringViewType,
		CompTime: true,
	}
}

var nullType = &types.Null{}

func (a *analyzer) VisitNull(_ *ast.Null) ExprInfo {
	return ExprInfo{
		Type:     nullType,
		CompTime: true,
	}
}

func (a *analyzer) VisitStructInitializer(s *ast.StructInitializer) ExprInfo {
	// Duplicate fields
	seen := make(map[string]struct{})

	for _, field := range s.Fields {
		name := field.Name.Token.Text

		if _, ok := seen[name]; ok {
			a.Error(field.Name, "field with name '%s' is already set", name)
			continue
		}

		seen[name] = struct{}{}
	}

	// Analyze fields based on target
	switch nTyp := s.Type.(type) {
	case *ast.IdentifierType:
		symbol, ok := a.GetSymbol(symbols.Type|symbols.Variable, nTyp.Path)
		if !ok {
			return ExprInfo{Type: types.Invalid}
		}

		switch symbol.Kind {
		case symbols.TypeAlias:
			t := symbol.Type.(*types.Alias)

			if core.IsNil(t.Type) {
				return a.Error(nTyp, "cannot resolve type alias '%s', aliases must be declared before use", symbol.Name)
			}

			if t, ok := t.Type.(*types.Struct); ok {
				a.sema.NodeTypes[nTyp] = t
				return a.VisitStructInitializerStruct(s, t)
			}

			a.Error(nTyp, "invalid target '%s' for a field initializer", nTyp)
			return ExprInfo{Type: types.Invalid}

		case symbols.Struct:
			t := symbol.Type.(*types.Struct)

			if nTyp.Mutable {
				a.Error(nTyp, "struct type '%s' cannot be mutable", t)
			}

			a.sema.NodeTypes[nTyp] = t
			return a.VisitStructInitializerStruct(s, t)

		case symbols.UnionCase:
			t := symbol.Type.(*types.Union)

			if nTyp.Mutable {
				a.Error(nTyp, "union type '%s' cannot be mutable", t)
			}

			a.sema.NodeTypes[nTyp] = t

			node := symbol.Node.(*ast.UnionCase)
			return a.VisitStructInitializerUnion(s, t, node)

		default:
			a.Error(nTyp, "invalid target '%s' for a field initializer", nTyp)
			return ExprInfo{Type: types.Invalid}
		}

	default:
		typ := a.ResolveAndAnalyzeType(s.Type)
		if typ == types.Invalid {
			return ExprInfo{Type: types.Invalid}
		}

		t, ok := typ.(*types.Struct)
		if !ok {
			return a.Error(s.Type, "type '%s' is not a struct", typ)
		}

		return a.VisitStructInitializerStruct(s, t)
	}
}

func (a *analyzer) VisitStructInitializerStruct(s *ast.StructInitializer, typ *types.Struct) ExprInfo {
	compTime := true

	for _, field := range s.Fields {
		value := a.VisitFieldInitializerStruct(field, typ)
		compTime = compTime && value.CompTime
	}

	if typ.Layout == types.LayoutUnion && len(s.Fields) > 1 {
		a.Error(s.Type, "when initializing an union struct, only one field can be set at most")
	}

	// Check for required and non Zeroable fields that are not initialized
	isZeroable := slices.Contains(a.ctx.TypeEnv.GetConformances(typ), a.ctx.Builtins.Zeroable)

	if typ.Layout == types.LayoutUnion {
		if len(s.Fields) == 0 && !isZeroable {
			a.Error(s.Type, "union '%s' is not zeroable, initialize one field", typ)
		}
	} else {
		for _, field := range typ.Fields {
			kind := ""

			if field.Required {
				kind = "required"
			} else if !isZeroable && !slices.Contains(a.ctx.TypeEnv.GetConformances(field.Type), a.ctx.Builtins.Zeroable) {
				kind = "non Zeroable"
			}

			if kind == "" {
				continue
			}

			ok := false

			for _, initializer := range s.Fields {
				if initializer.Name.Token.Text == field.Name {
					ok = true
					break
				}
			}

			if !ok {
				a.Error(s.Type, "struct '%s' has a %s field '%s' that is not initialized", typ, kind, field.Name)
			}
		}
	}

	return ExprInfo{
		Type:     typ,
		CompTime: compTime,
	}
}

func (a *analyzer) VisitStructInitializerUnion(s *ast.StructInitializer, typ *types.Union, node *ast.UnionCase) ExprInfo {
	cas := typ.Case(node.Name.Token.Text)
	if cas == nil {
		panic(fmt.Sprintf("sema.analyzer.VisitStructInitializerUnion() - Failed to find union case '%s::%s'", typ, node.Name.Token.Text))
	}

	compTime := true

	for _, field := range s.Fields {
		value := a.VisitFieldInitializerUnion(field, cas, node)
		compTime = compTime && value.CompTime
	}

	complete := true

	for _, field := range cas.Fields {
		has := false

		for _, fieldInit := range s.Fields {
			if fieldInit.Name.Token.Text == field.Name {
				has = true
				break
			}
		}

		if !has {
			a.Error(s.Type, "union initializer is missing field '%s' on '%s::%s'", field.Name, typ, cas.Name)
			complete = false
		}
	}

	return ExprInfo{
		Type:     typ,
		Node:     node,
		Symbol:   symbols.UnionCase,
		CompTime: compTime && complete,
	}
}

func (a *analyzer) VisitWith(w *ast.With) ExprInfo {
	expr := a.AnalyzeExpr(w.Expr)
	if expr.Invalid() {
		return ExprInfo{Type: types.Invalid}
	}

	t, ok := expr.Type.(*types.Struct)
	if !ok {
		return a.Error(w.Expr, "type '%s' is not a struct", expr.Type)
	}

	compTime := expr.CompTime

	for _, field := range w.Fields {
		value := a.VisitFieldInitializerStruct(field, t)
		compTime = compTime && value.CompTime
	}

	if t.Layout == types.LayoutUnion && len(w.Fields) > 1 {
		a.Error(w, "when modifying an union struct, only one field can be set at most")
	}

	return ExprInfo{
		Type:     t,
		CompTime: compTime,
	}
}

func (a *analyzer) VisitFieldInitializerStruct(field *ast.FieldInitializer, t *types.Struct) ExprInfo {
	f := t.Field(field.Name.Token.Text)

	if f == nil {
		a.Error(field.Name, "field '%s' doesn't exist on struct '%s'", field.Name.Token.Text, t)
		a.AnalyzeExpr(field.Value)
		return ExprInfo{Type: types.Invalid}
	}

	fieldNode := a.resolveStructFieldNode(t, field.Name.Token.Text)
	a.CheckDeprecated(field.Name, fieldNode)

	a.exprInfos[field] = ExprInfo{
		Type: f.Type,
		Node: fieldNode,
	}

	value := a.AnalyzeExpr(field.Value)
	a.ExpectType(f.Type, value, field.Value)

	if t.Layout == types.LayoutUnion && ContainsPointer(f.Type) {
		value.CompTime = false
	}

	return value
}

func (a *analyzer) VisitFieldInitializerUnion(field *ast.FieldInitializer, cas *types.UnionCase, node *ast.UnionCase) ExprInfo {
	name := field.Name.Token.Text
	f := cas.Field(name)

	if f == nil {
		a.Error(field.Name, "field '%s' doesn't exist on union case '%s::%s'", name, cas.Union, cas.Name)
		a.AnalyzeExpr(field.Value)
		return ExprInfo{Type: types.Invalid}
	}

	a.exprInfos[field] = ExprInfo{
		Type: f.Type,
		Node: node.Field(name),
	}

	value := a.AnalyzeExpr(field.Value)
	a.ExpectType(f.Type, value, field.Value)

	if ContainsPointer(f.Type) {
		value.CompTime = false
	}

	return value
}

func (a *analyzer) VisitArrayInitializer(ai *ast.ArrayInitializer) ExprInfo {
	typ := a.ResolveAndAnalyzeType(ai.Type)
	if typ == types.Invalid {
		return ExprInfo{Type: types.Invalid}
	}

	t := typ.(*types.Array)

	if t.Size != uint32(len(ai.Elements)) {
		a.Error(ai.Type, "mismatched array size, type has size of %d but got %d elements", t.Size, len(ai.Elements))
	}

	compTime := true

	for _, element := range ai.Elements {
		expr := a.AnalyzeExpr(element)
		compTime = compTime && expr.CompTime

		a.ExpectType(t.Element, expr, element)
	}

	return ExprInfo{
		Type:     t,
		CompTime: compTime,
	}
}

func (a *analyzer) VisitTupleInitializer(t *ast.TupleInitializer) ExprInfo {
	compTime := true

	var wantedTyp *types.Tuple
	typ := &types.Tuple{Types: make([]types.Type, len(t.Values))}

	if wantedTypRaw, ok := GetWantedTypeOfParent(a.ctx, t); ok {
		if typ, ok := wantedTypRaw.(*types.Tuple); ok {
			wantedTyp = typ
		}
	}

	for i := range t.Values {
		valueTyp := types.Type(types.Invalid)

		if wantedTyp != nil && i < len(wantedTyp.Types) {
			valueTyp = wantedTyp.Types[i]
		}

		typ.Types[i] = valueTyp
	}

	a.exprInfos[t] = ExprInfo{Type: typ}

	for i, value := range t.Values {
		expr := a.AnalyzeExpr(value)
		compTime = compTime && expr.CompTime

		valueTyp := expr.Type

		if wantedTyp != nil && i < len(wantedTyp.Types) {
			valueTyp = wantedTyp.Types[i]
			a.ExpectType(valueTyp, expr, value)
		} else if isLiteralExpr(value) {
			valueTyp = DefaultType(valueTyp)
		}

		if types.IsNonValue(valueTyp) {
			a.Error(value, "'%s' is not allowed inside a tuple", valueTyp)
			valueTyp = types.Invalid
		}

		typ.Types[i] = valueTyp
	}

	return ExprInfo{
		Type:     typ,
		CompTime: compTime,
	}
}

func (a *analyzer) VisitSizeOf(s *ast.SizeOf) ExprInfo {
	typ := a.ResolveAndAnalyzeType(s.Type)
	if typ == types.Invalid || isUnresolvedGeneric(typ) {
		return ExprInfo{Type: types.Invalid}
	}
	if types.IsNonValue(typ) {
		return a.Error(s.Type, "'%s' is not allowed inside 'sizeof'", typ)
	}

	return ExprInfo{
		Type:     types.PrimitiveU32,
		CompTime: true,
	}
}

func (a *analyzer) VisitAlignOf(e *ast.AlignOf) ExprInfo {
	typ := a.ResolveAndAnalyzeType(e.Type)
	if typ == types.Invalid || isUnresolvedGeneric(typ) {
		return ExprInfo{Type: types.Invalid}
	}
	if types.IsNonValue(typ) {
		return a.Error(e.Type, "'%s' is not allowed inside 'alignof'", typ)
	}

	return ExprInfo{
		Type:     types.PrimitiveU32,
		CompTime: true,
	}
}

func (a *analyzer) VisitOffsetOf(o *ast.OffsetOf) ExprInfo {
	typ := a.ResolveAndAnalyzeType(o.Type)
	if typ == types.Invalid || isUnresolvedGeneric(typ) {
		return ExprInfo{Type: types.Invalid}
	}
	if types.IsNonValue(typ) {
		return a.Error(o.Type, "'%s' is not allowed inside 'offsetof'", typ)
	}

	if t, ok := typ.(*types.Tuple); ok {
		typ = t.Underlying()
	}

	if s, ok := typ.(*types.Struct); ok {
		if field := s.Field(o.Field.Token.Text); field == nil {
			a.Error(o.Field, "field '%s' doesn't exist on '%s'", o.Field.Token.Text, s)
		} else {
			fieldNode := a.resolveStructFieldNode(s, o.Field.Token.Text)
			a.CheckDeprecated(o.Field, fieldNode)

			a.exprInfos[o] = ExprInfo{
				Type: field.Type,
				Node: fieldNode,
			}
		}
	} else {
		a.Error(o.Type, "expected a struct or tuple type, not '%s'", typ)
	}

	return ExprInfo{
		Type:     types.PrimitiveU32,
		CompTime: true,
	}
}

func (a *analyzer) VisitTypeOf(t *ast.TypeOf) ExprInfo {
	typ := a.ResolveAndAnalyzeType(t.Type)
	if typ == types.Invalid || isUnresolvedGeneric(typ) {
		return ExprInfo{Type: types.Invalid}
	}

	return ExprInfo{
		Type:     &types.Reference{Pointee: a.typeInfoType},
		CompTime: true,
	}
}

func isUnresolvedGeneric(typ types.Type) bool {
	switch t := typ.(type) {
	case *types.Struct:
		return len(t.TypeParams) > 0
	case *types.Union:
		return len(t.TypeParams) > 0
	case *types.Interface:
		return len(t.TypeParams) > 0
	case *types.Alias:
		return len(t.TypeParams) > 0
	default:
		return false
	}
}

func (a *analyzer) VisitPrefix(p *ast.Prefix) ExprInfo {
	expr := a.AnalyzeExpr(p.Expr)
	if expr.Invalid() {
		return ExprInfo{Type: types.Invalid}
	}

	// core::<interface>
	if _, ok := expr.Type.(*types.Primitive); !ok {
		if f, _ := GetUnaryMethod(a.ctx, p.Op.InterfaceName(), expr.Type); f != nil {
			if param, ok := f.Returns.(*types.Param); ok && param.Associated {
				return a.Error(p, "cannot call a function which return type is not fully defined")
			}

			return ExprInfo{Type: f.Returns}
		}
	}

	// Built-in
	switch p.Op {
	case ast.Negate:
		if i, ok := expr.Type.(*types.Integer); ok {
			if i.Unsigned {
				return a.Error(p.Expr, "expected signed numeric type, got '%s'", i)
			}

			return ExprInfo{
				Type: &types.Integer{
					Negative: !i.Negative,
					Unsigned: false,
					Value:    i.Value,
				},
				CompTime: true,
			}
		}

		return ExprInfo{
			Type:     a.ExpectPrimitiveClass(types.IsSigned, "signed numeric", expr, p.Expr),
			CompTime: expr.CompTime,
		}

	case ast.Not:
		a.ExpectType(types.PrimitiveBool, expr, p.Expr)

		return ExprInfo{
			Type:     types.PrimitiveBool,
			CompTime: expr.CompTime,
		}

	case ast.BitNot:
		return ExprInfo{
			Type:     a.ExpectPrimitiveClass(types.IsInteger, "integer", expr, p.Expr),
			CompTime: expr.CompTime,
		}

	case ast.IncrementE:
		if !expr.Address {
			return a.Error(p.Expr, "cannot increment a temporary expression")
		}
		if !expr.Mutable {
			return a.Error(p.Expr, "cannot increment an immutable value")
		}

		return ExprInfo{Type: a.ExpectPrimitiveClass(types.IsNumeric, "numeric", expr, p.Expr)}

	case ast.DecrementE:
		if !expr.Address {
			return a.Error(p.Expr, "cannot decrement a temporary expression")
		}
		if !expr.Mutable {
			return a.Error(p.Expr, "cannot decrement an immutable value")
		}

		return ExprInfo{Type: a.ExpectPrimitiveClass(types.IsNumeric, "numeric", expr, p.Expr)}

	case ast.AddressOf:
		if !expr.Address {
			return a.Error(p.Expr, "cannot take address of a temporary expression")
		}

		if a.AddressDerivedFromRawPointer(p.Expr) {
			return ExprInfo{
				Type:     &types.Pointer{Mutable: expr.Mutable, Pointee: expr.Type},
				CompTime: expr.CompTime,
			}
		}

		return ExprInfo{
			Type:     &types.Reference{Mutable: expr.Mutable, Pointee: expr.Type},
			CompTime: expr.CompTime,
		}

	case ast.Dereference:
		switch typ := expr.Type.(type) {
		case *types.Reference:
			return ExprInfo{
				Type:     typ.Pointee,
				Mutable:  typ.Mutable,
				Address:  true,
				CompTime: expr.CompTime,
			}

		case *types.Pointer:
			return ExprInfo{
				Type:     typ.Pointee,
				Mutable:  typ.Mutable,
				Address:  true,
				CompTime: expr.CompTime,
			}

		default:
			return a.Error(p.Expr, "can only dereference references and pointers, not '%s'", expr.Type)
		}

	default:
		panic("sema.analyzer.VisitPrefix() - Invalid operator kind")
	}
}

func (a *analyzer) VisitPostfix(p *ast.Postfix) ExprInfo {
	expr := a.AnalyzeExpr(p.Expr)
	if expr.Invalid() {
		return ExprInfo{Type: types.Invalid}
	}

	switch p.Op {
	case ast.IncrementO:
		if !expr.Address {
			return a.Error(p.Expr, "cannot increment a temporary expression")
		}
		if !expr.Mutable {
			return a.Error(p.Expr, "cannot increment an immutable value")
		}

		return ExprInfo{Type: a.ExpectPrimitiveClass(types.IsNumeric, "numeric", expr, p.Expr)}

	case ast.DecrementO:
		if !expr.Address {
			return a.Error(p.Expr, "cannot decrement a temporary expression")
		}
		if !expr.Mutable {
			return a.Error(p.Expr, "cannot decrement an immutable value")
		}

		return ExprInfo{Type: a.ExpectPrimitiveClass(types.IsNumeric, "numeric", expr, p.Expr)}

	case ast.PropagateO:
		inner := getOptionInnerType(expr.Type)

		if core.IsNil(inner) {
			return a.Error(p.Expr, "can only propagate 'core::Option', not '%s'", expr.Type)
		}
		if inner := getOptionInnerType(a.funcType.Returns); core.IsNil(inner) {
			a.Error(p, "can only propagate from a function that returns 'core::Option', not '%s'", a.funcType.Returns)
		}

		return ExprInfo{Type: inner}

	case ast.Spread:
		typOk := false

		switch typ := expr.Type.(type) {
		case *types.Array:
			typOk = true

		case *types.Struct:
			typOk = typ.Name == "core::Slice" || typ.Name == "core::MutSlice"
		}

		if !typOk {
			a.Error(p, "spread operator can only work with arrays and slices, not '%s'", expr.Type)
			return ExprInfo{Type: types.Invalid}
		}

		if c, ok := p.Parent().(*ast.Call); !ok || !slices.Contains(c.Args, ast.Expr(p)) {
			a.Error(p, "spread operator can only be used as a variadic argument of a call")
			return ExprInfo{Type: types.Invalid}
		}

		return expr

	default:
		panic("sema.analyzer.VisitPostfix() - Invalid operator kind")
	}
}

func (a *analyzer) VisitBinary(b *ast.Binary) ExprInfo {
	left := a.AnalyzeExpr(b.Left)
	right := a.AnalyzeExpr(b.Right)

	if left.Invalid() || right.Invalid() {
		return ExprInfo{Type: types.Invalid}
	}

	// Compound assignment
	if b.Op.IsCompoundAssign() {
		if !left.Address {
			return a.Error(b.Left, "cannot assign to a non-addressable expression")
		}
		if !left.Mutable {
			return a.Error(b.Left, "cannot assign to an immutable value")
		}

		op := b.Op.CompoundAssignBase()
		right := a.AnalyzeBaseBinaryOp(b, left, right, op)

		a.ExpectType(left.Type, right, b.Right)

		return ExprInfo{
			Type:     left.Type,
			CompTime: left.CompTime && right.CompTime,
		}
	}

	// Assignment
	if b.Op == ast.Assign {
		if !left.Address {
			return a.Error(b.Left, "cannot assign to a non-addressable expression")
		}
		if !left.Mutable {
			return a.Error(b.Left, "cannot assign to an immutable value")
		}

		a.ExpectType(left.Type, right, b.Right)

		return ExprInfo{
			Type:     left.Type,
			CompTime: left.CompTime && right.CompTime,
		}
	}

	// Base
	return a.AnalyzeBaseBinaryOp(b, left, right, b.Op)
}

func (a *analyzer) AnalyzeBaseBinaryOp(b *ast.Binary, left, right ExprInfo, op ast.BinaryOp) ExprInfo {
	// core::<interface>
	if _, ok := left.Type.(*types.Primitive); !ok {
		if f, _ := GetBinaryMethod(a.ctx, op.InterfaceName(), left.Type, right.Type); f != nil {
			if p, ok := f.Returns.(*types.Param); ok && p.Associated {
				return a.Error(b, "cannot call a function which return type is not fully defined")
			}

			if op.IsRelational() {
				return ExprInfo{Type: types.PrimitiveBool}
			}

			return ExprInfo{Type: f.Returns}
		}
	}

	// Math
	if op.IsMath() {
		leftT := a.ExpectPrimitiveClass(types.IsNumeric, "numeric", left, b.Left)
		rightT := a.ExpectPrimitiveClass(types.IsNumeric, "numeric", right, b.Right)

		if leftT == types.Invalid || rightT == types.Invalid {
			return ExprInfo{Type: types.Invalid}
		}

		typ := CommonType(a.ctx, leftT, rightT)
		if typ == nil {
			return a.Error(b, "binary operator needs compatible types, got '%s' and '%s'", leftT, rightT)
		}

		return ExprInfo{
			Type:     typ,
			CompTime: left.CompTime && right.CompTime,
		}
	}

	// Bitwise
	if op.IsBitwise() {
		leftT := a.ExpectPrimitiveClass(types.IsInteger, "integer", left, b.Left)
		rightT := a.ExpectPrimitiveClass(types.IsInteger, "integer", right, b.Right)

		if leftT == types.Invalid || rightT == types.Invalid {
			return ExprInfo{Type: types.Invalid}
		}

		typ := CommonType(a.ctx, leftT, rightT)
		if typ == nil {
			return a.Error(b, "binary operator needs compatible types, got '%s' and '%s'", leftT, rightT)
		}

		return ExprInfo{
			Type:     typ,
			CompTime: left.CompTime && right.CompTime,
		}
	}

	// Boolean
	if op.IsBoolean() {
		a.ExpectType(types.PrimitiveBool, left, b.Left)
		a.ExpectType(types.PrimitiveBool, right, b.Right)

		return ExprInfo{
			Type:     types.PrimitiveBool,
			CompTime: left.CompTime && right.CompTime,
		}
	}

	// Equality
	if op.IsEquality() {
		if common := CommonType(a.ctx, left.Type, right.Type); common == nil && !left.Type.Equals(right.Type) {
			return a.Error(b, "binary operator needs compatible types, got '%s' and '%s'", left.Type, right.Type)
		}

		if !HasNativeEquality(left.Type) {
			return a.Error(b, "equality operators only work on primitive types, references, pointers, function references or enums, not %s", left.Type)
		}

		return ExprInfo{
			Type:     types.PrimitiveBool,
			CompTime: left.CompTime && right.CompTime,
		}
	}

	// Relational
	if op.IsRelational() {
		leftT := a.ExpectPrimitiveClass(types.IsNumeric, "numeric", left, b.Left)
		rightT := a.ExpectPrimitiveClass(types.IsNumeric, "numeric", right, b.Right)

		if leftT == types.Invalid || rightT == types.Invalid {
			return ExprInfo{Type: types.Invalid}
		}

		if common := CommonType(a.ctx, leftT, rightT); common == nil {
			return a.Error(b, "binary operator needs compatible types, got '%s' and '%s'", leftT, rightT)
		}

		return ExprInfo{
			Type:     types.PrimitiveBool,
			CompTime: left.CompTime && right.CompTime,
		}
	}

	// Or
	if op == ast.Or {
		leftInner := getOptionInnerType(left.Type)
		if core.IsNil(leftInner) {
			return a.Error(b.Left, "'or' operator only works on 'core::Option', not '%s'", left.Type)
		}

		a.ExpectType(leftInner, right, b.Right)

		return ExprInfo{
			Type:     leftInner,
			CompTime: left.CompTime && right.CompTime,
		}
	}

	panic("sema.analyzer.AnalyzeBaseBinaryOp() - Invalid base operator")
}

func (a *analyzer) VisitIdentifier(i *ast.Identifier) ExprInfo {
	var symbol symbols.Symbol
	var ok bool

	if WantsFunction(a.ctx, i) {
		prevDiag := a.diagnostics
		symbol, ok = a.GetSymbol(symbols.Function, i.Path)

		if !ok {
			a.diagnostics = prevDiag
		}
	}

	if !ok {
		symbol, ok = a.GetSymbol(symbols.Variable, i.Path)
		if !ok {
			return ExprInfo{Type: types.Invalid}
		}
	}

	a.sema.NodeTypes[symbol.Node] = symbol.Type

	switch symbol.Kind {
	case symbols.EnumCase:
		return ExprInfo{
			CompTime: true,
			Type:     symbol.Type,
			Node:     symbol.Node,
			Symbol:   symbol.Kind,
			Mutable:  false,
			Address:  false,
		}

	case symbols.AssociatedConst, symbols.Const:
		return ExprInfo{
			Type:     symbol.Type,
			Node:     symbol.Node,
			Symbol:   symbol.Kind,
			Mutable:  false,
			Address:  true,
			CompTime: true,
		}

	case symbols.Param, symbols.Var:
		switch symbol.Node.(type) {
		case *ast.Var, *ast.Param, *ast.Leaf:
			a.varAccessed[symbol.Node] = true
		}

		return ExprInfo{
			Type:    symbol.Type,
			Node:    symbol.Node,
			Symbol:  symbol.Kind,
			Mutable: true,
			Address: true,
		}

	case symbols.Func:
		if ast.GetAttribute[*ast.Intrinsic](symbol.Node.(*ast.Func)) != nil {
			if _, ok := i.Parent().(*ast.Call); !ok {
				a.Error(i, "intrinsic functions can only be used directly in call expressions")
			}
		}

		return ExprInfo{
			Type:     symbol.Type,
			Node:     symbol.Node,
			Symbol:   symbol.Kind,
			CompTime: true,
		}

	case symbols.UnionCase:
		// Simple
		if len(symbol.Node.(*ast.UnionCase).Fields) == 0 {
			return ExprInfo{
				Type:     symbol.Type,
				Node:     symbol.Node,
				Symbol:   symbol.Kind,
				CompTime: true,
			}
		}

		// Fields
		var sb strings.Builder

		for j, entry := range i.Path {
			if j > 0 {
				sb.WriteString("::")
			}

			sb.WriteString(entry.Name.Token.Text)
		}

		return a.Error(i, "union case with fields '%s' needs to be initialized with { }", sb.String())

	case symbols.Struct, symbols.Enum, symbols.Union, symbols.Interface, symbols.TypeParam:
		return a.Error(i, "symbol '%s' is a type and cannot be used as an expression", i.Path[len(i.Path)-1].Name.Token.Text)

	default:
		panic("sema.analyzer.VisitIdentifier() - Invalid symbol kind")
	}
}

func (a *analyzer) VisitIndex(i *ast.Index) ExprInfo {
	// Expression
	expr := a.AnalyzeExpr(i.Expr)
	if expr.Invalid() {
		return ExprInfo{Type: types.Invalid}
	}

	// Index
	index := a.AnalyzeExpr(i.Index)
	if index.Invalid() {
		return ExprInfo{Type: types.Invalid}
	}

	// core::Index[T] / core::IndexMut[T]
	var indexRefType *types.Reference

	for _, name := range GetIndexInterfaceNames(i, expr) {
		if f, _ := GetBinaryMethod(a.ctx, name, expr.Type, index.Type); f != nil {
			if ref, ok := f.Returns.(*types.Reference); ok {
				if p, ok := ref.Pointee.(*types.Param); ok && p.Associated {
					return a.Error(i.Expr, "cannot call a function which return type is not fully defined")
				}

				indexRefType = ref
				break
			} else {
				return ExprInfo{Type: types.Invalid}
			}
		}
	}

	if indexRefType != nil {
		address := expr.Address

		switch expr.Type.(type) {
		case *types.Reference, *types.Pointer:
			address = true
		}

		return ExprInfo{
			Type:    indexRefType.Pointee,
			Mutable: indexRefType.Mutable,
			Address: address,
		}
	}

	// Pointer
	if p, ok := expr.Type.(*types.Pointer); ok {
		a.ExpectPrimitiveClass(types.IsInteger, "integer", index, i.Index)

		return ExprInfo{
			Type:     p.Pointee,
			Mutable:  p.Mutable,
			Address:  true,
			CompTime: expr.CompTime && index.CompTime,
		}
	}

	// Array
	if t, ok := expr.Type.(*types.Array); ok {
		a.ExpectPrimitiveClass(types.IsInteger, "integer", index, i.Index)

		return ExprInfo{
			Type:     t.Element,
			Mutable:  expr.Mutable,
			Address:  expr.Address,
			CompTime: expr.CompTime && index.CompTime,
		}
	}

	// Tuple
	if t, ok := expr.Type.(*types.Tuple); ok {
		num, ok := i.Index.(*ast.Number)
		if !ok || (num.Token.Kind != lexer.BinaryInteger && num.Token.Kind != lexer.HexInteger && num.Token.Kind != lexer.UnsignedInteger && num.Token.Kind != lexer.SignedInteger) {
			return a.Error(i.Index, "tuples can only be indexed by literal integers")
		}

		index, err := lexer.ParseIntegerChecked(num.Token)
		if err != nil || index.Negative() {
			return a.Error(i.Index, "invalid tuple index '%s'", num.Token.Text)
		}

		if index.Unsigned() >= uint64(len(t.Types)) {
			return a.Error(i.Index, "invalid tuple index %d for tuple of size %d", index.Unsigned(), len(t.Types))
		}

		return ExprInfo{
			Type:     t.Types[index.Unsigned()],
			Mutable:  expr.Mutable,
			Address:  expr.Address,
			CompTime: expr.CompTime,
		}
	}

	// Invalid
	return a.Error(i.Expr, "expected an array, tuple, pointer or type implementing 'core::Index[T]', got '%s'", expr.Type)
}

func (a *analyzer) VisitMember(m *ast.Member) (v ExprInfo) {
	expr := a.AnalyzeExpr(m.Expr)
	if expr.Invalid() {
		return ExprInfo{Type: types.Invalid}
	}

	defer func() {
		a.CheckDeprecated(m.Name, v.Node)
	}()

	typ := expr.Type
	address := expr.Address
	mutable := expr.Mutable

	// Interface
	if t, ok := typ.(*types.Interface); ok {
		for _, method := range t.InstanceMethods {
			if method.Name == m.Name.Token.Text {
				in := a.ctx.TypeEnv.GetInterfaceNode(t)
				if in == nil {
					return ExprInfo{Type: types.Invalid}
				}

				var f *ast.Func

				for _, m := range in.Methods {
					if m.Name().Token.Text == method.Name {
						f = m
						break
					}
				}

				if f == nil {
					panic("sema.analyzer.VisitMember() - Failed to find interface method node")
				}

				methodType := a.applyMethodTypeArgs(m, method.Type, nil)

				a.sema.NodeTypes[f] = methodType
				return ExprInfo{Type: methodType, Node: f}
			}
		}

		return a.Error(m.Name, "method '%s' doesn't exist on interface '%s'", m.Name.Token.Text, t)
	}

	// Constrained type parameter
	if t, ok := typ.(*types.Param); ok {
		if len(t.Constraints) == 0 {
			return a.Error(m.Expr, "cannot call method '%s' on unconstrained type parameter '%s'", m.Name.Token.Text, t.Name)
		}

		for _, constraint := range t.Constraints {
			for _, method := range constraint.InstanceMethods {
				if method.Name != m.Name.Token.Text {
					continue
				}

				in := a.ctx.TypeEnv.GetInterfaceNode(constraint)
				if in == nil {
					return ExprInfo{Type: types.Invalid}
				}

				var f *ast.Func

				for _, mf := range in.Methods {
					if mf.Name().Token.Text == method.Name {
						f = mf
						break
					}
				}

				if f == nil {
					panic("sema.analyzer.VisitMember() - missing interface method AST node")
				}

				methodType := method.Type
				subs := []types.Substitution{{Param: constraint.SelfParam, Type: t}}
				methodType = a.applyMethodTypeArgs(m, methodType, subs)

				a.sema.NodeTypes[f] = methodType
				return ExprInfo{Type: methodType, Node: f}
			}
		}

		// Build constraint list for error message
		sb := strings.Builder{}

		for i, c := range t.Constraints {
			if i > 0 {
				sb.WriteString(" + ")
			}
			sb.WriteString(c.String())
		}

		return a.Error(m.Name, "method '%s' does not exist on constraint '%s'", m.Name.Token.Text, sb.String())
	}

	// Reference / Pointer
	if r, ok := typ.(*types.Reference); ok {
		address = true
		mutable = r.Mutable
		typ = r.Pointee
	} else if p, ok := typ.(*types.Pointer); ok {
		address = true
		mutable = p.Mutable
		typ = p.Pointee
	}

	// Tuple
	if t, ok := typ.(*types.Tuple); ok {
		if len(m.TypeArgs) > 0 {
			a.ErrorRange(ast.SliceRange(m.TypeArgs), "tuple field '%s' cannot have type arguments", m.Name.Token.Text)
		}

		name := m.Name.Token.Text
		if name == "" {
			// The member name is still being typed, so the leaf has no range.
			return a.Error(m, "invalid tuple field name")
		}
		if name[0] != '_' {
			return a.Error(m.Name, "invalid tuple field name '%s'", name)
		}

		num, err := strconv.ParseUint(name[1:], 10, 64)
		if err != nil {
			return a.Error(m.Name, "invalid tuple field name '%s'", name)
		}

		if num < uint64(len(t.Types)) {
			return ExprInfo{
				Type:     t.Types[num],
				Mutable:  mutable,
				Address:  address,
				CompTime: expr.CompTime,
			}
		}

		return a.Error(m.Name, "member '%s' doesn't exist on type '%s'", m.Name.Token.Text, t)
	}

	// Struct
	if t, ok := typ.(*types.Struct); ok {
		if field := t.Field(m.Name.Token.Text); field != nil {
			_, fieldIsFunc := field.Type.(*types.Func)

			if !WantsFunction(a.ctx, m) || fieldIsFunc {
				if a.checkVisibility && !field.Public && !slices.Equal(t.ModulePath, a.fileModPath) {
					a.Error(m.Name, "field '%s' is private", m.Name.Token.Text)
				}

				if len(m.TypeArgs) > 0 {
					a.ErrorRange(ast.SliceRange(m.TypeArgs), "field '%s' cannot have type arguments", m.Name.Token.Text)
				}

				return ExprInfo{
					Type:     field.Type,
					Node:     a.resolveStructFieldNode(t, m.Name.Token.Text),
					Mutable:  mutable,
					Address:  address,
					CompTime: expr.CompTime,
				}
			}
		}

		// Instance method
		if sym, subs, ok := a.ctx.TypeEnv.GetInstanceMethodWithSubs(t, m.Name.Token.Text); ok {
			if a.checkVisibility && !sym.Public && !slices.Equal(t.ModulePath, a.fileModPath) {
				a.Error(m.Name, "method '%s' is private", m.Name.Token.Text)
			}

			methodType := a.applyMethodTypeArgs(m, sym.Type.(*types.Func), subs)

			a.sema.NodeTypes[sym.Node] = methodType
			return ExprInfo{Type: methodType, Node: sym.Node}
		}

		return a.Error(m.Name, "member '%s' doesn't exist on type '%s'", m.Name.Token.Text, t)
	}

	// Enum
	if t, ok := typ.(*types.Enum); ok {
		// Instance method
		if sym, ok := a.ctx.TypeEnv.GetInstanceMethod(t, m.Name.Token.Text); ok {
			if a.checkVisibility && !sym.Public && !slices.Equal(t.ModulePath, a.fileModPath) {
				a.Error(m.Name, "method '%s' is private", m.Name.Token.Text)
			}

			methodType := a.applyMethodTypeArgs(m, sym.Type.(*types.Func), nil)

			a.sema.NodeTypes[sym.Node] = methodType
			return ExprInfo{Type: methodType, Node: sym.Node}
		}

		return a.Error(m.Name, "member '%s' doesn't exist on type '%s'", m.Name.Token.Text, t)
	}

	// Union
	if t, ok := typ.(*types.Union); ok {
		// Instance method
		if sym, subs, ok := a.ctx.TypeEnv.GetInstanceMethodWithSubs(t, m.Name.Token.Text); ok {
			if a.checkVisibility && !sym.Public && !slices.Equal(t.ModulePath, a.fileModPath) {
				a.Error(m.Name, "method '%s' is private", m.Name.Token.Text)
			}

			methodType := a.applyMethodTypeArgs(m, sym.Type.(*types.Func), subs)

			a.sema.NodeTypes[sym.Node] = methodType
			return ExprInfo{Type: methodType, Node: sym.Node}
		}

		return a.Error(m.Name, "member '%s' doesn't exist on type '%s'", m.Name.Token.Text, t)
	}

	return a.Error(m.Expr, "expected a tuple, struct, enum, union or a reference / pointer to one, got '%s'", expr.Type)
}

func (a *analyzer) resolveStructFieldNode(t *types.Struct, name string) *ast.Field {
	lookup := t
	if t.Generic != nil {
		lookup = t.Generic
	}

	if structNode := a.ctx.TypeEnv.GetStructNode(lookup); structNode != nil {
		for _, f := range structNode.Fields {
			if f.Name.Token.Text == name {
				return f
			}
		}
	}

	return nil
}

// applyMethodTypeArgs substitutes a method's own type parameters using the type
// arguments written on the member access (m.TypeArgs), composing them with the
// receiver's generic substitutions (structSubs) in a single instantiation. The
// input `f` must be the canonical method template (whose TypeParams are intact).
// It emits diagnostics when the method is generic but no type arguments are
// given, when it is not generic but type arguments are, or when the count is
// wrong.
func (a *analyzer) applyMethodTypeArgs(m *ast.Member, f *types.Func, structSubs []types.Substitution) *types.Func {
	name := m.Name.Token.Text

	if len(f.TypeParams) == 0 {
		if len(m.TypeArgs) > 0 {
			a.ErrorRange(ast.SliceRange(m.TypeArgs), "method '%s' does not take type arguments", name)
		}

		if len(structSubs) > 0 {
			return a.ctx.Instantiations.Get(f, structSubs).(*types.Func)
		}

		return f
	}

	// f is the canonical template; compose the receiver substitutions with the
	// method's own type arguments so struct and method params resolve together.
	subs := append([]types.Substitution{}, structSubs...)

	if len(m.TypeArgs) == 0 {
		a.Error(m.Name, "generic method '%s' requires type arguments, use '%s:[...]' to specify them", name, name)

		if len(subs) > 0 {
			return a.ctx.Instantiations.Get(f, subs).(*types.Func)
		}

		return f
	}

	if len(f.TypeParams) != len(m.TypeArgs) {
		a.ErrorRange(ast.SliceRange(m.TypeArgs), "method '%s' expects %d type arguments, got %d", name, len(f.TypeParams), len(m.TypeArgs))

		if len(subs) > 0 {
			return a.ctx.Instantiations.Get(f, subs).(*types.Func)
		}

		return f
	}

	// Build the method's own substitutions from the given type arguments
	base := len(subs)

	for i, param := range f.TypeParams {
		arg := a.ResolveTypeArgument(m.TypeArgs[i])
		subs = append(subs, types.Substitution{Param: param, Type: arg})
	}

	// Check the method type-param constraints
	for i, param := range f.TypeParams {
		for _, constraint := range param.Constraints {
			if in, ok := a.ctx.Instantiations.Substitute(constraint, subs).(*types.Interface); ok {
				a.CheckConstraint(subs[base+i].Type, in, m.TypeArgs[i])
			}
		}
	}

	return a.ctx.Instantiations.Substitute(f, subs).(*types.Func)
}

func (a *analyzer) VisitCall(c *ast.Call) ExprInfo {
	expr := a.AnalyzeExpr(c.Callee)
	if expr.Invalid() {
		return ExprInfo{Type: types.Invalid}
	}

	if f, ok := expr.Type.(*types.Func); ok {
		params := f.Params

		if funcNode, ok := expr.Node.(*ast.Func); ok {
			// Build substitutions
			var subs []types.Substitution

			// Generic receiver
			if funcNode.IsMethod() {
				if member, ok := c.Callee.(*ast.Member); ok {
					receiverType := a.exprInfos[member.Expr].Type

					if r, ok := receiverType.(*types.Reference); ok {
						receiverType = r.Pointee
					} else if p, ok := receiverType.(*types.Pointer); ok {
						receiverType = p.Pointee
					}

					implNode, isImplMethod := funcNode.Parent().(*ast.Impl)
					if s, ok := receiverType.(*types.Struct); ok && s.Generic != nil &&
						isImplMethod && len(implNode.TypeParams) > 0 {
						subs = append(subs, s.Substitutions...)

						// Check that type args satisfy the impl's type param constraints
						template := s.Generic

						if len(template.TypeParams) == len(implNode.TypeParams) {
							for i, typeParam := range implNode.TypeParams {
								if resolvedParam, ok := a.sema.NodeTypes[typeParam].(*types.Param); ok {
									for _, constraint := range resolvedParam.Constraints {
										for _, sub := range s.Substitutions {
											if sub.Param == template.TypeParams[i] {
												substituted := a.ctx.Instantiations.Substitute(constraint, []types.Substitution{{Param: resolvedParam, Type: sub.Type}}).(*types.Interface)
												a.CheckConstraint(sub.Type, substituted, c.Callee)
												break
											}
										}
									}
								}
							}
						}
					}
				}
			}

			// Instantiate
			if len(subs) > 0 {
				f = a.ctx.Instantiations.Substitute(f, subs).(*types.Func)
				a.sema.NodeTypes[funcNode] = f
				a.sema.NodeTypes[c] = f
			}

			params = f.Params

			if funcNode.Receiver != nil {
				params = params[1:]

				if funcNode.Receiver.Mutable {
					if member, ok := c.Callee.(*ast.Member); ok {
						info := a.exprInfos[member.Expr]

						switch t := info.Type.(type) {
						case *types.Reference:
							if !t.Mutable {
								a.Error(member.Expr, "cannot call mutable method '%s' on an immutable reference", funcNode.Name().Token.Text)
							}

						case *types.Pointer:
							if !t.Mutable {
								a.Error(member.Expr, "cannot call mutable method '%s' on an immutable pointer", funcNode.Name().Token.Text)
							}

						case *types.Interface:
							if !t.Mutable {
								a.Error(member.Expr, "cannot call mutable method '%s' on an immutable interface", funcNode.Name().Token.Text)
							}

						case *types.Param:
							// Find which constraint owns this method and check its mutability
							if parentIface, ok := funcNode.Parent().(*ast.Interface); ok {
								for _, constraint := range t.Constraints {
									if a.ctx.TypeEnv.GetInterfaceNode(constraint) == parentIface && !constraint.Mutable {
										a.Error(member.Expr, "cannot call mutable method '%s' on type parameter '%s' with immutable constraint '%s'", funcNode.Name().Token.Text, t.Name, constraint)
										break
									}
								}
							}

						default:
							if info.Address && !info.Mutable {
								a.Error(member.Expr, "cannot call mutable method '%s' on an immutable value", funcNode.Name().Token.Text)
							}
						}
					}
				}
			}
		}

		// Return value
		if p, ok := f.Returns.(*types.Param); ok && p.Associated {
			return a.Error(c.Callee, "cannot call a function which return type is not fully defined")
		}

		// Arguments
		fixed := len(params)
		if f.Variadic && fixed > 0 {
			fixed--
		}

		if f.Variadic || f.VarArgs {
			if len(c.Args) < fixed {
				a.Error(c.Callee, "expected at least %d arguments, got %d", fixed, len(c.Args))
			}
		} else if len(c.Args) != len(params) {
			a.Error(c.Callee, "expected %d arguments, got %d", len(params), len(c.Args))
		}

		// Fixed parameters
		for i := 0; i < min(len(c.Args), fixed); i++ {
			arg := a.AnalyzeExpr(c.Args[i])
			if arg.Invalid() {
				continue
			}

			if p, ok := c.Args[i].(*ast.Postfix); ok && p.Op == ast.Spread {
				a.Error(p, "spread operator can only be used as a variadic argument of a call")
				continue
			}

			a.ExpectCallArgType(params[i], arg, c.Args[i])
		}

		// Extra arguments
		if f.Variadic {
			elem := f.VariadicElement()

			for i := fixed; i < len(c.Args); i++ {
				arg := a.AnalyzeExpr(c.Args[i])
				if arg.Invalid() {
					continue
				}

				if p, ok := c.Args[i].(*ast.Postfix); ok && p.Op == ast.Spread {
					if len(c.Args)-fixed > 1 {
						a.Error(c.Args[i], "spread operator cannot be mixed with other variadic values")
						break
					}

					a.ExpectType(params[fixed], arg, c.Args[i])
					break
				}

				if types.IsNonValue(arg.Type) {
					a.Error(c.Args[i], "'%s' is not allowed as a variadic argument", arg.Type)
					continue
				}

				a.ExpectCallArgType(elem, arg, c.Args[i])
			}
		} else {
			for i := fixed; i < len(c.Args); i++ {
				arg := a.AnalyzeExpr(c.Args[i])

				if p, ok := c.Args[i].(*ast.Postfix); ok && p.Op == ast.Spread {
					a.Error(p, "spread operator can only be used as a variadic argument of a call")
					continue
				}

				if types.IsNonValue(arg.Type) {
					a.Error(c.Args[i], "'%s' is not allowed as a C var args argument", arg.Type)
				}
			}
		}

		return ExprInfo{Type: f.Returns}
	}

	return a.Error(c.Callee, "expected a function, got '%s'", expr.Type)
}

func (a *analyzer) VisitCast(c *ast.Cast) ExprInfo {
	// Resolve the target type first, so that it is available in 'nodeTypes'
	// when 'WantsFunction' is consulted while analyzing the expression
	to := a.ResolveAndAnalyzeType(c.Type)

	expr := a.AnalyzeExpr(c.Expr)
	if expr.Invalid() {
		return ExprInfo{Type: types.Invalid}
	}

	if to == types.Invalid {
		return ExprInfo{Type: types.Invalid}
	}

	if kind, ok := GetExplicitCast(a.ctx, expr, to); ok {
		switch kind {
		case InterfaceToOptionReference, InterfaceToOptionInterface:
			opt := a.ctx.Instantiations.Get(a.ctx.Builtins.Option, []types.Substitution{{
				Param: a.ctx.Builtins.Option.TypeParams[0],
				Type:  to,
			}})

			return ExprInfo{
				Type:     opt,
				CompTime: expr.CompTime && kind.CompTime(),
			}

		default:
			return ExprInfo{
				Type:     to,
				CompTime: expr.CompTime && kind.CompTime(),
			}
		}
	}

	return a.Error(c, "'%s' cannot be cast to '%s'", expr.Type, to)
}

func (a *analyzer) VisitBadExpr(_ *ast.BadExpr) ExprInfo {
	return ExprInfo{Type: types.Invalid}
}

// Utils

func ContainsPointer(typ types.Type) bool {
	switch typ := typ.(type) {
	case *types.Pointer, *types.Reference, *types.Func, *types.Interface:
		return true

	case *types.Array:
		return typ.Size != 0 && ContainsPointer(typ.Element)

	case *types.Tuple:
		return slices.ContainsFunc(typ.Types, ContainsPointer)

	case *types.Struct:
		for _, field := range typ.Fields {
			if ContainsPointer(field.Type) {
				return true
			}
		}

	case *types.Union:
		for _, c := range typ.Cases {
			for _, field := range c.Fields {
				if ContainsPointer(field.Type) {
					return true
				}
			}
		}
	}

	return false
}

func HasEquality(ctx *Context, typ types.Type) bool {
	if HasNativeEquality(typ) {
		return true
	}

	f, _ := GetBinaryMethod(ctx, ast.Equal.InterfaceName(), typ, typ)
	return f != nil
}

func HasNativeEquality(typ types.Type) bool {
	switch typ.(type) {
	case *types.Null, *types.Integer, *types.Primitive, *types.Reference, *types.Pointer, *types.Func, *types.Enum, *types.Interface:
		return true

	default:
		return false
	}
}

func GetIndexInterfaceNames(i *ast.Index, base ExprInfo) []string {
	if !indexBaseMutable(base) {
		return []string{"core::Index"}
	}

	if exprContextMutating(i) {
		return []string{"core::IndexMut", "core::Index"}
	}

	return []string{"core::Index", "core::IndexMut"}
}

func exprContextMutating(expr ast.Expr) bool {
	switch parent := expr.Parent().(type) {
	case *ast.Prefix:
		return parent.Op == ast.AddressOf || parent.Op.Mutating()
	case *ast.Postfix:
		return parent.Op.Mutating()
	case *ast.Binary:
		return parent.Left == expr && (parent.Op == ast.Assign || parent.Op.IsCompoundAssign())
	case *ast.Index:
		return parent.Expr == expr && exprContextMutating(parent)
	case *ast.Member:
		return parent.Expr == expr && exprContextMutating(parent)

	case *ast.Call:
		// A method call may require a mutable receiver, since the method isn't resolved
		// yet, prefer a mutable reference and fall back to an immutable one
		return parent.Callee == expr

	default:
		return false
	}
}

func indexBaseMutable(info ExprInfo) bool {
	switch t := info.Type.(type) {
	case *types.Reference:
		return t.Mutable
	case *types.Pointer:
		return t.Mutable
	default:
		return info.Mutable
	}
}

func GetUnaryMethod(ctx *Context, inName string, calleeType types.Type) (*types.Func, string) {
	if inName == "" {
		return nil, ""
	}

	if param, ok := calleeType.(*types.Param); ok {
		for _, in := range param.Constraints {
			if in.Name == inName {
				return in.InstanceMethods[0].Type, in.InstanceMethods[0].Name
			}
		}

		return nil, ""
	}

	if ptr, ok := calleeType.(*types.Pointer); ok {
		calleeType = ptr.Pointee
	}

	for _, in := range ctx.TypeEnv.GetConformances(calleeType) {
		if in.Name == inName {
			if sym, subs, ok := ctx.TypeEnv.GetInstanceMethodWithSubs(calleeType, in.InstanceMethods[0].Name); ok {
				fTyp := sym.Type
				if len(subs) > 0 {
					fTyp = ctx.Instantiations.Get(fTyp, subs).(*types.Func)
				}

				return fTyp.(*types.Func), sym.Name
			}
		}
	}

	return nil, ""
}

func GetBinaryMethod(ctx *Context, inName string, calleeType types.Type, rhsType types.Type) (*types.Func, string) {
	if inName == "" {
		return nil, ""
	}

	if param, ok := calleeType.(*types.Param); ok {
		for _, in := range param.Constraints {
			if in.Name == inName && len(in.Substitutions) == 1 {
				if _, ok := GetImplicitCast(ctx, ExprInfo{Type: rhsType}, in.Substitutions[0].Type); ok {
					return in.InstanceMethods[0].Type, in.InstanceMethods[0].Name
				}
			}
		}

		return nil, ""
	}

	switch typ := calleeType.(type) {
	case *types.Reference:
		calleeType = typ.Pointee
	case *types.Pointer:
		calleeType = typ.Pointee
	}

	for _, in := range ctx.TypeEnv.GetConformances(calleeType) {
		if in.Name == inName && len(in.Substitutions) == 1 {
			if _, ok := GetImplicitCast(ctx, ExprInfo{Type: rhsType}, in.Substitutions[0].Type); ok {
				if sym, subs, ok := ctx.TypeEnv.GetInstanceMethodWithSubs(calleeType, in.InstanceMethods[0].Name); ok {
					fTyp := sym.Type
					if len(subs) > 0 {
						fTyp = ctx.Instantiations.Get(fTyp, subs).(*types.Func)
					}

					return fTyp.(*types.Func), sym.Name
				}
			}
		}
	}

	return nil, ""
}

func (a *analyzer) AddressDerivedFromRawPointer(node ast.Expr) bool {
	switch e := node.(type) {
	case *ast.Member:
		return a.AddressDerivedFromRawPointer(e.Expr)

	case *ast.Index:
		if _, ok := a.exprInfos[e.Expr].Type.(*types.Pointer); ok {
			return true
		}

		return a.AddressDerivedFromRawPointer(e.Expr)

	case *ast.Prefix:
		if e.Op != ast.Dereference {
			return false
		}

		_, isRaw := a.exprInfos[e.Expr].Type.(*types.Pointer)
		return isRaw

	default:
		return false
	}
}

// WantsFunction reports whether the position of `node` expects a function
// value. `nodeTypes` and `exprInfos` are the analysis maps of the file the
// node belongs to.
//
// Callers must make sure types read from `nodeTypes` (Var, Const, Cast) have
// been resolved before this is consulted, see VisitCast for the ordering
// requirement.
func WantsFunction(ctx *Context, node ast.Node) bool {
	// Callee
	if parent, ok := node.Parent().(*ast.Call); ok && parent.Callee == node {
		return true
	}

	// Wanted type of parent
	if typ, ok := GetWantedTypeOfParent(ctx, node); ok {
		return TypeWantsFunction(typ)
	}

	return false
}

// TypeWantsFunction reports whether `typ` is a function type, unwrapping
// 'core::Option'.
func TypeWantsFunction(typ types.Type) bool {
	if inner := getOptionInnerType(typ); inner != nil {
		typ = inner
	}

	_, ok := typ.(*types.Func)
	return ok
}

func GetWantedTypeOfParent(ctx *Context, node ast.Node) (types.Type, bool) {
	data := ctx.Files[ast.GetFile(node)]

	switch parent := node.Parent().(type) {
	case *ast.Const:
		if parent.Value == node && !core.IsNil(parent.Type) {
			return data.NodeTypes[parent.Type], true
		}

	case *ast.Var:
		if parent.Initializer == node && !core.IsNil(parent.Type) {
			return data.NodeTypes[parent.Type], true
		}

	case *ast.Return:
		f := ast.GetClosestParent[*ast.Func](parent)

		fn, ok := data.NodeTypes[f].(*types.Func)
		if !ok {
			return nil, false
		}

		return fn.Returns, true

	case *ast.Call:
		for i, arg := range parent.Args {
			if arg == node {
				if f, ok := data.ExprInfos[parent.Callee].Type.(*types.Func); ok {
					if f.HasReceiver {
						i++
					}

					if i < len(f.Params) {
						return f.Params[i], true
					}
				}
			}
		}

	case *ast.Index:
		if parent.Index == node {
			expr := data.ExprInfos[parent.Expr]

			for _, name := range GetIndexInterfaceNames(parent, expr) {
				calleeType := expr.Type

				switch typ := calleeType.(type) {
				case *types.Reference:
					calleeType = typ.Pointee
				case *types.Pointer:
					calleeType = typ.Pointee
				}

				for _, in := range ctx.TypeEnv.GetConformances(calleeType) {
					if in.Name == name && len(in.Substitutions) == 1 {
						return in.Substitutions[0].Type, true
					}
				}
			}
		}

	case *ast.Binary:
		if (parent.Op == ast.Assign || parent.Op.IsCompoundAssign()) && parent.Right == node {
			return data.ExprInfos[parent.Left].Type, true
		}

	case *ast.Cast:
		return data.NodeTypes[parent.Type], true

	case *ast.FieldInitializer:
		return data.ExprInfos[parent].Type, true

	case *ast.ArrayInitializer:
		return data.NodeTypes[parent.Type], true

	case *ast.TupleInitializer:
		if t, ok := data.ExprInfos[parent].Type.(*types.Tuple); ok {
			for i, value := range parent.Values {
				if value == node && i < len(t.Types) {
					return t.Types[i], true
				}
			}
		}
	}

	return nil, false
}

func (a *analyzer) AnalyzeExpr(expr ast.Expr) ExprInfo {
	if core.IsNil(expr) {
		return ExprInfo{}
	}

	info := ast.VisitExpr(a, expr)
	a.exprInfos[expr] = info

	return info
}
