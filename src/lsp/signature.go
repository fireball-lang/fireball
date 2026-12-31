package lsp

import (
	"context"
	"fireball/ast"
	"fireball/core"
	"fireball/project"
	"fireball/symbols"
	"fireball/types"
	"strings"

	"go.lsp.dev/protocol"
)

func (s *Server) SignatureHelp(_ context.Context, params *protocol.SignatureHelpParams) (*protocol.SignatureHelp, error) {
	s.waitForPath(params.TextDocument.URI.FsPath())

	// Get file
	file, locker := s.getFile(params.TextDocument.URI.FsPath())
	if file == nil {
		return nil, nil
	}

	// Lock file
	locker.Lock()
	defer locker.Unlock()

	// Find the deepest node at cursor position
	pos := toCorePos(params.Position)

	node := ast.GetNodeAtPos(file.Ast, pos)
	if core.IsNil(node) {
		return nil, nil
	}

	// Walk up to find the enclosing call expression.
	call := findEnclosingCall(node, pos)
	if call == nil {
		return nil, nil
	}

	_, root := s.workspaceAndRoot(file)

	return s.buildSignatureHelp(file, root, call, pos), nil
}

func (s *Server) buildSignatureHelp(file *project.File, root symbols.Scope, call *ast.Call, pos core.Pos) *protocol.SignatureHelp {
	fn, typ := s.resolveFuncSignature(file, call.Callee)

	var signature protocol.SignatureInformation

	if fn != nil {
		signature = protocol.SignatureInformation{
			Label:         s.funcSignatureLabel(file, root, fn, typ),
			Documentation: s.completionMarkup(symbolDocumentation(fn)),
			Parameters:    buildParamInfos(file, root, fn, typ),
		}
	} else if typ != nil {
		signature = protocol.SignatureInformation{
			Label:      visibleTypeString(file, root, typ),
			Parameters: buildTypeParamInfos(file, root, typ),
		}
	} else {
		return nil
	}

	active := clampActiveParameter(activeParamIndex(call, pos), len(signature.Parameters))

	return &protocol.SignatureHelp{
		Signatures:      []protocol.SignatureInformation{signature},
		ActiveSignature: new(uint32(0)),
		ActiveParameter: protocol.NewNullable(active),
	}
}

func (s *Server) resolveFuncSignature(file *project.File, callee ast.Expr) (*ast.Func, *types.Func) {
	var typ *types.Func

	if info, ok := file.Sema.ExprInfos[callee]; ok {
		if resolved, ok := info.Type.(*types.Func); ok {
			typ = resolved
		}
	}

	// Direct reference to a function declaration
	if defNode := s.resolveDefinition(file, callee); !core.IsNil(defNode) {
		if fn, ok := defNode.(*ast.Func); ok {
			return fn, typ
		}
	}

	if typ == nil {
		return nil, nil
	}

	template := typ
	if typ.Generic != nil {
		template = typ.Generic
	}

	// Function type with a known declaration
	if fn := s.findFuncNode(template); fn != nil {
		return fn, typ
	}

	// Anonymous function type without a declaration
	return nil, typ
}

func findEnclosingCall(node ast.Node, pos core.Pos) *ast.Call {
	for !core.IsNil(node) {
		if call, ok := node.(*ast.Call); ok {
			if !call.Callee.Range().Contains(pos) {
				return call
			}
		}

		node = node.Parent()
	}

	return nil
}

func (s *Server) funcSignatureLabel(file *project.File, root symbols.Scope, fn *ast.Func, resolved *types.Func) string {
	var sb strings.Builder

	sb.WriteString("func ")
	sb.WriteString(fn.Name_.Token.Text)

	sb.WriteString(typeParamsSuffix(fn.TypeParams))

	sb.WriteRune('(')

	hasParams := false
	offset := paramOffset(fn, resolved)

	if fn.Receiver != nil {
		if fn.Receiver.Mutable {
			sb.WriteString("mut self")
		} else {
			sb.WriteString("self")
		}

		hasParams = true
	}

	for i, param := range fn.Params {
		if hasParams {
			sb.WriteString(", ")
		}

		sb.WriteString(param.Name.Token.Text)
		sb.WriteString(": ")
		sb.WriteString(resolvedParamType(file, root, param, resolved, i+offset))
		hasParams = true
	}

	if fn.VarArgs {
		if hasParams {
			sb.WriteString(", ")
		}

		sb.WriteString("...")
	}

	sb.WriteString(")")

	if resolved != nil && resolved.Returns != nil {
		if !resolved.Returns.Equals(types.PrimitiveVoid) {
			sb.WriteRune(' ')
			sb.WriteString(visibleTypeString(file, root, resolved.Returns))
		}
	} else if !core.IsNil(fn.Returns) && fn.Returns.String() != "void" {
		sb.WriteRune(' ')
		sb.WriteString(typeString(file, root, fn, fn.Returns))
	}

	return sb.String()
}

func buildParamInfos(file *project.File, root symbols.Scope, fn *ast.Func, resolved *types.Func) []protocol.ParameterInformation {
	infos := make([]protocol.ParameterInformation, 0, len(fn.Params))
	offset := paramOffset(fn, resolved)

	for i, p := range fn.Params {
		infos = append(infos, protocol.ParameterInformation{
			Label: protocol.String(p.Name.Token.Text + ": " + resolvedParamType(file, root, p, resolved, i+offset)),
		})
	}

	return infos
}

func buildTypeParamInfos(file *project.File, root symbols.Scope, fn *types.Func) []protocol.ParameterInformation {
	params := fn.Params

	if fn.HasReceiver && len(params) > 0 {
		params = params[1:]
	}

	infos := make([]protocol.ParameterInformation, 0, len(params))

	for _, param := range params {
		infos = append(infos, protocol.ParameterInformation{
			Label: protocol.String(visibleTypeString(file, root, param)),
		})
	}

	return infos
}

func paramOffset(fn *ast.Func, resolved *types.Func) int {
	if fn.Receiver != nil && resolved != nil && resolved.HasReceiver {
		return 1
	}

	return 0
}

func resolvedParamType(file *project.File, root symbols.Scope, param *ast.Param, resolved *types.Func, index int) string {
	if _, variadic := param.Type.(*ast.VariadicType); variadic {
		return param.Type.String()
	}

	if resolved != nil && index >= 0 && index < len(resolved.Params) {
		return visibleTypeString(file, root, resolved.Params[index])
	}

	return typeString(file, root, param, param.Type)
}

func clampActiveParameter(index uint32, count int) uint32 {
	if count <= 0 {
		return 0
	}

	if index >= uint32(count) {
		return uint32(count - 1)
	}

	return index
}

func activeParamIndex(call *ast.Call, pos core.Pos) uint32 {
	for i, arg := range call.Args {
		end := arg.Range().End

		if pos.Line < end.Line || (pos.Line == end.Line && pos.Column <= end.Column) {
			return uint32(i)
		}
	}

	return uint32(len(call.Args))
}
