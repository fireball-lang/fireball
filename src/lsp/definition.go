package lsp

import (
	"context"
	"fireball/ast"
	"fireball/core"
	"fireball/lexer"
	"fireball/project"
	"fireball/sema"
	"fireball/symbols"
	"fireball/types"
	"iter"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"
)

func (s *Server) Definition(ctx context.Context, params *protocol.DefinitionParams) (protocol.DefinitionResult, error) {
	s.waitForPath(params.TextDocument.URI.FsPath())

	// Get file
	file, locker := s.getFile(params.TextDocument.URI.FsPath())
	if file == nil {
		return nil, nil
	}

	// Lock file
	locker.Lock()
	defer locker.Unlock()

	// Deepest node at the cursor position
	node := ast.GetNodeAtPos(file.Ast, toCorePos(params.Position))

	if core.IsNil(node) {
		s.warn(ctx, "failed to get leaf node at position")
		return nil, nil
	}

	// Only resolve definitions when the cursor is positioned on an identifier
	// token (or the 'Self' type), so that empty space doesn't resolve to an
	// enclosing declaration.
	if leaf, ok := node.(*ast.Leaf); ok {
		if leaf.Token.Kind != lexer.Identifier {
			return nil, nil
		}
	} else if _, ok := node.(*ast.SelfType); !ok {
		return nil, nil
	}

	// Resolve definition
	defNode := s.resolveDefinition(file, node)
	if core.IsNil(defNode) {
		return nil, nil
	}

	return s.buildDefinitionResult(defNode), nil
}

func (s *Server) resolveDefinition(file *project.File, node ast.Node) ast.Node {
outer:
	for !core.IsNil(node) {
		switch n := node.(type) {

		// Variable, function, static-method identifier, member access
		// (field, method), struct initializer field and offsetof field
		case *ast.Identifier, *ast.Member, *ast.FieldInitializer, *ast.OffsetOf:
			info, ok := file.Sema.ExprInfos[n]
			if !ok || core.IsNil(info.Node) {
				break outer
			}

			return info.Node

		// Type annotation
		case *ast.IdentifierType:
			if info, ok := unionInitializerInfo(file, n); ok {
				return info.Node
			}

			typ, ok := resolveIdentifierType(file, n)
			if !ok {
				break outer
			}

			return s.findTypeDeclaration(typ)

		// Self type
		case *ast.SelfType:
			return s.findTypeDeclaration(s.resolveSelf(file, n))

		// Leaf
		case *ast.Leaf:
			// Import symbols
			if _, ok := n.Parent().(*ast.Import); ok {
				typ, ok := file.Sema.NodeTypes[n]
				if !ok {
					break outer
				}

				return s.findTypeDeclaration(typ)
			}

		// IdentifierEntry
		case *ast.IdentifierEntry:
			var path []*ast.IdentifierEntry

			switch parent := n.Parent().(type) {
			case *ast.Identifier:
				path = parent.Path
			case *ast.IdentifierType:
				path = parent.Path
			}

			isLast := path[len(path)-1] == n

			if !isLast {
				typ, ok := file.Sema.NodeTypes[n]
				if !ok {
					break outer
				}

				return s.findTypeDeclaration(typ)
			}
		}

		node = node.Parent()
	}

	return nil
}

func (s *Server) resolveSelf(file *project.File, n *ast.SelfType) types.Type {
	if impl := ast.GetClosestParent[*ast.Impl](n); !core.IsNil(impl) {
		if typ, ok := file.Sema.NodeTypes[impl.Type]; ok {
			return typ
		}
	}

	if iface := ast.GetClosestParent[*ast.Interface](n); !core.IsNil(iface) {
		if typ, ok := file.Sema.NodeTypes[iface]; ok {
			return typ
		}
	}

	return nil
}

func resolveIdentifierType(file *project.File, n *ast.IdentifierType) (types.Type, bool) {
	if len(n.Path) > 0 {
		if typ, ok := file.Sema.NodeTypes[n.Path[len(n.Path)-1]]; ok {
			if _, isAlias := typ.(*types.Alias); isAlias {
				return typ, true
			}
		}
	}

	typ, ok := file.Sema.NodeTypes[n]
	return typ, ok
}

func (s *Server) findTypeDeclaration(typ types.Type) ast.Node {
	switch t := typ.(type) {
	case *types.Param:
		return s.findParamNode(t)

	case *types.Alias:
		template := t
		if t.Generic != nil {
			template = t.Generic
		}

		return s.findTypeAliasNode(template)

	case *types.Struct:
		template := t
		if t.Generic != nil {
			template = t.Generic
		}

		return s.findStructNode(template)

	case *types.Enum:
		return s.findEnumNode(t)

	case *types.Union:
		template := t
		if t.Generic != nil {
			template = t.Generic
		}

		return s.findUnionNode(template)

	case *types.Interface:
		template := t.AsImmutable()
		if template.Generic != nil {
			template = template.Generic
		}

		return s.findInterfaceNode(template)

	case *types.Func:
		return s.findFuncNode(t)
	}

	return nil
}

func (s *Server) findTypeAliasNode(a *types.Alias) *ast.TypeAlias {
	for sym := range s.allSymbols() {
		if sym.Kind == symbols.TypeAlias && sym.Type == a {
			if n, ok := sym.Node.(*ast.TypeAlias); ok {
				return n
			}
		}
	}

	return nil
}

func (s *Server) findStructNode(st *types.Struct) *ast.Struct {
	for sym := range s.allSymbols() {
		if sym.Kind == symbols.Struct && sym.Type == st {
			if n, ok := sym.Node.(*ast.Struct); ok {
				return n
			}
		}
	}

	return nil
}

func (s *Server) findEnumNode(et *types.Enum) *ast.Enum {
	for sym := range s.allSymbols() {
		if sym.Kind == symbols.Enum && sym.Type == et {
			if e, ok := sym.Node.(*ast.Enum); ok {
				return e
			}
		}
	}

	return nil
}

func (s *Server) findUnionNode(u *types.Union) *ast.Union {
	for sym := range s.allSymbols() {
		if sym.Kind == symbols.Union && sym.Type == u {
			if n, ok := sym.Node.(*ast.Union); ok {
				return n
			}
		}
	}

	return nil
}

func (s *Server) findInterfaceNode(in *types.Interface) *ast.Interface {
	for sym := range s.allSymbols() {
		if sym.Kind == symbols.Interface && sym.Type == in {
			if n, ok := sym.Node.(*ast.Interface); ok {
				return n
			}
		}
	}

	return nil
}

func (s *Server) findFuncNode(fn *types.Func) *ast.Func {
	for sym := range s.allSymbols() {
		if sym.Kind == symbols.Func && sym.Type == fn {
			if n, ok := sym.Node.(*ast.Func); ok {
				return n
			}
		}
	}

	return nil
}

func (s *Server) findParamNode(p *types.Param) ast.Node {
	for _, workspace := range s.getWorkspaces() {
		workspace.mutex.RLock()

		var result ast.Node

	outer:
		for _, proj := range workspace.projMap {
			for _, file := range proj.Files {
				for node, typ := range file.Sema.NodeTypes {
					if typ != p {
						continue
					}

					switch node.(type) {
					case *ast.TypeParam, *ast.AssociatedType:
						result = node
						break outer
					}
				}
			}
		}

		workspace.mutex.RUnlock()

		if result != nil {
			return result
		}
	}

	return nil
}

func (s *Server) allSymbols() iter.Seq[symbols.Symbol] {
	return func(yield func(symbols.Symbol) bool) {
		for _, workspace := range s.getWorkspaces() {
			workspace.mutex.RLock()

			cont := true
			for _, proj := range workspace.projMap {
				for _, file := range proj.Files {
					for _, sym := range file.Sema.Symbols {
						if !yield(sym) {
							cont = false
							break
						}
					}
					if !cont {
						break
					}
				}
				if !cont {
					break
				}
			}

			workspace.mutex.RUnlock()

			if !cont {
				return
			}
		}
	}
}

func (s *Server) buildDefinitionResult(defNode ast.Node) protocol.DefinitionResult {
	nodeFile := ast.GetFile(defNode)
	if nodeFile == nil {
		return nil
	}

	link := protocol.DefinitionLink{
		TargetURI:            uri.File(nodeFile.Path),
		TargetRange:          toLspRange(defNode.Range()),
		TargetSelectionRange: toLspRange(defNode.Range()),
	}

	switch n := defNode.(type) {
	case ast.Decl:
		if n.Name() != nil {
			link.TargetSelectionRange = toLspRange(n.Name().Range())
		}
	case *ast.Field:
		link.TargetSelectionRange = toLspRange(n.Name.Range())
	case *ast.TypeParam:
		link.TargetSelectionRange = toLspRange(n.Name.Range())
	case *ast.AssociatedType:
		link.TargetSelectionRange = toLspRange(n.Name.Range())
	case *ast.Param:
		link.TargetSelectionRange = toLspRange(n.Name.Range())
	case *ast.Var:
		link.TargetSelectionRange = toLspRange(n.Name.Range())
	}

	if s.definitionLinkSupport {
		return protocol.DefinitionLinkSlice{link}
	}

	return &protocol.Location{
		URI:   link.TargetURI,
		Range: link.TargetRange,
	}
}

func unionInitializerInfo(file *project.File, target *ast.IdentifierType) (sema.ExprInfo, bool) {
	owner, ok := target.Parent().(*ast.StructInitializer)
	if !ok || owner.Type != target {
		return sema.ExprInfo{}, false
	}

	info, ok := file.Sema.ExprInfos[owner]
	if !ok || info.Symbol != symbols.UnionCase || core.IsNil(info.Node) {
		return sema.ExprInfo{}, false
	}

	return info, true
}
