package fb_core

import (
	"fireball/ast"
	"fireball/types"
)

type Builtins struct {
	StringView *types.Struct
	Option     *types.Struct

	Any      *types.Interface
	Zeroable *types.Interface
	Drop     *types.Interface

	PanicNode *ast.Func
	PanicType *types.Func

	// Reflection

	TupleField *types.Struct
	EnumCase   *types.Struct
	UnionCase  *types.Struct
	Field      *types.Struct

	Method         *types.Struct
	Implementation *types.Struct

	TypeInfo *types.Struct
}
