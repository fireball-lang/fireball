package sema

import (
	"fireball/ast"
	"fireball/core"
	"fireball/symbols"
	"fireball/types"
)

func (b *flowBuilder) expr(e ast.Expr, cur *block) flowResult {
	if core.IsNil(e) {
		return flowResult{end: cur, exits: ExitFallthrough}
	}

	switch e := e.(type) {
	case *ast.Bool, *ast.Number, *ast.Character, *ast.String, *ast.Null:
		return flowResult{end: cur, exits: ExitFallthrough}

	case *ast.StructInitializer:
		return b.eachField(e.Fields, flowResult{end: cur, exits: ExitFallthrough})

	case *ast.With:
		result := b.expr(e.Expr, cur)
		return b.eachField(e.Fields, result)

	case *ast.ArrayInitializer:
		return b.eachExpr(e.Elements, flowResult{end: cur, exits: ExitFallthrough})

	case *ast.TupleInitializer:
		return b.eachExpr(e.Values, flowResult{end: cur, exits: ExitFallthrough})

	case *ast.SizeOf, *ast.AlignOf, *ast.OffsetOf, *ast.TypeOf:
		return flowResult{end: cur, exits: ExitFallthrough}

	case *ast.Prefix:
		return b.lowerPrefix(e, cur)

	case *ast.Postfix:
		return b.lowerPostfix(e, cur)

	case *ast.Binary:
		return b.lowerBinary(e, cur)

	case *ast.Identifier:
		return b.lowerIdentifier(e, cur)

	case *ast.Index:
		return b.lowerSequence(e.Expr, e.Index, cur)

	case *ast.Member:
		return b.expr(e.Expr, cur)

	case *ast.Call:
		return b.lowerCall(e, cur)

	case *ast.Cast:
		return b.expr(e.Expr, cur)

	case *ast.BadExpr:
		return flowResult{end: cur, exits: ExitFallthrough}

	default:
		panic("sema.flowBuilder.expr() - Unhandled expression")
	}
}

func (b *flowBuilder) eachField(fields []*ast.FieldInitializer, result flowResult) flowResult {
	for _, field := range fields {
		r := b.expr(field.Value, result.end)
		result.exits = flowSequence(result.exits, r.exits)
		result.end = r.end
	}

	return result
}

func (b *flowBuilder) eachExpr(exprs []ast.Expr, result flowResult) flowResult {
	for _, expr := range exprs {
		r := b.expr(expr, result.end)
		result.exits = flowSequence(result.exits, r.exits)
		result.end = r.end
	}

	return result
}

func (b *flowBuilder) lowerPrefix(p *ast.Prefix, cur *block) flowResult {
	switch p.Op {
	case ast.IncrementE, ast.DecrementE:
		return b.lowerMutation(p.Expr, cur)
	default:
		return b.expr(p.Expr, cur)
	}
}

func (b *flowBuilder) lowerPostfix(p *ast.Postfix, cur *block) flowResult {
	switch p.Op {
	case ast.IncrementO, ast.DecrementO:
		return b.lowerMutation(p.Expr, cur)

	case ast.PropagateO:
		result := b.expr(p.Expr, cur)

		if b.loweringDefers != 0 {
			result.exits = flowSequence(result.exits, ExitReturn|ExitFallthrough)
			return result
		}

		ret := b.newBlock()
		b.edge(result.end, ret)

		cleanup := b.lowerDefers(ret, 0)
		retExits := cleanup.exits
		if retExits&ExitFallthrough != 0 {
			retExits = flowSequence(retExits, ExitReturn)
		}

		result.exits = flowSequence(result.exits, retExits|ExitFallthrough)
		return result

	default:
		return b.expr(p.Expr, cur)
	}
}

func (b *flowBuilder) lowerMutation(targetExpr ast.Expr, cur *block) flowResult {
	target := b.target(targetExpr, cur)

	if target.direct != nil {
		target.end.ops = append(target.end.ops,
			op{kind: opUse, decl: target.direct, node: target.ident},
			op{kind: opAssign, decl: target.direct},
		)
	}

	return flowResult{end: target.end, exits: target.exits}
}

func (b *flowBuilder) lowerBinary(e *ast.Binary, cur *block) flowResult {
	switch {
	case e.Op == ast.Assign:
		return b.lowerAssignment(e, cur, false)
	case e.Op.IsCompoundAssign():
		return b.lowerAssignment(e, cur, true)
	case e.Op == ast.BoolAnd || e.Op == ast.BoolOr:
		return b.lowerBoolBinary(e, cur)
	case e.Op == ast.Or:
		return b.shortCircuit(e.Left, e.Right, cur)
	default:
		return b.lowerSequence(e.Left, e.Right, cur)
	}
}

func (b *flowBuilder) lowerAssignment(e *ast.Binary, cur *block, compound bool) flowResult {
	target := b.target(e.Left, cur)

	if compound && target.direct != nil {
		target.end.ops = append(target.end.ops, op{kind: opUse, decl: target.direct, node: target.ident})
	}

	right := b.expr(e.Right, target.end)

	if target.direct != nil {
		right.end.ops = append(right.end.ops, op{kind: opAssign, decl: target.direct})
	}

	return flowResult{
		end:   right.end,
		exits: flowSequence(target.exits, right.exits),
	}
}

func (b *flowBuilder) lowerBoolBinary(e *ast.Binary, cur *block) flowResult {
	if value, known := flowBool(e.Left); known {
		left := b.expr(e.Left, cur)

		if (e.Op == ast.BoolAnd && !value) || (e.Op == ast.BoolOr && value) {
			return left
		}

		right := b.expr(e.Right, left.end)

		return flowResult{
			end:   right.end,
			exits: flowSequence(left.exits, right.exits),
		}
	}

	return b.shortCircuit(e.Left, e.Right, cur)
}

func (b *flowBuilder) lowerSequence(leftExpr, rightExpr ast.Expr, cur *block) flowResult {
	left := b.expr(leftExpr, cur)
	right := b.expr(rightExpr, left.end)

	return flowResult{
		end:   right.end,
		exits: flowSequence(left.exits, right.exits),
	}
}

func (b *flowBuilder) lowerIdentifier(i *ast.Identifier, cur *block) flowResult {
	if decl := b.localDecl(i); decl != nil {
		cur.ops = append(cur.ops, op{kind: opUse, decl: decl, node: i})
	}

	return flowResult{end: cur, exits: ExitFallthrough}
}

func (b *flowBuilder) lowerCall(c *ast.Call, cur *block) flowResult {
	result := b.expr(c.Callee, cur)
	result = b.eachExpr(c.Args, result)

	if decl := b.dropReceiverDecl(c); decl != nil {
		result.end.ops = append(result.end.ops, op{
			kind: opUninitialize,
			decl: decl,
		})
	}

	if b.sema.ExprInfos[c].Type == types.NeverType {
		return flowResult{
			end:   b.newBlock(),
			exits: flowSequence(result.exits, 0),
		}
	}

	return result
}

func (b *flowBuilder) dropReceiverDecl(c *ast.Call) ast.Node {
	member, ok := c.Callee.(*ast.Member)
	if !ok || member.Name.Token.Text != "drop" {
		return nil
	}

	ident, ok := member.Expr.(*ast.Identifier)
	if !ok {
		return nil
	}

	fn, ok := b.sema.ExprInfos[c.Callee].Node.(*ast.Func)
	if !ok || !b.isDropMethod(fn) {
		return nil
	}

	return b.localDecl(ident)
}

func (b *flowBuilder) nodeType(node ast.Node) types.Type {
	if file, ok := b.ctx.Files[ast.GetFile(node)]; ok {
		return file.NodeTypes[node]
	}

	return nil
}

func (b *flowBuilder) isDropMethod(fn *ast.Func) bool {
	drop := b.ctx.Builtins.Drop.AsImmutable()

	switch parent := fn.Parent().(type) {
	case *ast.Interface:
		in, ok := b.nodeType(parent).(*types.Interface)
		return ok && in.AsImmutable() == drop

	case *ast.Impl:
		if parent.Interface == nil {
			return false
		}

		in, ok := b.nodeType(parent.Interface).(*types.Interface)
		return ok && in.AsImmutable() == drop

	default:
		return false
	}
}

func (b *flowBuilder) shortCircuit(leftExpr, rightExpr ast.Expr, cur *block) flowResult {
	left := b.expr(leftExpr, cur)

	rightEntry := b.newBlock()
	join := b.newBlock()

	b.edge(left.end, rightEntry)
	b.edge(left.end, join)

	right := b.expr(rightExpr, rightEntry)
	b.edge(right.end, join)

	return flowResult{
		end:   join,
		exits: flowSequence(left.exits, ExitFallthrough|right.exits),
	}
}

// Conditions

func (b *flowBuilder) cond(e ast.Expr, cur, trueTarget, falseTarget *block) Exits {
	if core.IsNil(e) {
		b.edge(cur, trueTarget)
		return ExitFallthrough
	}

	if value, known := flowBool(e); known {
		if value {
			b.edge(cur, trueTarget)
		} else {
			b.edge(cur, falseTarget)
		}

		return ExitFallthrough
	}

	switch e := e.(type) {
	case *ast.Prefix:
		if e.Op == ast.Not {
			return b.cond(e.Expr, cur, falseTarget, trueTarget)
		}

	case *ast.Binary:
		switch e.Op {
		case ast.BoolAnd:
			return b.condAnd(e, cur, trueTarget, falseTarget)
		case ast.BoolOr:
			return b.condOr(e, cur, trueTarget, falseTarget)
		default:
			// nop
		}
	}

	return b.condExpr(e, cur, trueTarget, falseTarget)
}

func (b *flowBuilder) condAnd(e *ast.Binary, cur, trueTarget, falseTarget *block) Exits {
	if value, known := flowBool(e.Left); known {
		if !value {
			b.edge(cur, falseTarget)
			return ExitFallthrough
		}

		return b.cond(e.Right, cur, trueTarget, falseTarget)
	}

	rightEntry := b.newBlock()
	left := b.cond(e.Left, cur, rightEntry, falseTarget)
	right := b.cond(e.Right, rightEntry, trueTarget, falseTarget)

	return flowSequence(left, ExitFallthrough|right)
}

func (b *flowBuilder) condOr(e *ast.Binary, cur, trueTarget, falseTarget *block) Exits {
	if value, known := flowBool(e.Left); known {
		if value {
			b.edge(cur, trueTarget)
			return ExitFallthrough
		}

		return b.cond(e.Right, cur, trueTarget, falseTarget)
	}

	rightEntry := b.newBlock()
	left := b.cond(e.Left, cur, trueTarget, rightEntry)
	right := b.cond(e.Right, rightEntry, trueTarget, falseTarget)

	return flowSequence(left, ExitFallthrough|right)
}

func (b *flowBuilder) condExpr(e ast.Expr, cur, trueTarget, falseTarget *block) Exits {
	result := b.expr(e, cur)
	b.edge(result.end, trueTarget)
	b.edge(result.end, falseTarget)

	return result.exits
}

// Targets

func (b *flowBuilder) target(e ast.Expr, cur *block) targetResult {
	if identifier, ok := e.(*ast.Identifier); ok {
		return targetResult{
			end:    cur,
			exits:  ExitFallthrough,
			direct: b.localDecl(identifier),
			ident:  identifier,
		}
	}

	switch e := e.(type) {
	case *ast.Member:
		result := b.expr(e.Expr, cur)
		return targetResult{end: result.end, exits: result.exits}

	case *ast.Index:
		result := b.lowerSequence(e.Expr, e.Index, cur)
		return targetResult{end: result.end, exits: result.exits}

	case *ast.Prefix:
		if e.Op == ast.Dereference {
			result := b.expr(e.Expr, cur)
			return targetResult{end: result.end, exits: result.exits}
		}
	}

	result := b.expr(e, cur)
	return targetResult{end: result.end, exits: result.exits}
}

func (b *flowBuilder) localDecl(identifier *ast.Identifier) ast.Node {
	info := b.sema.ExprInfos[identifier]

	if info.Symbol != symbols.Var && info.Symbol != symbols.Param {
		return nil
	}

	switch info.Node.(type) {
	case *ast.Var, *ast.Param, *ast.Receiver, *ast.Leaf:
		return info.Node
	default:
		return nil
	}
}
