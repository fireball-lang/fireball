package sema

import "fireball/ast"

// A functionCFG is a small control-flow graph used by the flow and
// initialization analyses. It only contains operations relevant to variable
// state changes; control flow itself is represented by block edges.
type functionCFG struct {
	blocks []*block
	entry  *block
}

type block struct {
	ops  []op
	succ []*block
}

type opKind uint8

const (
	opUse          opKind = iota // read a variable
	opAssign                     // assign to a variable
	opDeclare                    // declare a local variable
	opUninitialize               // mark a variable as uninitialized after it is consumed
)

type declareInit uint8

const (
	declareNoInitializer declareInit = iota
	declareWithValue
)

type op struct {
	kind opKind

	// decl is the declaration node of the variable this operation refers to.
	decl ast.Node

	// node is the source identifier for reads, used for diagnostics.
	node ast.Node

	// init is only used by opDeclare.
	init declareInit
}
