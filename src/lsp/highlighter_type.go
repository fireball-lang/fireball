package lsp

import (
	"fireball/ast"
	"fireball/core"
	"fireball/types"
)

func (hi *highlighter) VisitNeverType(n *ast.NeverType) int {
	hi.AddFull(n, typeKind, 0)

	return 0
}

func (hi *highlighter) VisitPrimitiveType(p *ast.PrimitiveType) int {
	hi.AddFull(p, typeKind, 0)

	return 0
}

func (hi *highlighter) VisitArrayType(a *ast.ArrayType) int {
	hi.VisitType(a.Type)

	return 0
}

func (hi *highlighter) VisitTupleType(t *ast.TupleType) int {
	for _, typ := range t.Types {
		hi.VisitType(typ)
	}

	return 0
}

func (hi *highlighter) VisitReferenceType(r *ast.ReferenceType) int {
	hi.VisitType(r.Pointee)

	return 0
}

func (hi *highlighter) VisitPointerType(p *ast.PointerType) int {
	hi.VisitType(p.Pointee)

	return 0
}

func (hi *highlighter) VisitFuncType(f *ast.FuncType) int {
	for _, param := range f.Params {
		hi.AddFull(param.Name, parameterKind, 0)
		hi.VisitType(param.Type)
	}

	hi.VisitType(f.Returns)

	return 0
}

func (hi *highlighter) VisitIdentifierType(i *ast.IdentifierType) int {
	if len(i.Path) > 0 {
		for _, entry := range i.Path[:len(i.Path)-1] {
			if typ, ok := hi.file.Sema.NodeTypes[entry]; ok {
				hi.AddType(entry.Name, typ)
			} else {
				hi.Add(entry.Name, namespaceKind, 0)
			}
		}

		last := i.Path[len(i.Path)-1].Name
		hi.AddType(last, hi.file.Sema.NodeTypes[i])
	}

	for _, entry := range i.Path {
		for _, arg := range entry.TypeArgs {
			hi.VisitType(arg)
		}
	}

	return 0
}

func (hi *highlighter) VisitSelfType(s *ast.SelfType) int {
	hi.AddType(s, hi.file.Sema.NodeTypes[s])

	return 0
}

func (hi *highlighter) VisitOptionType(o *ast.OptionType) int {
	hi.VisitType(o.Type)

	return 0
}

func (hi *highlighter) VisitSliceType(s *ast.SliceType) int {
	hi.VisitType(s.Type)

	return 0
}

func (hi *highlighter) VisitVariadicType(v *ast.VariadicType) int {
	hi.VisitType(v.Type)

	return 0
}

func (hi *highlighter) VisitBadType(_ *ast.BadType) int {
	return 0
}

// Utils

func (hi *highlighter) AddType(node ast.Node, typ types.Type) {
	switch typ := typ.(type) {
	case *types.Primitive:
		hi.AddFull(node, typeKind, 0)
	case *types.Array:
		if node, ok := node.(*ast.ArrayType); ok {
			hi.AddType(node.Type, typ.Element)
		}
	case *types.Reference:
		if node, ok := node.(*ast.ReferenceType); ok {
			hi.AddType(node.Pointee, typ.Pointee)
		}
	case *types.Pointer:
		if node, ok := node.(*ast.PointerType); ok {
			hi.AddType(node.Pointee, typ.Pointee)
		}

	case *types.Struct:
		hi.Add(node, classKind, 0)
	case *types.Enum:
		hi.Add(node, enumKind, 0)
	case *types.Union:
		hi.Add(node, enumKind, 0)
	case *types.Interface:
		hi.Add(node, interfaceKind, 0)
	case *types.Func:
		hi.Add(node, functionKind, 0)
	case *types.Param:
		hi.Add(node, genericKind, 0)

	case *types.Alias:
		hi.Add(node, typeKind, 0)
	}
}

func (hi *highlighter) VisitType(t ast.Type) {
	if !core.IsNil(t) {
		ast.VisitType(hi, t)
	}
}
