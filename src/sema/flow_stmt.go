package sema

import (
	"fireball/ast"
	"fireball/core"
	"fireball/types"
)

func (b *flowBuilder) lowerStmt(s ast.Stmt, cur *block) flowResult {
	switch s := s.(type) {
	case *ast.Block:
		return b.lowerBlock(s, cur)
	case *ast.Expression:
		return b.expr(s.Expr, cur)
	case *ast.Var:
		return b.lowerVar(s, cur)
	case *ast.If:
		return b.lowerIf(s, cur)
	case *ast.Match:
		return b.lowerMatch(s, cur)
	case *ast.While:
		return b.lowerWhile(s, cur)
	case *ast.For:
		return b.lowerFor(s, cur)
	case *ast.ForEach:
		return b.lowerForEach(s, cur)
	case *ast.Defer:
		return b.lowerDefer(s, cur)
	case *ast.Return:
		return b.lowerReturn(s, cur)
	case *ast.Break:
		return b.lowerBreak(cur)
	case *ast.Continue:
		return b.lowerContinue(cur)
	case *ast.BadStmt:
		return flowResult{end: cur, exits: ExitFallthrough}

	default:
		panic("sema.flowBuilder.lowerStmt() - Unhandled statement")
	}
}

func (b *flowBuilder) lowerBlock(s *ast.Block, cur *block) flowResult {
	result := flowResult{end: cur, exits: ExitFallthrough}

	b.pushScope()

	for _, stmt := range s.Stmts {
		r := b.stmt(stmt, result.end)
		result.exits = flowSequence(result.exits, r.exits)
		result.end = r.end
	}

	return b.popScope(result)
}

func (b *flowBuilder) lowerVar(s *ast.Var, cur *block) flowResult {
	if core.IsNil(s.Initializer) {
		cur.ops = append(cur.ops, op{
			kind: opDeclare,
			decl: s,
			init: declareNoInitializer,
		})

		return flowResult{end: cur, exits: ExitFallthrough}
	}

	result := b.expr(s.Initializer, cur)
	result.end.ops = append(result.end.ops, op{
		kind: opDeclare,
		decl: s,
		init: declareWithValue,
	})

	return result
}

func (b *flowBuilder) lowerIf(s *ast.If, cur *block) flowResult {
	join := b.newBlock()
	thenEntry := b.newBlock()

	hasElse := !core.IsNil(s.BranchFalse)
	elseEntry := join

	if hasElse {
		elseEntry = b.newBlock()
	}

	condition := b.cond(s.Condition, cur, thenEntry, elseEntry)

	b.pushScope()
	thenResult := b.stmt(s.BranchTrue, thenEntry)
	thenResult = b.popScope(thenResult)

	b.edge(thenResult.end, join)

	falseExits := ExitFallthrough

	if hasElse {
		b.pushScope()

		elseResult := b.stmt(s.BranchFalse, elseEntry)
		elseResult = b.popScope(elseResult)

		b.edge(elseResult.end, join)

		falseExits = elseResult.exits
	}

	branches := thenResult.exits | falseExits

	if value, known := flowBool(s.Condition); known {
		if value {
			branches = thenResult.exits
		} else {
			branches = falseExits
		}
	}

	return flowResult{
		end:   join,
		exits: flowSequence(condition, branches),
	}
}

func (b *flowBuilder) lowerMatch(s *ast.Match, cur *block) flowResult {
	value := b.expr(s.Value, cur)
	join := b.newBlock()

	var arms Exits

	for _, arm := range s.Arms {
		b.pushScope()

		armEntry := b.newBlock()
		b.edge(value.end, armEntry)

		b.declarePatternBindings(armEntry, arm)

		b.pushScope()
		armResult := b.stmt(arm.Body, armEntry)
		armResult = b.popScope(armResult)

		armResult = b.popScope(armResult)

		b.edge(armResult.end, join)

		arms |= armResult.exits
	}

	if len(s.Arms) == 0 {
		b.edge(value.end, join)
		arms = ExitFallthrough
	}

	return flowResult{
		end:   join,
		exits: flowSequence(value.exits, arms),
	}
}

func (b *flowBuilder) declarePatternBindings(armEntry *block, arm *ast.Arm) {
	for _, pattern := range b.sema.ArmPatterns[arm] {
		union, ok := pattern.(*UnionPattern)
		if !ok {
			continue
		}

		for _, binding := range union.Bindings {
			if binding.Local == nil {
				continue
			}

			armEntry.ops = append(armEntry.ops, op{
				kind: opDeclare,
				decl: binding.Local,
				init: declareWithValue,
			})
		}
	}
}

func (b *flowBuilder) lowerWhile(s *ast.While, cur *block) flowResult {
	header := b.newBlock()
	b.edge(cur, header)

	bodyEntry := b.newBlock()
	exit := b.newBlock()

	condition := b.cond(s.Condition, header, bodyEntry, exit)
	value, known := flowBool(s.Condition)

	b.pushLoop(loopTarget{
		breakBlock:    exit,
		continueBlock: header,
		scopeDepth:    len(b.scopes),
	})

	b.pushScope()
	body := b.stmt(s.Body, bodyEntry)
	body = b.popScope(body)

	b.edge(body.end, header)

	b.popLoop()

	return flowResult{
		end:   exit,
		exits: flowLoop(condition, value, known, body.exits, ExitFallthrough),
	}
}

func (b *flowBuilder) lowerFor(s *ast.For, cur *block) flowResult {
	b.pushScope()

	initializer := b.stmt(s.Initializer, cur)

	header := b.newBlock()
	b.edge(initializer.end, header)

	bodyEntry := b.newBlock()
	exit := b.newBlock()
	incrementEntry := b.newBlock()

	value, known := flowBool(s.Condition)
	var condition Exits

	if core.IsNil(s.Condition) {
		value, known = true, true
		condition = ExitFallthrough
		b.edge(header, bodyEntry)
	} else {
		condition = b.cond(s.Condition, header, bodyEntry, exit)
	}

	b.pushLoop(loopTarget{
		breakBlock:    exit,
		continueBlock: incrementEntry,
		scopeDepth:    len(b.scopes),
	})

	b.pushScope()
	body := b.stmt(s.Body, bodyEntry)
	body = b.popScope(body)

	b.edge(body.end, incrementEntry)

	increment := b.expr(s.Increment, incrementEntry)
	b.edge(increment.end, header)

	b.popLoop()

	return b.popScope(flowResult{
		end:   exit,
		exits: flowSequence(initializer.exits, flowLoop(condition, value, known, body.exits, increment.exits)),
	})
}

func (b *flowBuilder) lowerForEach(s *ast.ForEach, cur *block) flowResult {
	b.pushScope()

	expr := b.expr(s.Expr, cur)

	header := b.newBlock()
	bodyEntry := b.newBlock()
	exit := b.newBlock()

	atLeastOnce := false
	if typ, ok := b.sema.ExprInfos[s.Expr].Type.(*types.Array); ok && typ.Size > 0 {
		atLeastOnce = true
	}

	if atLeastOnce {
		b.edge(expr.end, bodyEntry)
	} else {
		b.edge(expr.end, header)
	}

	b.edge(header, bodyEntry)
	b.edge(header, exit)

	bodyEntry.ops = append(bodyEntry.ops, op{
		kind: opDeclare,
		decl: s.Binding,
		init: declareWithValue,
	})

	b.pushLoop(loopTarget{
		breakBlock:    exit,
		continueBlock: header,
		scopeDepth:    len(b.scopes),
	})

	b.pushScope()
	body := b.stmt(s.Body, bodyEntry)
	body = b.popScope(body)

	b.edge(body.end, header)

	b.popLoop()

	var loopExits Exits

	if atLeastOnce {
		loopExits = body.exits & ExitReturn

		if body.exits&(ExitFallthrough|ExitBreak|ExitContinue) != 0 {
			loopExits |= ExitFallthrough
		}
	} else {
		loopExits = ExitFallthrough | (body.exits & ExitReturn)
	}

	return b.popScope(flowResult{
		end:   exit,
		exits: flowSequence(expr.exits, loopExits),
	})
}

func (b *flowBuilder) lowerDefer(s *ast.Defer, cur *block) flowResult {
	b.defers = append(b.defers, s)

	return flowResult{
		end:   cur,
		exits: ExitFallthrough,
	}
}

func (b *flowBuilder) lowerReturn(s *ast.Return, cur *block) flowResult {
	if b.loweringDefers != 0 {
		return flowResult{end: b.newBlock(), exits: ExitReturn}
	}

	value := b.expr(s.Value, cur)
	cleanup := b.lowerDefers(value.end, 0)

	after := cleanup.exits
	if after&ExitFallthrough != 0 {
		after = flowSequence(after, ExitReturn)
	}

	return flowResult{
		end:   b.newBlock(),
		exits: flowSequence(value.exits, after),
	}
}

func (b *flowBuilder) lowerBreak(cur *block) flowResult {
	if len(b.loops) == 0 {
		return flowResult{end: b.newBlock(), exits: ExitBreak}
	}
	if b.breakEscapesDefer() {
		return flowResult{end: b.newBlock(), exits: ExitBreak}
	}

	target := b.loops[len(b.loops)-1]
	cutoff := b.deferCutoff(target.scopeDepth)
	cleanup := b.lowerDefers(cur, cutoff)

	exits := cleanup.exits
	if exits&ExitFallthrough != 0 {
		b.edge(cleanup.end, target.breakBlock)
		exits = flowSequence(exits, ExitBreak)
	}

	return flowResult{end: b.newBlock(), exits: exits}
}

func (b *flowBuilder) lowerContinue(cur *block) flowResult {
	if len(b.loops) == 0 {
		return flowResult{end: b.newBlock(), exits: ExitContinue}
	}
	if b.breakEscapesDefer() {
		return flowResult{end: b.newBlock(), exits: ExitContinue}
	}

	target := b.loops[len(b.loops)-1]
	cutoff := b.deferCutoff(target.scopeDepth)
	cleanup := b.lowerDefers(cur, cutoff)

	exits := cleanup.exits
	if exits&ExitFallthrough != 0 {
		b.edge(cleanup.end, target.continueBlock)
		exits = flowSequence(exits, ExitContinue)
	}

	return flowResult{end: b.newBlock(), exits: exits}
}
