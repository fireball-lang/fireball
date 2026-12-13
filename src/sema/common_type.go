package sema

import (
	"fireball/ast"
	"fireball/core"
	"fireball/lexer"
	"fireball/symbols"
	"fireball/types"
	"math"
)

// Visitor

func (c *common) VisitNeverType(t *ast.NeverType) types.Type {
	c.sema.NodeTypes[t] = types.NeverType
	return types.NeverType
}

func (c *common) VisitPrimitiveType(t *ast.PrimitiveType) types.Type {
	typ := types.GetPrimitive(t.Kind)

	c.sema.NodeTypes[t] = typ
	return typ
}

func (c *common) VisitArrayType(t *ast.ArrayType) types.Type {
	if typ := c.sema.NodeTypes[t]; !core.IsNil(typ) {
		return typ
	}

	element := c.ResolveAndAnalyzeType(t.Type)
	if element == types.Invalid {
		return types.Invalid
	}
	if types.IsNonValue(element) {
		return c.Error(t, "arrays of '%s' are not allowed", element).Type
	}

	size, err := lexer.ParseIntegerChecked(t.Size)
	if err != nil {
		return c.Error(t, "array size is out of range").Type
	}
	if size.Negative() {
		return c.Error(t, "array size cannot be negative").Type
	}
	if size.Raw() == 0 {
		return c.Error(t, "zero-sized arrays are not allowed").Type
	}
	if size.Raw() > math.MaxUint32 {
		return c.Error(t, "array size cannot be bigger than an unsigned 32-bit integer").Type
	}

	typ := &types.Array{
		Size:    uint32(size.Raw()),
		Element: element,
	}

	c.sema.NodeTypes[t] = typ
	return typ
}

func (c *common) VisitTupleType(t *ast.TupleType) types.Type {
	if len(t.Types) == 0 {
		return c.Error(t, "tuples cannot be empty").Type
	}

	if typ := c.sema.NodeTypes[t]; !core.IsNil(typ) {
		return typ
	}

	typ := &types.Tuple{
		Types: make([]types.Type, len(t.Types)),
	}

	for i, t := range t.Types {
		tTyp := c.ResolveAndAnalyzeType(t)

		if types.IsNonValue(tTyp) {
			c.Error(t, "'%s' is not allowed inside a tuple", tTyp)
			tTyp = types.Invalid
		}

		typ.Types[i] = tTyp
	}

	c.sema.NodeTypes[t] = typ
	return typ
}

func (c *common) VisitReferenceType(t *ast.ReferenceType) types.Type {
	if typ := c.sema.NodeTypes[t]; !core.IsNil(typ) {
		return typ
	}

	pointee := c.ResolveAndAnalyzeType(t.Pointee)
	if pointee == types.Invalid {
		return types.Invalid
	}
	if pointee == types.NeverType {
		return c.Error(t, "references of 'never' are not allowed").Type
	}

	typ := &types.Reference{
		Mutable: t.Mutable,
		Pointee: pointee,
	}

	c.sema.NodeTypes[t] = typ
	return typ
}

func (c *common) VisitPointerType(t *ast.PointerType) types.Type {
	if typ := c.sema.NodeTypes[t]; !core.IsNil(typ) {
		return typ
	}

	pointee := c.ResolveAndAnalyzeType(t.Pointee)
	if pointee == types.Invalid {
		return types.Invalid
	}
	if pointee == types.NeverType {
		return c.Error(t, "pointers of 'never' are not allowed").Type
	}

	typ := &types.Pointer{
		Mutable: t.Mutable,
		Pointee: pointee,
	}

	c.sema.NodeTypes[t] = typ
	return typ
}

func (c *common) VisitFuncType(t *ast.FuncType) types.Type {
	if typ := c.sema.NodeTypes[t]; !core.IsNil(typ) {
		return typ
	}

	params := make([]types.Type, len(t.Params))

	variadic := false
	varArgs := t.VarArgs

	for i, param := range t.Params {
		if _, ok := param.Type.(*ast.VariadicType); ok {
			if i < len(t.Params)-1 || varArgs {
				errNode := ast.Node(param.Name)
				if param.Name == nil {
					errNode = param.Type
				}

				c.Error(errNode, "only the last parameter can be variadic")
			}

			if i == len(t.Params)-1 {
				variadic = true
				varArgs = false
			}
		}

		typ := c.ResolveAndAnalyzeType(param.Type)

		if types.IsNonValue(typ) {
			c.Error(param.Type, "'%s' is not allowed as a parameter", typ)
			typ = types.Invalid
		}

		params[i] = typ
	}

	typ := &types.Func{
		Params:   params,
		Variadic: variadic,
		VarArgs:  varArgs,
		Returns:  c.ResolveAndAnalyzeType(t.Returns),
	}

	c.sema.NodeTypes[t] = typ
	return typ
}

func (c *common) VisitIdentifierType(t *ast.IdentifierType) types.Type {
	// Get symbol for path
	symbol, ok := c.GetSymbol(symbols.Type, t.Path)
	if !ok {
		return types.Invalid
	}

	// Check nodeTypes for an existing type
	cached := c.sema.NodeTypes[t]
	if !core.IsNil(cached) {
		return cached
	}

	switch symbol.Kind {
	case symbols.TypeAlias:
		a := symbol.Type.(*types.Alias)

		if core.IsNil(a.Type) {
			return c.Error(t, "cannot resolve type alias '%s', aliases must be declared before use", symbol.Name).Type
		}

		c.sema.NodeTypes[t] = a.Type
		return a.Type

	case symbols.Struct:
		s := symbol.Type.(*types.Struct)

		if t.Mutable {
			c.Error(t, "struct type '%s' cannot be mutable", s)
		}

		c.sema.NodeTypes[t] = s
		return s

	case symbols.Enum:
		if t.Mutable {
			c.Error(t, "enum type '%s' cannot be mutable", symbol.Name)
		}

		c.sema.NodeTypes[t] = symbol.Type
		return symbol.Type

	case symbols.Union:
		if t.Mutable {
			c.Error(t, "union type '%s' cannot be mutable", symbol.Name)
		}

		c.sema.NodeTypes[t] = symbol.Type
		return symbol.Type

	case symbols.Interface:
		in := symbol.Type.(*types.Interface)

		if t.Mutable {
			in = in.AsMutable()
		}

		c.sema.NodeTypes[t] = in
		return in

	case symbols.TypeParam:
		if t.Mutable {
			c.Error(t, "type parameter '%s' cannot be mutable", symbol.Name)
		}

		c.sema.NodeTypes[t] = symbol.Type
		return symbol.Type

	case symbols.Func, symbols.Param, symbols.Var:
		c.Error(t, "'%s' cannot be used as a type", t.Path[len(t.Path)-1].Name.Token.Text)
		return types.Invalid

	default:
		panic("sema.analyzer.VisitIdentifierType() - Invalid kind")
	}
}

func (c *common) VisitSelfType(t *ast.SelfType) types.Type {
	if typ := c.sema.NodeTypes[t]; !core.IsNil(typ) {
		return typ
	}

	if c.selfType == nil {
		return c.Error(t, "'Self' can only be used inside an impl or interface block").Type
	}

	c.sema.NodeTypes[t] = c.selfType
	return c.selfType
}

func (c *common) VisitOptionType(t *ast.OptionType) types.Type {
	if typ := c.sema.NodeTypes[t]; !core.IsNil(typ) {
		return typ
	}

	path := []*ast.IdentifierEntry{
		{
			Name: &ast.Leaf{Token: lexer.Token{Text: "core"}},
		},
		{
			Name:     &ast.Leaf{Token: lexer.Token{Text: "Option"}},
			TypeArgs: []ast.Type{t.Type},
		},
	}

	symbol, ok := c.GetSymbol(symbols.Type, path)
	if !ok {
		panic("sema.common.VisitOptionType() - Failed to find 'core::Option'")
	}

	c.sema.NodeTypes[t] = symbol.Type
	return symbol.Type
}

func (c *common) VisitSliceType(t *ast.SliceType) types.Type {
	if typ := c.sema.NodeTypes[t]; !core.IsNil(typ) {
		return typ
	}

	name := "Slice"
	if t.Mutable {
		name = "MutSlice"
	}

	path := []*ast.IdentifierEntry{
		{
			Name: &ast.Leaf{Token: lexer.Token{Text: "core"}},
		},
		{
			Name:     &ast.Leaf{Token: lexer.Token{Text: name}},
			TypeArgs: []ast.Type{t.Type},
		},
	}

	symbol, ok := c.GetSymbol(symbols.Type, path)
	if !ok {
		panic("sema.common.VisitSliceType() - Failed to find 'core::" + name + "'")
	}

	c.sema.NodeTypes[t] = symbol.Type
	return symbol.Type
}

func (c *common) VisitVariadicType(t *ast.VariadicType) types.Type {
	if typ := c.sema.NodeTypes[t]; !core.IsNil(typ) {
		return typ
	}

	// Check type
	elem := c.ResolveAndAnalyzeType(t.Type)
	if elem == types.Invalid {
		c.sema.NodeTypes[t] = types.Invalid
		return types.Invalid
	}

	if types.IsNonValue(elem) {
		c.Error(t, "'%s' is not allowed as a variadic element type", elem)
		c.sema.NodeTypes[t] = types.Invalid
		return types.Invalid
	}

	// Build underlying slice
	path := []*ast.IdentifierEntry{
		{
			Name: &ast.Leaf{Token: lexer.Token{Text: "core"}},
		},
		{
			Name:     &ast.Leaf{Token: lexer.Token{Text: "Slice"}},
			TypeArgs: []ast.Type{t.Type},
		},
	}

	symbol, ok := c.GetSymbol(symbols.Type, path)
	if !ok {
		panic("sema.common.VisitVariadicType() - Failed to find 'core::Slice'")
	}

	c.sema.NodeTypes[t] = symbol.Type
	return symbol.Type
}

func (c *common) VisitBadType(t *ast.BadType) types.Type {
	c.sema.NodeTypes[t] = types.Invalid
	return types.Invalid
}

// Utils

func (c *common) ResolveAndAnalyzeType(typ ast.Type) types.Type {
	return ast.VisitType(c, typ)
}
