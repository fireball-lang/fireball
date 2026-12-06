package lsp

import (
	"fireball/ast"
	"fireball/core"
	"fireball/project"
	"fireball/sema"
	"fireball/symbols"
	"fireball/types"
	"fmt"
	"slices"
	"strings"
)

// signature returns the canonical code text for a symbol. It is shared by
// completion item details and hover so both features render a symbol the same
// way.
func (s *Server) signature(request *project.File, root symbols.Scope, node ast.Node) string {
	if core.IsNil(node) {
		return ""
	}

	file := request

	if astFile := ast.GetFile(node); astFile != nil && (request == nil || astFile != request.Ast) {
		if declFile, locker := s.getFile(astFile.Path); declFile != nil {
			locker.Lock()
			defer locker.Unlock()

			file = declFile
		}
	}

	if file == nil {
		return ""
	}

	switch n := node.(type) {
	case *ast.Func:
		return n.String(true)

	case *ast.Struct:
		return "struct " + n.Name().Token.Text + typeParamsSuffix(n.TypeParams)

	case *ast.Enum:
		label := "enum " + n.Name().Token.Text

		if typ, ok := file.Sema.NodeTypes[n]; ok {
			if enum, ok := typ.(*types.Enum); ok && enum.CaseType != nil {
				label += ": " + visibleTypeString(file, root, enum.CaseType)
			}
		}

		return label

	case *ast.Union:
		return "union " + n.Name().Token.Text + typeParamsSuffix(n.TypeParams)

	case *ast.Interface:
		return "interface " + n.Name().Token.Text + typeParamsSuffix(n.TypeParams)

	case *ast.TypeAlias:
		return "type " + n.Name().Token.Text + typeParamsSuffix(n.TypeParams) + " = " + typeString(file, root, n, n.Type)

	case *ast.Const:
		return constHoverLabel(file, root, "const ", n.Name().Token.Text, n.Type, n.Value)

	case *ast.AssociatedConst:
		return constHoverLabel(file, root, "const ", n.Name.Token.Text, n.Type, n.Value)

	case *ast.GlobalVar:
		return "var " + n.Name().Token.Text + ": " + typeString(file, root, n, n.Type)

	case *ast.Field:
		return typeString(file, root, n, n.Type)

	case *ast.Param:
		return typeString(file, root, n, n.Type)

	case *ast.Var:
		return typeString(file, root, n, n.Type)

	case *ast.UnionCaseField:
		return typeString(file, root, n, n.Type)

	case *ast.TypeParam:
		label := n.Name.Token.Text

		if len(n.Constraints) > 0 {
			var sb strings.Builder

			sb.WriteString(label)
			sb.WriteString(": ")

			for i, constraint := range n.Constraints {
				if i > 0 {
					sb.WriteString(" + ")
				}

				sb.WriteString(constraint.String())
			}

			label = sb.String()
		}

		return label

	case *ast.AssociatedType:
		label := "type " + n.Name.Token.Text

		if !core.IsNil(n.Type) {
			if _, bad := n.Type.(*ast.BadType); !bad {
				label += " = " + typeString(file, root, n, n.Type)
			}
		}

		return label

	case *ast.EnumCase:
		label := n.Name.Token.Text

		if enumDecl := ast.GetClosestParent[*ast.Enum](n); !core.IsNil(enumDecl) {
			if typ, ok := file.Sema.NodeTypes[enumDecl]; ok {
				if enum, ok := typ.(*types.Enum); ok {
					label = visibleExpressionTypeName(request, root, enum) + "::" + label

					if value, ok := enum.Case(n.Name.Token.Text); ok {
						label += " = " + value.String()
					}
				}
			} else {
				label = enumDecl.Name().Token.Text + "::" + label
			}
		}

		return label

	case *ast.UnionCase:
		label := n.Name.Token.Text

		if unionDecl := ast.GetClosestParent[*ast.Union](n); !core.IsNil(unionDecl) {
			if typ, ok := file.Sema.NodeTypes[unionDecl]; ok {
				if union, ok := typ.(*types.Union); ok {
					label = visibleExpressionTypeName(request, root, union) + "::" + label
				}
			} else {
				label = unionDecl.Name().Token.Text + "::" + label
			}
		}

		if len(n.Fields) > 0 {
			var sb strings.Builder

			sb.WriteString(label)
			sb.WriteString(" { ")

			for i, field := range n.Fields {
				if i > 0 {
					sb.WriteString(", ")
				}

				sb.WriteString(field.Name.Token.Text)
				sb.WriteString(": ")
				sb.WriteString(typeString(file, root, field, field.Type))
			}

			sb.WriteString(" }")
			label = sb.String()
		}

		return label

	case *ast.Leaf:
		field, ok := n.Parent().(*ast.FieldInitializer)
		if !ok || field.Name != n {
			return ""
		}

		typ, ok := file.Sema.NodeTypes[n]
		if !ok || typ == nil || typ == types.Invalid {
			return ""
		}

		return visibleTypeString(file, root, typ)
	}

	return ""
}

// symbolDocumentation returns the documentation attached to a symbol node.
func symbolDocumentation(node ast.Node) []*ast.Leaf {
	if core.IsNil(node) {
		return nil
	}

	if decl, ok := node.(ast.Decl); ok {
		return decl.Documentation()
	}

	switch n := node.(type) {
	case *ast.Field:
		return n.Documentation

	case *ast.EnumCase:
		return n.Documentation

	case *ast.UnionCase:
		return n.Documentation

	case *ast.UnionCaseField:
		return n.Documentation

	case *ast.AssociatedType:
		return n.Documentation

	case *ast.AssociatedConst:
		return n.Documentation
	}

	return nil
}

func typeParamsSuffix(params []*ast.TypeParam) string {
	if len(params) == 0 {
		return ""
	}

	names := make([]string, len(params))

	for i, param := range params {
		if param.Name != nil {
			names[i] = param.Name.Token.Text
		}
	}

	return "[" + strings.Join(names, ", ") + "]"
}

// visibleTypeString renders a type using the shortest names visible in file.
func visibleTypeString(file *project.File, root symbols.Scope, typ types.Type) string {
	if typ == nil {
		return ""
	}

	switch t := typ.(type) {
	case *types.Struct:
		if t.Generic != nil {
			return visibleNamedType(file, root, typ, t.Generic.Name, t.Generic.ModulePath, t.Substitutions, nil)
		}

		return visibleNamedType(file, root, typ, t.Name, t.ModulePath, nil, t.TypeParams)

	case *types.Enum:
		return visibleNamedType(file, root, typ, t.Name, t.ModulePath, nil, nil)

	case *types.Union:
		if t.Generic != nil {
			return visibleNamedType(file, root, typ, t.Generic.Name, t.Generic.ModulePath, t.Substitutions, nil)
		}

		return visibleNamedType(file, root, typ, t.Name, t.ModulePath, nil, t.TypeParams)

	case *types.Interface:
		prefix := ""

		if t.Mutable {
			prefix = "mut "
		}

		if t.Generic != nil {
			return prefix + visibleNamedType(file, root, typ, t.Generic.Name, t.Generic.ModulePath, t.Substitutions, nil)
		}

		return prefix + visibleNamedType(file, root, typ, t.Name, t.ModulePath, nil, t.TypeParams)

	case *types.Alias:
		if t.Generic != nil {
			return visibleNamedType(file, root, typ, t.Generic.Name, t.Generic.ModulePath, t.Substitutions, nil)
		}

		return visibleNamedType(file, root, typ, t.Name, t.ModulePath, nil, t.TypeParams)

	case *types.Pointer:
		if t.Mutable {
			return "mut *" + visibleTypeString(file, root, t.Pointee)
		}

		return "*" + visibleTypeString(file, root, t.Pointee)

	case *types.Reference:
		if t.Mutable {
			return "mut &" + visibleTypeString(file, root, t.Pointee)
		}

		return "&" + visibleTypeString(file, root, t.Pointee)

	case *types.Array:
		return fmt.Sprintf("[%d]%s", t.Size, visibleTypeString(file, root, t.Element))

	case *types.Tuple:
		parts := make([]string, len(t.Types))

		for i, element := range t.Types {
			parts[i] = visibleTypeString(file, root, element)
		}

		return "(" + strings.Join(parts, ", ") + ")"

	case *types.Func:
		return visibleFuncString(file, root, t)

	case *types.Param:
		return t.Name

	case *types.Primitive:
		return t.String()

	case *types.Integer:
		return t.String()

	case *types.Never:
		return t.String()

	case *types.Null:
		return t.String()

	default:
		return typ.String()
	}
}

func visibleExpressionTypeName(file *project.File, root symbols.Scope, typ types.Type) string {
	name := visibleTypeString(file, root, typ)

	if index := strings.IndexByte(name, '['); index >= 0 {
		return name[:index] + ":" + name[index:]
	}

	return name
}

func visibleNamedType(file *project.File, root symbols.Scope, typ types.Type, fullName string, module []string, substitutions []types.Substitution, params []*types.Param) string {
	short := shortTypeName(fullName)
	name := visibleTypePrefix(file, root, typ, module, short, fullName)

	var args []string

	if len(substitutions) > 0 {
		args = make([]string, len(substitutions))

		for i, substitution := range substitutions {
			args[i] = visibleTypeString(file, root, substitution.Type)
		}
	} else if len(params) > 0 {
		args = make([]string, len(params))

		for i, param := range params {
			args[i] = param.Name
		}
	}

	if len(args) == 0 {
		return name
	}

	return name + "[" + strings.Join(args, ", ") + "]"
}

func visibleFuncString(file *project.File, root symbols.Scope, fn *types.Func) string {
	var sb strings.Builder

	sb.WriteString("func")

	if fn.Generic != nil {
		sb.WriteRune('[')

		for i, substitution := range fn.Substitutions {
			if i > 0 {
				sb.WriteString(", ")
			}

			sb.WriteString(visibleTypeString(file, root, substitution.Type))
		}

		sb.WriteRune(']')
	} else if len(fn.TypeParams) > 0 {
		sb.WriteRune('[')

		for i, param := range fn.TypeParams {
			if i > 0 {
				sb.WriteString(", ")
			}

			sb.WriteString(param.Name)
		}

		sb.WriteRune(']')
	}

	sb.WriteRune('(')

	for i, param := range fn.Params {
		if i > 0 {
			sb.WriteString(", ")
		}

		if fn.Variadic && i == len(fn.Params)-1 {
			sb.WriteString("...")
			sb.WriteString(visibleTypeString(file, root, fn.VariadicElement()))
		} else {
			sb.WriteString(visibleTypeString(file, root, param))
		}
	}

	if fn.VarArgs {
		if len(fn.Params) > 0 {
			sb.WriteString(", ")
		}

		sb.WriteString("...")
	}

	sb.WriteRune(')')

	if fn.Returns != nil && !fn.Returns.Equals(types.PrimitiveVoid) {
		sb.WriteRune(' ')
		sb.WriteString(visibleTypeString(file, root, fn.Returns))
	}

	return sb.String()
}

func visibleTypePrefix(file *project.File, root symbols.Scope, typ types.Type, module []string, short, fullName string) string {
	if file == nil {
		return fullName
	}

	if slices.Equal(module, modulePath(file)) {
		return short
	}

	for _, imp := range file.Ast.Imports {
		pathLeaves := validLeaves(imp.Path)
		path := leafNames(pathLeaves)

		if len(imp.Symbols) > 0 {
			scope, ok := sema.GetScope(root, pathLeaves)
			if !ok {
				continue
			}

			for _, name := range validLeaves(imp.Symbols) {
				symbol, ok := scope.GetSymbol(symbols.Type, name.Token.Text)
				if ok && sameDeclaredType(symbol.Type, typ) {
					return name.Token.Text
				}
			}

			continue
		}

		if !modulePrefix(path, module) {
			continue
		}

		alias := ""

		if imp.Alias != nil && imp.Alias.Token.Text != "" {
			alias = imp.Alias.Token.Text
		} else if len(path) > 0 {
			alias = path[len(path)-1]
		}

		if alias == "" {
			continue
		}

		parts := make([]string, 0, 1+len(module)-len(path)+1)
		parts = append(parts, alias)
		parts = append(parts, module[len(path):]...)
		parts = append(parts, short)

		return strings.Join(parts, "::")
	}

	if root != nil {
		if symbol, ok := root.GetSymbol(symbols.Type, short); ok && sameDeclaredType(symbol.Type, typ) {
			return short
		}
	}

	return fullName
}

func shortTypeName(fullName string) string {
	if index := strings.LastIndex(fullName, "::"); index >= 0 {
		return fullName[index+2:]
	}

	return fullName
}

func leafNames(leaves []*ast.Leaf) []string {
	names := make([]string, len(leaves))

	for i, leaf := range leaves {
		names[i] = leaf.Token.Text
	}

	return names
}

func modulePrefix(prefix, path []string) bool {
	return len(prefix) <= len(path) && slices.Equal(prefix, path[:len(prefix)])
}

func sameDeclaredType(a, b types.Type) bool {
	if a == b {
		return true
	}

	if generic, ok := a.(types.Generic); ok && generic.GetGeneric() != nil {
		a = generic.GetGeneric()
	}

	if generic, ok := b.(types.Generic); ok && generic.GetGeneric() != nil {
		b = generic.GetGeneric()
	}

	return a == b
}
func typeString(file *project.File, root symbols.Scope, node ast.Node, astType ast.Type) string {
	if core.IsNil(astType) {
		if typ, ok := file.Sema.NodeTypes[node]; ok && typ != nil && typ != types.Invalid {
			return visibleTypeString(file, root, typ)
		}

		return ""
	}

	// 'Self' is already substituted with the concrete type in the resolved
	// type graph inside impls, so prefer the resolved type when the syntax
	// tree mentions it. Inside interfaces the resolved type still prints
	// 'Self' via the interface's self parameter.
	if containsSelfType(astType) {
		if typ, ok := file.Sema.NodeTypes[astType]; ok && typ != nil && typ != types.Invalid {
			return visibleTypeString(file, root, typ)
		}

		if !core.IsNil(node) {
			if typ, ok := file.Sema.NodeTypes[node]; ok && typ != nil && typ != types.Invalid {
				return visibleTypeString(file, root, typ)
			}
		}
	}

	return astType.String()
}

func containsSelfType(node ast.Node) bool {
	if core.IsNil(node) {
		return false
	}

	if _, ok := node.(*ast.SelfType); ok {
		return true
	}

	for child := range node.Children() {
		if child, ok := child.(ast.Type); ok {
			if containsSelfType(child) {
				return true
			}
		}
	}

	return false
}

func constHoverLabel(file *project.File, root symbols.Scope, prefix, name string, typeAst ast.Type, value ast.Expr) string {
	label := prefix + name

	if !core.IsNil(typeAst) {
		if typ := typeString(file, root, nil, typeAst); typ != "" {
			if label != "" {
				label += ": "
			}

			label += typ
		}
	}

	if core.IsNil(value) {
		return label
	}

	v, ok := file.Sema.Evaluations[value]
	if !ok {
		return label
	}

	typ, ok := file.Sema.NodeTypes[value]
	if !ok || typ == nil || typ == types.Invalid {
		typ = file.Sema.NodeTypes[typeAst]
	}

	if typ == nil || typ == types.Invalid {
		return label
	}

	if formatted, ok := formatEvalValue(v, typ); ok {
		label += " = " + formatted
	}

	return label
}
