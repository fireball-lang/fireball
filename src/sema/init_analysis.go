package sema

import (
	"fireball/ast"
	"fireball/core"
	"fireball/types"
	"slices"
)

type varState uint8

const (
	stateUninitialized varState = iota
	stateInitialized
	stateUnknown
)

func joinVarState(a, b varState) varState {
	if a == b {
		return a
	}

	return stateUnknown
}

type initVar struct {
	node ast.Node
	name string
}

func (a *analyzer) checkInitialization(f *ast.Func, receiverTyp types.Type, cfg *functionCFG) {
	defer core.Scope()()

	// Collect parameters and receiver first. They always start initialized.
	ids := make(map[ast.Node]int)
	var vars []initVar

	addVar := func(node ast.Node, name string) int {
		if id, ok := ids[node]; ok {
			return id
		}

		id := len(vars)
		ids[node] = id
		vars = append(vars, initVar{node: node, name: name})

		return id
	}

	if !core.IsNil(receiverTyp) && f.Receiver != nil {
		addVar(f.Receiver, "self")
	}

	for _, param := range f.Params {
		name := "parameter"
		if param.Name != nil {
			name = param.Name.Token.Text
		}

		addVar(param, name)
	}

	seedCount := len(vars)

	// Collect the rest of the declarations and their initial states.
	declInits := make(map[ast.Node]varState)

	for _, blk := range cfg.blocks {
		for _, op := range blk.ops {
			if op.kind != opDeclare || op.decl == nil {
				continue
			}

			if _, ok := ids[op.decl]; ok {
				continue
			}

			typ := a.sema.NodeTypes[op.decl]
			if typ == nil || typ == types.Invalid {
				continue
			}

			name, ok := declarationName(op.decl)
			if !ok {
				continue
			}

			addVar(op.decl, name)

			if op.init == declareWithValue {
				declInits[op.decl] = stateInitialized
			} else if a.isZeroable(typ) {
				declInits[op.decl] = stateInitialized
			} else {
				declInits[op.decl] = stateUninitialized
			}
		}
	}

	if len(vars) == 0 {
		return
	}

	// Dataflow fixed point.
	blockIndices := make(map[*block]int, len(cfg.blocks))

	for i, blk := range cfg.blocks {
		blockIndices[blk] = i
	}

	inStates := make([][]varState, len(cfg.blocks))
	reachable := make([]bool, len(cfg.blocks))
	inQueue := make([]bool, len(cfg.blocks))

	entryState := make([]varState, len(vars))
	for i := range entryState {
		entryState[i] = stateUninitialized
	}

	for i := range seedCount {
		entryState[i] = stateInitialized
	}

	entry := blockIndices[cfg.entry]
	inStates[entry] = entryState
	reachable[entry] = true
	inQueue[entry] = true

	queue := []int{entry}

	for len(queue) > 0 {
		index := queue[0]
		queue = queue[1:]
		inQueue[index] = false

		blk := cfg.blocks[index]
		out := slices.Clone(inStates[index])

		for _, op := range blk.ops {
			applyInitOp(op, out, ids, declInits)
		}

		for _, succ := range blk.succ {
			succIndex := blockIndices[succ]

			if !reachable[succIndex] {
				reachable[succIndex] = true
				inStates[succIndex] = slices.Clone(out)

				if !inQueue[succIndex] {
					queue = append(queue, succIndex)
					inQueue[succIndex] = true
				}

				continue
			}

			changed := false

			for i, state := range out {
				joined := joinVarState(inStates[succIndex][i], state)
				if joined != inStates[succIndex][i] {
					inStates[succIndex][i] = joined
					changed = true
				}
			}

			if changed && !inQueue[succIndex] {
				queue = append(queue, succIndex)
				inQueue[succIndex] = true
			}
		}
	}

	// Validate reachable blocks once, using the converged input states.
	for index, blk := range cfg.blocks {
		if !reachable[index] {
			continue
		}

		state := slices.Clone(inStates[index])

		for _, op := range blk.ops {
			if op.kind == opUse && op.decl != nil && op.node != nil {
				if id, ok := ids[op.decl]; ok {
					switch state[id] {
					case stateInitialized: // nop
					case stateUninitialized:
						a.Error(op.node, "use of uninitialized variable '%s'", vars[id].name)
					case stateUnknown:
						a.Error(op.node, "variable '%s' may be uninitialized", vars[id].name)
					}
				}
			}

			applyInitOp(op, state, ids, declInits)
		}
	}
}

func applyInitOp(op op, state []varState, ids map[ast.Node]int, declInits map[ast.Node]varState) {
	if op.decl == nil {
		return
	}

	id, ok := ids[op.decl]
	if !ok {
		return
	}

	switch op.kind {
	case opUse: // nop
	case opAssign:
		state[id] = stateInitialized
	case opDeclare:
		state[id] = declInits[op.decl]
	case opUninitialize:
		state[id] = stateUninitialized
	}
}

func declarationName(node ast.Node) (string, bool) {
	switch node := node.(type) {
	case *ast.Var:
		if node.Name == nil {
			return "", false
		}

		return node.Name.Token.Text, true

	case *ast.Param:
		if node.Name == nil {
			return "", false
		}

		return node.Name.Token.Text, true

	case *ast.Receiver:
		return "self", true

	case *ast.Leaf:
		return node.Token.Text, true

	default:
		return "", false
	}
}

func (a *analyzer) isZeroable(typ types.Type) bool {
	if typ == nil || typ == types.Invalid {
		return false
	}

	return slices.Contains(a.ctx.TypeEnv.GetConformances(typ), a.ctx.Builtins.Zeroable)
}
