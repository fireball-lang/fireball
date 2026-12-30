package parser

import (
	"fireball/ast"
	"fireball/lexer"
)

func (p *parser) parseFile() (f *ast.File) {
	f = &ast.File{}
	f.Path = p.path
	f.Range_.Start = p.current.Range.Start
	defer func() {
		f.Range_.End = p.previous.Range.End
	}()

	recoverId := -1

	p.pushRecoverPoint(
		kindToken(lexer.Hashtag),
		kindToken(lexer.Documentation),
		wordToken("import"),
		wordToken("pub"),
		wordToken("type"),
		wordToken("struct"),
		wordToken("enum"),
		wordToken("union"),
		wordToken("interface"),
		wordToken("impl"),
		wordToken("const"),
		wordToken("var"),
		wordToken("func"),
	)

	// Attributes

	if p.current.Kind == lexer.Hashtag {
		f.Attributes_, _ = p.parseAttributes()
	}

	// Mod

	if f.Mod, recoverId = p.parseMod(); recoverId >= 0 && p.current.Kind == lexer.EOF {
		return
	}

	// Imports / Declarations

	for p.current.Kind != lexer.EOF {
		var documentation []*ast.Leaf
		var attributes []ast.Attribute

		if p.current.Kind == lexer.Documentation {
			documentation = p.parseDocumentation()
		}

		if p.current.Kind == lexer.Hashtag {
			attributes, _ = p.parseAttributes()
		}

		if p.atWord("import") {
			if len(documentation) != 0 {
				p.reportError(ast.SliceRange(documentation), "documentation cannot be added on imports")
			}

			i, _ := p.parseImport()
			i.Attributes_ = attributes

			f.Imports = append(f.Imports, i)
		} else {
			decl, _ := p.parseDecl(documentation, attributes)
			f.Decls = append(f.Decls, decl)
		}
	}

	return
}

func (p *parser) parseMod() (m *ast.Mod, recoverId int) {
	m = &ast.Mod{}
	m.Range_.Start = p.current.Range.Start
	defer func() {
		m.Range_.End = p.previous.Range.End
	}()

	// 'mod'
	if recoverId = p.expectWord("mod", "expected 'mod'"); recoverId >= 0 {
		return
	}

	// Path
	if m.Path, recoverId = p.parsePath(false); recoverId >= 0 {
		return
	}

	// ';'
	if recoverId = p.expect(lexer.Semicolon, "expected ';' after module"); recoverId >= 0 {
		return
	}

	return
}

func (p *parser) parseImport() (i *ast.Import, recoverId int) {
	i = &ast.Import{}
	i.Range_.Start = p.current.Range.Start
	defer func() {
		i.Range_.End = p.previous.Range.End
	}()

	// 'import'
	if recoverId = p.expectWord("import", "expected 'import'"); recoverId >= 0 {
		return
	}

	// Path
	if i.Path, recoverId = p.parsePath(true); recoverId >= 0 {
		return
	}

	// '::' '{' Symbols '}'
	symbols := false

	if p.current.Kind == lexer.ColonColon {
		symbols = true

		// '::'
		if recoverId = p.expect(lexer.ColonColon, "expected '::' before import symbols"); recoverId >= 0 {
			return
		}

		// '{'
		if recoverId = p.expect(lexer.LeftBrace, "expected '{' before import symbols"); recoverId >= 0 {
			return
		}

		// Symbols
		myRecoverId := p.pushRecoverPoint(kindToken(lexer.RightBrace))
		i.Symbols, recoverId = parseCommaList(p, lexer.Identifier, lexer.RightBrace, p.parseLeaf)
		p.popRecoverPoint()

		if recoverId >= 0 {
			if recoverId == myRecoverId {
				recoverId = -1
			} else {
				return
			}
		}

		// '}'
		if recoverId = p.expect(lexer.RightBrace, "expected '}' before import symbols"); recoverId >= 0 {
			return
		}
	}

	// 'as' Alias
	if !symbols && p.atWord("as") {
		// 'as'
		if recoverId = p.expectWord("as", "expected 'as' before module alias"); recoverId >= 0 {
			return
		}

		// Alias
		if i.Alias, recoverId = p.parseLeaf(); recoverId >= 0 {
			return
		}
	}

	// ';'
	if recoverId = p.expect(lexer.Semicolon, "expected ';' after import"); recoverId >= 0 {
		return
	}

	return
}
