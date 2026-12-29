package sema

import (
	"fireball/ast"
	"fireball/core"
	"fireball/symbols"
	"fireball/types"
	"reflect"
	"slices"
	"strings"
	"unicode"
)

// Visitor

var typeAliasAllowedAttributes = []reflect.Type{
	reflect.TypeFor[ast.Cfg](),
	reflect.TypeFor[ast.Deprecated](),
}

func (a *analyzer) VisitTypeAlias(t *ast.TypeAlias) {
	// Attributes
	a.CheckAttributes(t.Attributes(), typeAliasAllowedAttributes)
}

var structAllowedAttributes = []reflect.Type{
	reflect.TypeFor[ast.Repr](),
	reflect.TypeFor[ast.Cfg](),
	reflect.TypeFor[ast.Deprecated](),
	reflect.TypeFor[ast.Derive](),
}

var fieldAllowedAttributes = []reflect.Type{
	reflect.TypeFor[ast.Required](),
	reflect.TypeFor[ast.Cfg](),
	reflect.TypeFor[ast.Deprecated](),
}

func (a *analyzer) VisitStruct(s *ast.Struct) {
	// Attributes
	a.CheckAttributes(s.Attributes(), structAllowedAttributes)

	typ, ok := a.sema.NodeTypes[s].(*types.Struct)
	if !ok {
		return
	}

	a.sema.NodeTypes[s] = typ

	// Fields
	names := make(map[string]any)

	for _, field := range s.Fields {
		name := field.Name.Token.Text
		if name == "" {
			continue
		}

		if _, ok := names[name]; ok {
			a.Error(field.Name, "field with the name '%s' already exists", name)
		}

		a.CheckAttributes(field.Attributes(), fieldAllowedAttributes)

		if fieldTyp := typ.Field(name); fieldTyp != nil && fieldTyp.Required && typ.Layout == types.LayoutUnion {
			a.Error(field.Name, "union structs cannot have required fields")
		}

		names[name] = nil
	}
}

var enumAllowedAttributes = []reflect.Type{
	reflect.TypeFor[ast.Cfg](),
	reflect.TypeFor[ast.Deprecated](),
	reflect.TypeFor[ast.Derive](),
}

func (a *analyzer) VisitEnum(e *ast.Enum) {
	// Attributes
	a.CheckAttributes(e.Attributes(), enumAllowedAttributes)

	typ, ok := a.sema.NodeTypes[e].(*types.Enum)
	if !ok {
		return
	}

	a.sema.NodeTypes[e] = typ

	// Duplicate names and const expressions
	names := make(map[string]any)

	for _, cas := range e.Cases {
		// Name
		name := cas.Name.Token.Text

		if _, ok := names[name]; ok {
			a.Error(cas.Name, "case with name '%s' already exists", name)
		}

		names[name] = nil

		// Value
		if !core.IsNil(cas.Value) {
			value := a.AnalyzeExpr(cas.Value)
			if value.Invalid() {
				continue
			}

			if !value.CompTime {
				expr, _ := a.FindDeepestNonCompTimeExpr(cas.Value)
				a.Error(expr, "expression cannot be evaluated at compile time")

				continue
			}

			a.ExpectPrimitiveClass(types.IsInteger, "integer", value, cas.Value)
		}
	}
}

var unionAllowedAttributes = []reflect.Type{
	reflect.TypeFor[ast.Cfg](),
	reflect.TypeFor[ast.Deprecated](),
	reflect.TypeFor[ast.Derive](),
}

func (a *analyzer) VisitUnion(u *ast.Union) {
	// Attributes
	a.CheckAttributes(u.Attributes(), unionAllowedAttributes)

	typ, ok := a.sema.NodeTypes[u].(*types.Union)
	if !ok {
		return
	}

	a.sema.NodeTypes[u] = typ

	// Empty
	if len(u.Cases) == 0 {
		a.Error(u.Name(), "empty unions are not allowed")
	}

	// Duplicate names
	names := make(map[string]any)

	for _, cas := range u.Cases {
		// Name
		name := cas.Name.Token.Text

		if _, ok := names[name]; ok {
			a.Error(cas.Name, "case with name '%s' already exists", name)
		}

		names[name] = nil

		// Field names
		names := make(map[string]any)

		for _, field := range cas.Fields {
			name := field.Name.Token.Text

			if _, ok := names[name]; ok {
				a.Error(field.Name, "field with name '%s' already exists", name)
			}

			names[name] = nil
		}
	}
}

var interfaceAllowedAttributes = []reflect.Type{
	reflect.TypeFor[ast.Cfg](),
	reflect.TypeFor[ast.Deprecated](),
}

var associatedTypeAllowedAttributes = []reflect.Type{
	reflect.TypeFor[ast.Cfg](),
	reflect.TypeFor[ast.Deprecated](),
}

var associatedConstAllowedAttributes = []reflect.Type{
	reflect.TypeFor[ast.Cfg](),
	reflect.TypeFor[ast.Deprecated](),
}

var methodAllowedAttributes = []reflect.Type{
	reflect.TypeFor[ast.Cfg](),
	reflect.TypeFor[ast.Deprecated](),
}

func (a *analyzer) VisitInterface(i *ast.Interface) {
	// Attributes
	a.CheckAttributes(i.Attributes(), interfaceAllowedAttributes)

	typ, ok := a.sema.NodeTypes[i].(*types.Interface)
	if !ok {
		return
	}

	a.sema.NodeTypes[i] = typ

	// Associated types
	for _, assocType := range i.AssociatedTypes {
		a.CheckAttributes(assocType.Attributes(), associatedTypeAllowedAttributes)
	}

	// Associated constants
	for _, assocConst := range i.AssociatedConsts {
		a.CheckAttributes(assocConst.Attributes(), associatedConstAllowedAttributes)
	}

	// Methods
	for _, method := range i.Methods {
		if !core.IsNil(method.Body) {
			a.Error(method.Name_, "interface methods cannot have default implementations")
		}

		if len(method.TypeParams) > 0 {
			a.Error(method.Name_, "interface methods cannot have type parameters")
		}

		a.CheckAttributes(method.Attributes(), methodAllowedAttributes)
	}
}

var implAllowedAttributes = []reflect.Type{
	reflect.TypeFor[ast.Cfg](),
}

func (a *analyzer) VisitImpl(i *ast.Impl) {
	// Attributes
	a.CheckAttributes(i.Attributes(), implAllowedAttributes)

	// Impl type-param scope + method registration target
	var lookupTyp types.Type
	var popScope func()

	if prev, ok := a.sema.NodeTypes[i.Type]; ok {
		switch typ := prev.(type) {
		case *types.Struct:
			lookupTyp, popScope = a.pushImplScope(i, typ)
			defer popScope()

		case *types.Union:
			lookupTyp, popScope = a.pushImplScope(i, typ)
			defer popScope()
		}
	}

	// Type
	typ := a.ResolveAndAnalyzeType(i.Type)
	if typ == types.Invalid {
		return
	}

	if core.IsNil(lookupTyp) {
		lookupTyp = typ
	}

	a.sema.NodeTypes[i] = typ

	// Self
	prevSelf := a.selfType
	a.selfType = lookupTyp
	defer func() { a.selfType = prevSelf }()

	// Add impl type param constraints to canonical type params for method body analysis
	var savedConstraints [][]*types.Interface

	if s, ok := typ.(types.Generic); ok && s.GetGeneric() != nil && len(i.TypeParams) > 0 {
		template := s.GetGeneric()

		if len(template.GetTypeParams()) == len(i.TypeParams) {
			savedConstraints = make([][]*types.Interface, len(template.GetTypeParams()))

			for j, tp := range template.GetTypeParams() {
				savedConstraints[j] = tp.Constraints

				if resolvedParam, ok := a.sema.NodeTypes[i.TypeParams[j]].(*types.Param); ok {
					for _, c := range resolvedParam.Constraints {
						substituted := a.ctx.Instantiations.Substitute(c, []types.Substitution{{Param: resolvedParam, Type: tp}}).(*types.Interface)
						tp.Constraints = append(tp.Constraints, substituted)
					}
				}
			}
		}
	}

	// Associated types
	for _, assocType := range i.AssociatedTypes {
		a.CheckAttributes(assocType.Attributes(), associatedTypeAllowedAttributes)
	}

	// Associated constants
	for _, assocConst := range i.AssociatedConsts {
		a.CheckAttributes(assocConst.Attributes(), associatedConstAllowedAttributes)

		// Type
		typ := a.ResolveAndAnalyzeType(assocConst.Type)
		a.sema.NodeTypes[assocConst] = typ

		// Value
		value := a.AnalyzeExpr(assocConst.Value)
		a.ExpectType(typ, value, assocConst.Value)

		if !value.CompTime {
			expr, _ := a.FindDeepestNonCompTimeExpr(assocConst.Value)
			a.Error(expr, "expression cannot be evaluated at compile time")
		}
	}

	// Methods
	for _, f := range i.Methods {
		if core.IsNil(f.Body) {
			a.Error(f.Name_, "methods need to have a body")
		}

		var fTyp *types.Func
		var receiverTyp types.Type

		if f.Receiver == nil {
			if sym, ok := a.ctx.TypeEnv.GetStaticMethod(lookupTyp, f.Name().Token.Text); ok {
				fTyp = sym.Type.(*types.Func)
			}
			receiverTyp = nil
		} else {
			if sym, ok := a.ctx.TypeEnv.GetInstanceMethod(lookupTyp, f.Name().Token.Text); ok {
				fTyp = sym.Type.(*types.Func)
				receiverTyp = fTyp.Params[0]
			}
		}

		if fTyp == nil {
			panic("sema.analyzer.VisitImpl() - Method typ not found")
		}

		if len(fTyp.TypeParams) > 0 {
			a.scopes.Push(&symbols.ParamScope{
				Params: fTyp.TypeParams,
				Nodes:  f.TypeParams,
			})
		}

		a.CheckAttributes(f.Attributes(), methodAllowedAttributes)

		a.sema.NodeTypes[f] = fTyp
		a.VisitFuncInner(f, fTyp, receiverTyp)

		if len(fTyp.TypeParams) > 0 {
			a.scopes.Pop()
		}
	}

	// Restore canonical type param constraints
	if savedConstraints != nil {
		template := typ.(types.Generic).GetGeneric()

		for j, tp := range template.GetTypeParams() {
			tp.Constraints = savedConstraints[j]
		}
	}

	// Interface
	if i.Interface != nil {
		inType, ok := a.sema.NodeTypes[i.Interface]
		if !ok || inType == types.Invalid {
			return
		}

		in, ok := inType.(*types.Interface)
		if !ok {
			return
		}

		inGeneric := in.Generic
		if inGeneric == nil {
			inGeneric = in
		}

		var methodSubs []types.Substitution
		methodSubs = append(methodSubs, in.Substitutions...)

		if inGeneric.SelfParam != nil {
			methodSubs = append(methodSubs, types.Substitution{Param: inGeneric.SelfParam, Type: lookupTyp})
		}

		for _, assocParam := range inGeneric.AssociatedTypes {
			for _, implAssoc := range i.AssociatedTypes {
				if implAssoc.Name.Token.Text != assocParam.Name {
					continue
				}

				if alias, ok := a.sema.NodeTypes[implAssoc]; ok {
					methodSubs = append(methodSubs, types.Substitution{Param: assocParam, Type: alias})
				}

				break
			}
		}

		for _, assocConst := range i.AssociatedConsts {
			i := slices.IndexFunc(in.AssociatedConsts, func(assoc types.AssociatedConst) bool {
				return assoc.Name == assocConst.Name.Token.Text
			})

			if i != -1 {
				// The impl side never references the interface's 'Self' param or
				// associated types (they resolve to the impl's own types), so it
				// is compared as-is; only the interface side is substituted.
				aTyp := a.sema.NodeTypes[assocConst]
				bTyp := a.ctx.Instantiations.Substitute(in.AssociatedConsts[i].Type, methodSubs)

				if aTyp != types.Invalid && bTyp != types.Invalid && !aTyp.Equals(bTyp) {
					a.Error(assocConst.Type, "associated constant type doesn't match interface, expected '%s', got '%s'", bTyp, aTyp)
				}
			}
		}

		substituteInMethod := func(t *types.Func) *types.Func {
			if len(methodSubs) == 0 {
				return t
			}

			return a.ctx.Instantiations.Substitute(t, methodSubs).(*types.Func)
		}

		for _, method := range inGeneric.InstanceMethods {
			sym, ok := a.ctx.TypeEnv.GetInstanceMethod(lookupTyp, method.Name)
			if !ok {
				a.Error(i.Type, "type '%s' does not implement interface '%s': missing instance method '%s'", typ, in, method.Name)
				continue
			}

			concrete := sym.Type.(*types.Func)
			substituted := substituteInMethod(method.Type)

			// Check receiver mutability using the substituted interface method type.
			if len(substituted.Params) > 0 && len(concrete.Params) > 0 {
				inRecv, inOk := substituted.Params[0].(*types.Reference)
				conRecv, conOk := concrete.Params[0].(*types.Reference)

				if inOk && conOk && inRecv.Mutable != conRecv.Mutable {
					a.Error(i.Type, "method '%s' receiver mutability does not match interface '%s'", method.Name, in)
				}
			}

			if !instanceSignatureMatches(substituted, concrete) {
				a.Error(i.Type, "method '%s' has wrong signature for interface '%s'", method.Name, in)
			}
		}

		for _, method := range inGeneric.StaticMethods {
			sym, ok := a.ctx.TypeEnv.GetStaticMethod(lookupTyp, method.Name)
			if !ok {
				a.Error(i.Type, "type '%s' does not implement interface '%s': missing static method '%s'", typ, in, method.Name)
				continue
			}

			concrete := sym.Type.(*types.Func)
			if !substituteInMethod(method.Type).Equals(concrete) {
				a.Error(i.Type, "static method '%s' has wrong signature for interface '%s'", method.Name, in)
			}
		}

		for _, f := range i.Methods {
			var methods []types.Method

			if f.Receiver != nil {
				methods = in.InstanceMethods
			} else {
				methods = in.StaticMethods
			}

			name := f.Name().Token.Text
			found := false

			for _, m := range methods {
				if m.Name == name {
					found = true
					break
				}
			}

			if !found {
				a.Error(f.Name_, "method '%s' is not part of interface '%s'", name, in)
			}
		}
	}
}

func instanceSignatureMatches(in *types.Func, concrete *types.Func) bool {
	inParams := in.Params
	if len(inParams) > 0 {
		inParams = inParams[1:]
	}

	concreteParams := concrete.Params
	if len(concreteParams) > 0 {
		concreteParams = concreteParams[1:]
	}

	if len(inParams) != len(concreteParams) || in.Variadic != concrete.Variadic || in.VarArgs != concrete.VarArgs {
		return false
	}

	for i, p := range inParams {
		if !p.Equals(concreteParams[i]) {
			return false
		}
	}

	return in.Returns.Equals(concrete.Returns)
}

var constAllowedAttributes = []reflect.Type{
	reflect.TypeFor[ast.Cfg](),
	reflect.TypeFor[ast.Deprecated](),
}

func (a *analyzer) VisitConst(c *ast.Const) {
	// Attributes
	a.CheckAttributes(c.Attributes(), constAllowedAttributes)

	// Type
	typ := a.ResolveAndAnalyzeType(c.Type)
	a.sema.NodeTypes[c] = typ

	// Value
	value := a.AnalyzeExpr(c.Value)
	a.ExpectType(typ, value, c.Value)

	if !value.CompTime {
		expr, _ := a.FindDeepestNonCompTimeExpr(c.Value)
		a.Error(expr, "expression cannot be evaluated at compile time")

		return
	}
}

var globalVarAllowedAttributes = []reflect.Type{
	reflect.TypeFor[ast.Extern](),
	reflect.TypeFor[ast.LinkName](),
	reflect.TypeFor[ast.Cfg](),
	reflect.TypeFor[ast.Deprecated](),
}

func (a *analyzer) VisitGlobalVar(g *ast.GlobalVar) {
	// Attributes
	a.CheckAttributes(g.Attributes(), globalVarAllowedAttributes)

	// Initializer
	typ := a.sema.NodeTypes[g.Type]

	if typ == types.Invalid {
		if !core.IsNil(g.Initializer) {
			a.AnalyzeExpr(g.Initializer)
		}

		return
	}

	if core.IsNil(g.Initializer) {
		if !slices.Contains(a.ctx.TypeEnv.GetConformances(typ), a.ctx.Builtins.Zeroable) {
			a.Error(g.Name(), "cannot zero-initialize a non Zeroable type '%s'", typ)
		}
	} else {
		initializer := a.AnalyzeExpr(g.Initializer)
		a.ExpectType(typ, initializer, g.Initializer)

		if !initializer.CompTime {
			expr, _ := a.FindDeepestNonCompTimeExpr(g.Initializer)
			a.Error(expr, "expression cannot be evaluated at compile time")

			return
		}
	}
}

var funcAllowedAttributes = []reflect.Type{
	reflect.TypeFor[ast.Init](),
	reflect.TypeFor[ast.Test](),
	reflect.TypeFor[ast.Extern](),
	reflect.TypeFor[ast.LinkName](),
	reflect.TypeFor[ast.Intrinsic](),
	reflect.TypeFor[ast.Cfg](),
	reflect.TypeFor[ast.Deprecated](),
}

func (a *analyzer) VisitFunc(f *ast.Func) {
	// Attributes
	a.CheckAttributes(f.Attributes(), funcAllowedAttributes)

	init := ast.GetAttribute[*ast.Init](f) != nil
	test := ast.GetAttribute[*ast.Test](f) != nil
	extern := ast.GetAttribute[*ast.Extern](f) != nil
	linkName := ast.GetAttribute[*ast.LinkName](f) != nil
	intrinsic := ast.GetAttribute[*ast.Intrinsic](f) != nil

	// Type
	symbol, _ := a.scopes.GetSymbol(symbols.Function, f.Name().Token.Text)

	typ := symbol.Type.(*types.Func)
	a.sema.NodeTypes[f] = typ

	// Init
	if init {
		if len(f.Params) != 0 || f.VarArgs {
			a.Error(f.Name(), "init functions cannot have any parameters")
		}

		if typ.Returns != types.PrimitiveVoid {
			a.Error(f.Returns, "init functions cannot return anything")
		}

		if test {
			a.Error(ast.GetAttribute[*ast.Test](f), "'init' and 'test' attributes are mutually exclusive")
			test = false
		}
		if extern {
			a.Error(ast.GetAttribute[*ast.Extern](f), "'init' and 'extern' attributes are mutually exclusive")
			extern = false
		}
		if intrinsic {
			a.Error(ast.GetAttribute[*ast.Intrinsic](f), "'init' and 'intrinsic' attributes are mutually exclusive")
			intrinsic = false
		}
	}

	// Test
	if test {
		if len(f.Params) != 0 || f.VarArgs {
			a.Error(f.Name(), "test functions cannot have any parameters")
		}

		if typ.Returns != types.PrimitiveBool {
			var node ast.Node = f.Returns
			if node.Range().Start == node.Range().End {
				node = f.Name()
			}

			a.Error(node, "test functions need to return a boolean")
		}

		if extern {
			a.Error(ast.GetAttribute[*ast.Extern](f), "'test' and 'extern' attributes are mutually exclusive")
			extern = false
		}
		if intrinsic {
			a.Error(ast.GetAttribute[*ast.Intrinsic](f), "'test' and 'intrinsic' attributes are mutually exclusive")
			intrinsic = false
		}
	}

	// Intrinsic
	if intrinsic {
		a.CheckIntrinsic(f)

		if linkName {
			a.Error(ast.GetAttribute[*ast.Intrinsic](f), "'intrinsic' and 'link_name' attributes are mutually exclusive")
			linkName = false
		}
	}

	// Body
	if extern {
		if !core.IsNil(f.Body) {
			a.Error(f.Body, "extern functions cannot have a body")
		}
	} else if intrinsic {
		if !core.IsNil(f.Body) {
			a.Error(f.Body, "intrinsic functions cannot have a body")
		}
	} else {
		if core.IsNil(f.Body) {
			a.Error(f.Name(), "non-extern functions need to have a body")
		}
	}

	// Inner
	if len(typ.TypeParams) > 0 {
		a.scopes.Push(&symbols.ParamScope{
			Params: typ.TypeParams,
			Nodes:  f.TypeParams,
		})

		defer a.scopes.Pop()
	}

	a.VisitFuncInner(f, typ, nil)
}

func (a *analyzer) VisitFuncInner(f *ast.Func, typ *types.Func, receiverTyp types.Type) {
	// Params
	a.PushScope()

	paramI := 0

	if !core.IsNil(receiverTyp) {
		symbol := symbols.Symbol{
			Kind:   symbols.Param,
			Public: true,
			Name:   "self",
			Node:   f.Receiver,
			Type:   receiverTyp,
		}

		if !a.locals.Add(symbol) {
			panic("analyzer.analyzer.VisitFuncInner() - Failed to add 'self' receiver to locals")
		}

		paramI++
	}

	for _, param := range f.Params {
		paramTyp := typ.Params[paramI]
		paramI++

		if _, ok := param.Type.(*ast.VariadicType); ok && (paramI < len(typ.Params) || f.VarArgs) {
			a.Error(param.Name, "only the last parameter can be variadic")
		}

		symbol := symbols.Symbol{
			Kind:   symbols.Param,
			Public: true,
			Name:   param.Name.Token.Text,
			Node:   param,
			Type:   paramTyp,
		}

		if !a.locals.Add(symbol) {
			a.Error(param.Name, "parameter with the name '%s' already exists", symbol.Name)
		}
	}

	// Body
	a.funcType = typ
	a.varAccessed = make(map[ast.Node]bool)

	if !core.IsNil(f.Body) && !f.IsInterfaceMethod() {
		for _, param := range f.Params {
			a.varAccessed[param] = false
		}
	}

	a.deferScopes = append(a.deferScopes, deferScope{})
	a.AnalyzeStmt(f.Body)
	a.deferScopes = a.deferScopes[:0]

	for node, accessed := range a.varAccessed {
		var kind string
		var name *ast.Leaf

		switch node := node.(type) {
		case *ast.Var:
			kind = "variable"
			name = node.Name

		case *ast.Param:
			kind = "parameter"
			name = node.Name

		case *ast.Leaf:
			kind = "binding"
			name = node
		}

		if !accessed && !strings.HasPrefix(name.Token.Text, "_") {
			a.Warning(name, "unused %s '%s'", kind, name.Token.Text)
		}
	}

	a.varAccessed = nil
	a.funcType = nil

	a.PopScope()

	// Return
	if !core.IsNil(f.Body) {
		flow := AnalyzeFlow(a.ctx, a.sema, f.Body)
		bodyExits := flow.Exits

		a.checkInitialization(f, receiverTyp, flow.cfg)

		if bodyExits&ExitFallthrough != 0 {
			switch {
			case typ.Returns == types.NeverType:
				a.Error(f.Name_, "never-returning function can reach the end of its body")

			case typ.Returns != types.PrimitiveVoid:
				a.Error(f.Name_, "missing return statement")
			}
		}
	}
}

func (a *analyzer) VisitBadDecl(_ *ast.BadDecl) {}

// Utils

func (a *analyzer) CheckAttributes(attributes []ast.Attribute, allowed []reflect.Type) {
	seen := make(map[reflect.Type]any)

	for _, attribute := range attributes {
		typ := reflect.TypeOf(attribute).Elem()

		if typ == reflect.TypeFor[ast.BadAttribute]() {
			continue
		}

		if _, ok := seen[typ]; ok {
			a.Error(attribute, "duplicate attribute '%s'", snakeCase(typ.Name()))
		}

		seen[typ] = nil

		if !slices.Contains(allowed, typ) {
			a.Error(attribute, "attribute '%s' is not allowed here", snakeCase(typ.Name()))
		}
	}
}

func (a *analyzer) FindDeepestNonCompTimeExpr(expr ast.Expr) (ast.Expr, int) {
	var deepest ast.Expr
	maxDepth := -1

	if !a.exprInfos[expr].CompTime {
		deepest = expr
		maxDepth = 0
	}

	for child := range expr.Children() {
		if child, ok := child.(ast.Expr); ok {
			childDeepest, childDepth := a.FindDeepestNonCompTimeExpr(child)

			if childDeepest != nil {
				currentDepth := childDepth + 1

				if currentDepth > maxDepth {
					maxDepth = currentDepth
					deepest = childDeepest
				}
			}
		}
	}

	return deepest, maxDepth
}

func snakeCase(str string) string {
	var sb strings.Builder

	for i, ch := range str {
		if unicode.IsUpper(ch) {
			if i > 0 {
				sb.WriteRune('_')
			}

			ch = unicode.ToLower(ch)
		}

		sb.WriteRune(ch)
	}

	return sb.String()
}
