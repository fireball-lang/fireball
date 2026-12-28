package sema

import (
	"fireball/ast"
	"fireball/core"
	"slices"
)

type Exits uint8

const (
	ExitFallthrough Exits = 1 << iota
	ExitReturn
	ExitBreak
	ExitContinue
)

// FunctionFlow contains the result of the flow analysis of a function.
type FunctionFlow struct {
	Exits Exits

	cfg *functionCFG
}

// AnalyzeFlow builds the control-flow graph of body and computes the exit
// summary of every statement. The exit summaries are stored in sema.StmtExits.
func AnalyzeFlow(ctx *Context, sema *FileData, body ast.Stmt) *FunctionFlow {
	defer core.Scope()()

	if sema.StmtExits == nil {
		sema.StmtExits = make(map[ast.Stmt]Exits)
	}

	b := flowBuilder{ctx: ctx, sema: sema}
	entry := b.newBlock()
	b.cfg.entry = entry

	result := b.stmt(body, entry)

	return &FunctionFlow{
		Exits: result.exits,
		cfg:   &b.cfg,
	}
}

type flowBuilder struct {
	ctx  *Context
	sema *FileData
	cfg  functionCFG

	defers []*ast.Defer
	scopes []flowScope

	loops []loopTarget

	loweringDefers int
	deferLoopBases []int
}

type flowScope struct {
	deferI int
}

type loopTarget struct {
	breakBlock    *block
	continueBlock *block

	scopeDepth int // number of scopes that stay active
}

type flowResult struct {
	end   *block
	exits Exits
}

type targetResult struct {
	end    *block
	exits  Exits
	direct ast.Node        // declaration node if the target is a direct variable
	ident  *ast.Identifier // identifier node of a direct target
}

func (b *flowBuilder) newBlock() *block {
	blk := &block{}
	b.cfg.blocks = append(b.cfg.blocks, blk)
	return blk
}

func (b *flowBuilder) edge(from, to *block) {
	from.succ = append(from.succ, to)
}

func (b *flowBuilder) pushScope() {
	b.scopes = append(b.scopes, flowScope{deferI: len(b.defers)})
}

func (b *flowBuilder) popScope(r flowResult) flowResult {
	scope := b.scopes[len(b.scopes)-1]

	// Only fallthrough paths reach the end of the scope; return/break/continue
	// paths already lowered their cleanup when the exit statement was lowered.
	if r.exits&ExitFallthrough != 0 {
		cleanup := b.lowerDefers(r.end, scope.deferI)

		r = flowResult{
			end:   cleanup.end,
			exits: flowSequence(r.exits, cleanup.exits),
		}
	}

	b.defers = b.defers[:scope.deferI]
	b.scopes = b.scopes[:len(b.scopes)-1]

	return r
}

func (b *flowBuilder) lowerDefers(from *block, cutoff int) flowResult {
	b.loweringDefers++
	b.deferLoopBases = append(b.deferLoopBases, len(b.loops))

	result := flowResult{end: from, exits: ExitFallthrough}

	for _, p := range slices.Backward(slices.Clone(b.defers[cutoff:])) {
		r := b.stmt(p.Stmt, result.end)

		result.exits = flowSequence(result.exits, r.exits)
		result.end = r.end
	}

	b.deferLoopBases = b.deferLoopBases[:len(b.deferLoopBases)-1]
	b.loweringDefers--

	return result
}

func (b *flowBuilder) deferCutoff(scopeDepth int) int {
	if scopeDepth >= len(b.scopes) {
		return len(b.defers)
	}

	return b.scopes[scopeDepth].deferI
}

func (b *flowBuilder) breakEscapesDefer() bool {
	n := len(b.deferLoopBases)
	return n > 0 && len(b.loops) <= b.deferLoopBases[n-1]
}

func (b *flowBuilder) pushLoop(target loopTarget) {
	b.loops = append(b.loops, target)
}

func (b *flowBuilder) popLoop() {
	b.loops = b.loops[:len(b.loops)-1]
}

// Statements

func (b *flowBuilder) stmt(s ast.Stmt, cur *block) flowResult {
	if core.IsNil(s) {
		return flowResult{end: cur, exits: ExitFallthrough}
	}

	result := b.lowerStmt(s, cur)
	b.sema.StmtExits[s] = result.exits

	return result
}

// Utils

func flowLoop(condition Exits, value, known bool, body, increment Exits) Exits {
	if known && !value {
		return flowSequence(condition, ExitFallthrough)
	}

	exits := body & ExitReturn
	if !known || body&ExitBreak != 0 {
		exits |= ExitFallthrough
	}

	if body&(ExitFallthrough|ExitContinue) != 0 {
		exits |= increment & ExitReturn
	}

	return flowSequence(condition, exits)
}

func flowSequence(first, second Exits) Exits {
	if first&ExitFallthrough == 0 {
		return first
	}

	return (first & ^ExitFallthrough) | second
}

func flowBool(expr ast.Expr) (value bool, known bool) {
	if core.IsNil(expr) {
		return false, false
	}

	if b, ok := expr.(*ast.Bool); ok {
		return b.Value, true
	}
	return false, false
}
