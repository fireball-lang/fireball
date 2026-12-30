package parser

import (
	"fireball/ast"
	"fireball/core"
	"fireball/lexer"
	"fireball/types"
)

func (p *parser) canStartType() bool {
	switch p.current.Kind {
	case lexer.Identifier, lexer.LeftBracket, lexer.LeftParen, lexer.Ampersand, lexer.Star, lexer.QuestionMark, lexer.DotDotDot:
		return true
	default:
		return false
	}
}

func (p *parser) parseType(allowsVariadic bool) (ast.Type, int) {
	if p.current.Kind == lexer.Identifier {
		if p.current.Text == "func" && p.next.Kind == lexer.LeftParen {
			return p.parseFuncType()
		}

		if p.current.Text == "mut" {
			switch p.next.Kind {
			case lexer.Ampersand:
				return p.parseReferenceType()
			case lexer.AmpersandAmpersand:
				return p.parse2ReferenceTypes()
			case lexer.Star:
				return p.parsePointerType()
			case lexer.LeftBracket:
				return p.parseSliceType()
			default:
			}
		}

		return p.parseIdentifierType()
	}

	switch p.current.Kind {
	case lexer.LeftBracket:
		if p.next.Kind == lexer.RightBracket {
			return p.parseSliceType()
		}
		return p.parseArrayType()
	case lexer.LeftParen:
		return p.parseTupleType()
	case lexer.Ampersand:
		return p.parseReferenceType()
	case lexer.AmpersandAmpersand:
		return p.parse2ReferenceTypes()
	case lexer.Star:
		return p.parsePointerType()
	case lexer.QuestionMark:
		return p.parseOptionType()
	case lexer.DotDotDot:
		if allowsVariadic {
			return p.parseVariadicType()
		}

		b := &ast.BadType{}
		b.Range_ = p.current.Range
		return b, p.error("variadic type cannot be used here")

	default:
		b := &ast.BadType{}
		b.Range_ = p.current.Range
		return b, p.error("expected type")
	}
}

func (p *parser) parseTypeNonVariadic() (ast.Type, int) {
	return p.parseType(false)
}

func (p *parser) parseIdentifierType() (ast.Type, int) {
	mutable := false
	var mutableRange core.Range

	if p.atWord("mut") && p.next.Kind == lexer.Identifier {
		mutableRange = p.advance().Range
		mutable = true
	}

	if p.current.Kind != lexer.Identifier {
		return p.badType(), p.error("expected an identifier")
	}

	if p.current.Text == "never" {
		if mutable {
			p.reportError(mutableRange, "'never' type cannot be mutable")
		}

		return p.neverType()
	}

	if p.current.Text == "Self" {
		if mutable {
			p.reportError(mutableRange, "'Self' type cannot be mutable")
		}

		return p.selfType()
	}

	var kind types.PrimitiveKind
	ok := true

	switch p.current.Text {
	case "void":
		kind = types.Void
	case "bool":
		kind = types.Bool

	case "u8":
		kind = types.U8
	case "u16":
		kind = types.U16
	case "u32":
		kind = types.U32
	case "u64":
		kind = types.U64

	case "i8":
		kind = types.I8
	case "i16":
		kind = types.I16
	case "i32":
		kind = types.I32
	case "i64":
		kind = types.I64

	case "f32":
		kind = types.F32
	case "f64":
		kind = types.F64

	default:
		ok = false
	}

	if ok {
		if mutable {
			p.reportError(mutableRange, "primitive type cannot be mutable")
		}

		return p.primitiveType(kind)
	}

	return p.parseNonPrimitiveIdentifierType(mutable)
}

func (p *parser) neverType() (*ast.NeverType, int) {
	t := &ast.NeverType{}
	t.Range_ = p.advance().Range
	return t, -1
}

func (p *parser) selfType() (*ast.SelfType, int) {
	t := &ast.SelfType{}
	t.Range_ = p.advance().Range
	return t, -1
}

func (p *parser) parseNonPrimitiveIdentifierType(mutable bool) (i *ast.IdentifierType, recoverId int) {
	i = &ast.IdentifierType{}
	i.Range_.Start = p.current.Range.Start
	i.Mutable = mutable
	defer func() {
		i.Range_.End = p.previous.Range.End
	}()

	recoverId = -1

	// Path
	if i.Path, recoverId = p.parseIdentifierPath(false); recoverId >= 0 {
		return
	}

	return
}

func (p *parser) primitiveType(kind types.PrimitiveKind) (*ast.PrimitiveType, int) {
	t := &ast.PrimitiveType{}
	t.Range_ = p.advance().Range
	t.Kind = kind

	return t, -1
}

func (p *parser) parseArrayType() (a *ast.ArrayType, recoverId int) {
	a = &ast.ArrayType{}
	a.Range_.Start = p.current.Range.Start
	defer func() {
		a.Range_.End = p.previous.Range.End

		if core.IsNil(a.Type) {
			a.Type = p.missingType()
		}
	}()

	recoverId = -1

	// '['
	if recoverId = p.expect(lexer.LeftBracket, "expected '[' before array size"); recoverId >= 0 {
		return
	}

	// Size
	if recoverId = p.expectFunc(lexer.IsInteger, "expected array size"); recoverId >= 0 {
		return
	}
	a.Size = p.previous

	// ']'
	if recoverId = p.expect(lexer.RightBracket, "expected ']' after array size"); recoverId >= 0 {
		return
	}

	// Type
	if a.Type, recoverId = p.parseType(false); recoverId >= 0 {
		return
	}

	return
}

func (p *parser) parseTupleType() (t *ast.TupleType, recoverId int) {
	t = &ast.TupleType{}
	t.Range_.Start = p.current.Range.Start
	defer func() {
		t.Range_.End = p.previous.Range.End
	}()

	recoverId = -1

	// '('
	if recoverId = p.expect(lexer.LeftParen, "expected '(' before tuple types"); recoverId >= 0 {
		return
	}

	// Types
	myRecoverId := p.pushRecoverPoint(kindToken(lexer.RightParen))
	t.Types, recoverId = parseCommaList(p, lexer.Comma, lexer.RightParen, p.parseTypeNonVariadic)
	p.popRecoverPoint()

	if recoverId >= 0 {
		if recoverId == myRecoverId {
			recoverId = -1
		} else {
			return
		}
	}

	// ')'
	if recoverId = p.expect(lexer.RightParen, "expected ')' after tuple types"); recoverId >= 0 {
		return
	}

	return
}

func (p *parser) parseReferenceType() (t *ast.ReferenceType, recoverId int) {
	t = &ast.ReferenceType{}
	t.Range_.Start = p.current.Range.Start
	defer func() {
		t.Range_.End = p.previous.Range.End
	}()

	recoverId = -1

	// 'mut'
	if p.atWord("mut") {
		p.advance()
		t.Mutable = true
	}

	// '&'
	if recoverId = p.expect(lexer.Ampersand, "expected '&' before pointee type"); recoverId >= 0 {
		return
	}

	// Pointee
	if t.Pointee, recoverId = p.parseType(false); recoverId >= 0 {
		return
	}

	return
}

func (p *parser) parse2ReferenceTypes() (t *ast.ReferenceType, recoverId int) {
	t = &ast.ReferenceType{}
	t.Range_.Start = p.current.Range.Start
	defer func() {
		t.Range_.End = p.previous.Range.End
	}()

	recoverId = -1

	// 'mut'
	if p.atWord("mut") {
		p.advance()
		t.Mutable = true
	}

	// '&'
	if recoverId = p.expect(lexer.AmpersandAmpersand, "expected '&' before pointee type"); recoverId >= 0 {
		return
	}

	// Pointee
	t2 := &ast.ReferenceType{}
	t2.Range_.Start = p.previous.Range.Start
	defer func() {
		t2.Range_.End = p.previous.Range.End
		t2.Range_.End.Column--
	}()

	t.Pointee = t2

	if t2.Pointee, recoverId = p.parseType(false); recoverId >= 0 {
		return
	}

	return
}

func (p *parser) parsePointerType() (t *ast.PointerType, recoverId int) {
	t = &ast.PointerType{}
	t.Range_.Start = p.current.Range.Start
	defer func() {
		t.Range_.End = p.previous.Range.End
	}()

	recoverId = -1

	// 'mut'
	if p.atWord("mut") {
		p.advance()
		t.Mutable = true
	}

	// '*'
	if recoverId = p.expect(lexer.Star, "expected '*' before pointee type"); recoverId >= 0 {
		return
	}

	// Pointee
	if t.Pointee, recoverId = p.parseType(false); recoverId >= 0 {
		return
	}

	return
}

func (p *parser) parseFuncType() (f *ast.FuncType, recoverId int) {
	f = &ast.FuncType{}
	f.Range_.Start = p.current.Range.Start
	defer func() {
		f.Range_.End = p.previous.Range.End
	}()

	recoverId = -1

	// 'func'
	funcRange := p.current.Range
	if recoverId = p.expectWord("func", "expected 'func'"); recoverId >= 0 {
		return
	}

	// Signature
	if _, f.Params, f.VarArgs, f.Returns, recoverId = p.parseFuncSignature(false, false); recoverId >= 0 {
		return
	}

	if f.Returns.Range() == (core.Range{}) {
		f.Returns.(*ast.PrimitiveType).Range_ = funcRange
	}

	return
}

func (p *parser) parseOptionType() (o *ast.OptionType, recoverId int) {
	o = &ast.OptionType{}
	o.Range_.Start = p.current.Range.Start
	defer func() {
		o.Range_.End = p.previous.Range.End

		if core.IsNil(o.Type) {
			o.Type = p.missingType()
		}
	}()

	recoverId = -1

	// '?'
	if recoverId = p.expect(lexer.QuestionMark, "expected '?'"); recoverId >= 0 {
		return
	}

	// Type
	if o.Type, recoverId = p.parseType(false); recoverId >= 0 {
		return
	}

	return
}

func (p *parser) parseSliceType() (s *ast.SliceType, recoverId int) {
	s = &ast.SliceType{}
	s.Range_.Start = p.current.Range.Start
	defer func() {
		s.Range_.End = p.previous.Range.End

		if core.IsNil(s.Type) {
			s.Type = p.missingType()
		}
	}()

	recoverId = -1

	// 'mut'
	if p.atWord("mut") {
		p.advance()
		s.Mutable = true
	}

	// '['
	if recoverId = p.expect(lexer.LeftBracket, "expected '['"); recoverId >= 0 {
		return
	}

	// ']'
	if recoverId = p.expect(lexer.RightBracket, "expected ']'"); recoverId >= 0 {
		return
	}

	// Type
	if s.Type, recoverId = p.parseType(false); recoverId >= 0 {
		return
	}

	return
}

func (p *parser) parseVariadicType() (v *ast.VariadicType, recoverId int) {
	v = &ast.VariadicType{}
	v.Range_.Start = p.current.Range.Start
	defer func() {
		v.Range_.End = p.previous.Range.End

		if core.IsNil(v.Type) {
			v.Type = p.missingType()
		}
	}()

	recoverId = -1

	// '...'
	if recoverId = p.expect(lexer.DotDotDot, "expected '...'"); recoverId >= 0 {
		return
	}

	// Type
	if v.Type, recoverId = p.parseType(false); recoverId >= 0 {
		return
	}

	return
}
