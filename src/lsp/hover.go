package lsp

import (
	"context"
	"fireball/ast"
	"fireball/core"
	"fireball/lexer"
	"fireball/project"
	"fireball/symbols"
	"fireball/types"
	"strings"

	"go.lsp.dev/protocol"
)

func (s *Server) Hover(ctx context.Context, params *protocol.HoverParams) (result *protocol.Hover, err error) {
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

	// Resolve hover
	_, root := s.workspaceAndRoot(file)

	return s.resolveHover(file, root, node), nil
}

func (s *Server) resolveHover(file *project.File, root symbols.Scope, node ast.Node) *protocol.Hover {
	// Only resolve hover when the cursor is positioned on an identifier token (or
	// the 'Self' type), so that hovering empty space (e.g. between parenthesis
	// or brackets) doesn't match an enclosing declaration.
	if leaf, ok := node.(*ast.Leaf); ok {
		if leaf.Token.Kind != lexer.Identifier {
			return nil
		}
	} else if _, ok := node.(*ast.SelfType); !ok {
		return nil
	}

	rng := node.Range()

outer:
	for !core.IsNil(node) {
		switch n := node.(type) {

		// Variable, function, static-method identifier, member access
		// (field, method), struct initializer field and offsetof field
		case *ast.Identifier, *ast.FieldInitializer, *ast.OffsetOf:
			info, ok := file.Sema.ExprInfos[n]
			if !ok || core.IsNil(info.Node) {
				break outer
			}

			return s.buildHover(file, root, info.Node, rng)

		case *ast.Member:
			if t, ok := file.Sema.ExprInfos[n.Expr].Type.(*types.Tuple); ok {
				if field := t.Underlying().(*types.Struct).Field(n.Name.Token.Text); field != nil {
					return s.formatHover(visibleTypeString(file, root, field.Type), nil, rng)
				}
			}

			info, ok := file.Sema.ExprInfos[n]
			if !ok || core.IsNil(info.Node) {
				break outer
			}

			return s.buildHover(file, root, info.Node, rng)

		// Type annotation
		case *ast.IdentifierType:
			if info, ok := unionInitializerInfo(file, n); ok {
				return s.buildHover(file, root, info.Node, rng)
			}

			typ, ok := resolveIdentifierType(file, n)
			if !ok {
				break outer
			}

			if decl := s.findTypeDeclaration(typ); !core.IsNil(decl) {
				return s.buildHover(file, root, decl, rng)
			}

			return s.buildTypeHover(file, root, typ, rng)

		// Self type
		case *ast.SelfType:
			typ := s.resolveSelf(file, n)
			if core.IsNil(typ) {
				break outer
			}

			if decl := s.findTypeDeclaration(typ); !core.IsNil(decl) {
				return s.buildHover(file, root, decl, rng)
			}

			return s.buildTypeHover(file, root, typ, rng)

		// Leaf
		case *ast.Leaf:
			// Import symbols
			if _, ok := n.Parent().(*ast.Import); ok {
				typ, ok := file.Sema.NodeTypes[n]
				if !ok {
					break outer
				}

				if decl := s.findTypeDeclaration(typ); !core.IsNil(decl) {
					return s.buildHover(file, root, decl, rng)
				}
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

				if decl := s.findTypeDeclaration(typ); !core.IsNil(decl) {
					return s.buildHover(file, root, decl, rng)
				}
			}
		}

		// Declarations: hovering over their own identifiers (buildHover
		// returns nil for every other node type)
		if hover := s.buildHover(file, root, node, rng); hover != nil {
			return hover
		}

		node = node.Parent()
	}

	return nil
}

func (s *Server) buildHover(file *project.File, root symbols.Scope, node ast.Node, rng core.Range) *protocol.Hover {
	label := s.signature(file, root, node)
	if label == "" {
		return nil
	}

	return s.formatHover(label, symbolDocumentation(node), rng)
}

func (s *Server) buildTypeHover(file *project.File, root symbols.Scope, typ types.Type, rng core.Range) *protocol.Hover {
	if typ == nil || typ == types.Invalid {
		return nil
	}

	return s.formatHover(visibleTypeString(file, root, typ), nil, rng)
}

func (s *Server) formatHover(label string, documentation []*ast.Leaf, rng core.Range) *protocol.Hover {
	if label == "" {
		return nil
	}

	var value strings.Builder

	value.WriteString("```fireball\n")
	value.WriteString(label)
	value.WriteString("\n```")

	if text := s.markup(documentation); len(text.Value) > 0 {
		value.WriteString("\n\n---\n\n")
		value.WriteString(text.Value)
	}

	lspRange := toLspRange(rng)

	return &protocol.Hover{
		Contents: &protocol.MarkupContent{
			Kind:  protocol.MarkupKindMarkdown,
			Value: value.String(),
		},
		Range: &lspRange,
	}
}
