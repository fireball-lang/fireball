package sema

import (
	"fireball/ast"
	"fireball/core"
	"fireball/lexer"
	"fireball/types"
	"fmt"
	"strconv"
	"strings"
)

type DeriveBuilder struct {
	target DeriveTarget
	impl   *ast.Impl
}

func newDeriveBuilder(target DeriveTarget) *DeriveBuilder {
	return &DeriveBuilder{target: target}
}

func (b *DeriveBuilder) range_() core.Range {
	if b.target.Token == nil {
		return core.Range{}
	}

	return b.target.Token.Range()
}

func (b *DeriveBuilder) leaf(text string) *ast.Leaf {
	return &ast.Leaf{
		Token: lexer.Token{
			Kind:  lexer.Identifier,
			Text:  text,
			Range: b.range_(),
		},
	}
}

func (b *DeriveBuilder) SelfType() *ast.SelfType {
	t := &ast.SelfType{}
	t.Range_ = b.range_()
	return t
}

func (b *DeriveBuilder) Primitive(kind types.PrimitiveKind) *ast.PrimitiveType {
	t := &ast.PrimitiveType{Kind: kind}
	t.Range_ = b.range_()
	return t
}

func (b *DeriveBuilder) BadType() *ast.BadType {
	t := &ast.BadType{}
	t.Range_ = b.range_()
	return t
}

func (b *DeriveBuilder) IdentifierType(path []string, typeArgs ...ast.Type) *ast.IdentifierType {
	t := &ast.IdentifierType{}
	t.Range_ = b.range_()

	for i, name := range path {
		entry := &ast.IdentifierEntry{Name: b.leaf(name)}
		entry.Range_ = b.range_()

		if i == len(path)-1 {
			entry.TypeArgs = typeArgs
		}

		t.Path = append(t.Path, entry)
	}

	return t
}

func (b *DeriveBuilder) TargetType() ast.Type {
	var typeArgs []ast.Type

	switch decl := b.target.Decl.(type) {
	case *ast.Struct:
		for _, param := range decl.TypeParams {
			typeArgs = append(typeArgs, b.IdentifierType([]string{param.Name.Token.Text}))
		}

	case *ast.Union:
		for _, param := range decl.TypeParams {
			typeArgs = append(typeArgs, b.IdentifierType([]string{param.Name.Token.Text}))
		}
	}

	return b.IdentifierType([]string{b.target.Decl.Name().Token.Text}, typeArgs...)
}

func (b *DeriveBuilder) CloneTypeParams(params []*ast.TypeParam) []*ast.TypeParam {
	if len(params) == 0 {
		return nil
	}

	result := make([]*ast.TypeParam, len(params))

	for i, param := range params {
		cloned := &ast.TypeParam{Name: b.leaf(param.Name.Token.Text)}
		cloned.Range_ = b.range_()

		for _, constraint := range param.Constraints {
			cloned.Constraints = append(cloned.Constraints, b.CloneType(constraint))
		}

		result[i] = cloned
	}

	return result
}

func (b *DeriveBuilder) CloneType(typ ast.Type) ast.Type {
	switch typ := typ.(type) {
	case *ast.NeverType:
		t := &ast.NeverType{}
		t.Range_ = b.range_()
		return t

	case *ast.PrimitiveType:
		return b.Primitive(typ.Kind)

	case *ast.ArrayType:
		t := &ast.ArrayType{
			Size: lexer.Token{
				Kind:  typ.Size.Kind,
				Text:  typ.Size.Text,
				Range: b.range_(),
			},
			Type: b.CloneType(typ.Type),
		}
		t.Range_ = b.range_()
		return t

	case *ast.TupleType:
		t := &ast.TupleType{}
		t.Range_ = b.range_()

		for _, elem := range typ.Types {
			t.Types = append(t.Types, b.CloneType(elem))
		}

		return t

	case *ast.ReferenceType:
		t := &ast.ReferenceType{
			Mutable: typ.Mutable,
			Pointee: b.CloneType(typ.Pointee),
		}
		t.Range_ = b.range_()
		return t

	case *ast.PointerType:
		t := &ast.PointerType{
			Mutable: typ.Mutable,
			Pointee: b.CloneType(typ.Pointee),
		}
		t.Range_ = b.range_()
		return t

	case *ast.FuncType:
		t := &ast.FuncType{VarArgs: typ.VarArgs}
		t.Range_ = b.range_()

		for _, param := range typ.Params {
			cloned := &ast.Param{Type: b.CloneType(param.Type)}
			cloned.Range_ = b.range_()

			if param.Name != nil {
				cloned.Name = b.leaf(param.Name.Token.Text)
			}

			t.Params = append(t.Params, cloned)
		}

		t.Returns = b.CloneType(typ.Returns)
		return t

	case *ast.IdentifierType:
		t := &ast.IdentifierType{Mutable: typ.Mutable}
		t.Range_ = b.range_()

		for _, entry := range typ.Path {
			cloned := &ast.IdentifierEntry{Name: b.leaf(entry.Name.Token.Text)}
			cloned.Range_ = b.range_()

			for _, arg := range entry.TypeArgs {
				cloned.TypeArgs = append(cloned.TypeArgs, b.CloneType(arg))
			}

			t.Path = append(t.Path, cloned)
		}

		return t

	case *ast.SelfType:
		return b.SelfType()

	case *ast.OptionType:
		t := &ast.OptionType{Type: b.CloneType(typ.Type)}
		t.Range_ = b.range_()
		return t

	case *ast.SliceType:
		t := &ast.SliceType{Mutable: typ.Mutable, Type: b.CloneType(typ.Type)}
		t.Range_ = b.range_()
		return t

	case *ast.VariadicType:
		t := &ast.VariadicType{Type: b.CloneType(typ.Type)}
		t.Range_ = b.range_()
		return t

	case *ast.BadType:
		return b.BadType()

	default:
		panic(fmt.Sprintf("sema.DeriveBuilder.CloneType() - Invalid type '%T'", typ))
	}
}

func (b *DeriveBuilder) TypeFromTypes(typ types.Type) ast.Type {
	if typ == nil || typ == types.Invalid {
		return b.BadType()
	}

	if b.target.Type != nil && typ.Equals(b.target.Type) {
		return b.SelfType()
	}

	switch typ := typ.(type) {
	case *types.Never:
		t := &ast.NeverType{}
		t.Range_ = b.range_()
		return t

	case *types.Primitive:
		return b.Primitive(typ.Kind)

	case *types.Integer:
		var kind types.PrimitiveKind = types.I32
		if typ.Unsigned {
			kind = types.U32
		}
		return b.Primitive(kind)

	case *types.Null:
		return b.Primitive(types.Void)

	case *types.Param:
		return b.IdentifierType([]string{typ.Name})

	case *types.Reference:
		t := &ast.ReferenceType{
			Mutable: typ.Mutable,
			Pointee: b.TypeFromTypes(typ.Pointee),
		}
		t.Range_ = b.range_()
		return t

	case *types.Pointer:
		t := &ast.PointerType{
			Mutable: typ.Mutable,
			Pointee: b.TypeFromTypes(typ.Pointee),
		}
		t.Range_ = b.range_()
		return t

	case *types.Array:
		t := &ast.ArrayType{
			Size: lexer.Token{
				Kind:  lexer.UnsignedInteger,
				Text:  strconv.FormatUint(uint64(typ.Size), 10),
				Range: b.range_(),
			},
			Type: b.TypeFromTypes(typ.Element),
		}
		t.Range_ = b.range_()
		return t

	case *types.Tuple:
		t := &ast.TupleType{}
		t.Range_ = b.range_()

		for _, elem := range typ.Types {
			t.Types = append(t.Types, b.TypeFromTypes(elem))
		}

		return t

	case *types.Struct:
		return b.namedType(typ.Name, typ.Substitutions)

	case *types.Union:
		return b.namedType(typ.Name, typ.Substitutions)

	case *types.Enum:
		return b.namedType(typ.Name, nil)

	case *types.Interface:
		return b.namedType(typ.Name, typ.Substitutions)

	case *types.Alias:
		if typ.Type != nil {
			return b.TypeFromTypes(typ.Type)
		}

		return b.namedType(typ.Name, typ.Substitutions)
	}

	return b.BadType()
}

func (b *DeriveBuilder) namedType(name string, substitutions []types.Substitution) *ast.IdentifierType {
	path := strings.Split(name, "::")

	var typeArgs []ast.Type

	for _, sub := range substitutions {
		typeArgs = append(typeArgs, b.TypeFromTypes(sub.Type))
	}

	return b.IdentifierType(path, typeArgs...)
}

func (b *DeriveBuilder) Method(name string) *ast.Func {
	if b.impl == nil {
		return nil
	}

	for _, method := range b.impl.Methods {
		if method.Name().Token.Text == name {
			return method
		}
	}

	return nil
}

func (b *DeriveBuilder) Identifier(path ...string) *ast.Identifier {
	i := &ast.Identifier{}
	i.Range_ = b.range_()

	for _, name := range path {
		entry := &ast.IdentifierEntry{Name: b.leaf(name)}
		entry.Range_ = b.range_()
		i.Path = append(i.Path, entry)
	}

	return i
}

func (b *DeriveBuilder) Member(expr ast.Expr, name string) *ast.Member {
	m := &ast.Member{
		Expr: expr,
		Name: b.leaf(name),
	}
	m.Range_ = b.range_()
	return m
}

func (b *DeriveBuilder) Binary(left, right ast.Expr, op ast.BinaryOp) *ast.Binary {
	bin := &ast.Binary{
		Left:  left,
		Op:    op,
		Right: right,
	}
	bin.Range_ = b.range_()
	return bin
}

func (b *DeriveBuilder) Bool(value bool) *ast.Bool {
	v := &ast.Bool{Value: value}
	v.Range_ = b.range_()
	return v
}

func (b *DeriveBuilder) Prefix(op ast.PrefixOp, expr ast.Expr) *ast.Prefix {
	p := &ast.Prefix{
		Op:   op,
		Expr: expr,
	}
	p.Range_ = b.range_()
	return p
}

func (b *DeriveBuilder) Deref(expr ast.Expr) *ast.Prefix {
	return b.Prefix(ast.Dereference, expr)
}

func (b *DeriveBuilder) Call(callee ast.Expr, args ...ast.Expr) *ast.Call {
	c := &ast.Call{
		Callee: callee,
		Args:   args,
	}
	c.Range_ = b.range_()
	return c
}

func (b *DeriveBuilder) Expr(expr ast.Expr) *ast.Expression {
	e := &ast.Expression{Expr: expr}
	e.Range_ = b.range_()
	return e
}

func (b *DeriveBuilder) Number(text string) *ast.Number {
	return &ast.Number{
		Token: lexer.Token{
			Kind:  lexer.SignedInteger,
			Text:  text,
			Range: b.range_(),
		},
	}
}

func (b *DeriveBuilder) Index(expr, index ast.Expr) *ast.Index {
	i := &ast.Index{Expr: expr, Index: index}
	i.Range_ = b.range_()
	return i
}

func (b *DeriveBuilder) Var(name string, init ast.Expr) *ast.Var {
	v := &ast.Var{Name: b.leaf(name), Initializer: init}
	v.Range_ = b.range_()
	return v
}

func (b *DeriveBuilder) For(init ast.Stmt, condition ast.Expr, increment ast.Expr, body ast.Stmt) *ast.For {
	f := &ast.For{
		Initializer: init,
		Condition:   condition,
		Increment:   increment,
		Body:        body,
	}
	f.Range_ = b.range_()
	return f
}

func (b *DeriveBuilder) Block(stmts ...ast.Stmt) *ast.Block {
	block := &ast.Block{Stmts: stmts}
	block.Range_ = b.range_()
	return block
}

func (b *DeriveBuilder) Return(expr ast.Expr) *ast.Return {
	ret := &ast.Return{Value: expr}
	ret.Range_ = b.range_()
	return ret
}

func (b *DeriveBuilder) Match(value ast.Expr, arms ...*ast.Arm) *ast.Match {
	m := &ast.Match{
		Value: value,
		Arms:  arms,
	}
	m.Range_ = b.range_()
	return m
}

func (b *DeriveBuilder) Arm(pattern ast.Expr, body ast.Stmt) *ast.Arm {
	arm := &ast.Arm{
		Patterns: []ast.Expr{pattern},
		Body:     body,
	}
	arm.Range_ = b.range_()
	return arm
}

type DeriveCaseOptions struct {
	// Emit union bindings as references to the payload instead of copies.
	ReferenceBindings bool

	// Optional field filter. Nil keeps all fields.
	Filter func(field DeriveField) bool
}

func filterCase(c DeriveCase, filter func(DeriveField) bool) DeriveCase {
	if filter == nil {
		return c
	}

	out := DeriveCase{Case: c.Case}

	for _, field := range c.Fields {
		if filter(field) {
			out.Fields = append(out.Fields, field)
		}
	}

	return out
}

func (b *DeriveBuilder) ForEachCase(t DeriveTarget, value ast.Expr, opts DeriveCaseOptions, build func(c DeriveCase, fields []ast.Expr) []ast.Stmt) []ast.Stmt {
	switch t.Type.(type) {
	case *types.Struct:
		cases := t.Cases()
		if len(cases) == 0 {
			return nil
		}

		c := filterCase(cases[0], opts.Filter)
		return build(c, b.structFieldExprs(value, c.Fields))

	case *types.Union:
		cases := t.Cases()
		arms := make([]*ast.Arm, 0, len(cases))

		for _, c := range cases {
			c = filterCase(c, opts.Filter)

			pattern, fields := b.casePattern(c, "self", opts.ReferenceBindings)
			stmts := build(c, fields)
			arms = append(arms, b.Arm(pattern, b.Block(stmts...)))
		}

		return []ast.Stmt{b.Match(b.Deref(value), arms...)}

	default:
		panic("sema.DeriveBuilder.ForEachCase() - Invalid target type")
	}
}

func (b *DeriveBuilder) MatchCase(value ast.Expr, c DeriveCase, build func(fields []ast.Expr) []ast.Stmt, fallback []ast.Stmt) []ast.Stmt {
	if c.Case == nil {
		return build(b.structFieldExprs(value, c.Fields))
	}

	pattern, fields := b.casePattern(c, "rhs", false)

	m := b.Match(
		value,
		b.Arm(pattern, b.Block(build(fields)...)),
		b.Arm(b.Identifier("_"), b.Block(fallback...)),
	)

	return []ast.Stmt{m}
}

func (b *DeriveBuilder) structFieldExprs(value ast.Expr, fields []DeriveField) []ast.Expr {
	exprs := make([]ast.Expr, len(fields))

	for i, field := range fields {
		exprs[i] = b.Member(value, field.Name)
	}

	return exprs
}

func (b *DeriveBuilder) casePattern(c DeriveCase, prefix string, references bool) (ast.Expr, []ast.Expr) {
	fields := make([]*ast.FieldInitializer, 0, len(c.Fields))
	exprs := make([]ast.Expr, 0, len(c.Fields))

	for i, field := range c.Fields {
		local := fmt.Sprintf("__%s_%d", prefix, i)

		value := ast.Expr(b.Identifier(field.Name))
		if references {
			value = b.Prefix(ast.AddressOf, b.Identifier(field.Name))
		}

		init := &ast.FieldInitializer{
			Name:  b.leaf(local),
			Value: value,
		}
		init.Range_ = b.range_()

		fields = append(fields, init)
		exprs = append(exprs, b.Identifier(local))
	}

	pattern := &ast.StructInitializer{
		Type:   b.unionCaseType(c.Case.Name),
		Fields: fields,
	}
	pattern.Range_ = b.range_()

	return pattern, exprs
}

func (b *DeriveBuilder) unionCaseType(caseName string) *ast.IdentifierType {
	t := &ast.IdentifierType{}
	t.Range_ = b.range_()

	target := &ast.IdentifierEntry{
		Name:     b.leaf(b.target.Decl.Name().Token.Text),
		TypeArgs: b.targetTypeArgs(),
	}
	target.Range_ = b.range_()

	cas := &ast.IdentifierEntry{Name: b.leaf(caseName)}
	cas.Range_ = b.range_()

	t.Path = []*ast.IdentifierEntry{target, cas}
	return t
}

func (b *DeriveBuilder) targetTypeArgs() []ast.Type {
	var typeArgs []ast.Type

	switch decl := b.target.Decl.(type) {
	case *ast.Struct:
		for _, param := range decl.TypeParams {
			typeArgs = append(typeArgs, b.IdentifierType([]string{param.Name.Token.Text}))
		}

	case *ast.Union:
		for _, param := range decl.TypeParams {
			typeArgs = append(typeArgs, b.IdentifierType([]string{param.Name.Token.Text}))
		}
	}

	return typeArgs
}
