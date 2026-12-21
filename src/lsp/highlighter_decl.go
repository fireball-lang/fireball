package lsp

import (
	"fireball/ast"
)

func (hi *highlighter) VisitTypeAlias(t *ast.TypeAlias) {
	hi.AddFull(t.Name(), typeKind, 0)
	hi.VisitTypeParams(t.TypeParams)
	hi.VisitType(t.Type)
}

func (hi *highlighter) VisitStruct(s *ast.Struct) {
	hi.AddFull(s.Name(), classKind, 0)
	hi.VisitTypeParams(s.TypeParams)

	for _, field := range s.Fields {
		hi.AddFull(field.Name, propertyKind, 0)
		hi.VisitType(field.Type)
	}
}

func (hi *highlighter) VisitEnum(e *ast.Enum) {
	hi.AddFull(e.Name(), enumKind, 0)

	for _, c := range e.Cases {
		hi.AddFull(c.Name, enumMemberKind, 0)
		hi.VisitExpr(c.Value)
	}
}

func (hi *highlighter) VisitUnion(u *ast.Union) {
	hi.AddFull(u.Name(), enumKind, 0)
	hi.VisitTypeParams(u.TypeParams)

	for _, c := range u.Cases {
		hi.AddFull(c.Name, enumMemberKind, 0)

		for _, field := range c.Fields {
			hi.AddFull(field.Name, propertyKind, 0)
			hi.VisitType(field.Type)
		}
	}
}

func (hi *highlighter) VisitInterface(in *ast.Interface) {
	hi.AddFull(in.Name(), interfaceKind, 0)
	hi.VisitTypeParams(in.TypeParams)

	for _, assocType := range in.AssociatedTypes {
		hi.AddFull(assocType.Name, typeKind, 0)
		hi.VisitType(assocType.Type)
	}

	for _, assocConst := range in.AssociatedConsts {
		hi.AddFull(assocConst.Name, variableKind, readonlyKind)
		hi.VisitType(assocConst.Type)
	}

	for _, method := range in.Methods {
		hi.VisitFunc(method)
	}
}

func (hi *highlighter) VisitImpl(im *ast.Impl) {
	hi.VisitTypeParams(im.TypeParams)

	hi.AddFull(im.Type, typeKind, 0)
	hi.AddFull(im.Interface, interfaceKind, 0)

	for _, assocType := range im.AssociatedTypes {
		hi.AddFull(assocType.Name, typeKind, 0)
		hi.VisitType(assocType.Type)
	}

	for _, assocConst := range im.AssociatedConsts {
		hi.AddFull(assocConst.Name, variableKind, readonlyKind)
		hi.VisitType(assocConst.Type)
		hi.VisitExpr(assocConst.Value)
	}

	for _, method := range im.Methods {
		hi.VisitFunc(method)
	}
}

func (hi *highlighter) VisitConst(c *ast.Const) {
	hi.AddFull(c.Name(), variableKind, readonlyKind)
	hi.VisitType(c.Type)
	hi.VisitExpr(c.Value)
}

func (hi *highlighter) VisitGlobalVar(g *ast.GlobalVar) {
	hi.AddFull(g.Name(), variableKind, 0)
	hi.VisitType(g.Type)
	hi.VisitExpr(g.Initializer)
}

func (hi *highlighter) VisitFunc(f *ast.Func) {
	hi.AddFull(f.Name(), functionKind, 0)
	hi.VisitTypeParams(f.TypeParams)

	hi.Add(f.Receiver, keywordKind, 0)

	for _, param := range f.Params {
		hi.AddFull(param.Name, parameterKind, 0)
		hi.VisitType(param.Type)
	}

	hi.VisitType(f.Returns)

	hi.VisitStmt(f.Body)
}

func (hi *highlighter) VisitBadDecl(_ *ast.BadDecl) {
}

// Utils

func (hi *highlighter) VisitTypeParams(params []*ast.TypeParam) {
	for _, param := range params {
		hi.AddFull(param.Name, genericKind, 0)

		for _, constraint := range param.Constraints {
			hi.AddFull(constraint, interfaceKind, 0)
		}
	}
}

func (hi *highlighter) VisitDecl(decl ast.Decl) {
	if derive := ast.GetAttribute[*ast.Derive](decl); derive != nil {
		for _, in := range derive.Interfaces {
			hi.Add(in, interfaceKind, 0)
		}
	}

	ast.VisitDecl(hi, decl)
}
