package sema

import (
	"fireball/ast"
	"fireball/core"
	"fireball/symbols"
	"fireball/types"
)

// Visitor

func (a *analyzer) VisitBlock(b *ast.Block) int {
	a.PushScope()

	for _, stmt := range b.Stmts {
		a.AnalyzeStmt(stmt)
	}

	a.PopScope()

	return 0
}

func (a *analyzer) VisitExpression(e *ast.Expression) int {
	a.AnalyzeExpr(e.Expr)

	return 0
}

func (a *analyzer) VisitVar(v *ast.Var) int {
	var typ types.Type

	if !core.IsNil(v.Type) {
		typ = a.ResolveAndAnalyzeType(v.Type)
	}

	if !core.IsNil(v.Initializer) {
		init := a.AnalyzeExpr(v.Initializer)

		if core.IsNil(typ) {
			if isLiteralExpr(v.Initializer) {
				typ = DefaultType(init.Type)
			} else {
				typ = init.Type
			}
		} else {
			a.ExpectType(typ, init, v.Initializer)
		}
	}

	if core.IsNil(typ) {
		a.Error(v.Name, "variable must have an explicit type or an initializer")
		return 0
	}

	if types.IsNonValue(typ) {
		a.Error(v.Name, "'%s' is not allowed as a local variable", typ)
		typ = types.Invalid
	}

	a.sema.NodeTypes[v] = typ

	symbol := symbols.Symbol{
		Kind:   symbols.Var,
		Public: true,
		Name:   v.Name.Token.Text,
		Node:   v,
		Type:   typ,
	}

	if !a.locals.Add(symbol) {
		a.Error(v.Name, "variable '%s' already exists in the current scope", symbol.Name)
	}

	a.varAccessed[v] = false

	return 0
}

func (a *analyzer) VisitIf(i *ast.If) int {
	condition := a.AnalyzeExpr(i.Condition)
	a.ExpectType(types.PrimitiveBool, condition, i.Condition)

	a.PushScope()
	a.AnalyzeStmt(i.BranchTrue)
	a.PopScope()

	if !core.IsNil(i.BranchFalse) {
		a.PushScope()
		a.AnalyzeStmt(i.BranchFalse)
		a.PopScope()
	}

	return 0
}

func (a *analyzer) VisitMatch(m *ast.Match) int {
	// Value
	value := a.AnalyzeExpr(m.Value)

	var union *types.Union

	if u, ok := value.Type.(*types.Union); ok {
		union = u
	} else if !HasEquality(a.ctx, value.Type) {
		a.Error(m.Value, "type '%s' cannot be matched", value.Type)
	}

	// Analyze arm patterns individually and their statements
	for _, arm := range m.Arms {
		patterns := make([]Pattern, len(arm.Patterns))

		for i, pattern := range arm.Patterns {
			patterns[i] = a.AnalyzePattern(value, pattern, union)
		}

		var union *UnionPattern

		if len(patterns) == 0 {
			a.Error(arm.Body, "a match arm needs to have a pattern")
		} else if len(patterns) > 1 {
			for i, pattern := range patterns {
				switch pattern.(type) {
				case *BadPattern, *ExprPattern:
					// NOP

				default:
					a.Error(arm.Patterns[i], "a match arm can only have multiple expression patterns")
					patterns[i] = &BadPattern{}
				}
			}
		} else {
			if pattern, ok := patterns[0].(*UnionPattern); ok {
				union = pattern
			}
		}

		a.sema.ArmPatterns[arm] = patterns

		a.PushScope()

		if union != nil {
			for _, binding := range union.Bindings {
				typ := binding.Target.Type

				if binding.Reference {
					typ = &types.Reference{
						Mutable: binding.Mutable,
						Pointee: typ,
					}
				}

				symbol := symbols.Symbol{
					Kind:   symbols.Var,
					Public: true,
					Name:   binding.Local.Token.Text,
					Node:   binding.Local,
					Type:   typ,
				}

				if !a.locals.Add(symbol) {
					a.Error(binding.Local, "variable '%s' already exists in the current scope", symbol.Name)
				} else {
					a.sema.NodeTypes[binding.Local] = symbol.Type
				}

				a.varAccessed[binding.Local] = false
			}
		}

		a.PushScope()
		a.AnalyzeStmt(arm.Body)
		a.PopScope()

		a.PopScope()
	}

	// Analyze fallback arm
	for i, arm := range m.Arms {
		patterns := a.sema.ArmPatterns[arm]

		if len(patterns) == 1 {
			if _, ok := patterns[0].(*FallbackPattern); ok && i != len(m.Arms)-1 {
				a.Error(m.Arms[i].Patterns[0], "a fallback pattern needs to be the the last arm")
			}
		}
	}

	return 0
}

func (a *analyzer) VisitWhile(w *ast.While) int {
	condition := a.AnalyzeExpr(w.Condition)
	a.ExpectType(types.PrimitiveBool, condition, w.Condition)

	a.DeferScope().loopDepth++

	a.PushScope()
	a.AnalyzeStmt(w.Body)
	a.PopScope()

	a.DeferScope().loopDepth--

	return 0
}

func (a *analyzer) VisitFor(f *ast.For) int {
	a.PushScope()

	a.AnalyzeStmt(f.Initializer)

	if !core.IsNil(f.Condition) {
		condition := a.AnalyzeExpr(f.Condition)
		a.ExpectType(types.PrimitiveBool, condition, f.Condition)
	}

	a.AnalyzeExpr(f.Increment)

	a.DeferScope().loopDepth++

	a.PushScope()
	a.AnalyzeStmt(f.Body)
	a.PopScope()

	a.DeferScope().loopDepth--

	a.PopScope()

	return 0
}

func (a *analyzer) VisitForEach(f *ast.ForEach) int {
	a.PushScope()

	// Expr
	expr := a.AnalyzeExpr(f.Expr)
	item := types.Type(types.Invalid)

	if !expr.Invalid() {
		ok := false
		isArray := false

		switch typ := expr.Type.(type) {
		case *types.Array:
			ok = true
			isArray = true
			item = typ.Element

		case *types.Interface:
			if typ.Name == "core::Iterator" && len(typ.Substitutions) == 1 {
				if !typ.Mutable {
					a.Error(f.Expr, "cannot iterate an immutable interface, use 'mut %s'", typ)
				}

				ok = true
				item = typ.Substitutions[0].Type
			}

		case *types.Param:
			for _, i := range typ.Constraints {
				if i.Name == "core::Iterator" && len(i.Substitutions) == 1 {
					if !i.Mutable {
						a.Error(f.Expr, "cannot iterate type parameter '%s' with an immutable iterator constraint, use 'mut %s'", typ.Name, i)
					}

					ok = true
					item = i.Substitutions[0].Type

					break
				}
			}

		default:
			for _, i := range a.ctx.TypeEnv.GetConformances(typ) {
				if i.Name == "core::Iterator" && len(i.Substitutions) == 1 {
					switch t := typ.(type) {
					case *types.Reference:
						if !t.Mutable {
							a.Error(f.Expr, "cannot iterate through an immutable reference")
						}

					case *types.Pointer:
						if !t.Mutable {
							a.Error(f.Expr, "cannot iterate through an immutable pointer")
						}
					}

					ok = true
					item = i.Substitutions[0].Type

					break
				}
			}
		}

		if ok && !isArray && expr.Address && !expr.Mutable {
			a.Error(f.Expr, "cannot iterate an immutable value")
		} else if !ok {
			a.Error(f.Expr, "for-each loop requires either an array or a type that implements 'Iterator', not '%s'", expr.Type)
		}
	}

	// Binding
	typ := item

	if f.Binding.Type != nil {
		typ = a.ResolveAndAnalyzeType(f.Binding.Type)

		if types.IsNonValue(typ) {
			a.Error(f.Binding.Name, "'%s' is not allowed as a loop variable", typ)
			typ = types.Invalid
		}

		if !expr.Invalid() {
			info := ExprInfo{Type: item}
			a.ExpectType(typ, info, f.Binding.Type)
		}
	}

	a.sema.NodeTypes[f.Binding] = typ

	symbol := symbols.Symbol{
		Kind:   symbols.Var,
		Public: true,
		Name:   f.Binding.Name.Token.Text,
		Node:   f.Binding,
		Type:   typ,
	}

	if !a.locals.Add(symbol) {
		a.Error(f.Binding.Name, "variable '%s' already exists in the current scope", symbol.Name)
	}

	a.varAccessed[f.Binding] = false

	// Body
	a.DeferScope().loopDepth++

	a.PushScope()
	a.AnalyzeStmt(f.Body)
	a.PopScope()

	a.DeferScope().loopDepth--

	a.PopScope()

	return 0
}

func (a *analyzer) VisitDefer(d *ast.Defer) int {
	a.defers = append(a.defers, d)

	return 0
}

func (a *analyzer) VisitReturn(r *ast.Return) int {
	if len(a.deferScopes) > 1 {
		a.Error(r, "'return' cannot be inside a defer")
	}

	if core.IsNil(r.Value) {
		switch {
		case a.funcType.Returns == types.NeverType:
			a.Error(r, "cannot return normally from a never-returning function")

		case !a.funcType.Returns.Equals(types.PrimitiveVoid):
			a.Error(r, "expected '%s' got nothing", a.funcType.Returns)
		}

		return 0
	}

	value := a.AnalyzeExpr(r.Value)

	if a.funcType.Returns == types.NeverType {
		if !value.Invalid() && value.Type != types.NeverType {
			a.Error(r, "cannot return normally from a never-returning function")
		}
	} else {
		if a.ExpectType(a.funcType.Returns, value, r.Value) {
			if value.Type == types.PrimitiveVoid {
				a.Error(r, "cannot return 'void'")
			}
		}
	}

	return 0
}

func (a *analyzer) VisitBreak(b *ast.Break) int {
	if a.DeferScope().loopDepth == 0 {
		msg := "'break' needs to be inside a loop"
		if len(a.deferScopes) > 1 {
			msg = "'break' cannot escape a defer"
		}

		a.Error(b, msg)
	}

	return 0
}

func (a *analyzer) VisitContinue(c *ast.Continue) int {
	if a.DeferScope().loopDepth == 0 {
		msg := "'continue' needs to be inside a loop"
		if len(a.deferScopes) > 1 {
			msg = "'continue' cannot escape a defer"
		}

		a.Error(c, msg)
	}

	return 0
}

func (a *analyzer) VisitBadStmt(_ *ast.BadStmt) int {
	return 0
}

// Utils

func (a *analyzer) AnalyzeStmt(stmt ast.Stmt) {
	if core.IsNil(stmt) {
		return
	}
	ast.VisitStmt(a, stmt)
}
