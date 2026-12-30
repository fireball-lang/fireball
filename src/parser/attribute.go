package parser

import (
	"fireball/ast"
	"fireball/core"
	"fireball/lexer"
	"fireball/types"
)

func (p *parser) parseAttributes() (attributes []ast.Attribute, recoverId int) {
	recoverId = -1

	for p.current.Kind == lexer.Hashtag {
		attrs, rec := p.parseAttributeGroup()

		attributes = append(attributes, attrs...)
		recoverId = rec

		if recoverId >= 0 {
			return
		}
	}

	return
}

func (p *parser) parseAttributeGroup() (attributes []ast.Attribute, recoverId int) {
	recoverId = -1

	// '#'
	if recoverId = p.expect(lexer.Hashtag, "expected '#' before attribute group"); recoverId >= 0 {
		return
	}

	// '['
	if recoverId = p.expect(lexer.LeftBracket, "expected '[' before attributes"); recoverId >= 0 {
		return
	}

	// Attributes
	myRecoverId := p.pushRecoverPoint(kindToken(lexer.RightBracket))
	attributes, recoverId = parseCommaList(p, lexer.Identifier, lexer.RightBracket, p.parseAttribute)
	p.popRecoverPoint()

	if recoverId >= 0 {
		if recoverId == myRecoverId {
			recoverId = -1
		} else {
			return
		}
	}

	// ']'
	if recoverId = p.expect(lexer.RightBracket, "expected ']' after attributes"); recoverId >= 0 {
		return
	}

	return
}

func (p *parser) parseAttribute() (ast.Attribute, int) {
	if p.current.Kind != lexer.Identifier {
		b := &ast.BadAttribute{}
		b.Range_ = p.current.Range
		return b, p.error("expected attribute")
	}

	switch p.current.Text {
	case "required":
		return p.parseRequired()
	case "init":
		return p.parseInit()
	case "test":
		return p.parseTest()
	case "extern":
		return p.parseExtern()
	case "link_name":
		return p.parseLinkName()
	case "intrinsic":
		return p.parseIntrinsic()
	case "repr":
		return p.parseRepr()
	case "cfg":
		return p.parseCfg()
	case "deprecated":
		return p.parseDeprecated()
	case "derive":
		return p.parseDerive()

	default:
		b := &ast.BadAttribute{}
		b.Range_ = p.current.Range

		p.reportError(p.current.Range, "unknown attribute '"+p.current.Text+"'")
		p.advance()

		return b, p.error("")
	}
}

func (p *parser) parseRequired() (r *ast.Required, recoverId int) {
	r = &ast.Required{}
	r.Range_.Start = p.current.Range.Start
	defer func() {
		r.Range_.End = p.previous.Range.End
	}()

	recoverId = -1

	// 'required'
	if recoverId = p.expect(lexer.Identifier, "expected 'required'"); recoverId >= 0 {
		return
	}

	return
}

func (p *parser) parseInit() (i *ast.Init, recoverId int) {
	i = &ast.Init{}
	i.Range_.Start = p.current.Range.Start
	defer func() {
		i.Range_.End = p.previous.Range.End
	}()

	recoverId = -1

	// 'init'
	if recoverId = p.expect(lexer.Identifier, "expected 'init'"); recoverId >= 0 {
		return
	}

	return
}

func (p *parser) parseTest() (t *ast.Test, recoverId int) {
	t = &ast.Test{}
	t.Range_.Start = p.current.Range.Start
	defer func() {
		t.Range_.End = p.previous.Range.End
	}()

	recoverId = -1

	// 'test'
	if recoverId = p.expect(lexer.Identifier, "expected 'test'"); recoverId >= 0 {
		return
	}

	// '(' Name ')'
	if p.current.Kind == lexer.LeftParen {
		// '('
		if recoverId = p.expect(lexer.LeftParen, "expected '(' before a test name"); recoverId >= 0 {
			return
		}

		// Name
		if t.Name, recoverId = p.parseString(); recoverId >= 0 {
			return
		}

		// ')'
		if recoverId = p.expect(lexer.RightParen, "expected ')' after a test name"); recoverId >= 0 {
			return
		}
	}

	return
}

func (p *parser) parseExtern() (e *ast.Extern, recoverId int) {
	e = &ast.Extern{}
	e.Range_.Start = p.current.Range.Start
	defer func() {
		e.Range_.End = p.previous.Range.End
	}()

	recoverId = -1

	// 'extern'
	if recoverId = p.expect(lexer.Identifier, "expected 'extern'"); recoverId >= 0 {
		return
	}

	return
}

func (p *parser) parseLinkName() (l *ast.LinkName, recoverId int) {
	l = &ast.LinkName{}
	l.Range_.Start = p.current.Range.Start
	defer func() {
		l.Range_.End = p.previous.Range.End

		if l.Name == nil {
			l.Name = &ast.String{}
		}
	}()

	recoverId = -1

	// 'link_name'
	if recoverId = p.expect(lexer.Identifier, "expected 'link_name'"); recoverId >= 0 {
		return
	}

	// '('
	if recoverId = p.expect(lexer.LeftParen, "expected '(' before a link name"); recoverId >= 0 {
		return
	}

	// Name
	if l.Name, recoverId = p.parseString(); recoverId >= 0 {
		return
	}

	// ')'
	if recoverId = p.expect(lexer.RightParen, "expected ')' after a link name"); recoverId >= 0 {
		return
	}

	return
}

func (p *parser) parseIntrinsic() (i *ast.Intrinsic, recoverId int) {
	i = &ast.Intrinsic{}
	i.Range_.Start = p.current.Range.Start
	defer func() {
		i.Range_.End = p.previous.Range.End
	}()

	recoverId = -1

	// 'intrinsic'
	if recoverId = p.expect(lexer.Identifier, "expected 'intrinsic'"); recoverId >= 0 {
		return
	}

	// '('
	if recoverId = p.expect(lexer.LeftParen, "expected '(' before an intrinsic name"); recoverId >= 0 {
		return
	}

	// Layout
	if recoverId = p.expect(lexer.Identifier, "expected an identifier"); recoverId >= 0 {
		return
	}

	switch p.previous.Text {
	case "syscall":
		i.Kind = ast.Syscall
	case "memcpy":
		i.Kind = ast.Memcpy
	case "memmove":
		i.Kind = ast.Memmove
	case "memset":
		i.Kind = ast.Memset
	case "volatile_read":
		i.Kind = ast.VolatileRead
	case "volatile_write":
		i.Kind = ast.VolatileWrite

	default:
		p.reportError(p.previous.Range, "invalid intrinsic name")
	}

	// ')'
	if recoverId = p.expect(lexer.RightParen, "expected ')' after an intrinsic layout"); recoverId >= 0 {
		return
	}

	return
}

func (p *parser) parseRepr() (r *ast.Repr, recoverId int) {
	r = &ast.Repr{}
	r.Range_.Start = p.current.Range.Start
	defer func() {
		r.Range_.End = p.previous.Range.End
	}()

	recoverId = -1

	// 'repr'
	if recoverId = p.expect(lexer.Identifier, "expected 'repr'"); recoverId >= 0 {
		return
	}

	// '('
	if recoverId = p.expect(lexer.LeftParen, "expected '(' before a struct layout"); recoverId >= 0 {
		return
	}

	// Layout
	if recoverId = p.expect(lexer.Identifier, "expected an identifier"); recoverId >= 0 {
		return
	}

	switch p.previous.Text {
	case "Fireball":
		r.Layout = types.LayoutFireball
	case "C":
		r.Layout = types.LayoutC
	case "Packed":
		r.Layout = types.LayoutPacked
	case "Union":
		r.Layout = types.LayoutUnion

	default:
		p.reportError(p.previous.Range, "invalid struct layout value, expected 'fireball', 'c', 'packed' or 'union'")
	}

	// ')'
	if recoverId = p.expect(lexer.RightParen, "expected ')' after a struct layout"); recoverId >= 0 {
		return
	}

	return
}

func (p *parser) parseCfg() (c *ast.Cfg, recoverId int) {
	c = &ast.Cfg{}
	c.Range_.Start = p.current.Range.Start
	defer func() {
		c.Range_.End = p.previous.Range.End

		if core.IsNil(c.Predicate) {
			c.Predicate = &ast.BadCfg{}
		}
	}()

	recoverId = -1

	// 'cfg'
	if recoverId = p.expect(lexer.Identifier, "expected 'cfg'"); recoverId >= 0 {
		return
	}

	// '('
	if recoverId = p.expect(lexer.LeftParen, "expected '(' before a predicate"); recoverId >= 0 {
		return
	}

	// Predicate
	if c.Predicate, recoverId = p.parseCfgPredicate(); recoverId >= 0 {
		return
	}

	// ')'
	if recoverId = p.expect(lexer.RightParen, "expected ')' after a predicate"); recoverId >= 0 {
		return
	}

	return
}

func (p *parser) parseDeprecated() (d *ast.Deprecated, recoverId int) {
	d = &ast.Deprecated{}
	d.Range_.Start = p.current.Range.Start
	defer func() {
		d.Range_.End = p.previous.Range.End
	}()

	recoverId = -1

	// 'deprecated'
	if recoverId = p.expect(lexer.Identifier, "expected 'deprecated'"); recoverId >= 0 {
		return
	}

	// '(' Message ')'
	if p.current.Kind == lexer.LeftParen {
		// '('
		if recoverId = p.expect(lexer.LeftParen, "expected '(' before deprecated message"); recoverId >= 0 {
			return
		}

		// Message
		if d.Message, recoverId = p.parseString(); recoverId >= 0 {
			return
		}

		// ')'
		if recoverId = p.expect(lexer.RightParen, "expected ')' after deprecated message"); recoverId >= 0 {
			return
		}
	}

	return
}

func (p *parser) parseDerive() (d *ast.Derive, recoverId int) {
	d = &ast.Derive{}
	d.Range_.Start = p.current.Range.Start
	defer func() {
		d.Range_.End = p.previous.Range.End
	}()

	recoverId = -1

	// 'derive'
	if recoverId = p.expect(lexer.Identifier, "expected 'derive'"); recoverId >= 0 {
		return
	}

	// '('
	if recoverId = p.expect(lexer.LeftParen, "expected '(' before interfaces"); recoverId >= 0 {
		return
	}

	// Interfaces
	if d.Interfaces, recoverId = parseCommaList(p, lexer.Identifier, lexer.RightParen, p.parseLeaf); recoverId >= 0 {
		return
	}

	// ')'
	if recoverId = p.expect(lexer.RightParen, "expected ')' after interfaces"); recoverId >= 0 {
		return
	}

	return
}
