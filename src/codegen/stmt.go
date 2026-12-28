package codegen

import (
	"fireball/ast"
	"fireball/core"
	"fireball/ir"
	"fireball/sema"
	"fireball/types"
	"fmt"
	"slices"
)

// Visitor

func (c *Codegen) VisitBlock(b *ast.Block) int {
	c.PushScope(c.emitMetaScope(b))

	for _, stmt := range b.Stmts {
		c.GenerateStmt(stmt)

		if !c.CanFallthrough(stmt) {
			break
		}
	}

	c.PopScope()

	return 0
}

func (c *Codegen) VisitExpression(e *ast.Expression) int {
	c.GenerateExpr(e.Expr)

	return 0
}

func (c *Codegen) VisitVar(v *ast.Var) int {
	// Type
	varTyp := c.ResolveType(c.Sema.NodeTypes[v])
	typ := c.Types.Get(varTyp)

	// Pointer
	ptr := c.Alloca(typ, "var."+v.Name.Token.Text)

	c.emitDbgDeclare(v.Name.Token.Text, varTyp, ptr, 0, v.Name)

	// Value
	if core.IsNil(v.Initializer) {
		if slices.Contains(c.Ctx.TypeEnv.GetConformances(c.Sema.NodeTypes[v]), c.Ctx.Builtins.Zeroable) {
			c.Emitter.Store(&ir.ZeroInitializer{Typ: typ}, ptr)
		}
	} else {
		value := c.LoadImplicitCast(v.Initializer, varTyp)
		c.Emitter.Store(value, ptr)
	}

	// Variable
	c.locals[v] = ptr

	return 0
}

func (c *Codegen) VisitIf(i *ast.If) int {
	// Handle literal ast.Bool condition
	if condition, ok := i.Condition.(*ast.Bool); ok {
		branch := i.BranchFalse
		if condition.Value {
			branch = i.BranchTrue
		}

		if !core.IsNil(branch) {
			c.PushScope(c.emitMetaScope(branch))
			c.GenerateStmt(branch)
			c.PopScope()
		}

		return 0
	}

	// Create blocks
	bThen := c.fun.NewBlock("if.then")

	var bElse *ir.Block
	if !core.IsNil(i.BranchFalse) {
		bElse = c.fun.NewBlock("if.else")
	}

	var bExit *ir.Block
	if c.CanFallthrough(i) {
		bExit = c.fun.NewBlock("if.exit")
	}

	if bElse == nil {
		bElse = bExit
	}

	// Condition
	condition := c.LoadImplicitCast(i.Condition, types.PrimitiveBool)
	c.Emitter.BrCond(condition, bThen, bElse)

	// Then
	c.Emitter.Begin(bThen)
	c.PushScope(c.emitMetaScope(i.BranchTrue))

	c.GenerateStmt(i.BranchTrue)

	c.PopScope()
	c.Emitter.Br(bExit)

	// Else
	if !core.IsNil(i.BranchFalse) {
		c.Emitter.Begin(bElse)
		c.PushScope(c.emitMetaScope(i.BranchFalse))

		c.GenerateStmt(i.BranchFalse)

		c.PopScope()
		c.Emitter.Br(bExit)
	}

	// Exit
	if bExit != nil {
		c.Emitter.Begin(bExit)
	}

	return 0
}

type armBlocks struct {
	condition *ir.Block
	body      *ir.Block
}

func (c *Codegen) VisitMatch(m *ast.Match) int {
	// Empty match
	if len(m.Arms) == 0 {
		c.GenerateExpr(m.Value)
		return 0
	}

	// Match with a single fallback arm
	if len(m.Arms) == 1 && len(m.Arms[0].Patterns) == 1 && c.Sema.ArmPatterns[m.Arms[0]][0] == sema.Fallback {
		c.GenerateExpr(m.Value)

		c.PushScope(c.emitMetaScope(m.Arms[0]))
		c.PushScope(c.emitMetaScope(m.Arms[0].Body))
		c.GenerateStmt(m.Arms[0].Body)
		c.PopScope()
		c.PopScope()

		return 0
	}

	// Create arm blocks
	blocks := make([]armBlocks, len(m.Arms))

	for i := range m.Arms {
		if i == len(m.Arms)-1 {
			bBody := c.fun.NewBlock(fmt.Sprintf("match.body.%d", i))
			blocks[i] = armBlocks{condition: bBody, body: bBody}
		} else {
			blocks[i] = armBlocks{
				condition: c.fun.NewBlock(fmt.Sprintf("match.condition.%d", i)),
				body:      c.fun.NewBlock(fmt.Sprintf("match.body.%d", i)),
			}
		}
	}

	var bExit *ir.Block
	if c.CanFallthrough(m) {
		bExit = c.fun.NewBlock("match.exit")
	}

	// Prepare receiver / primitive value for comparisons
	var value, storage ir.Value
	typ := c.ExprType(m.Value)
	_, isUnionMatch := c.Sema.ExprInfos[m.Value].Type.(*types.Union)

	if isUnionMatch {
		value, storage = c.PrepareUnionMatch(m.Value, typ.(*types.Union))
	} else if _, ok := typ.(*types.Primitive); !ok {
		if fTyp, _ := sema.GetBinaryMethod(c.Ctx, ast.Equal.InterfaceName(), typ, typ); fTyp != nil {
			if _, ok := typ.(*types.Interface); ok {
				value = c.Load(m.Value)
			} else {
				value = c.ResolveReceiver(m.Value)
			}
		}
	}

	if value == nil {
		value = c.Load(m.Value)
	}

	// Start
	c.Emitter.Br(blocks[0].condition)

	// Arms
	for i, arm := range m.Arms {
		patterns := c.Sema.ArmPatterns[arm]

		bCondition := blocks[i].condition
		bBody := blocks[i].body

		// Condition
		if bCondition != bBody {
			bNext := blocks[i+1].condition

			c.Emitter.Begin(bCondition)
			c.Emitter.SetDebugLocation(arm.Patterns[0].Range().Start)
			matched := c.EmitCmpPatterns(m.Value, value, typ, patterns, i)
			c.Emitter.BrCond(matched, bBody, bNext)
		}

		// Body
		c.Emitter.Begin(bBody)
		c.EmitMatchArm(arm, patterns[0], typ, storage)
		c.Emitter.Br(bExit)
	}

	// Exit
	if bExit != nil {
		c.Emitter.Begin(bExit)
	}

	return 0
}

func (c *Codegen) PrepareUnionMatch(expr ast.Expr, typ *types.Union) (tag, storage ir.Value) {
	layout := c.Types.Get(typ).(ir.StructLikeType)

	tagType, tagIndex := layout.Field("tag")
	_, dataIndex := layout.Field("data")
	if tagIndex < 0 || dataIndex < 0 {
		panic("codegen.Codegen.PrepareUnionMatch() - Invalid union layout")
	}

	var slot ir.Value

	if c.Sema.ExprInfos[expr].Address {
		// The union already lives in memory, use it directly instead of copying it
		slot = c.GenerateExpr(expr)

		tagPtr := c.Emitter.GetElementPtrConst(layout, slot, 0, uint32(tagIndex))
		tag = c.Emitter.Load(tagType, tagPtr)
	} else {
		value := c.Load(expr)
		tag = c.Emitter.ExtractValue(value, uint32(tagIndex))

		slot = c.Alloca(layout, "match.union")
		c.Emitter.Store(value, slot)
	}

	storage = c.Emitter.GetElementPtrConst(layout, slot, 0, uint32(dataIndex), 1)
	return tag, storage
}

func (c *Codegen) EmitCmpPatterns(valueExpr ast.Expr, value ir.Value, typ types.Type, patterns []sema.Pattern, armI int) ir.Value {
	// Single
	if len(patterns) == 1 {
		switch pattern := patterns[0].(type) {
		case *sema.ExprPattern:
			return c.EmitCmpExprPattern(valueExpr, value, typ, pattern)
		case *sema.UnionPattern:
			return c.EmitCmpUnionPattern(value, pattern)
		default:
			panic("codegen.Codegen.EmitCmpPatterns - Invalid pattern")
		}
	}

	// Multiple
	bExit := c.fun.NewBlock(fmt.Sprintf("match.condition.%d.exit", armI))
	pairs := make([]ir.PhiPair, len(patterns))

	for i, pattern := range patterns {
		matched := c.EmitCmpExprPattern(valueExpr, value, typ, pattern.(*sema.ExprPattern))
		from := c.Emitter.Block()

		if i == len(patterns)-1 {
			pairs[i] = ir.PhiPair{Block: from, Value: matched}
			c.Emitter.Br(bExit)
		} else {
			bNext := c.fun.NewBlock(fmt.Sprintf("match.condition.%d.pattern.%d", armI, i+1))
			pairs[i] = ir.PhiPair{Block: from, Value: ir.True}

			c.Emitter.BrCond(matched, bExit, bNext)
			c.Emitter.Begin(bNext)
		}
	}

	c.Emitter.Begin(bExit)
	return c.Emitter.Phi(pairs...)
}

func (c *Codegen) EmitCmpExprPattern(valueExpr ast.Expr, value ir.Value, typ types.Type, pattern *sema.ExprPattern) ir.Value {
	expr := pattern.Expr

	c.Emitter.SetDebugLocation(expr.Range().Start)
	target := c.GetIrValue(c.Sema.Evaluations[expr], typ)

	// core::Eq
	if _, ok := typ.(*types.Primitive); !ok {
		if fTyp, fName := sema.GetBinaryMethod(c.Ctx, ast.Equal.InterfaceName(), typ, typ); fTyp != nil {
			var callee ir.Value
			var sig *ir.Signature
			var receiver ir.Value

			_, isInterfaceDispatch := typ.(*types.Interface)

			if isInterfaceDispatch {
				// Interface dispatch
				callee, receiver = c.LookupInterfaceMethod(typ.(*types.Interface), value, fName, valueExpr)
				sig = c.BuildCallSignature(fTyp, true)
			} else {
				// Method from interface, resolved to concrete impl
				callee, sig, fTyp = c.ResolveInterfaceMethod(typ, fName, false)
				receiver = value
			}

			rhsType := fTyp.Params[1]
			target = c.ImplicitCast(target, sema.ExprInfo{Type: typ}, rhsType, expr)

			return c.EmitCall(callee, sig, fTyp, receiver, []ir.Value{target}, []types.Type{rhsType}, types.PrimitiveBool)
		}
	}

	// Native
	if sema.HasNativeEquality(typ) {
		return c.EmitCmpRaw(ir.Eq, typ, value, target)
	}

	// Invalid
	panic("codegen.Codegen.EmitCmpPattern - Invalid type")
}

func (c *Codegen) EmitCmpUnionPattern(value ir.Value, pattern *sema.UnionPattern) ir.Value {
	patternValue := &ir.Integer{Typ: value.Type(), Value: core.Unsigned(false, uint64(pattern.Case.Index))}
	return c.Emitter.ICmp(ir.Eq, false, value, patternValue)
}

func (c *Codegen) EmitMatchArm(arm *ast.Arm, pattern sema.Pattern, typ types.Type, storage ir.Value) {
	c.PushScope(c.emitMetaScope(arm))

	if pattern, ok := pattern.(*sema.UnionPattern); ok {
		c.EmitUnionBindings(typ.(*types.Union), storage, pattern)
	}

	c.PushScope(c.emitMetaScope(arm))
	c.GenerateStmt(arm.Body)
	c.PopScope()

	c.PopScope()
}

func (c *Codegen) EmitUnionBindings(typ *types.Union, storage ir.Value, pattern *sema.UnionPattern) {
	if len(pattern.Bindings) == 0 {
		return
	}

	var payload ir.StructLikeType

	if cas := typ.Cases[pattern.Case.Index]; len(cas.Fields) > 1 {
		payload = c.Types.Get(cas.PayloadType()).(ir.StructLikeType)
	}

	for _, binding := range pattern.Bindings {
		src := storage

		c.Emitter.SetDebugLocation(binding.Local.Range().Start)

		if payload != nil {
			_, index := payload.Field(binding.Target.Name)
			if index < 0 {
				panic("codegen.Codegen.EmitUnionBindings() - Missing payload field")
			}

			src = c.Emitter.GetElementPtrConst(payload, storage, 0, uint32(index))
		}

		bindType := c.ResolveType(binding.Target.Type)

		if binding.Reference {
			bindType = &types.Reference{
				Mutable: binding.Mutable,
				Pointee: bindType,
			}
		}

		name := binding.Local.Token.Text
		bindIR := c.Types.Get(bindType)

		local := c.Alloca(bindIR, "binding."+name)
		c.emitDbgDeclare(name, bindType, local, 0, binding.Local)

		if binding.Reference {
			c.Emitter.Store(src, local)
		} else {
			c.Emitter.Store(c.Emitter.Load(bindIR, src), local)
		}

		c.locals[binding.Local] = local
	}
}

func (c *Codegen) VisitWhile(w *ast.While) int {
	// Handle literal ast.Bool condition
	literal, isLiteral := w.Condition.(*ast.Bool)

	if isLiteral && !literal.Value {
		return 0
	}

	// Create blocks
	var bCondition *ir.Block
	if !isLiteral {
		bCondition = c.fun.NewBlock("while.condition")
	}

	bBody := c.fun.NewBlock("while.body")

	var bExit *ir.Block
	if c.CanFallthrough(w) {
		bExit = c.fun.NewBlock("while.exit")
	}

	bContinue := bBody
	if bCondition != nil {
		bContinue = bCondition
	}

	c.loops = append(c.loops, loopTarget{
		bBreak:    bExit,
		bContinue: bContinue,
		deferI:    len(c.defers),
	})

	defer func() {
		c.loops = c.loops[:len(c.loops)-1]
	}()

	// Condition
	if bCondition != nil {
		c.Emitter.Br(bCondition)
		c.Emitter.Begin(bCondition)

		condition := c.LoadImplicitCast(w.Condition, types.PrimitiveBool)
		c.Emitter.BrCond(condition, bBody, bExit)
	} else {
		c.Emitter.Br(bBody)
	}

	// Body
	c.Emitter.Begin(bBody)
	c.PushScope(c.emitMetaScope(w.Body))

	c.GenerateStmt(w.Body)

	c.PopScope()
	c.Emitter.Br(bContinue)

	// Exit
	if bExit != nil {
		c.Emitter.Begin(bExit)
	}

	return 0
}

func (c *Codegen) VisitFor(f *ast.For) int {
	// Scope
	c.PushScope(c.emitMetaScope(f))
	defer c.PopScope()

	// Initializer
	if !core.IsNil(f.Initializer) {
		c.GenerateStmt(f.Initializer)

		if !c.CanFallthrough(f.Initializer) {
			return 0
		}
	}

	// Handle literal ast.Bool condition
	condition := f.Condition

	if literal, ok := condition.(*ast.Bool); ok {
		if !literal.Value {
			return 0
		}

		condition = nil
	}

	// Create blocks
	var bCondition *ir.Block
	if !core.IsNil(condition) {
		bCondition = c.fun.NewBlock("for.condition")
	}

	bBody := c.fun.NewBlock("for.body")

	reachesIncrement := c.CanFallthrough(f.Body) || c.Sema.StmtExits[f.Body]&sema.ExitContinue != 0

	var bIncrement *ir.Block
	if !core.IsNil(f.Increment) && reachesIncrement {
		bIncrement = c.fun.NewBlock("for.increment")
	}

	var bExit *ir.Block
	if c.CanFallthrough(f) {
		bExit = c.fun.NewBlock("for.exit")
	}

	bNext := bBody
	if bCondition != nil {
		bNext = bCondition
	}

	bContinue := bNext
	if bIncrement != nil {
		bContinue = bIncrement
	}

	c.loops = append(c.loops, loopTarget{
		bBreak:    bExit,
		bContinue: bContinue,
		deferI:    len(c.defers),
	})

	defer func() {
		c.loops = c.loops[:len(c.loops)-1]
	}()

	// Condition
	c.Emitter.Br(bNext)

	if bCondition != nil {
		c.Emitter.Begin(bCondition)
		value := c.LoadImplicitCast(condition, types.PrimitiveBool)
		c.Emitter.BrCond(value, bBody, bExit)
	}

	// Body
	c.Emitter.Begin(bBody)
	c.PushScope(c.emitMetaScope(f.Body))

	c.GenerateStmt(f.Body)

	c.PopScope()
	c.Emitter.Br(bContinue)

	// Increment
	if bIncrement != nil {
		c.Emitter.Begin(bIncrement)
		c.GenerateExpr(f.Increment)
		c.Emitter.Br(bNext)
	}

	// Exit
	if bExit != nil {
		c.Emitter.Begin(bExit)
	}

	return 0
}

func (c *Codegen) VisitForEach(f *ast.ForEach) int {
	iterType := c.ExprType(f.Expr)

	var emitNext func() (ir.Value, func() ir.Value, types.Type)
	var emitAdvance func()

	if arr, ok := iterType.(*types.Array); ok {
		// Array
		arrayPtr := c.ResolveReceiver(f.Expr)

		index := c.Alloca(ir.I64, "foreach.index")
		zero := &ir.Integer{Typ: ir.I64, Value: core.Unsigned(false, 0)}
		one := &ir.Integer{Typ: ir.I64, Value: core.Unsigned(false, 1)}
		size := &ir.Integer{Typ: ir.I64, Value: core.Unsigned(false, uint64(arr.Size))}

		c.Emitter.Store(zero, index)

		emitNext = func() (ir.Value, func() ir.Value, types.Type) {
			i := c.Emitter.Load(ir.I64, index)
			has := c.Emitter.ICmp(ir.Lt, false, i, size)

			return has, func() ir.Value {
				ptr := c.Emitter.GetElementPtrDyn(
					c.Types.Get(arr),
					arrayPtr,
					zero,
					i,
				)

				return c.Emitter.Load(c.Types.Get(arr.Element), ptr)
			}, arr.Element
		}

		emitAdvance = func() {
			i := c.Emitter.Load(ir.I64, index)
			c.Emitter.Store(c.Emitter.Add(i, one), index)
		}
	} else {
		// Iterator
		var callee ir.Value
		var sig *ir.Signature
		var nextType *types.Func
		var receiver ir.Value

		if iface, ok := iterType.(*types.Interface); ok {
			// Iterator has exactly one method: next()
			nextType = iface.InstanceMethods[0].Type
			callee, receiver = c.LookupInterfaceMethod(iface, c.Load(f.Expr), "next", f.Expr)
			sig = c.BuildCallSignature(nextType, true)
		} else {
			callee, sig, nextType = c.ResolveInterfaceMethod(iterType, "next", false)
			receiver = c.ResolveReceiver(f.Expr)
		}

		emitNext = func() (ir.Value, func() ir.Value, types.Type) {
			option := c.EmitCall(callee, sig, nextType, receiver, nil, nil, nextType.Returns)
			optionType := c.ResolveType(nextType.Returns)

			layout := c.Types.Get(optionType).(ir.StructLikeType)
			_, hasIndex := layout.Field("has_value")
			if hasIndex < 0 {
				panic("codegen.VisitForEach() - invalid 'core::Option' layout")
			}

			itemType := optionType.(*types.Struct).Substitutions[0].Type
			has := c.Emitter.ExtractValue(option, uint32(hasIndex))

			return has, func() ir.Value {
				return c.Emitter.ExtractValue(option, uint32(1-hasIndex))
			}, itemType
		}
	}

	c.emitForEachLoop(f, emitNext, emitAdvance)
	return 0
}

func (c *Codegen) emitForEachLoop(f *ast.ForEach, emitNext func() (ir.Value, func() ir.Value, types.Type), emitAdvance func()) {
	bNext := c.fun.NewBlock("foreach.next")
	bBody := c.fun.NewBlock("foreach.body")

	bContinue := bNext
	var bAdvance *ir.Block

	if emitAdvance != nil {
		bAdvance = c.fun.NewBlock("foreach.advance")
		bContinue = bAdvance
	}

	bExit := c.fun.NewBlock("foreach.exit")

	c.PushScope(c.emitMetaScope(f))
	defer c.PopScope()

	bindingType := c.NodeType(f.Binding)

	bindingPtr := c.Alloca(c.Types.Get(bindingType), "foreach.var."+f.Binding.Name.Token.Text)
	c.emitDbgDeclare(f.Binding.Name.Token.Text, bindingType, bindingPtr, 0, f.Binding.Name)

	c.locals[f.Binding] = bindingPtr

	c.loops = append(c.loops, loopTarget{
		bBreak:    bExit,
		bContinue: bContinue,
		deferI:    len(c.defers),
	})

	defer func() {
		c.loops = c.loops[:len(c.loops)-1]
	}()

	c.Emitter.Br(bNext)

	// Next
	c.Emitter.Begin(bNext)

	has, load, itemType := emitNext()
	c.Emitter.BrCond(has, bBody, bExit)

	// Body
	c.Emitter.Begin(bBody)
	c.Emitter.SetDebugLocation(f.Binding.Name.Range().Start)
	c.PushScope(c.emitMetaScope(f.Body))

	item := c.ImplicitCast(load(), sema.ExprInfo{Type: itemType}, bindingType, f.Binding.Name)
	c.Emitter.Store(item, bindingPtr)

	c.GenerateStmt(f.Body)

	c.PopScope()
	c.Emitter.Br(bContinue)

	// Advance
	if bAdvance != nil {
		c.Emitter.Begin(bAdvance)
		emitAdvance()
		c.Emitter.Br(bNext)
	}

	// Exit
	c.Emitter.Begin(bExit)

	if !c.CanFallthrough(f) {
		c.Emitter.Unreachable()
	}
}

func (c *Codegen) VisitDefer(d *ast.Defer) int {
	c.defers = append(c.defers, d)

	return 0
}

func (c *Codegen) VisitReturn(r *ast.Return) int {
	var value ir.Value

	if !core.IsNil(r.Value) {
		if c.ExprType(r.Value) == types.NeverType {
			c.GenerateExpr(r.Value)
			return 0
		}

		value = c.LoadImplicitCast(r.Value, c.ResolveType(c.funcTyp.Returns))
	}

	c.ReturnValue(value)

	return 0
}

func (c *Codegen) VisitBreak(_ *ast.Break) int {
	loop := c.loops[len(c.loops)-1]

	c.EmitDefers(loop.deferI)
	c.Emitter.Br(loop.bBreak)

	return 0
}

func (c *Codegen) VisitContinue(_ *ast.Continue) int {
	loop := c.loops[len(c.loops)-1]

	c.EmitDefers(loop.deferI)
	c.Emitter.Br(loop.bContinue)

	return 0
}

func (c *Codegen) VisitBadStmt(_ *ast.BadStmt) int {
	return 0
}

// Utils

func (c *Codegen) CanFallthrough(stmt ast.Stmt) bool {
	if core.IsNil(stmt) {
		return true
	}

	exits, ok := c.Sema.StmtExits[stmt]
	if !ok {
		panic("codegen.Codegen.CanFallthrough - Statement doesn't have flow analysis results")
	}

	return exits&sema.ExitFallthrough != 0
}

func (c *Codegen) ReturnValue(value ir.Value) {
	if !core.IsNil(value) {
		if core.IsNil(c.returnPtr) {
			value = c.BitCast(value, c.fun.Signature.Returns)
		} else {
			c.Emitter.Store(value, c.returnPtr)
			value = nil
		}
	}

	c.EmitDefers(0)

	c.Emitter.Ret(value)
}

func (c *Codegen) GenerateStmt(stmt ast.Stmt) {
	c.Emitter.SetDebugLocation(stmt.Range().Start)
	ast.VisitStmt(c, stmt)
}
