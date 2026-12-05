package sema

import (
	"fireball/ast"
	"fireball/core"
	"fireball/symbols"
	"fireball/types"
	"slices"
)

type resolver struct {
	common
}

func Resolve(ctx *Context, file *ast.File, root symbols.Scope, path string) []core.Diagnostic {
	defer core.Scope()()

	r := resolver{
		common: setupCommon(ctx, file, root, path),
	}

	r.checkTypeConstraints = false

	// Resolve

	fileSymbols := ctx.Files[file].Symbols

	for i := range fileSymbols {
		if fileSymbols[i].Kind == symbols.TypeAlias {
			r.ResolveSymbol(&fileSymbols[i])
		}
	}

	for i := range fileSymbols {
		if fileSymbols[i].Kind != symbols.TypeAlias {
			r.ResolveSymbol(&fileSymbols[i])
		}
	}

	for _, decl := range file.Decls {
		switch decl := decl.(type) {
		case *ast.Impl:
			r.ResolveImpl(decl)
		}
	}

	// Cleanup

	for range 3 {
		r.scopes.Pop()
	}

	r.scopes.ValidateEmpty()

	return r.diagnostics
}

func (r *resolver) ResolveImpl(impl *ast.Impl) {
	// Temporarily push impl type params so the impl type itself can resolve
	if len(impl.TypeParams) > 0 {
		typeParams := make([]*types.Param, 0, len(impl.TypeParams))

		for _, param := range impl.TypeParams {
			typeParams = append(typeParams, &types.Param{Name: param.Name.Token.Text})
		}

		r.ResolveTypeParams(impl.TypeParams, typeParams)
		r.ctx.TypeEnv.RegisterImplParams(impl, typeParams)
		defer r.scopes.Pop()
	}

	typ := r.ResolveAndAnalyzeType(impl.Type)
	okType := true

	if typ != types.Invalid {
		if _, ok := typ.(*types.Primitive); !ok {
			if _, ok := typ.(*types.Enum); !ok {
				if _, ok := typ.(*types.Union); !ok {
					if _, ok := typ.(*types.Struct); !ok {
						r.Error(impl.Type, "implementation blocks can only be attached to primitives, enums, unions and structs, not '%s'", typ)
						okType = false
					}
				}
			}
		}
	}

	// Set up the method type-param scope
	methodTyp := typ

	switch typ := typ.(type) {
	case *types.Struct:
		var pop func()
		methodTyp, pop = r.pushImplScope(impl, typ)
		defer pop()

	case *types.Union:
		var pop func()
		methodTyp, pop = r.pushImplScope(impl, typ)
		defer pop()
	}

	r.ctx.TypeEnv.RegisterImplTarget(methodTyp, impl)

	// Self
	prevSelf := r.selfType
	r.selfType = methodTyp
	defer func() { r.selfType = prevSelf }()

	// Interface
	if impl.Interface != nil {
		inRaw := r.ResolveAndAnalyzeType(impl.Interface)
		in, ok := inRaw.(*types.Interface)

		if inRaw != types.Invalid && !ok {
			r.Error(impl.Interface, "'%s' is not an interface", impl.Interface)
		} else if ok && isAny(r.ctx, in) {
			r.Error(impl.Interface, "cannot implement 'any' manually")
		} else if ok {
			if !r.ctx.TypeEnv.AddConformance(methodTyp, in) {
				r.Error(impl.Type, "type '%s' already implements interface '%s'", typ, in)
			}

			inGeneric := in.Generic
			if inGeneric == nil {
				inGeneric = in
			}

			r.ctx.TypeEnv.RegisterImplNode(methodTyp, inGeneric, impl)

			// Associated types
			matchedNodes := make([]*ast.AssociatedType, 0, len(impl.AssociatedTypes))
			aliasTypes := make([]types.Type, 0, len(impl.AssociatedTypes))

			for _, assocType := range impl.AssociatedTypes {
				i := slices.IndexFunc(in.AssociatedTypes, func(param *types.Param) bool {
					return param.Name == assocType.Name.Token.Text
				})

				if i == -1 {
					r.Error(assocType, "interface '%s' does not have an associated type '%s'", in.String(), assocType.Name.Token.Text)
					continue
				}

				alias := r.ResolveAndAnalyzeType(assocType.Type)

				matchedNodes = append(matchedNodes, assocType)
				aliasTypes = append(aliasTypes, alias)
			}

			if len(aliasTypes) < len(in.AssociatedTypes) {
				r.Error(impl.Type, "implementation of interface '%s' for '%s' is missing some associated types", in.String(), typ.String())
			}

			if r.PushAssociatedTypes(matchedNodes, aliasTypes) {
				defer r.scopes.Pop()
			}

			// Associated constants
			for _, assocConst := range impl.AssociatedConsts {
				i := slices.IndexFunc(in.AssociatedConsts, func(assoc types.AssociatedConst) bool {
					return assoc.Name == assocConst.Name.Token.Text
				})

				if i == -1 {
					r.Error(assocConst.Name, "interface '%s' does not have an associated constant '%s'", in.String(), assocConst.Name.Token.Text)
				}
			}

			if len(impl.AssociatedConsts) < len(in.AssociatedConsts) {
				r.Error(impl.Type, "implementation of interface '%s' for '%s' is missing some associated constants", in.String(), typ.String())
			}
		}
	} else {
		// Associated types
		for _, associatedType := range impl.AssociatedTypes {
			r.Error(associatedType, "associated types can only be used with interfaces")
		}
	}

	// Associated constants
	for _, assocConst := range impl.AssociatedConsts {
		constTyp := r.ResolveAndAnalyzeType(assocConst.Type)

		ok := r.ctx.TypeEnv.AddAssociatedConst(methodTyp, symbols.Symbol{
			Kind:   symbols.AssociatedConst,
			Public: true,
			Name:   assocConst.Name.Token.Text,
			Node:   assocConst,
			Type:   constTyp,
		})

		if !ok {
			r.Error(assocConst.Name, "associated constant with the name '%s' already exists on type '%s'", assocConst.Name.Token.Text, typ)
		}
	}

	// Methods
	for _, f := range impl.Methods {
		r.ResolveMethod(f, okType, typ, methodTyp)
	}
}

func (r *resolver) ResolveMethod(f *ast.Func, okType bool, typ, methodTyp types.Type) {
	var funcTypeParams []*types.Param

	if len(f.TypeParams) > 0 {
		funcTypeParams = make([]*types.Param, 0, len(f.TypeParams))

		for _, param := range f.TypeParams {
			funcTypeParams = append(funcTypeParams, &types.Param{Name: param.Name.Token.Text})
		}

		r.ResolveTypeParams(f.TypeParams, funcTypeParams)
		defer r.scopes.Pop()
	}

	// Create type
	t := &types.Func{}
	if len(f.TypeParams) > 0 {
		t.TypeParams = funcTypeParams
	}

	t.Params = make([]types.Type, 0, 1+len(f.Params))
	t.VarArgs = f.VarArgs

	if f.Receiver != nil {
		t.HasReceiver = true
		t.Params = append(t.Params, &types.Reference{Mutable: f.Receiver.Mutable, Pointee: methodTyp})
	}

	for i, param := range f.Params {
		if _, ok := param.Type.(*ast.VariadicType); ok && i == len(f.Params)-1 {
			t.Variadic = true
			t.VarArgs = false
		}

		typ := r.ResolveAndAnalyzeType(param.Type)

		if types.IsNonValue(typ) {
			r.Error(param.Type, "'%s' is not allowed as a parameter", typ)
			typ = types.Invalid
		}

		t.Params = append(t.Params, typ)
	}

	t.Returns = r.ResolveAndAnalyzeType(f.Returns)

	symbol := symbols.Symbol{
		Kind:   symbols.Func,
		Public: f.Public,
		Name:   f.Name().Token.Text,
		Node:   f,
		Type:   t,
	}

	var okAdd bool

	if f.Receiver == nil {
		okAdd = r.ctx.TypeEnv.AddStaticMethod(methodTyp, symbol)
	} else {
		okAdd = r.ctx.TypeEnv.AddInstanceMethod(methodTyp, symbol)
	}

	if okType && !okAdd {
		r.Error(f.Name_, "method with the name '%s' already exists on type '%s'", f.Name().Token.Text, typ)
	}
}

func (r *resolver) PushAssociatedTypes(astAssocTypes []*ast.AssociatedType, aliasTypes []types.Type) bool {
	if len(astAssocTypes) == 0 {
		return false
	}

	syms := make([]symbols.Symbol, 0, len(astAssocTypes))

	for i, assocType := range astAssocTypes {
		if i >= len(aliasTypes) {
			continue
		}

		r.sema.NodeTypes[assocType] = aliasTypes[i]

		syms = append(syms, symbols.Symbol{
			Kind: symbols.TypeParam,
			Name: assocType.Name.Token.Text,
			Node: assocType.Type,
			Type: aliasTypes[i],
		})
	}

	r.scopes.Push(symbols.SymbolScope(syms))

	return true
}
