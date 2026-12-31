package lsp

import (
	"context"
	"fireball/ast"
	"fireball/core"
	"fireball/project"
	"fireball/symbols"
	"fireball/types"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"
)

type symbol struct {
	file *project.File
	kind protocol.SymbolKind

	name   string
	detail string

	range_         core.Range
	selectionRange core.Range
}

type symbolConsumer interface {
	add(symbol symbol) int
	addChild(parent int, child symbol)

	supportsDetail() bool
}

func (s *Server) DocumentSymbol(_ context.Context, params *protocol.DocumentSymbolParams) (result protocol.DocumentSymbolResult, err error) {
	s.waitForPath(params.TextDocument.URI.FsPath())

	// Get file
	file, locker := s.getFile(params.TextDocument.URI.FsPath())
	if file == nil {
		return nil, nil
	}

	// Lock file
	locker.Lock()
	defer locker.Unlock()

	// Get symbols
	_, root := s.workspaceAndRoot(file)

	consumer := documentSymbolConsumer{}
	s.getSymbols(&consumer, []*project.File{file}, func(*project.File) symbols.Scope {
		return root
	})

	return protocol.DocumentSymbolSlice(consumer.symbols), nil
}

func (s *Server) Symbols(_ context.Context, _ *protocol.WorkspaceSymbolParams) (result protocol.WorkspaceSymbolResult, err error) {
	consumer := workspaceSymbolConsumer{}

	for _, workspace := range s.getWorkspaces() {
		workspace.mutex.RLock()

		var files []*project.File

		for _, proj := range workspace.projMap {
			files = append(files, proj.Files...)
		}

		s.getSymbols(&consumer, files, func(file *project.File) symbols.Scope {
			return file.Proj.GetRootScope(workspace.depMap)
		})

		workspace.mutex.RUnlock()
	}

	return protocol.SymbolInformationSlice(consumer.symbols), nil
}

func (s *Server) getSymbols(consumer symbolConsumer, files []*project.File, rootFor func(*project.File) symbols.Scope) {
	decls := make(map[types.Type]int)

	for _, file := range files {
		detailFor := s.symbolDetailFor(consumer, file, rootFor(file))

		for _, decl := range file.Ast.Decls {
			switch decl := decl.(type) {
			case *ast.Struct:
				typ, ok := file.Sema.NodeTypes[decl]
				if !ok {
					continue
				}

				id := consumer.add(symbol{
					file:           file,
					kind:           protocol.SymbolKindStruct,
					name:           getText(decl.Name_),
					detail:         detailFor(decl),
					range_:         getRange(decl),
					selectionRange: getRange(decl.Name_),
				})

				for _, field := range decl.Fields {
					consumer.addChild(id, symbol{
						file:           file,
						kind:           protocol.SymbolKindField,
						name:           getText(field.Name),
						detail:         detailFor(field),
						range_:         getRange(field),
						selectionRange: getRange(field.Name),
					})
				}

				decls[typ] = id

			case *ast.Enum:
				typ, ok := file.Sema.NodeTypes[decl]
				if !ok {
					continue
				}

				id := consumer.add(symbol{
					file:           file,
					kind:           protocol.SymbolKindEnum,
					name:           getText(decl.Name_),
					detail:         detailFor(decl),
					range_:         getRange(decl),
					selectionRange: getRange(decl.Name_),
				})

				for _, c := range decl.Cases {
					consumer.addChild(id, symbol{
						file:           file,
						kind:           protocol.SymbolKindEnumMember,
						name:           c.Name.Token.Text,
						detail:         detailFor(c),
						range_:         getRange(c),
						selectionRange: getRange(c.Name),
					})
				}

				decls[typ] = id

			case *ast.Union:
				typ, ok := file.Sema.NodeTypes[decl]
				if !ok {
					continue
				}

				id := consumer.add(symbol{
					file:           file,
					kind:           protocol.SymbolKindEnum,
					name:           getText(decl.Name_),
					detail:         detailFor(decl),
					range_:         getRange(decl),
					selectionRange: getRange(decl.Name_),
				})

				for _, cas := range decl.Cases {
					consumer.addChild(id, symbol{
						file:           file,
						kind:           protocol.SymbolKindEnumMember,
						name:           getText(cas.Name),
						detail:         detailFor(cas),
						range_:         getRange(cas),
						selectionRange: getRange(cas.Name),
					})
				}

				decls[typ] = id

			case *ast.Interface:
				typ, ok := file.Sema.NodeTypes[decl]
				if !ok {
					continue
				}

				id := consumer.add(symbol{
					file:           file,
					kind:           protocol.SymbolKindInterface,
					name:           getText(decl.Name_),
					detail:         detailFor(decl),
					range_:         getRange(decl),
					selectionRange: getRange(decl.Name_),
				})

				for _, assocType := range decl.AssociatedTypes {
					consumer.addChild(id, symbol{
						file:           file,
						kind:           protocol.SymbolKindTypeParameter,
						name:           getText(assocType.Name),
						detail:         detailFor(assocType),
						range_:         getRange(assocType),
						selectionRange: getRange(assocType.Name),
					})
				}

				for _, assocConst := range decl.AssociatedConsts {
					consumer.addChild(id, symbol{
						file:           file,
						kind:           protocol.SymbolKindConstant,
						name:           getText(assocConst.Name),
						detail:         detailFor(assocConst),
						range_:         getRange(assocConst),
						selectionRange: getRange(assocConst.Name),
					})
				}

				for _, method := range decl.Methods {
					addFuncSymbol(consumer, file, method, id, detailFor(method))
				}

				decls[typ] = id

			case *ast.TypeAlias:
				id := consumer.add(symbol{
					file:           file,
					kind:           protocol.SymbolKindClass,
					name:           getText(decl.Name_),
					detail:         detailFor(decl),
					range_:         getRange(decl),
					selectionRange: getRange(decl.Name_),
				})

				for _, param := range decl.TypeParams {
					consumer.addChild(id, symbol{
						file:           file,
						kind:           protocol.SymbolKindTypeParameter,
						name:           getText(param.Name),
						detail:         detailFor(param),
						range_:         getRange(param),
						selectionRange: getRange(param.Name),
					})
				}
			}
		}
	}

	for _, file := range files {
		s.addRemainingSymbols(consumer, file, rootFor(file), decls)
	}
}

func (s *Server) symbolDetailFor(consumer symbolConsumer, file *project.File, root symbols.Scope) func(ast.Node) string {
	return func(node ast.Node) string {
		if !consumer.supportsDetail() {
			return ""
		}

		return s.signature(file, root, node)
	}
}

func (s *Server) addRemainingSymbols(consumer symbolConsumer, file *project.File, root symbols.Scope, decls map[types.Type]int) {
	detailFor := s.symbolDetailFor(consumer, file, root)
	for _, decl := range file.Ast.Decls {
		switch decl := decl.(type) {
		case *ast.Const:
			consumer.add(symbol{
				file:           file,
				kind:           protocol.SymbolKindConstant,
				name:           getText(decl.Name()),
				detail:         detailFor(decl),
				range_:         getRange(decl),
				selectionRange: getRange(decl.Name()),
			})

		case *ast.GlobalVar:
			consumer.add(symbol{
				file:           file,
				kind:           protocol.SymbolKindVariable,
				name:           getText(decl.Name()),
				detail:         detailFor(decl),
				range_:         getRange(decl),
				selectionRange: getRange(decl.Name()),
			})

		case *ast.Impl:
			if core.IsNil(decl.Type) {
				continue
			}

			typ, ok := file.Sema.NodeTypes[decl]
			if !ok {
				continue
			}

			if s, ok := typ.(*types.Struct); ok && s.Generic != nil {
				typ = s.Generic
			}
			if u, ok := typ.(*types.Union); ok && u.Generic != nil {
				typ = u.Generic
			}

			id, ok := decls[typ]

			if !ok {
				id = consumer.add(symbol{
					file: file,
					kind: protocol.SymbolKindStruct,
					name: visibleTypeString(file, root, typ),
				})

				decls[typ] = id
			}

			for _, assocType := range decl.AssociatedTypes {
				consumer.addChild(id, symbol{
					file:           file,
					kind:           protocol.SymbolKindTypeParameter,
					name:           getText(assocType.Name),
					detail:         detailFor(assocType),
					range_:         getRange(assocType),
					selectionRange: getRange(assocType.Name),
				})
			}

			for _, assocConst := range decl.AssociatedConsts {
				consumer.addChild(id, symbol{
					file:           file,
					kind:           protocol.SymbolKindConstant,
					name:           getText(assocConst.Name),
					detail:         detailFor(assocConst),
					range_:         getRange(assocConst),
					selectionRange: getRange(assocConst.Name),
				})
			}

			for _, method := range decl.Methods {
				addFuncSymbol(consumer, file, method, id, detailFor(method))
			}

		case *ast.Func:
			addFuncSymbol(consumer, file, decl, -1, detailFor(decl))
		}
	}
}

func addFuncSymbol(consumer symbolConsumer, file *project.File, f *ast.Func, parent int, detail string) {
	sym := symbol{
		file:           file,
		kind:           protocol.SymbolKindFunction,
		name:           getText(f.Name_),
		detail:         detail,
		range_:         getRange(f),
		selectionRange: getRange(f.Name_),
	}

	if parent != -1 {
		sym.kind = protocol.SymbolKindMethod
		consumer.addChild(parent, sym)
	} else {
		consumer.add(sym)
	}
}

func getText(leaf *ast.Leaf) string {
	if leaf != nil {
		return leaf.Token.Text
	}

	return ""
}

func getRange(node ast.Node) core.Range {
	if !core.IsNil(node) {
		return node.Range()
	}

	return core.Range{}
}

// Document symbols

type documentSymbolConsumer struct {
	symbols []protocol.DocumentSymbol
}

func (d *documentSymbolConsumer) add(symbol symbol) int {
	if symbol.name == "" {
		return -1
	}

	d.symbols = append(d.symbols, d.convert(symbol))
	return len(d.symbols) - 1
}

func (d *documentSymbolConsumer) addChild(parent int, child symbol) {
	if parent == -1 || child.name == "" {
		return
	}

	symbol := d.symbols[parent]
	symbol.Children = append(symbol.Children, d.convert(child))

	d.symbols[parent] = symbol
}

func (d *documentSymbolConsumer) supportsDetail() bool {
	return true
}

func (d *documentSymbolConsumer) convert(symbol symbol) protocol.DocumentSymbol {
	return protocol.DocumentSymbol{
		Name:           symbol.name,
		Detail:         new(symbol.detail),
		Kind:           symbol.kind,
		Range:          toLspRange(symbol.range_),
		SelectionRange: toLspRange(symbol.selectionRange),
	}
}

// Workspace symbols

type workspaceSymbolConsumer struct {
	symbols []protocol.SymbolInformation
}

func (w *workspaceSymbolConsumer) add(symbol symbol) int {
	if symbol.name == "" {
		return -1
	}

	w.symbols = append(w.symbols, w.convert(symbol, -1))
	return len(w.symbols) - 1
}

func (w *workspaceSymbolConsumer) addChild(parent int, child symbol) {
	if parent == -1 || child.name == "" {
		return
	}

	w.symbols = append(w.symbols, w.convert(child, parent))
}

func (w *workspaceSymbolConsumer) supportsDetail() bool {
	return false
}

func (w *workspaceSymbolConsumer) convert(symbol symbol, parent int) protocol.SymbolInformation {
	containerName := ""

	if parent >= 0 {
		containerName = w.symbols[parent].Name
	}

	return protocol.SymbolInformation{
		Name: symbol.name,
		Kind: symbol.kind,
		Tags: nil,
		Location: protocol.Location{
			URI:   uri.File(symbol.file.Path),
			Range: toLspRange(symbol.range_),
		},
		ContainerName: new(containerName),
	}
}
