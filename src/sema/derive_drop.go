package sema

import (
	"fireball/ast"
	"fireball/types"
	"fmt"
	"slices"
)

type drop struct{}

func (d *drop) Supports(decl ast.Decl) bool {
	switch decl.(type) {
	case *ast.Struct, *ast.Union:
		return true
	default:
		return false
	}
}

func (d *drop) Interface(b *DeriveBuilder) *ast.IdentifierType {
	return b.IdentifierType([]string{"core", "Drop"})
}

func (d *drop) Validate(_ *Context, _ DeriveTarget) []string {
	return nil
}

func (d *drop) BuildBodies(ctx *Context, b *DeriveBuilder) {
	method := b.Method("drop")
	if method == nil {
		panic("sema.drop.BuildBodies() - Failed to find 'drop' method")
	}

	e := dropEmitter{ctx: ctx, b: b}

	stmts := b.ForEachCase(
		b.target,
		b.Identifier("self"),
		DeriveCaseOptions{
			ReferenceBindings: true,
			Filter: func(field DeriveField) bool {
				return e.canDrop(field.Type)
			},
		},
		func(c DeriveCase, selfFields []ast.Expr) []ast.Stmt {
			var stmts []ast.Stmt

			for i, v := range slices.Backward(c.Fields) {
				base, reference := e.fieldExpr(c, v, selfFields[i])
				stmts = append(stmts, e.emit(base, v.Type, reference)...)
			}

			return stmts
		})

	method.Body = b.Block(stmts...)
}

type dropEmitter struct {
	ctx *Context
	b   *DeriveBuilder
}

func (e *dropEmitter) canDrop(typ types.Type) bool {
	switch typ := typ.(type) {
	case *types.Reference, *types.Pointer:
		return false
	case *types.Array:
		return e.canDrop(typ.Element)
	case *types.Tuple:
		return slices.ContainsFunc(typ.Types, e.canDrop)
	default:
		return slices.Contains(e.ctx.TypeEnv.GetConformances(typ), e.ctx.Builtins.Drop)
	}
}

func (e *dropEmitter) fieldExpr(c DeriveCase, field DeriveField, bound ast.Expr) (func() ast.Expr, bool) {
	if c.Case == nil {
		return func() ast.Expr {
			return e.b.Member(e.b.Identifier("self"), field.Name)
		}, false
	}

	ident, ok := bound.(*ast.Identifier)
	if !ok || len(ident.Path) != 1 {
		panic("sema.drop.BuildBodies() - Expected union field binding identifier")
	}

	name := ident.Path[0].Name.Token.Text

	return func() ast.Expr {
		return e.b.Identifier(name)
	}, true
}

func (e *dropEmitter) emit(base func() ast.Expr, typ types.Type, reference bool) []ast.Stmt {
	switch typ := typ.(type) {
	case *types.Array:
		if !e.canDrop(typ.Element) {
			return nil
		}

		index := e.b.Identifier("i")

		declare := e.b.Var("i", e.b.Number(fmt.Sprintf("%d", typ.Size)))
		condition := e.b.Binary(index, e.b.Number("0"), ast.Greater)
		increment := e.b.Binary(index, e.b.Binary(index, e.b.Number("1"), ast.Subtract), ast.Assign)

		element := func() ast.Expr {
			array := base()
			if reference {
				array = e.b.Deref(array)
			}

			elemIndex := e.b.Binary(index, e.b.Number("1"), ast.Subtract)
			return e.b.Index(array, elemIndex)
		}

		body := e.emit(element, typ.Element, false)

		return []ast.Stmt{
			e.b.For(declare, condition, increment, e.b.Block(body...)),
		}

	case *types.Tuple:
		var stmts []ast.Stmt

		for i, v := range slices.Backward(typ.Types) {
			if !e.canDrop(v) {
				continue
			}

			name := fmt.Sprintf("_%d", i)
			member := func() ast.Expr {
				return e.b.Member(base(), name)
			}

			stmts = append(stmts, e.emit(member, v, false)...)
		}

		return stmts

	default:
		if !e.canDrop(typ) {
			return nil
		}

		call := e.b.Call(e.b.Member(base(), "drop"))
		return []ast.Stmt{e.b.Expr(call)}
	}
}
