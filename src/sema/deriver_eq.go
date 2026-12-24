package sema

import (
	"fireball/ast"
	"fmt"
	"strings"
)

type eq struct {
}

func (e *eq) Supports(decl ast.Decl) bool {
	switch decl.(type) {
	case *ast.Struct, *ast.Union:
		return true
	default:
		return false
	}
}

func (e *eq) Interface(b *DeriveBuilder) *ast.IdentifierType {
	return b.IdentifierType([]string{"core", "Eq"}, b.SelfType())
}

func (e *eq) Validate(ctx *Context, t DeriveTarget) []string {
	var problems []string

	for field := range t.Fields() {
		if !HasEquality(ctx, field.Type) {
			problems = append(problems, fmt.Sprintf(
				"field '%s' of type '%s' does not implement 'core::Eq' and has no native equality",
				field.DisplayName(), field.Type,
			))
		}
	}

	if len(problems) == 0 {
		return nil
	}

	return []string{fmt.Sprintf(
		"cannot derive 'Eq' for '%s': %s",
		t.Decl.Name().Token.Text, strings.Join(problems, "; "),
	)}
}

func (e *eq) BuildBodies(_ *Context, b *DeriveBuilder) {
	method := b.Method("eq")
	if method == nil || len(method.Params) == 0 {
		panic("sema.eq.BuildBodies() - Failed to find 'eq' method")
	}

	rhs := method.Params[0].Name.Token.Text

	stmts := b.ForEachCase(
		b.target,
		b.Identifier("self"),
		DeriveCaseOptions{},
		func(c DeriveCase, selfFields []ast.Expr) []ast.Stmt {
			return b.MatchCase(
				b.Identifier(rhs),
				c,
				func(rhsFields []ast.Expr) []ast.Stmt {
					if len(selfFields) == 0 {
						return []ast.Stmt{b.Return(b.Bool(true))}
					}

					expr := b.Binary(selfFields[0], rhsFields[0], ast.Equal)

					for i := 1; i < len(selfFields); i++ {
						cmp := b.Binary(selfFields[i], rhsFields[i], ast.Equal)
						expr = b.Binary(expr, cmp, ast.BoolAnd)
					}

					return []ast.Stmt{b.Return(expr)}
				},
				[]ast.Stmt{b.Return(b.Bool(false))},
			)
		})

	method.Body = b.Block(stmts...)
}
