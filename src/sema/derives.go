package sema

import (
	"fireball/ast"
	"fireball/core"
	"fireball/symbols"
	"fireball/types"
	"fmt"
	"strings"
)

type resolverDerives struct {
	resolver
}

func ResolveDerives(ctx *Context, file *ast.File, root symbols.Scope, path string) []core.Diagnostic {
	defer core.Scope()()

	r := resolverDerives{
		common: setupCommon(ctx, file, root, path),
	}

	r.checkTypeConstraints = false

	// Resolve

	r.resolveDerives(file)

	// Cleanup

	for range 3 {
		r.scopes.Pop()
	}

	r.scopes.ValidateEmpty()

	return r.diagnostics
}

func BuildDerives(ctx *Context, file *ast.File, path string) []core.Diagnostic {
	data, ok := ctx.Files[file]
	if !ok || data == nil {
		return nil
	}

	var diagnostics []core.Diagnostic

	for i := range data.DerivedImpls {
		entry := &data.DerivedImpls[i]

		if entry.Invalid {
			continue
		}

		problems := entry.Deriver.Validate(ctx, entry.Target)
		if len(problems) > 0 {
			entry.Invalid = true

			diagnostics = append(diagnostics, core.Diagnostic{
				Kind:    core.Error,
				Path:    path,
				Range:   entry.Target.Token.Range(),
				Message: strings.Join(problems, "; "),
			})

			continue
		}

		b := newDeriveBuilder(entry.Target)
		b.impl = entry.Impl

		entry.Deriver.BuildBodies(ctx, b)
		setDeriveParents(entry.Target.File, entry.Impl)
	}

	return diagnostics
}

func (r *resolverDerives) resolveDerives(file *ast.File) {
	// Loop all declarations with the derive attribute
	for _, decl := range file.Decls {
		switch decl.(type) {
		case *ast.Struct, *ast.Union, *ast.Enum:
		default:
			continue
		}

		derive := ast.GetAttribute[*ast.Derive](decl)
		if derive == nil {
			continue
		}

		seen := make(map[string]struct{})

		// Loop derived interfaces
		for _, in := range derive.Interfaces {
			if in == nil || in.Token.Text == "" {
				continue
			}

			name := in.Token.Text

			// Duplicate
			if _, ok := seen[name]; ok {
				r.Error(in, "derive interface '%s' is listed more than once", name)
				continue
			}

			seen[name] = struct{}{}

			// Deriver
			deriver, ok := derivers[name]
			if !ok {
				r.Error(in, "unknown derive interface '%s'", name)
				continue
			}

			if !deriver.Supports(decl) {
				r.Error(in, "derive '%s' is not supported for %s declarations", name, declKindName(decl))
				continue
			}

			// Derive target
			typ := r.sema.NodeTypes[decl]
			if typ == nil || typ == types.Invalid {
				continue
			}

			target := DeriveTarget{
				File:  file,
				Decl:  decl,
				Type:  typ,
				Token: in,
			}

			// Generate impl block without method bodies
			impl := r.buildDerivedImpl(deriver, target)
			if impl == nil {
				continue
			}

			setDeriveParents(file, impl)

			r.sema.DerivedImpls = append(r.sema.DerivedImpls, DerivedImpl{
				Impl:    impl,
				Target:  target,
				Deriver: deriver,
			})

			// Resolve impl using like any other
			r.ResolveImpl(impl)
		}
	}
}

func (r *resolverDerives) buildDerivedImpl(deriver Deriver, target DeriveTarget) *ast.Impl {
	b := newDeriveBuilder(target)

	// Basic impl setup
	impl := &ast.Impl{}
	impl.Range_ = b.range_()
	b.impl = impl

	switch decl := target.Decl.(type) {
	case *ast.Struct:
		impl.TypeParams = b.CloneTypeParams(decl.TypeParams)
	case *ast.Union:
		impl.TypeParams = b.CloneTypeParams(decl.TypeParams)
	}

	impl.Type = b.TargetType()
	impl.Interface = deriver.Interface(b)

	if impl.Interface == nil {
		return nil
	}

	// Resolve the interface early so its method signatures can be used to build
	// the impl's method stubs before ResolveImpl runs.
	prevSelf := r.selfType
	r.selfType = target.Type
	inRaw := r.ResolveAndAnalyzeType(impl.Interface)
	r.selfType = prevSelf

	in, ok := inRaw.(*types.Interface)
	if !ok {
		if inRaw != types.Invalid {
			r.Error(impl.Interface, "'%s' is not an interface", inRaw)
		}
		return nil
	}

	inGeneric := in.Generic
	if inGeneric == nil {
		inGeneric = in
	}

	subs := append([]types.Substitution(nil), in.Substitutions...)

	if inGeneric.SelfParam != nil {
		subs = append(subs, types.Substitution{
			Param: inGeneric.SelfParam,
			Type:  target.Type,
		})
	}

	ifaceNode := r.ctx.TypeEnv.GetInterfaceNode(inGeneric)
	if ifaceNode == nil {
		r.Error(target.Token, "cannot find declaration for interface '%s'", in)
		return nil
	}

	// Add instance methods
	for _, method := range inGeneric.InstanceMethods {
		ifaceMethod := findInterfaceMethod(ifaceNode, method.Name, true)
		if ifaceMethod == nil {
			continue
		}

		methodType, ok := r.ctx.Instantiations.Substitute(method.Type, subs).(*types.Func)
		if !ok {
			continue
		}

		impl.Methods = append(impl.Methods, b.buildMethodSignature(method.Name, methodType, ifaceMethod))
	}

	// Add static methods
	for _, method := range inGeneric.StaticMethods {
		ifaceMethod := findInterfaceMethod(ifaceNode, method.Name, false)
		if ifaceMethod == nil {
			continue
		}

		methodType, ok := r.ctx.Instantiations.Substitute(method.Type, subs).(*types.Func)
		if !ok {
			continue
		}

		impl.Methods = append(impl.Methods, b.buildMethodSignature(method.Name, methodType, ifaceMethod))
	}

	return impl
}

func (b *DeriveBuilder) buildMethodSignature(name string, typ *types.Func, ifaceMethod *ast.Func) *ast.Func {
	// Basic func setup
	f := &ast.Func{Public: true}
	f.Range_ = b.range_()
	f.Name_ = b.leaf(name)

	params := typ.Params

	// Receiver
	if typ.HasReceiver {
		mutable := false

		if len(params) > 0 {
			if ref, ok := params[0].(*types.Reference); ok {
				mutable = ref.Mutable
			}
		}

		if ifaceMethod != nil && ifaceMethod.Receiver != nil {
			mutable = ifaceMethod.Receiver.Mutable
		}

		receiver := &ast.Receiver{Mutable: mutable}
		receiver.Range_ = b.range_()
		f.Receiver = receiver

		if len(params) > 0 {
			params = params[1:]
		}
	}

	// Parameters
	for i, paramType := range params {
		paramName := fmt.Sprintf("arg%d", i)

		if ifaceMethod != nil && i < len(ifaceMethod.Params) && ifaceMethod.Params[i].Name != nil {
			if name := ifaceMethod.Params[i].Name.Token.Text; name != "" {
				paramName = name
			}
		}

		if !strings.HasPrefix(paramName, "_") {
			paramName = "_" + paramName
		}

		param := &ast.Param{
			Name: b.leaf(paramName),
			Type: b.TypeFromTypes(paramType),
		}
		param.Range_ = b.range_()

		f.Params = append(f.Params, param)
	}

	// Returns
	f.Returns = b.TypeFromTypes(typ.Returns)

	return f
}

func findInterfaceMethod(in *ast.Interface, name string, instance bool) *ast.Func {
	for _, method := range in.Methods {
		if method.Name().Token.Text != name {
			continue
		}

		if instance && method.Receiver == nil {
			continue
		}

		if !instance && method.Receiver != nil {
			continue
		}

		return method
	}

	return nil
}

func setDeriveParents(parent ast.Node, node ast.Node) {
	if core.IsNil(node) {
		return
	}

	node.SetParent(parent)

	for child := range node.Children() {
		setDeriveParents(node, child)
	}
}

func declKindName(decl ast.Decl) string {
	switch decl.(type) {
	case *ast.Struct:
		return "struct"
	case *ast.Union:
		return "union"
	case *ast.Enum:
		return "enum"
	default:
		return "declaration"
	}
}
