package sema

import (
	"fireball/ast"
	"fireball/core"
	"fireball/lexer"
	"fireball/symbols"
	"fireball/types"
	"reflect"
	"slices"
)

type analyzer struct {
	common

	locals *symbols.BlockScope

	topLevelModule string

	exprInfos map[ast.Node]ExprInfo

	stringViewType types.Type
	typeInfoType   types.Type

	funcType    *types.Func
	varAccessed map[ast.Node]bool

	// the first entry is an "implicit" scope created by the function
	deferScopes []deferScope

	defers            []*ast.Defer
	scopeDeferIndices []int
}

type deferScope struct {
	loopDepth int
}

var fileAllowedAttributes = []reflect.Type{
	reflect.TypeFor[ast.Cfg](),
}

var importAllowedAttributes = []reflect.Type{
	reflect.TypeFor[ast.Cfg](),
}

func Analyze(ctx *Context, file *ast.File, root symbols.Scope, topLevelModule, path string) []core.Diagnostic {
	defer core.Scope()()

	// Setup

	a := analyzer{
		common:         setupCommon(ctx, file, root, path),
		locals:         &symbols.BlockScope{},
		topLevelModule: topLevelModule,
		exprInfos:      ctx.Files[file].ExprInfos,
	}

	a.checkTypeConstraints = true

	a.scopes.Push(a.locals)

	// Core

	stringViewSymbol, ok := a.GetSymbol(symbols.Type, []*ast.IdentifierEntry{
		{Name: &ast.Leaf{Token: lexer.Token{Text: "core"}}},
		{Name: &ast.Leaf{Token: lexer.Token{Text: "StringView"}}},
	})
	if !ok {
		panic("analyze.Analyze() - Failed to find 'core::StringView'")
	}

	a.stringViewType = stringViewSymbol.Type

	typeInfoSymbol, ok := a.GetSymbol(symbols.Type, []*ast.IdentifierEntry{
		{Name: &ast.Leaf{Token: lexer.Token{Text: "core"}}},
		{Name: &ast.Leaf{Token: lexer.Token{Text: "TypeInfo"}}},
	})
	if !ok {
		panic("analyze.Analyze() - Failed to find 'core::TypeInfo'")
	}

	a.typeInfoType = typeInfoSymbol.Type

	// Module

	if len(file.Mod.Path) > 0 && file.Mod.Path[0].Token.Text != a.topLevelModule {
		a.Error(file.Mod.Path[0], "top level module needs to match the project name")
	}

	// File & Import attributes

	a.CheckAttributes(file.Attributes_, fileAllowedAttributes)

	for _, import_ := range file.Imports {
		a.CheckAttributes(import_.Attributes_, importAllowedAttributes)
	}

	// Declarations

	for _, decl := range file.Decls {
		ast.VisitDecl(&a, decl)
	}

	// Derived implementations

	for i := range a.sema.DerivedImpls {
		entry := &a.sema.DerivedImpls[i]

		if entry.Invalid {
			continue
		}

		a.VisitImpl(entry.Impl)
	}

	// Cleanup

	for range 4 {
		a.scopes.Pop()
	}

	a.scopes.ValidateEmpty()

	return a.diagnostics
}

// Utils

func (a *analyzer) DeferScope() *deferScope {
	return &a.deferScopes[len(a.deferScopes)-1]
}

func (a *analyzer) PushScope() {
	a.locals.Push()
	a.scopeDeferIndices = append(a.scopeDeferIndices, len(a.defers))
}

func (a *analyzer) PopScope() {
	deferI := a.scopeDeferIndices[len(a.scopeDeferIndices)-1]

	for _, d := range slices.Backward(slices.Clone(a.defers[deferI:])) {
		a.deferScopes = append(a.deferScopes, deferScope{})
		a.AnalyzeStmt(d.Stmt)
		a.deferScopes = a.deferScopes[:len(a.deferScopes)-1]
	}

	a.locals.Pop()

	a.defers = a.defers[:deferI]
	a.scopeDeferIndices = a.scopeDeferIndices[:len(a.scopeDeferIndices)-1]
}

func (a *analyzer) ExpectPrimitiveClass(predicate func(kind types.PrimitiveKind) bool, className string, expr ExprInfo, node ast.Node) types.Type {
	if expr.Invalid() {
		return types.Invalid
	}

	switch typ := expr.Type.(type) {
	case *types.Integer:
		if predicate(typ.ToPrimitive().Kind) {
			return typ
		}

	case *types.Primitive:
		if predicate(typ.Kind) {
			return typ
		}
	}

	a.Error(node, "expected %s type, got '%s'", className, expr.Type)
	return types.Invalid
}

func (a *analyzer) ExpectType(typ types.Type, expr ExprInfo, node ast.Node) bool {
	if typ != types.Invalid && !expr.Invalid() {
		if _, ok := GetImplicitCast(a.ctx, expr, typ); !ok {
			a.Error(node, "expected '%s', got '%s'", typ, expr.Type)
			return false
		}
	}

	return true
}

func (a *analyzer) ExpectCallArgType(typ types.Type, expr ExprInfo, node ast.Expr) {
	if typ != types.Invalid && !expr.Invalid() {
		if _, ok := GetImplicitCastCallArg(a.ctx, expr, typ, node); !ok {
			a.Error(node, "expected '%s', got '%s'", typ, expr.Type)
		}
	}
}
