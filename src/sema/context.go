package sema

import (
	"fireball/ast"
	"fireball/core"
	fb_core "fireball/fb-core"
	"fireball/ir/eval"
	"fireball/symbols"
	"fireball/types"
)

type Context struct {
	Instantiations *types.InstantiationCache
	TypeEnv        *TypeEnvironment
	Builtins       fb_core.Builtins

	Files map[*ast.File]*FileData
}

type DerivedImpl struct {
	Impl    *ast.Impl
	Target  DeriveTarget
	Deriver Deriver
	Invalid bool
}

type FileData struct {
	Symbols []symbols.Symbol

	DerivedImpls []DerivedImpl

	ExprInfos map[ast.Node]ExprInfo

	NodeTypes         map[ast.Node]types.Type
	ImportSymbolKinds map[*ast.Leaf]symbols.Kind
	ArmPatterns       map[*ast.Arm][]Pattern
	StmtExits         map[ast.Stmt]Exits

	Evaluations map[ast.Expr]eval.Value

	DeprecatedRanges map[core.Range]struct{}
}

type ExprInfo struct {
	Type types.Type
	Node ast.Node

	Symbol symbols.Kind

	Mutable  bool
	Address  bool
	CompTime bool
}

func (e ExprInfo) Invalid() bool {
	return e.Type == types.Invalid
}
