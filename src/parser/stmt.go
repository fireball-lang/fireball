package parser

import (
	"fireball/ast"
	"fireball/core"
	"fireball/lexer"
)

func (p *parser) parseStmt() (stmt ast.Stmt, recoverId int) {
	defer func() {
		if recoverId == -1 {
			if needsSemicolon(stmt) {
				recoverId = p.expect(lexer.Semicolon, "expected ';' after statement")
			}
		} else if p.current.Kind == lexer.Semicolon {
			p.advance()
		}
	}()

	if p.current.Kind == lexer.LeftBrace {
		return p.parseBlock()
	}

	if p.current.Kind == lexer.Identifier {
		switch p.current.Text {
		case "var":
			return p.parseVar()
		case "if":
			return p.parseIf()
		case "match":
			return p.parseMatch()
		case "while":
			return p.parseWhile()
		case "for":
			return p.parseFor()
		case "defer":
			return p.parseDefer()

		case "return":
			return p.parseReturn()
		case "break":
			return p.parseBreak()
		case "continue":
			return p.parseContinue()
		}
	}

	return p.parseExpression()
}

func (p *parser) parseBlock() (b *ast.Block, recoverId int) {
	b = &ast.Block{}
	b.Range_.Start = p.current.Range.Start
	defer func() {
		b.Range_.End = p.previous.Range.End
	}()

	recoverId = -1

	// '{'
	if recoverId = p.expect(lexer.LeftBrace, "expected '{' before block"); recoverId >= 0 {
		return
	}

	// Statements
	for p.current.Kind != lexer.RightBrace && p.current.Kind != lexer.EOF {
		myRecoverId := p.pushRecoverPoint(
			kindToken(lexer.RightBrace),
			kindToken(lexer.Semicolon),
			wordToken("var"),
			wordToken("if"),
			wordToken("match"),
			wordToken("while"),
			wordToken("for"),
			wordToken("defer"),
			wordToken("return"),
			wordToken("break"),
			wordToken("continue"),
		)

		var stmt ast.Stmt
		stmt, recoverId = p.parseStmt()

		if !core.IsNil(stmt) {
			b.Stmts = append(b.Stmts, stmt)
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
	if recoverId = p.expect(lexer.RightBrace, "expected '}' after block"); recoverId >= 0 {
		return
	}

	return
}

func (p *parser) parseExpression() (e *ast.Expression, recoverId int) {
	e = &ast.Expression{}
	e.Range_.Start = p.current.Range.Start
	defer func() {
		e.Range_.End = p.previous.Range.End
	}()

	recoverId = -1

	// Expression
	if e.Expr, recoverId = p.parseExpr(); recoverId >= 0 {
		return
	}

	return
}

func (p *parser) parseVar() (v *ast.Var, recoverId int) {
	v, recoverId = p.parseVarPrefix()
	defer func() {
		v.Range_.End = p.previous.Range.End
	}()

	if recoverId >= 0 {
		return
	}

	// '=' Initializer
	if p.current.Kind != lexer.Semicolon {
		if recoverId = p.expect(lexer.Equal, "expected '=' before variable initializer"); recoverId >= 0 {
			return
		}

		if v.Initializer, recoverId = p.parseExpr(); recoverId >= 0 {
			return
		}
	}

	return
}

func (p *parser) parseVarPrefix() (v *ast.Var, recoverId int) {
	v = &ast.Var{}
	v.Range_.Start = p.current.Range.Start
	v.Name = emptyLeaf

	recoverId = -1

	// 'var'
	if recoverId = p.expectWord("var", "expected 'var' before variable name"); recoverId >= 0 {
		return
	}

	// Name
	if v.Name, recoverId = p.parseLeaf(); recoverId >= 0 {
		return
	}

	// (':' Type)?
	myRecoverId := p.pushRecoverPoint(kindToken(lexer.Equal), wordToken("in"))

	if p.current.Kind == lexer.Colon {
		p.advance()
		v.Type, recoverId = p.parseType(false)
	}

	p.popRecoverPoint()

	if recoverId >= 0 {
		if recoverId == myRecoverId {
			recoverId = -1
		} else {
			return
		}
	}

	v.Range_.End = p.previous.Range.End
	return
}

func (p *parser) parseIf() (i *ast.If, recoverId int) {
	i = &ast.If{}
	i.Range_.Start = p.current.Range.Start
	defer func() {
		i.Range_.End = p.previous.Range.End

		if core.IsNil(i.Condition) {
			i.Condition = p.badExpr()
		}
		if core.IsNil(i.BranchTrue) {
			i.BranchTrue = p.badStmt()
		}
	}()

	recoverId = -1

	// 'if'
	if recoverId = p.expectWord("if", "expected 'if' before condition"); recoverId >= 0 {
		return
	}

	// '(' Condition ')'
	if i.Condition, recoverId = parseParenWrapped(p, p.parseExpr); recoverId >= 0 {
		return
	}

	// Branch true
	if i.BranchTrue, recoverId = p.parseStmt(); recoverId >= 0 {
		return
	}

	// 'else' Branch false
	if p.atWord("else") {
		p.advance()

		if i.BranchFalse, recoverId = p.parseStmt(); recoverId >= 0 {
			return
		}
	}

	return
}

func (p *parser) parseMatch() (m *ast.Match, recoverId int) {
	m = &ast.Match{}
	m.Range_.Start = p.current.Range.Start
	defer func() {
		m.Range_.End = p.previous.Range.End

		if core.IsNil(m.Value) {
			m.Value = p.badExpr()
		}
	}()

	recoverId = -1

	// 'match'
	if recoverId = p.expectWord("match", "expected 'match' before value"); recoverId >= 0 {
		return
	}

	// '(' Value ')'
	if m.Value, recoverId = parseParenWrapped(p, p.parseExpr); recoverId >= 0 {
		return
	}

	// '{' Arms '}'
	{
		// '{'
		if recoverId = p.expect(lexer.LeftBrace, "expected '{' before match arms"); recoverId >= 0 {
			return
		}

		// Arms
		for p.current.Kind != lexer.RightBrace && p.current.Kind != lexer.EOF {
			myRecoverId := p.pushRecoverPoint(kindToken(lexer.Identifier), kindToken(lexer.Comma))

			var arm *ast.Arm
			arm, recoverId = p.parseArm()
			m.Arms = append(m.Arms, arm)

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
		if recoverId = p.expect(lexer.RightBrace, "expected '}' after match arms"); recoverId >= 0 {
			return
		}
	}

	return
}

func (p *parser) parseArm() (a *ast.Arm, recoverId int) {
	a = &ast.Arm{}
	a.Range_.Start = p.current.Range.Start
	defer func() {
		a.Range_.End = p.previous.Range.End

		if core.IsNil(a.Body) {
			a.Body = p.badStmt()
		}
	}()

	recoverId = -1

	// Patterns
	myRecoverId := p.pushRecoverPoint(kindToken(lexer.RightBrace))
	a.Patterns, recoverId = parseCommaList(p, lexer.Identifier, lexer.EqualGreater, p.parseExpr)
	p.popRecoverPoint()

	if recoverId >= 0 {
		if recoverId == myRecoverId {
			recoverId = -1
		} else {
			return
		}
	}

	// '=>'
	if recoverId = p.expect(lexer.EqualGreater, "expected '=>' after arm patterns"); recoverId >= 0 {
		return
	}

	// Body
	if a.Body, recoverId = p.parseStmt(); recoverId >= 0 {
		return
	}

	return
}

func (p *parser) parseWhile() (w *ast.While, recoverId int) {
	w = &ast.While{}
	w.Range_.Start = p.current.Range.Start
	defer func() {
		w.Range_.End = p.previous.Range.End

		if core.IsNil(w.Condition) {
			w.Condition = p.badExpr()
		}
		if core.IsNil(w.Body) {
			w.Body = p.badStmt()
		}
	}()

	recoverId = -1

	// 'while'
	if recoverId = p.expectWord("while", "expected 'while' before condition"); recoverId >= 0 {
		return
	}

	// '(' Condition ')'
	if w.Condition, recoverId = parseParenWrapped(p, p.parseExpr); recoverId >= 0 {
		return
	}

	// Body
	if w.Body, recoverId = p.parseStmt(); recoverId >= 0 {
		return
	}

	return
}

func (p *parser) parseFor() (stmt ast.Stmt, recoverId int) {
	start := p.current.Range.Start

	recoverId = -1

	// 'for'
	if recoverId = p.expectWord("for", "expected 'for' before clauses"); recoverId >= 0 {
		return
	}

	// '(' Clauses ')'
	var clauses forClauses
	clauses, recoverId = parseParenWrapped(p, p.parseForClauses)
	if recoverId >= 0 {
		if clauses.binding == nil {
			f := &ast.For{
				Initializer: clauses.initializer,
				Condition:   clauses.condition,
				Increment:   clauses.increment,
				Body:        p.badStmt(),
			}

			f.Range_.Start = start
			f.Range_.End = p.previous.Range.End

			stmt = f
			return
		}

		f := &ast.ForEach{
			Binding: clauses.binding,
			Expr:    clauses.expr,
			Body:    p.badStmt(),
		}

		f.Range_.Start = start
		f.Range_.End = p.previous.Range.End

		stmt = f
		return
	}

	// For
	if clauses.binding == nil {
		f := &ast.For{
			Initializer: clauses.initializer,
			Condition:   clauses.condition,
			Increment:   clauses.increment,
		}

		f.Range_.Start = start
		defer func() {
			f.Range_.End = p.previous.Range.End

			if core.IsNil(f.Body) {
				f.Body = p.badStmt()
			}
		}()

		if f.Body, recoverId = p.parseStmt(); recoverId >= 0 {
			return
		}

		stmt = f
		return
	}

	// For-Each
	f := &ast.ForEach{
		Binding: clauses.binding,
		Expr:    clauses.expr,
	}

	f.Range_.Start = start
	defer func() {
		f.Range_.End = p.previous.Range.End

		if core.IsNil(f.Body) {
			f.Body = p.badStmt()
		}
	}()

	if f.Body, recoverId = p.parseStmt(); recoverId >= 0 {
		return
	}

	stmt = f
	return
}

type forClauses struct {
	initializer ast.Stmt
	condition   ast.Expr
	increment   ast.Expr

	binding *ast.Var
	expr    ast.Expr
}

func (p *parser) parseForClauses() (c forClauses, recoverId int) {
	recoverId = -1

	if p.atWord("var") {
		// 'var'
		var v *ast.Var
		v, recoverId = p.parseVarPrefix()
		if recoverId >= 0 {
			c.initializer = v
			v.Range_.End = p.previous.Range.End
			return
		}

		// 'in'?
		if p.atWord("in") {
			c.binding = v
			v.Range_.End = p.previous.Range.End
			defer func() {
				if core.IsNil(c.expr) {
					c.expr = p.badExpr()
				}
			}()

			// 'in'
			if recoverId = p.expectWord("in", "expected 'in'"); recoverId >= 0 {
				return
			}

			// Expr
			if c.expr, recoverId = p.parseExpr(); recoverId >= 0 {
				return
			}

			return
		}

		c.initializer = v

		// '=' Initializer
		if p.current.Kind != lexer.Semicolon {
			if recoverId = p.expect(lexer.Equal, "expected '=' before variable initializer"); recoverId >= 0 {
				return
			}

			if v.Initializer, recoverId = p.parseExpr(); recoverId >= 0 {
				v.Range_.End = p.previous.Range.End
				return
			}
		}

		v.Range_.End = p.previous.Range.End

		// ';'
		if recoverId = p.expect(lexer.Semicolon, "expected ';' after initializer"); recoverId >= 0 {
			return
		}
	} else {
		// Initializer? ';'
		if p.current.Kind != lexer.Semicolon {
			if c.initializer, recoverId = p.parseStmt(); recoverId >= 0 {
				return
			}
		} else if recoverId = p.expect(lexer.Semicolon, "expected ';' after initializer"); recoverId >= 0 {
			return
		}
	}

	// Condition? ';'
	if p.current.Kind != lexer.Semicolon {
		if c.condition, recoverId = p.parseExpr(); recoverId >= 0 {
			return
		}
	}

	if recoverId = p.expect(lexer.Semicolon, "expected ';' after condition"); recoverId >= 0 {
		return
	}

	// Increment?
	if p.current.Kind != lexer.RightParen {
		if c.increment, recoverId = p.parseExpr(); recoverId >= 0 {
			return
		}
	}

	return
}

func (p *parser) parseDefer() (d *ast.Defer, recoverId int) {
	d = &ast.Defer{}
	d.Range_.Start = p.current.Range.Start
	defer func() {
		d.Range_.End = p.previous.Range.End

		if core.IsNil(d.Stmt) {
			d.Stmt = p.badStmt()
		}
	}()

	recoverId = -1

	// 'defer'
	if recoverId = p.expectWord("defer", "expected 'defer'"); recoverId >= 0 {
		return
	}

	// Stmt
	if p.current.Kind == lexer.LeftBrace {
		if d.Stmt, recoverId = p.parseBlock(); recoverId >= 0 {
			return
		}
	} else {
		if d.Stmt, recoverId = p.parseExpression(); recoverId >= 0 {
			return
		}

		if recoverId = p.expect(lexer.Semicolon, "expected ';'"); recoverId >= 0 {
			return
		}
	}

	return
}

func (p *parser) parseReturn() (r *ast.Return, recoverId int) {
	r = &ast.Return{}
	r.Range_.Start = p.current.Range.Start
	defer func() {
		r.Range_.End = p.previous.Range.End
	}()

	recoverId = -1

	// 'return'
	if recoverId = p.expectWord("return", "expected 'return'"); recoverId >= 0 {
		return
	}

	// Value?
	if p.current.Kind != lexer.Semicolon {
		if r.Value, recoverId = p.parseExpr(); recoverId >= 0 {
			return
		}
	}

	return
}

func (p *parser) parseBreak() (b *ast.Break, recoverId int) {
	b = &ast.Break{}
	b.Range_.Start = p.current.Range.Start
	defer func() {
		b.Range_.End = p.previous.Range.End
	}()

	recoverId = -1

	// 'break'
	if recoverId = p.expectWord("break", "expected 'break'"); recoverId >= 0 {
		return
	}

	return
}

func (p *parser) parseContinue() (c *ast.Continue, recoverId int) {
	c = &ast.Continue{}
	c.Range_.Start = p.current.Range.Start
	defer func() {
		c.Range_.End = p.previous.Range.End
	}()

	recoverId = -1

	// 'continue'
	if recoverId = p.expectWord("continue", "expected 'continue'"); recoverId >= 0 {
		return
	}

	return
}

// Helpers

func needsSemicolon(stmt ast.Stmt) bool {
	switch stmt.(type) {
	case *ast.Block:
		return false
	case *ast.Expression:
		return true

	case *ast.Var:
		return true
	case *ast.If:
		return false
	case *ast.Match:
		return false
	case *ast.While:
		return false
	case *ast.For:
		return false
	case *ast.ForEach:
		return false
	case *ast.Defer:
		return false

	case *ast.Return:
		return true
	case *ast.Break:
		return true
	case *ast.Continue:
		return true

	case *ast.BadStmt:
		return false

	default:
		panic("parser.needsSemicolon() - Invalid type")
	}
}
