package lsp

import (
	"fireball/ast"
	"fireball/core"
	"fireball/symbols"
)

func (hi *highlighter) VisitBool(_ *ast.Bool) int {
	return 0
}

func (hi *highlighter) VisitNumber(_ *ast.Number) int {
	return 0
}

func (hi *highlighter) VisitCharacter(_ *ast.Character) int {
	return 0
}

func (hi *highlighter) VisitString(_ *ast.String) int {
	return 0
}

func (hi *highlighter) VisitNull(_ *ast.Null) int {
	return 0
}

func (hi *highlighter) VisitStructInitializer(s *ast.StructInitializer) int {
	info := hi.file.Sema.ExprInfos[s]

	if target, ok := s.Type.(*ast.IdentifierType); ok && info.Symbol == symbols.UnionCase && len(target.Path) > 0 {
		hi.UnionCasePath(target)
	} else {
		hi.VisitType(s.Type)
	}

	for _, field := range s.Fields {
		hi.AddFull(field.Name, propertyKind, 0)
		hi.VisitExpr(field.Value)
	}

	return 0
}

func (hi *highlighter) UnionCasePath(target *ast.IdentifierType) {
	last := len(target.Path) - 1

	for i, entry := range target.Path {
		if i == last {
			hi.Add(entry.Name, enumMemberKind, 0)
		} else if typ, ok := hi.file.Sema.NodeTypes[entry]; ok {
			hi.AddType(entry.Name, typ)
		} else {
			hi.Add(entry.Name, namespaceKind, 0)
		}

		for _, arg := range entry.TypeArgs {
			hi.VisitType(arg)
		}
	}
}

func (hi *highlighter) VisitWith(w *ast.With) int {
	hi.VisitExpr(w.Expr)

	for _, field := range w.Fields {
		hi.AddFull(field.Name, propertyKind, 0)
		hi.VisitExpr(field.Value)
	}

	return 0
}

func (hi *highlighter) VisitArrayInitializer(a *ast.ArrayInitializer) int {
	hi.VisitType(a.Type)

	for _, element := range a.Elements {
		hi.VisitExpr(element)
	}

	return 0
}

func (hi *highlighter) VisitTupleInitializer(t *ast.TupleInitializer) int {
	for _, value := range t.Values {
		hi.VisitExpr(value)
	}

	return 0
}

func (hi *highlighter) VisitSizeOf(s *ast.SizeOf) int {
	hi.VisitType(s.Type)

	return 0
}

func (hi *highlighter) VisitAlignOf(a *ast.AlignOf) int {
	hi.VisitType(a.Type)

	return 0
}

func (hi *highlighter) VisitOffsetOf(o *ast.OffsetOf) int {
	hi.VisitType(o.Type)
	hi.AddFull(o.Field, propertyKind, 0)

	return 0
}

func (hi *highlighter) VisitTypeOf(t *ast.TypeOf) int {
	hi.VisitType(t.Type)

	return 0
}

func (hi *highlighter) VisitPrefix(p *ast.Prefix) int {
	hi.VisitExpr(p.Expr)

	return 0
}

func (hi *highlighter) VisitPostfix(p *ast.Postfix) int {
	hi.VisitExpr(p.Expr)

	return 0
}

func (hi *highlighter) VisitBinary(b *ast.Binary) int {
	hi.VisitExpr(b.Left)
	hi.VisitExpr(b.Right)

	return 0
}

func (hi *highlighter) VisitIdentifier(i *ast.Identifier) int {
	if len(i.Path) == 0 {
		return 0
	}

	// Entries before last one
	for _, entry := range i.Path[:len(i.Path)-1] {
		if typ, ok := hi.file.Sema.NodeTypes[entry]; ok {
			hi.AddType(entry.Name, typ)
		} else {
			hi.Add(entry.Name, namespaceKind, 0)
		}

		for _, arg := range entry.TypeArgs {
			hi.VisitType(arg)
		}
	}

	// Last entry
	lastEntry := i.Path[len(i.Path)-1]
	entry := lastEntry.Name

	if info, ok := hi.file.Sema.ExprInfos[i]; ok {
		switch info.Symbol {
		case symbols.Invalid:

		case symbols.Struct:
			hi.Add(entry, classKind, 0)

		case symbols.Enum:
			hi.Add(entry, enumKind, 0)

		case symbols.Interface:
			hi.Add(entry, interfaceKind, 0)

		case symbols.Func:
			hi.Add(entry, functionKind, 0)

		case symbols.TypeParam:
			hi.Add(entry, genericKind, 0)

		case symbols.EnumCase, symbols.UnionCase:
			hi.Add(entry, enumMemberKind, 0)

		case symbols.Param:
			kind := parameterKind

			if len(i.Path) == 1 && entry.Token.Text == "self" {
				if f := ast.GetClosestParent[*ast.Func](i); f != nil && f.Receiver != nil {
					kind = keywordKind
				}
			}

			hi.Add(entry, kind, 0)

		case symbols.AssociatedConst, symbols.Const:
			hi.Add(entry, variableKind, readonlyKind)

		case symbols.Var:
			hi.Add(entry, variableKind, 0)
		}
	}

	for _, arg := range lastEntry.TypeArgs {
		hi.VisitType(arg)
	}

	return 0
}

func (hi *highlighter) VisitIndex(i *ast.Index) int {
	hi.VisitExpr(i.Expr)
	hi.VisitExpr(i.Index)

	return 0
}

func (hi *highlighter) VisitMember(m *ast.Member) int {
	hi.VisitExpr(m.Expr)

	if info, ok := hi.file.Sema.ExprInfos[m]; ok {
		switch info.Node.(type) {
		case *ast.Func:
			hi.Add(m.Name, functionKind, 0)
		case *ast.Field:
			hi.Add(m.Name, propertyKind, 0)
		}
	}

	return 0
}

func (hi *highlighter) VisitCall(c *ast.Call) int {
	hi.VisitExpr(c.Callee)

	for _, arg := range c.Args {
		hi.VisitExpr(arg)
	}

	return 0
}

func (hi *highlighter) VisitCast(c *ast.Cast) int {
	hi.VisitExpr(c.Expr)
	hi.VisitType(c.Type)

	return 0
}

func (hi *highlighter) VisitBadExpr(_ *ast.BadExpr) int {
	return 0
}

// Utils

func (hi *highlighter) VisitExpr(expr ast.Expr) {
	if !core.IsNil(expr) {
		ast.VisitExpr(hi, expr)
	}
}
