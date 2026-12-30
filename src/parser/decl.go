package parser

import (
	"fireball/ast"
	"fireball/core"
	"fireball/lexer"
	"fireball/types"
	"slices"
)

func (p *parser) parseDecl(documentation []*ast.Leaf, attributes []ast.Attribute) (decl ast.Decl, recoverId int) {
	public := false
	var publicToken lexer.Token

	start := p.current

	if p.atWord("pub") {
		publicToken = p.advance()
		public = true
	}

	if p.current.Kind == lexer.Identifier {
		switch p.current.Text {
		case "type":
			return p.parseTypeAlias(documentation, attributes, public, start)
		case "struct":
			return p.parseStruct(documentation, attributes, public, start)
		case "enum":
			return p.parseEnum(documentation, attributes, public, start)
		case "union":
			return p.parseUnion(documentation, attributes, public, start)
		case "interface":
			return p.parseInterface(documentation, attributes, public, start)
		case "impl":
			if public {
				p.reportError(publicToken.Range, "implementation blocks cannot be marked as public")
			}
			return p.parseImpl(documentation, attributes)

		case "const":
			return p.parseConst(documentation, attributes, public, start)
		case "var":
			return p.parseGlobalVar(documentation, attributes, public, start)
		case "func":
			return p.parseFunc(documentation, attributes, public, false, start)
		}
	}

	b := &ast.BadDecl{}
	b.Range_ = p.current.Range
	return b, p.error("expected declaration")
}

func (p *parser) parseTypeAlias(documentation []*ast.Leaf, attributes []ast.Attribute, public bool, start lexer.Token) (t *ast.TypeAlias, recoverId int) {
	t = &ast.TypeAlias{}
	t.Range_.Start = start.Range.Start
	t.Documentation_ = documentation
	t.Attributes_ = attributes
	t.Public = public
	defer func() {
		t.Range_.End = p.previous.Range.End

		if t.Name_ == nil {
			t.Name_ = p.badLeaf()
		}
		if core.IsNil(t.Type) {
			t.Type = p.missingType()
		}
	}()

	recoverId = -1

	// 'type'
	if recoverId = p.expectWord("type", "expected 'type'"); recoverId >= 0 {
		return
	}

	// Name
	if t.Name_, recoverId = p.parseLeaf(); recoverId >= 0 {
		return
	}

	// '[' Type Parameters ']'
	if p.current.Kind == lexer.LeftBracket {
		if t.TypeParams, recoverId = p.parseTypeParams(); recoverId >= 0 {
			return
		}
	}

	// '='
	if recoverId = p.expect(lexer.Equal, "expected '=' after type alias name"); recoverId >= 0 {
		return
	}

	// Type
	if t.Type, recoverId = p.parseType(false); recoverId > 0 {
		return
	}

	// ';'
	if recoverId = p.expect(lexer.Semicolon, "expected ';' after type alias"); recoverId >= 0 {
		return
	}

	return
}

func (p *parser) parseStruct(documentation []*ast.Leaf, attributes []ast.Attribute, public bool, start lexer.Token) (s *ast.Struct, recoverId int) {
	s = &ast.Struct{}
	s.Range_.Start = start.Range.Start
	s.Documentation_ = documentation
	s.Attributes_ = attributes
	s.Public = public
	defer func() {
		s.Range_.End = p.previous.Range.End

		if s.Name_ == nil {
			s.Name_ = p.badLeaf()
		}
	}()

	recoverId = -1

	// 'struct'
	if recoverId = p.expectWord("struct", "expected 'struct'"); recoverId >= 0 {
		return
	}

	// Name
	if s.Name_, recoverId = p.parseLeaf(); recoverId >= 0 {
		return
	}

	// '[' Type Parameters ']'
	if p.current.Kind == lexer.LeftBracket {
		if s.TypeParams, recoverId = p.parseTypeParams(); recoverId >= 0 {
			return
		}
	}

	// '{' Fields '}'
	{
		// '{'
		if recoverId = p.expect(lexer.LeftBrace, "expected '{' before struct fields"); recoverId >= 0 {
			return
		}

		// Fields
		myRecoverId := p.pushRecoverPoint(kindToken(lexer.RightBrace))
		s.Fields, recoverId = parseCommaList(p, lexer.Identifier, lexer.RightBrace, p.parseField)
		p.popRecoverPoint()

		if recoverId >= 0 {
			if recoverId == myRecoverId {
				recoverId = -1
			} else {
				return
			}
		}

		// '}'
		if recoverId = p.expect(lexer.RightBrace, "expected '}' after struct fields"); recoverId >= 0 {
			return
		}
	}

	return
}

func (p *parser) parseField() (f *ast.Field, recoverId int) {
	f = &ast.Field{}
	defer func() {
		f.Range_.End = p.previous.Range.End

		if core.IsNil(f.Type) {
			f.Type = p.missingType()
		}
	}()

	recoverId = -1

	// Documentation
	if p.current.Kind == lexer.Documentation {
		f.Documentation = p.parseDocumentation()
	}

	// Attributes
	if p.current.Kind == lexer.Hashtag {
		f.Attributes_, _ = p.parseAttributes()
	}

	f.Range_.Start = p.current.Range.Start

	// 'pub'
	if p.atWord("pub") && p.next.Kind != lexer.Colon {
		f.Public = true
		p.advance()
	}

	// Name
	if f.Name, recoverId = p.parseLeaf(); recoverId >= 0 {
		return
	}

	// ':'
	if recoverId = p.expect(lexer.Colon, "expected ':' before type"); recoverId >= 0 {
		return
	}

	// Type
	if f.Type, recoverId = p.parseType(false); recoverId >= 0 {
		return
	}

	return
}

func (p *parser) parseEnum(documentation []*ast.Leaf, attributes []ast.Attribute, public bool, start lexer.Token) (e *ast.Enum, recoverId int) {
	e = &ast.Enum{}
	e.Range_.Start = start.Range.Start
	e.Documentation_ = documentation
	e.Attributes_ = attributes
	e.Public = public
	defer func() {
		e.Range_.End = p.previous.Range.End

		if e.Name_ == nil {
			e.Name_ = p.badLeaf()
		}
	}()

	recoverId = -1

	// 'enum'
	if recoverId = p.expectWord("enum", "expected 'enum'"); recoverId >= 0 {
		return
	}

	// Name
	if e.Name_, recoverId = p.parseLeaf(); recoverId >= 0 {
		return
	}

	// ':' Type
	if p.current.Kind == lexer.Colon {
		// ':'
		p.advance()

		// Type
		if e.Type, recoverId = p.parseType(false); recoverId >= 0 {
			return
		}
	}

	// '{'
	if recoverId = p.expect(lexer.LeftBrace, "expected '{' before enum cases"); recoverId >= 0 {
		return
	}

	// Cases
	myRecoverId := p.pushRecoverPoint(kindToken(lexer.RightBrace))
	e.Cases, recoverId = parseCommaList(p, lexer.Identifier, lexer.RightBrace, p.parseEnumCase)
	p.popRecoverPoint()

	if recoverId >= 0 {
		if recoverId == myRecoverId {
			recoverId = -1
		} else {
			return
		}
	}

	// '}'
	if recoverId = p.expect(lexer.RightBrace, "expected '}' after enum cases"); recoverId >= 0 {
		return
	}

	return
}

func (p *parser) parseEnumCase() (c *ast.EnumCase, recoverId int) {
	c = &ast.EnumCase{}
	c.Range_.Start = p.current.Range.Start
	defer func() {
		c.Range_.End = p.previous.Range.End

		if c.Name == nil {
			c.Name = p.badLeaf()
		}
	}()

	recoverId = -1

	// Documentation
	if p.current.Kind == lexer.Documentation {
		c.Documentation = p.parseDocumentation()
	}

	// Name
	if c.Name, recoverId = p.parseLeaf(); recoverId >= 0 {
		return
	}

	// '=' Value
	if p.current.Kind == lexer.Equal {
		// '='
		if recoverId = p.expect(lexer.Equal, "expected '=' before enum case value"); recoverId >= 0 {
			return
		}

		// Value
		if c.Value, recoverId = p.parseExpr(); recoverId >= 0 {
			return
		}
	}

	return
}

func (p *parser) parseUnion(documentation []*ast.Leaf, attributes []ast.Attribute, public bool, start lexer.Token) (u *ast.Union, recoverId int) {
	u = &ast.Union{}
	u.Range_.Start = start.Range.Start
	u.Documentation_ = documentation
	u.Attributes_ = attributes
	u.Public = public
	defer func() {
		u.Range_.End = p.previous.Range.End

		if u.Name_ == nil {
			u.Name_ = p.badLeaf()
		}
	}()

	recoverId = -1

	// 'union'
	if recoverId = p.expectWord("union", "expected 'union'"); recoverId >= 0 {
		return
	}

	// Name
	if u.Name_, recoverId = p.parseLeaf(); recoverId >= 0 {
		return
	}

	// '[' Type Parameters ']'
	if p.current.Kind == lexer.LeftBracket {
		if u.TypeParams, recoverId = p.parseTypeParams(); recoverId >= 0 {
			return
		}
	}

	// '{' Cases '}'
	{
		// '{'
		if recoverId = p.expect(lexer.LeftBrace, "expected '{' before union cases"); recoverId >= 0 {
			return
		}

		// Cases
		for p.current.Kind != lexer.RightBrace && p.current.Kind != lexer.EOF {
			myRecoverId := p.pushRecoverPoint(kindToken(lexer.RightBrace), kindToken(lexer.Documentation), kindToken(lexer.Identifier))

			var case_ *ast.UnionCase
			case_, recoverId = p.parseUnionCase()
			u.Cases = append(u.Cases, case_)

			p.popRecoverPoint()

			if recoverId >= 0 {
				if recoverId == myRecoverId {
					recoverId = -1
				} else {
					return
				}
			}
		}

		// '}'
		if recoverId = p.expect(lexer.RightBrace, "expected '}' after union cases"); recoverId >= 0 {
			return
		}
	}

	return
}

func (p *parser) parseUnionCase() (u *ast.UnionCase, recoverId int) {
	u = &ast.UnionCase{}
	u.Range_.Start = p.current.Range.Start
	defer func() {
		u.Range_.End = p.previous.Range.End

		if u.Name == nil {
			u.Name = p.badLeaf()
		}
	}()

	recoverId = -1

	// Documentation
	if p.current.Kind == lexer.Documentation {
		u.Documentation = p.parseDocumentation()
	}

	// Name
	if u.Name, recoverId = p.parseLeaf(); recoverId >= 0 {
		return
	}

	// '{' Fields '}'
	if p.current.Kind == lexer.LeftBrace {
		// '{'
		if recoverId = p.expect(lexer.LeftBrace, "expected '{' before union case fields"); recoverId >= 0 {
			return
		}

		// Field
		myRecoverId := p.pushRecoverPoint(kindToken(lexer.RightBrace))
		u.Fields, recoverId = parseCommaList(p, lexer.Identifier, lexer.RightBrace, p.parseUnionCaseField)
		p.popRecoverPoint()

		if recoverId >= 0 {
			if recoverId == myRecoverId {
				recoverId = -1
			} else {
				return
			}
		}

		// '}'
		if recoverId = p.expect(lexer.RightBrace, "expected '}' after union case fields"); recoverId >= 0 {
			return
		}
	}

	// ';'
	if recoverId = p.expect(lexer.Semicolon, "expected ';' after union case"); recoverId >= 0 {
		return
	}

	return
}

func (p *parser) parseUnionCaseField() (u *ast.UnionCaseField, recoverId int) {
	u = &ast.UnionCaseField{}
	u.Range_.Start = p.current.Range.Start
	defer func() {
		u.Range_.End = p.previous.Range.End

		if u.Name == nil {
			u.Name = p.badLeaf()
		}
		if core.IsNil(u.Type) {
			u.Type = p.missingType()
		}
	}()

	recoverId = -1

	// Documentation
	if p.current.Kind == lexer.Documentation {
		u.Documentation = p.parseDocumentation()
	}

	// Name
	if u.Name, recoverId = p.parseLeaf(); recoverId >= 0 {
		return
	}

	// ':'
	if recoverId = p.expect(lexer.Colon, "expected ':' before field type"); recoverId >= 0 {
		return
	}

	// Type
	if u.Type, recoverId = p.parseType(false); recoverId >= 0 {
		return
	}

	return
}

func (p *parser) parseInterface(documentation []*ast.Leaf, attributes []ast.Attribute, public bool, start lexer.Token) (i *ast.Interface, recoverId int) {
	i = &ast.Interface{}
	i.Range_.Start = start.Range.Start
	i.Documentation_ = documentation
	i.Attributes_ = attributes
	i.Public = public
	defer func() {
		i.Range_.End = p.previous.Range.End

		if i.Name_ == nil {
			i.Name_ = p.badLeaf()
		}
	}()

	recoverId = -1

	// 'interface'
	if recoverId = p.expectWord("interface", "expected 'interface'"); recoverId >= 0 {
		return
	}

	// Name
	if i.Name_, recoverId = p.parseLeaf(); recoverId >= 0 {
		return
	}

	// '[' Type Parameters ']'
	if p.current.Kind == lexer.LeftBracket {
		if i.TypeParams, recoverId = p.parseTypeParams(); recoverId >= 0 {
			return
		}
	}

	// '{'
	if recoverId = p.expect(lexer.LeftBrace, "expected '{' before members"); recoverId >= 0 {
		return
	}

	// Methods
	for p.current.Kind != lexer.RightBrace && p.current.Kind != lexer.EOF {
		myRecoverId := p.pushRecoverPoint(kindToken(lexer.RightBrace), kindToken(lexer.Documentation), kindToken(lexer.Hashtag), wordToken("type"), wordToken("func"))

		var documentation []*ast.Leaf
		var attributes []ast.Attribute

		if p.current.Kind == lexer.Documentation {
			documentation = p.parseDocumentation()
		}

		if p.current.Kind == lexer.Hashtag {
			attributes, _ = p.parseAttributes()
		}

		if p.atWord("type") {
			// Associate type
			var a *ast.AssociatedType
			a, recoverId = p.parseAssociatedType(documentation, attributes, false)

			i.AssociatedTypes = append(i.AssociatedTypes, a)
		} else if p.atWord("const") {
			// Associated constant
			var a *ast.AssociatedConst
			a, recoverId = p.parseAssociatedConst(documentation, attributes, false)

			i.AssociatedConsts = append(i.AssociatedConsts, a)
		} else if p.atWord("func") {
			// Method
			var f *ast.Func
			f, recoverId = p.parseFunc(documentation, attributes, true, true, p.current)
			i.Methods = append(i.Methods, f)
		} else {
			// Invalid
			recoverId = p.error("expected 'type' or 'func'")
		}

		p.popRecoverPoint()

		if recoverId >= 0 {
			if recoverId == myRecoverId {
				recoverId = -1
			} else {
				return
			}
		}
	}

	// '}'
	if recoverId = p.expect(lexer.RightBrace, "expected '}' after members"); recoverId >= 0 {
		return
	}

	return
}

func (p *parser) parseImpl(documentation []*ast.Leaf, attributes []ast.Attribute) (i *ast.Impl, recoverId int) {
	i = &ast.Impl{}
	i.Range_.Start = p.current.Range.Start
	i.Documentation_ = documentation
	i.Attributes_ = attributes
	defer func() {
		i.Range_.End = p.previous.Range.End

		if core.IsNil(i.Type) {
			i.Type = p.missingType()
		}
	}()

	recoverId = -1

	// 'impl'
	if recoverId = p.expectWord("impl", "expected 'impl'"); recoverId >= 0 {
		return
	}

	// '[' Type Parameters ']'
	if p.current.Kind == lexer.LeftBracket {
		if i.TypeParams, recoverId = p.parseTypeParams(); recoverId >= 0 {
			return
		}
	}

	// Type
	if i.Type, recoverId = p.parseType(false); recoverId >= 0 {
		return
	}

	// (':' Interface)?
	if p.current.Kind == lexer.Colon {
		p.advance()

		if i.Interface, recoverId = p.parseNonPrimitiveIdentifierType(false); recoverId >= 0 {
			return
		}
	}

	// '{'
	if recoverId = p.expect(lexer.LeftBrace, "expected '{' before members"); recoverId >= 0 {
		return
	}

	// Methods
	for p.current.Kind != lexer.RightBrace && p.current.Kind != lexer.EOF {
		myRecoverId := p.pushRecoverPoint(kindToken(lexer.RightBrace), kindToken(lexer.Documentation), kindToken(lexer.Hashtag), wordToken("type"), wordToken("pub"), wordToken("func"))

		var documentation []*ast.Leaf
		var attributes []ast.Attribute

		if p.current.Kind == lexer.Documentation {
			documentation = p.parseDocumentation()
		}

		if p.current.Kind == lexer.Hashtag {
			attributes, _ = p.parseAttributes()
		}

		if p.atWord("type") {
			// Associated type
			var a *ast.AssociatedType
			a, recoverId = p.parseAssociatedType(documentation, attributes, true)

			i.AssociatedTypes = append(i.AssociatedTypes, a)
		} else if p.atWord("const") {
			// Associated constant
			var a *ast.AssociatedConst
			a, recoverId = p.parseAssociatedConst(documentation, attributes, true)

			i.AssociatedConsts = append(i.AssociatedConsts, a)
		} else if p.atWord("pub") || p.atWord("func") {
			// Method
			public := false
			start := p.current

			if p.atWord("pub") {
				p.advance()
				public = true
			}

			var f *ast.Func
			f, recoverId = p.parseFunc(documentation, attributes, public, true, start)
			i.Methods = append(i.Methods, f)
		} else {
			// Invalid
			recoverId = p.error("expected 'type', 'pub' or 'func'")
		}

		p.popRecoverPoint()

		if recoverId >= 0 {
			if recoverId == myRecoverId {
				recoverId = -1
			} else {
				return
			}
		}
	}

	// '}'
	if recoverId = p.expect(lexer.RightBrace, "expected '}' after members"); recoverId >= 0 {
		return
	}

	return
}

func (p *parser) parseAssociatedType(documentation []*ast.Leaf, attributes []ast.Attribute, hasType bool) (a *ast.AssociatedType, recoverId int) {
	a = &ast.AssociatedType{}
	a.Range_.Start = p.current.Range.Start
	a.Documentation = documentation
	a.Attributes_ = attributes
	a.Name = emptyLeaf
	defer func() {
		a.Range_.End = p.previous.Range.End

		if core.IsNil(a.Type) {
			a.Type = p.missingType()
		}
	}()

	recoverId = -1

	// 'type'
	if recoverId = p.expectWord("type", "expected 'type'"); recoverId >= 0 {
		return
	}

	// Name
	if a.Name, recoverId = p.parseLeaf(); recoverId >= 0 {
		return
	}

	// '=' Type
	if hasType {
		// '='
		if recoverId = p.expect(lexer.Equal, "expected '=' before type"); recoverId >= 0 {
			return
		}

		// Type
		if a.Type, recoverId = p.parseType(false); recoverId >= 0 {
			return
		}
	}

	// ';'
	if recoverId = p.expect(lexer.Semicolon, "expected ';'"); recoverId >= 0 {
		return
	}

	return
}

func (p *parser) parseAssociatedConst(documentation []*ast.Leaf, attributes []ast.Attribute, hasValue bool) (a *ast.AssociatedConst, recoverId int) {
	a = &ast.AssociatedConst{}
	a.Range_.Start = p.current.Range.Start
	a.Documentation = documentation
	a.Attributes_ = attributes
	a.Name = emptyLeaf
	defer func() {
		a.Range_.End = p.previous.Range.End

		if core.IsNil(a.Type) {
			a.Type = p.missingType()
		}
		if core.IsNil(a.Value) {
			a.Value = p.badExpr()
		}
	}()

	recoverId = -1

	// 'const'
	if recoverId = p.expectWord("const", "expected 'const'"); recoverId >= 0 {
		return
	}

	// Name
	if a.Name, recoverId = p.parseLeaf(); recoverId >= 0 {
		return
	}

	// ':'
	if recoverId = p.expect(lexer.Colon, "expected ':' before type"); recoverId >= 0 {
		return
	}

	// Type
	if a.Type, recoverId = p.parseType(false); recoverId >= 0 {
		return
	}

	// '=' Value
	if hasValue {
		// '='
		if recoverId = p.expect(lexer.Equal, "expected '=' before value"); recoverId >= 0 {
			return
		}

		// Value
		if a.Value, recoverId = p.parseExpr(); recoverId >= 0 {
			return
		}
	}

	// ';'
	if recoverId = p.expect(lexer.Semicolon, "expected ';' after a constant"); recoverId >= 0 {
		return
	}

	return
}

func (p *parser) parseConst(documentation []*ast.Leaf, attributes []ast.Attribute, public bool, start lexer.Token) (c *ast.Const, recoverId int) {
	c = &ast.Const{}
	c.Range_.Start = start.Range.Start
	c.Documentation_ = documentation
	c.Attributes_ = attributes
	c.Public = public
	c.Name_ = emptyLeaf
	defer func() {
		c.Range_.End = p.previous.Range.End

		if core.IsNil(c.Type) {
			c.Type = p.missingType()
		}
		if core.IsNil(c.Value) {
			c.Value = p.badExpr()
		}
	}()

	recoverId = -1

	// 'const'
	if recoverId = p.expectWord("const", "expected 'const'"); recoverId >= 0 {
		return
	}

	// Name
	if c.Name_, recoverId = p.parseLeaf(); recoverId >= 0 {
		return
	}

	// ':'
	if recoverId = p.expect(lexer.Colon, "expected ':' before type"); recoverId >= 0 {
		return
	}

	// Type
	if c.Type, recoverId = p.parseType(false); recoverId >= 0 {
		return
	}

	// '='
	if recoverId = p.expect(lexer.Equal, "expected '=' before value"); recoverId >= 0 {
		return
	}

	// Value
	if c.Value, recoverId = p.parseExpr(); recoverId >= 0 {
		return
	}

	// ';'
	if recoverId = p.expect(lexer.Semicolon, "expected ';' after a constant"); recoverId >= 0 {
		return
	}

	return
}

func (p *parser) parseGlobalVar(documentation []*ast.Leaf, attributes []ast.Attribute, public bool, start lexer.Token) (g *ast.GlobalVar, recoverId int) {
	g = &ast.GlobalVar{}
	g.Range_.Start = start.Range.Start
	g.Documentation_ = documentation
	g.Attributes_ = attributes
	g.Public = public
	g.Name_ = emptyLeaf
	defer func() {
		g.Range_.End = p.previous.Range.End

		if core.IsNil(g.Type) {
			g.Type = p.missingType()
		}
	}()

	recoverId = -1

	// 'var'
	if recoverId = p.expectWord("var", "expected 'var'"); recoverId >= 0 {
		return
	}

	// Name
	if g.Name_, recoverId = p.parseLeaf(); recoverId >= 0 {
		return
	}

	// ':'
	if recoverId = p.expect(lexer.Colon, "expected ':' before type"); recoverId >= 0 {
		return
	}

	// Type
	if g.Type, recoverId = p.parseType(false); recoverId >= 0 {
		return
	}

	// '=' Initializer
	if p.current.Kind == lexer.Equal {
		// '='
		if recoverId = p.expect(lexer.Equal, "expected '=' before initializer"); recoverId >= 0 {
			return
		}

		// Initializer
		if g.Initializer, recoverId = p.parseExpr(); recoverId >= 0 {
			return
		}
	}

	// ';'
	if recoverId = p.expect(lexer.Semicolon, "expected ';' after a global variable"); recoverId >= 0 {
		return
	}

	return
}

func (p *parser) parseFunc(documentation []*ast.Leaf, attributes []ast.Attribute, public bool, allowReceiver bool, start lexer.Token) (f *ast.Func, recoverId int) {
	f = &ast.Func{}
	f.Range_.Start = start.Range.Start
	f.Documentation_ = documentation
	f.Attributes_ = attributes
	f.Public = public
	f.Name_ = emptyLeaf
	defer func() {
		f.Range_.End = p.previous.Range.End

		if core.IsNil(f.Returns) {
			f.Returns = p.missingType()
		}
	}()

	recoverId = -1

	// 'func'
	if recoverId = p.expectWord("func", "expected 'func'"); recoverId >= 0 {
		return
	}

	// Name
	if f.Name_, recoverId = p.parseLeaf(); recoverId >= 0 {
		return
	}

	// '[' Type Parameters ']'
	if p.current.Kind == lexer.LeftBracket {
		if f.TypeParams, recoverId = p.parseTypeParams(); recoverId >= 0 {
			return
		}
	}

	// Signature
	if f.Receiver, f.Params, f.VarArgs, f.Returns, recoverId = p.parseFuncSignature(allowReceiver, true); recoverId >= 0 {
		return
	}

	if f.Returns.Range() == (core.Range{}) {
		f.Returns.(*ast.PrimitiveType).Range_ = f.Name().Range()
	}

	// Body
	if p.current.Kind == lexer.LeftBrace {
		if f.Body, recoverId = p.parseStmt(); recoverId >= 0 {
			return
		}
	} else {
		if recoverId = p.expect(lexer.Semicolon, "expected ';' after a function with no body"); recoverId >= 0 {
			return
		}
	}

	return
}

func (p *parser) parseFuncSignature(allowReceiver, paramNameRequired bool) (receiver *ast.Receiver, params []*ast.Param, varArgs bool, returns ast.Type, recoverId int) {
	defer func() {
		if core.IsNil(returns) {
			returns = p.missingType()
		}
	}()

	// '(' Parameters ')'
	{
		// '('
		if recoverId = p.expect(lexer.LeftParen, "expected '(' before function parameters"); recoverId >= 0 {
			return
		}

		// Receiver
		if allowReceiver && (p.atWord("self") || (p.atWord("mut") && p.next.Kind == lexer.Identifier && p.next.Text == "self")) {
			if receiver, recoverId = p.parseReceiver(); recoverId >= 0 {
				return
			}

			if p.current.Kind != lexer.RightParen {
				if recoverId = p.expect(lexer.Comma, "expected ',' after receiver"); recoverId >= 0 {
					return
				}
			}
		}

		// Parameters
		myRecoverId := p.pushRecoverPoint(kindToken(lexer.RightParen))
		params, recoverId = parseCommaList(p, lexer.Identifier, lexer.RightParen, func() (*ast.Param, int) {
			return p.parseFuncParam(paramNameRequired)
		})
		p.popRecoverPoint()

		for i, param := range params {
			if param.Name != nil && param.Name.Token.Kind == lexer.DotDotDot && i != len(params)-1 {
				p.diagnostics = append(p.diagnostics, core.Diagnostic{
					Kind:    core.Error,
					Path:    p.path,
					Range:   param.Name.Range(),
					Message: "var args '...' needs to be the last parameter",
				})
			}
		}

		for {
			i := slices.IndexFunc(params, func(n *ast.Param) bool {
				return n.Name != nil && n.Name.Token.Kind == lexer.DotDotDot
			})

			if i == -1 {
				break
			}

			params = append(params[:i], params[i+1:]...)
			varArgs = true
		}

		if recoverId >= 0 {
			if recoverId == myRecoverId {
				recoverId = -1
			} else {
				return
			}
		}

		// ')'
		if recoverId = p.expect(lexer.RightParen, "expected ')' after function parameters"); recoverId >= 0 {
			return
		}
	}

	// Returns
	if p.canStartType() {
		myRecoverId := p.pushRecoverPoint(kindToken(lexer.LeftBrace))
		returns, recoverId = p.parseType(false)
		p.popRecoverPoint()

		if recoverId >= 0 {
			if recoverId == myRecoverId {
				recoverId = -1
			} else {
				return
			}
		}
	} else {
		returns = &ast.PrimitiveType{Kind: types.Void}
	}

	return
}

func (p *parser) parseReceiver() (r *ast.Receiver, recoverId int) {
	r = &ast.Receiver{}
	r.Range_.Start = p.current.Range.Start
	defer func() {
		r.Range_.End = p.previous.Range.End
	}()

	recoverId = -1

	// 'mut'
	if p.atWord("mut") {
		p.advance()
		r.Mutable = true
	}

	// 'self'
	if p.current.Kind != lexer.Identifier || p.current.Text != "self" {
		recoverId = p.error("expected 'self'")
		return
	}

	p.advance()
	return
}

func (p *parser) parseFuncParam(nameRequired bool) (param *ast.Param, recoverId int) {
	if p.current.Kind == lexer.DotDotDot && (nameRequired || p.next.Kind == lexer.RightParen || p.next.Kind == lexer.Comma) {
		param = &ast.Param{}
		param.Name = &ast.Leaf{Token: p.advance()}
		param.Range_ = p.previous.Range

		recoverId = -1
		return
	}

	param = &ast.Param{}
	param.Range_.Start = p.current.Range.Start
	defer func() {
		param.Range_.End = p.previous.Range.End

		if core.IsNil(param.Type) {
			param.Type = p.missingType()
		}
	}()

	recoverId = -1

	if nameRequired || (p.current.Kind == lexer.Identifier && p.next.Kind == lexer.Colon) {
		// Name
		if param.Name, recoverId = p.parseLeaf(); recoverId >= 0 {
			return
		}

		// ':'
		if recoverId = p.expect(lexer.Colon, "expected ':' before type"); recoverId >= 0 {
			return
		}
	}

	// Type
	if param.Type, recoverId = p.parseType(true); recoverId >= 0 {
		return
	}

	return
}

func (p *parser) parseTypeParams() (params []*ast.TypeParam, recoverId int) {
	// '['
	if recoverId = p.expect(lexer.LeftBracket, "expected '[' before type parameters"); recoverId >= 0 {
		return
	}

	// Type Parameters
	myRecoverId := p.pushRecoverPoint(kindToken(lexer.RightBracket))
	params, recoverId = parseCommaList(p, lexer.Identifier, lexer.RightBracket, p.parseTypeParam)
	p.popRecoverPoint()

	if recoverId >= 0 {
		if recoverId == myRecoverId {
			recoverId = -1
		} else {
			return
		}
	}

	// ']'
	if recoverId = p.expect(lexer.RightBracket, "expected ']' after type parameters"); recoverId >= 0 {
		return
	}

	return
}

func (p *parser) parseTypeParam() (param *ast.TypeParam, recoverId int) {
	param = &ast.TypeParam{}
	param.Range_.Start = p.current.Range.Start
	defer func() {
		param.Range_.End = p.previous.Range.End
	}()

	recoverId = -1

	// Name
	if param.Name, recoverId = p.parseLeaf(); recoverId >= 0 {
		return
	}

	// ':' Types
	if p.current.Kind == lexer.Colon {
		// ':'
		p.advance()

		// Type
		var constraint ast.Type

		constraint, recoverId = p.parseType(false)
		param.Constraints = append(param.Constraints, constraint)
		if recoverId >= 0 {
			return
		}

		for p.current.Kind == lexer.Plus {
			// '+'
			p.advance()

			// Type
			constraint, recoverId = p.parseType(false)
			param.Constraints = append(param.Constraints, constraint)
			if recoverId >= 0 {
				return
			}
		}
	}

	return
}
