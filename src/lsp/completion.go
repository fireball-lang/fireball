package lsp

import (
	"bytes"
	"context"
	"fireball/ast"
	"fireball/core"
	"fireball/lexer"
	"fireball/project"
	"fireball/sema"
	"fireball/symbols"
	"fireball/types"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"go.lsp.dev/protocol"
)

type completions struct {
	s *Server

	workspace *Workspace
	file      *project.File

	root symbols.Scope

	cursor        core.Pos
	requestCursor core.Pos
	node          ast.Node

	exprContext bool

	seen  map[string]struct{}
	items []protocol.CompletionItem
}

func (s *Server) Completion(_ context.Context, params *protocol.CompletionParams) (protocol.CompletionResult, error) {
	s.waitForPath(params.TextDocument.URI.FsPath())

	// Get file
	file, locker := s.getFile(params.TextDocument.URI.FsPath())
	if file == nil {
		return nil, nil
	}

	// Lock file
	locker.Lock()
	defer locker.Unlock()

	// Get node at cursor
	requestCursor := toCorePos(params.Position)
	cursor := snapCursorLeft(file, requestCursor)
	node := ast.GetNodeAtPos(file.Ast, cursor)

	// Construct completions
	workspace, root := s.workspaceAndRoot(file)

	c := completions{
		s:             s,
		workspace:     workspace,
		file:          file,
		root:          root,
		cursor:        cursor,
		requestCursor: requestCursor,
		node:          node,
		seen:          make(map[string]struct{}),
	}

	// Cursor based context completions
	if !core.IsNil(node) {
		// Import context completions
		if imp := ast.GetClosestParent[*ast.Import](node); imp != nil {
			c.Import(imp)
			return c.Build(), nil
		}

		// Attribute context completions
		if c.AttributeContext() {
			return c.Build(), nil
		}

		// Type context completions
		if c.TypeContext() {
			return c.Build(), nil
		}

		// Union match patterns
		if c.UnionPatternFields() {
			return c.Build(), nil
		}

		// Field list completions
		if c.FieldList() {
			return c.Build(), nil
		}

		// Offsetof field completions
		if c.OffsetOfField() {
			return c.Build(), nil
		}

		// Name contexts
		if c.NameContext() {
			return c.Build(), nil
		}

		// Union match patterns
		if c.UnionPatternCasePath() {
			return c.Build(), nil
		}

		// Match arm pattern completions
		if c.MatchPattern() {
			return c.Build(), nil
		}

		// Identifier path completions
		if id := ast.GetClosestParent[*ast.Identifier](node); id != nil && len(id.Path) >= 2 && cursor.GreaterThan(id.Path[len(id.Path)-2].Range().End) {
			c.exprContext = !sema.WantsFunction(workspace.ctx, id)
			c.Identifier(id)
			return c.Build(), nil
		}

		// Member expression completions
		if m := ast.GetClosestParent[*ast.Member](node); m != nil && !core.IsNil(m.Expr) && cursor.GreaterThan(m.Expr.Range().End) {
			c.exprContext = !sema.WantsFunction(workspace.ctx, m)
			c.Member(m)
			return c.Build(), nil
		}

		// Expression context inside a function body
		c.exprContext = ast.GetClosestParent[*ast.Block](node) != nil

		// Single-segment identifiers: the call/reference decision applies here too
		if id := ast.GetClosestParent[*ast.Identifier](node); id != nil {
			c.exprContext = c.exprContext && !sema.WantsFunction(workspace.ctx, id)
		}
	}

	// Add narrower scopes first: items are deduplicated by label with the first
	// occurrence winning. Locals, parameters, type parameters and associated
	// members therefore shadow file-level, imported and core symbols.
	if !core.IsNil(node) {
		c.EnclosingDecl(ast.GetClosestParent[ast.Decl](node))
	}

	// Get file declaration completions
	for _, decl := range file.Ast.Decls {
		c.Decl(file, decl, 0)
	}

	// Get imported completions
	for _, imp := range file.Ast.Imports {
		c.Imported(imp)
	}

	// Implicitly imported core symbols
	if module, sameModule := c.coreModule(); module != nil {
		c.ModuleSymbol(module, sameModule, false)
	}

	// Get top level module completions
	c.RootModule()

	// Keywords and declarations
	c.Keywords()

	// Expression snippets
	if c.exprContext {
		c.ExprSnippets()
	}

	// Return completions
	return c.Build(), nil
}

// Import

func (c *completions) Import(imp *ast.Import) {
	// Error recovery can leave leaves with empty tokens in the path and symbol list
	path := validLeaves(imp.Path)

	// Alias zone ('import path as |')
	if imp.Alias != nil && imp.Alias.Token.Text != "" && imp.Alias.Range().Contains(c.cursor) {
		return
	}

	// Symbol import zone ('import path:: { | }'). The symbol list can be empty
	// while typing, so detect the braces instead of relying on parsed symbols.
	if len(path) > 0 && c.importSymbolZone(path[len(path)-1]) {
		c.ImportSymbol(path)
		return
	}

	// Path segment: count leaves that end before the cursor, so the resolved prefix
	// is 'path[:segment]' and the segment being typed comes right after it
	segment := 0

	for _, leaf := range path {
		if !c.cursor.GreaterThan(leaf.Range().End) {
			break
		}

		segment++
	}

	// Root modules
	if segment == 0 {
		c.RootModule()
		return
	}

	// Submodules of the resolved prefix
	scope, ok := sema.GetScope(c.root, path[:segment])
	if !ok {
		return
	}

	module, ok := scope.(*project.Module)
	if !ok {
		return
	}

	for _, child := range module.Children {
		c.Add(c.moduleItem(child.Name, moduleDetail(child)))
	}
}

// importSymbolZone reports whether the cursor is inside the '{ ... }' symbol
// list of an import. The parsed symbol list may still be empty while typing.
func (c *completions) importSymbolZone(lastPathLeaf *ast.Leaf) bool {
	if lastPathLeaf == nil || !c.cursor.GreaterThan(lastPathLeaf.Range().End) {
		return false
	}

	text, ok := c.sourceBetween(lastPathLeaf.Range().End, c.cursor)
	if !ok {
		return false
	}

	return bytes.ContainsRune(text, '{')
}

func (c *completions) ImportSymbol(path []*ast.Leaf) {
	// Resolve module scope
	scope, ok := sema.GetScope(c.root, path)
	if !ok {
		return
	}

	module, ok := scope.(*project.Module)
	if !ok {
		return
	}

	// Private symbols can only be imported from the file's own module
	sameModule := slices.EqualFunc(path, c.file.Ast.Mod.Path, func(a, b *ast.Leaf) bool {
		return a.Token.Text == b.Token.Text
	})

	// Skip symbols that are already explicitly imported from this module.
	for name := range c.importedSymbolNames(path) {
		c.seen[name] = struct{}{}
	}

	c.ModuleSymbol(module, sameModule, false)
}

func (c *completions) importedSymbolNames(path []*ast.Leaf) map[string]struct{} {
	names := make(map[string]struct{})

	for _, imp := range c.file.Ast.Imports {
		importPath := validLeaves(imp.Path)

		if !slices.EqualFunc(importPath, path, func(a, b *ast.Leaf) bool {
			return a.Token.Text == b.Token.Text
		}) {
			continue
		}

		for _, symbol := range validLeaves(imp.Symbols) {
			names[symbol.Token.Text] = struct{}{}
		}
	}

	return names
}

// Imported

func (c *completions) Imported(imp *ast.Import) {
	// Module
	if len(imp.Symbols) == 0 {
		c.ImportedModule(imp)
		return
	}

	// Symbols
	c.ImportedSymbols(imp)
}

func (c *completions) importedModuleItem(imp *ast.Import) protocol.CompletionItem {
	path := validLeaves(imp.Path)
	name := path[len(path)-1].Token.Text

	if imp.Alias != nil {
		name = imp.Alias.Token.Text
	}

	detail := strings.Builder{}
	for i, leaf := range path {
		if i > 0 {
			detail.WriteString("::")
		}

		detail.WriteString(leaf.Token.Text)
	}

	return c.moduleItem(name, detail.String())
}

func (c *completions) ImportedModule(imp *ast.Import) {
	c.Add(c.importedModuleItem(imp))
}

func (c *completions) ImportedSymbols(imp *ast.Import) {
	c.importedSymbolDecls(imp, symbols.Type|symbols.Variable|symbols.Function)
}

func (c *completions) importedSymbolDecls(imp *ast.Import, domain symbols.Domain) {
	importScope, ok := sema.GetScope(c.root, imp.Path)
	if !ok {
		return
	}

	sameModule := slices.EqualFunc(validLeaves(imp.Path), c.file.Ast.Mod.Path, func(a, b *ast.Leaf) bool {
		return a.Token.Text == b.Token.Text
	})

	for _, name := range validLeaves(imp.Symbols) {
		symbol, ok := importScope.GetSymbol(domain, name.Token.Text)
		if !ok || (!symbol.Public && !sameModule) {
			continue
		}

		if decl, ok := symbol.Node.(ast.Decl); ok {
			file, locker := c.s.getFile(ast.GetFile(decl).Path)
			if file == nil {
				continue
			}

			locker.Lock()
			c.Decl(file, decl, 0)
			locker.Unlock()
		}
	}
}

// Module

func (c *completions) RootModule() {
	// Current project
	c.Add(c.moduleItem(c.file.Proj.Config.Name, c.file.Proj.Config.Name))

	// Dependencies
	coreDep := project.Dependency{Path: "core"}

	for _, dep := range c.file.Proj.Config.Dependencies {
		if dep == coreDep {
			continue
		}

		proj, ok := c.workspace.depMap[dep]
		if !ok {
			continue
		}

		c.Add(c.moduleItem(proj.Config.Name, proj.Config.Name))
	}

	if proj, ok := c.workspace.depMap[coreDep]; ok {
		c.Add(c.moduleItem(proj.Config.Name, proj.Config.Name))
	}
}

func (c *completions) moduleItem(name, detail string) protocol.CompletionItem {
	item := protocol.CompletionItem{
		Kind:   protocol.CompletionItemKindModule,
		Label:  name,
		Detail: protocol.NewOptional(detail),
	}

	c.setLabelDetails(&item, "", detail)
	return item
}

// coreModule returns the language core module and whether the file being
// completed belongs to it. Core is embedded in the compiler and implicitly
// imported into every file, so its public symbols are always in scope.
func (c *completions) coreModule() (*project.Module, bool) {
	proj, ok := c.workspace.depMap[project.Dependency{Path: "core"}]
	if !ok {
		return nil, false
	}

	sameModule := slices.Equal(modulePath(c.file), []string{proj.Config.Name})
	return proj.Module, sameModule
}

func (c *completions) ModuleSymbol(module *project.Module, sameModule, typesOnly bool) {
	for _, moduleFile := range module.Files {
		for _, symbol := range moduleFile.Sema.Symbols {
			// Visibility
			if !symbol.Public && !sameModule {
				continue
			}

			// Types only
			if typesOnly {
				switch symbol.Kind {
				case symbols.TypeAlias, symbols.Struct, symbols.Enum, symbols.Union, symbols.Interface:
				default:
					continue
				}
			}

			// Declaration
			decl, ok := symbol.Node.(ast.Decl)
			if !ok {
				continue
			}

			declFile, declLocker := c.s.getFile(ast.GetFile(decl).Path)
			if declFile == nil {
				continue
			}

			declLocker.Lock()
			c.Decl(declFile, decl, 0)
			declLocker.Unlock()
		}
	}
}

// Identifier expression

func (c *completions) Identifier(id *ast.Identifier) {
	// Prefix path
	entries := id.Path[:len(id.Path)-1]
	prefix := make([]*ast.Leaf, 0, len(entries))

	for _, entry := range entries {
		prefix = append(prefix, entry.Name)
	}

	// Module scope
	if module, ok := c.moduleForPrefix(prefix); ok {
		c.NamespaceModule(module, false)
		return
	}

	// Type scope
	if typ, ok := c.file.Sema.NodeTypes[entries[len(entries)-1]]; ok {
		c.TypeMember(typ)
	}
}

func (c *completions) NamespaceModule(module *project.Module, typesOnly bool) {
	// Private symbols can only be accessed from the file's own module
	sameModule := c.moduleIsCurrent(module)

	// Submodules
	for _, child := range module.Children {
		c.Add(c.moduleItem(child.Name, moduleDetail(child)))
	}

	// Symbols
	c.ModuleSymbol(module, sameModule, typesOnly)
}

// moduleForPrefix resolves a qualified path through module imports first, then
// through the root scope. Sema resolves imported module aliases before modules
// in the root scope, so alias completion must do the same.
func (c *completions) moduleForPrefix(prefix []*ast.Leaf) (*project.Module, bool) {
	if len(prefix) == 0 {
		return nil, false
	}

	for _, imp := range c.file.Ast.Imports {
		if len(imp.Symbols) != 0 {
			continue
		}

		path := validLeaves(imp.Path)
		if len(path) == 0 {
			continue
		}

		alias := path[len(path)-1]
		if imp.Alias != nil {
			alias = imp.Alias
		}

		if alias.Token.Text != prefix[0].Token.Text {
			continue
		}

		fullPath := make([]*ast.Leaf, 0, len(path)+len(prefix)-1)
		fullPath = append(fullPath, path...)
		fullPath = append(fullPath, prefix[1:]...)

		scope, ok := sema.GetScope(c.root, fullPath)
		if !ok {
			return nil, false
		}

		module, ok := scope.(*project.Module)
		return module, ok
	}

	scope, ok := sema.GetScope(c.root, prefix)
	if !ok {
		return nil, false
	}

	module, ok := scope.(*project.Module)
	return module, ok
}

func (c *completions) moduleIsCurrent(module *project.Module) bool {
	var path []string

	for m := module; m != nil; m = m.Parent {
		path = append([]string{m.Name}, path...)
	}

	if len(path) != len(c.file.Ast.Mod.Path) {
		return false
	}

	for i, leaf := range c.file.Ast.Mod.Path {
		if leaf.Token.Text != path[i] {
			return false
		}
	}

	return true
}

// Types ('var x: Poi|')

func (c *completions) TypeContext() bool {
	for n := c.node; !core.IsNil(n); n = n.Parent() {
		// Type position
		if typ, ok := n.(ast.Type); ok {
			c.Types(typ)
			return true
		}

		// Expression position
		if _, ok := n.(ast.Expr); ok {
			return false
		}

		// Empty type slots on declarations
		if typ, name := typeSlot(n); typ != nil && c.emptyTypeSlot(typ, name, n.Range().Start) {
			c.Types(nil)
			return true
		}
	}

	return false
}

// Name contexts

func (c *completions) NameContext() bool {
	for n := c.node; !core.IsNil(n); n = n.Parent() {
		// Type / expression positions are handled by their own contexts
		if _, ok := n.(ast.Type); ok {
			return false
		}

		if _, ok := n.(ast.Expr); ok {
			return false
		}

		switch n := n.(type) {
		case *ast.Func:
			if c.funcName(n) {
				// Declaration name: no completions
				return true
			}

		case *ast.Var:
			if c.declNameContext(n.Name, n.Range().Start) {
				return true
			}

		case *ast.TypeAlias:
			if c.declNameContext(n.Name_, n.Range().Start) {
				return true
			}

		case *ast.Struct:
			if c.declNameContext(n.Name_, n.Range().Start) {
				return true
			}

		case *ast.Enum:
			if c.declNameContext(n.Name_, n.Range().Start) {
				return true
			}

		case *ast.Union:
			if c.declNameContext(n.Name_, n.Range().Start) {
				return true
			}

		case *ast.Interface:
			if c.declNameContext(n.Name_, n.Range().Start) {
				return true
			}

		case *ast.Const:
			if c.declNameContext(n.Name_, n.Range().Start) {
				return true
			}

		case *ast.GlobalVar:
			if c.declNameContext(n.Name_, n.Range().Start) {
				return true
			}

		case *ast.Field, *ast.Param, *ast.TypeParam, *ast.EnumCase,
			*ast.UnionCase, *ast.UnionCaseField, *ast.AssociatedType,
			*ast.Mod:
			// These nodes only contain a name and, for some of them, a type or
			// an expression. Those type/expression children were already
			// excluded above, so the cursor is in a name-only position.
			return true
		}
	}

	// Parser recovery can leave an incomplete declaration without a useful
	// declaration node (for example, 'pub |'). Fall back to lexing the source
	// before the cursor and checking for a declaration keyword in a valid
	// position.
	return c.afterDeclKeyword()
}

func (c *completions) declNameContext(name *ast.Leaf, declStart core.Pos) bool {
	if name == nil || name.Token.Text == "" {
		return c.cursor.GreaterThan(declStart)
	}

	return name.Range().Contains(c.cursor)
}

func (c *completions) afterDeclKeyword() bool {
	prefix, ok := c.sourceBetween(core.Pos{Line: 1, Column: 1}, c.requestCursor)
	if !ok {
		return false
	}

	l := lexer.New(bytes.NewReader(prefix))

	var tokens []lexer.Token

	for {
		token := l.Next()
		if token.Kind == lexer.EOF {
			break
		}
		if token.Kind == lexer.Documentation {
			continue
		}

		tokens = append(tokens, token)
	}

	// The identifier touching the cursor is the name being completed.
	if len(tokens) > 0 {
		last := tokens[len(tokens)-1]
		if last.Kind == lexer.Identifier && last.Range.End == c.requestCursor {
			tokens = tokens[:len(tokens)-1]
		}
	}

	if len(tokens) == 0 {
		return false
	}

	keyword := tokens[len(tokens)-1]
	if keyword.Kind != lexer.Identifier || !isDeclKeyword(keyword.Text) || !c.declKeywordAllowed(keyword.Text) {
		return false
	}

	if len(tokens) >= 2 && !isDeclBoundary(tokens[len(tokens)-2]) {
		return false
	}

	return true
}

func isDeclKeyword(word string) bool {
	switch word {
	case "mod", "pub", "type", "struct", "enum", "union", "interface", "impl", "const", "var", "func":
		return true
	default:
		return false
	}
}

func isDeclBoundary(token lexer.Token) bool {
	switch token.Kind {
	case lexer.Semicolon, lexer.LeftBrace, lexer.RightBrace, lexer.RightBracket:
		return true
	case lexer.Identifier:
		return token.Text == "pub"
	default:
		return false
	}
}

func (c *completions) declKeywordAllowed(word string) bool {
	for n := c.node; !core.IsNil(n); n = n.Parent() {
		switch n.(type) {
		case *ast.Block, *ast.Func:
			return word == "var"

		case *ast.Impl:
			switch word {
			case "pub", "func", "const", "type":
				return true
			}
			return false

		case *ast.Interface:
			switch word {
			case "func", "const", "type":
				return true
			}
			return false

		case *ast.Struct, *ast.Union, *ast.Enum:
			return false

		case *ast.File:
			switch word {
			case "mod", "pub", "type", "struct", "enum", "union", "interface", "impl", "const", "var", "func":
				return true
			}
			return false
		}
	}

	return false
}

// attributeText returns the text after an unfinished '#[' up to the cursor.
func (c *completions) attributeText() (string, bool) {
	text, ok := c.sourceBetween(core.Pos{Line: 1, Column: 1}, c.cursor)
	if !ok {
		return "", false
	}

	open := bytes.LastIndex(text, []byte("#["))
	if open < 0 {
		return "", false
	}

	closed := bytes.LastIndexByte(text, ']')
	if open <= closed {
		return "", false
	}

	// Attribute groups start at the beginning of a line (ignoring indentation).
	// This avoids treating a '#[' inside a string or comment as an attribute.
	lineStart := bytes.LastIndexByte(text[:open], '\n') + 1

	for _, b := range text[lineStart:open] {
		if b != ' ' && b != '\t' && b != '\r' {
			return "", false
		}
	}

	return string(text[open+2:]), true
}

// AttributeContext provides attribute names and known attribute argument values.
func (c *completions) AttributeContext() bool {
	text, ok := c.attributeText()
	if !ok {
		return false
	}

	lastOpen := strings.LastIndexByte(text, '(')
	lastClose := strings.LastIndexByte(text, ')')

	if lastOpen <= lastClose {
		c.attributeNames()
		return true
	}

	name := attributeName(text)
	args := text[lastOpen+1:]

	switch name {
	case "repr":
		for _, value := range []string{"Fireball", "C", "Packed", "Union"} {
			c.addAttributeValue(value, value)
		}

	case "intrinsic":
		for _, value := range []string{"syscall", "memcpy", "memmove", "memset", "volatile_read", "volatile_write"} {
			c.addAttributeValue(value, value)
		}

	case "cfg":
		c.cfgAttributeValues(args)

	case "derive":
		for _, value := range []string{"Eq", "Drop"} {
			c.addAttributeValue(value, value)
		}
	}

	return true
}

func (c *completions) attributeNames() {
	attributes := []struct {
		name   string
		insert string
	}{
		{"required", ""},
		{"init", ""},
		{"test", ""},
		{"extern", ""},
		{"link_name", "link_name($1)"},
		{"intrinsic", "intrinsic($1)"},
		{"repr", "repr($1)"},
		{"cfg", "cfg($1)"},
		{"deprecated", ""},
		{"derive", "derive($1)"},
	}

	for _, attribute := range attributes {
		item := protocol.CompletionItem{
			Kind:  protocol.CompletionItemKindProperty,
			Label: attribute.name,
		}

		if attribute.insert != "" && c.s.completionSnippets {
			item.InsertTextFormat = protocol.InsertTextFormatSnippet
			item.InsertText = protocol.NewOptional(attribute.insert)
		}

		c.AddPriority(item, completionPrioritySnippet)
	}
}

func (c *completions) cfgAttributeValues(text string) {
	insideString := strings.Count(text, "\"")%2 == 1

	if insideString {
		switch {
		case strings.Contains(text, "target_os"):
			for _, value := range []string{"windows", "linux", "macos"} {
				c.addAttributeValue(value, value)
			}

		case strings.Contains(text, "target_family"):
			for _, value := range []string{"windows", "unix"} {
				c.addAttributeValue(value, value)
			}

		default:
			for _, value := range []string{"windows", "linux", "macos", "unix"} {
				c.addAttributeValue(value, value)
			}
		}

		return
	}

	if strings.Contains(text, "target_os") && strings.Contains(text, "=") {
		for _, value := range []string{"windows", "linux", "macos"} {
			c.addAttributeValue(value, "\""+value+"\"")
		}

		return
	}

	if strings.Contains(text, "target_family") && strings.Contains(text, "=") {
		for _, value := range []string{"windows", "unix"} {
			c.addAttributeValue(value, "\""+value+"\"")
		}

		return
	}

	for _, value := range []string{"target_os", "target_family", "not", "all", "any"} {
		c.addAttributeValue(value, value)
	}
}

func (c *completions) addAttributeValue(label, insert string) {
	c.AddPriority(protocol.CompletionItem{
		Kind:       protocol.CompletionItemKindEnumMember,
		Label:      label,
		InsertText: protocol.NewOptional(insert),
	}, completionPriorityConstant)
}

func attributeName(text string) string {
	start := 0
	depth := 0

	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '(':
			depth++

		case ')':
			if depth > 0 {
				depth--
			}

		case ',':
			if depth == 0 {
				start = i + 1
			}
		}
	}

	for start < len(text) && (text[start] == ' ' || text[start] == '\t' || text[start] == '\r' || text[start] == '\n') {
		start++
	}

	end := start
	for end < len(text) && isIdentifierByte(text[end]) {
		end++
	}

	return text[start:end]
}

func (c *completions) funcName(fn *ast.Func) bool {
	name := fn.Name_

	// Untyped name: anywhere after the keyword / receiver
	if name == nil || name.Token.Text == "" {
		bound := fn.Range().Start

		if fn.Receiver != nil {
			bound = fn.Receiver.Range().End
		}

		return c.cursor.GreaterThan(bound)
	}

	// Formed name: cursor within the name
	return !c.cursor.GreaterThan(name.Range().End)
}

func (c *completions) Types(typ ast.Type) {
	if target, ok := typ.(*ast.IdentifierType); ok {
		if c.InitializerCasePath(target) {
			return
		}
	}

	// Type path ('module::Type')
	if id, ok := typ.(*ast.IdentifierType); ok && len(id.Path) >= 2 && c.cursor.GreaterThan(id.Path[len(id.Path)-2].Range().End) {
		entries := id.Path[:len(id.Path)-1]

		prefix := make([]*ast.Leaf, 0, len(entries))
		for _, entry := range entries {
			prefix = append(prefix, entry.Name)
		}

		c.TypePath(prefix)
		return
	}

	// File type declarations
	for _, decl := range c.file.Ast.Decls {
		switch decl.(type) {
		case *ast.TypeAlias, *ast.Struct, *ast.Enum, *ast.Union, *ast.Interface:
			c.Decl(c.file, decl, 0)
		}
	}

	// Imported types. Module imports only bind the module alias, while symbol
	// imports bind the listed names directly, matching sema's imports scope.
	for _, imp := range c.file.Ast.Imports {
		if len(imp.Symbols) == 0 {
			c.Add(c.importedModuleItem(imp))
			continue
		}

		c.importedSymbolDecls(imp, symbols.Type)
	}

	// Primitives
	for i := range types.PrimitiveKindCount {
		kind := types.PrimitiveKind(i)

		if kind != types.Void {
			c.Add(protocol.CompletionItem{
				Kind:  protocol.CompletionItemKindClass,
				Label: kind.String(),
			})
		}
	}

	c.Add(protocol.CompletionItem{
		Kind:  protocol.CompletionItemKindClass,
		Label: "never",
	})

	// Types in scope (type parameters, 'Self')
	c.scopeTypes(ast.GetClosestParent[ast.Decl](c.node))

	// Implicitly imported core types
	if module, sameModule := c.coreModule(); module != nil {
		c.ModuleSymbol(module, sameModule, true)
	}
}

func (c *completions) InitializerCasePath(target *ast.IdentifierType) bool {
	owner, ok := target.Parent().(*ast.StructInitializer)
	if !ok || owner.Type != target || len(target.Path) < 2 {
		return false
	}

	prefix := target.Path[len(target.Path)-2]
	if !c.cursor.GreaterThan(prefix.Range().End) {
		return false
	}

	typ, ok := c.file.Sema.NodeTypes[prefix]
	if !ok {
		return false
	}

	if alias, ok := typ.(*types.Alias); ok {
		typ = alias.Type
	}

	union, ok := typ.(*types.Union)
	if !ok || c.workspace.ctx.TypeEnv == nil {
		return false
	}

	c.UnionCases(union)
	return true
}

func (c *completions) TypePath(prefix []*ast.Leaf) {
	if module, ok := c.moduleForPrefix(prefix); ok {
		c.NamespaceModule(module, true)
		return
	}

	if typ, ok := c.typePathType(prefix); ok {
		c.TypeMember(typ)
	}
}

func (c *completions) typePathType(prefix []*ast.Leaf) (types.Type, bool) {
	if len(prefix) == 0 {
		return nil, false
	}

	if len(prefix) > 1 {
		if scope, ok := sema.GetScope(c.root, prefix[:len(prefix)-1]); ok {
			if module, ok := scope.(*project.Module); ok {
				if symbol, ok := module.GetSymbol(symbols.Type, prefix[len(prefix)-1].Token.Text); ok {
					return symbol.Type, true
				}
			}
		}
	}

	if len(prefix) != 1 {
		return nil, false
	}

	name := prefix[0].Token.Text

	if name == "Self" {
		if typ := c.enclosingSelfType(); typ != nil {
			return typ, true
		}
	}

	if typ := c.typeParameter(name); typ != nil {
		return typ, true
	}

	if kind, ok := types.GetPrimitiveByName(name); ok {
		return types.GetPrimitive(kind), true
	}

	for _, decl := range c.file.Ast.Decls {
		if decl.Name() != nil && decl.Name().Token.Text == name {
			if typ, ok := c.file.Sema.NodeTypes[decl]; ok {
				return typ, true
			}
		}
	}

	for _, imp := range c.file.Ast.Imports {
		if len(imp.Symbols) == 0 {
			continue
		}

		scope, ok := sema.GetScope(c.root, validLeaves(imp.Path))
		if !ok {
			continue
		}

		for _, symbol := range validLeaves(imp.Symbols) {
			if symbol.Token.Text != name {
				continue
			}

			if resolved, ok := scope.GetSymbol(symbols.Type, name); ok {
				return resolved.Type, true
			}
		}
	}

	return nil, false
}

func (c *completions) enclosingSelfType() types.Type {
	if impl := ast.GetClosestParent[*ast.Impl](c.node); !core.IsNil(impl) {
		if typ, ok := c.file.Sema.NodeTypes[impl.Type]; ok {
			return typ
		}
	}

	if iface := ast.GetClosestParent[*ast.Interface](c.node); !core.IsNil(iface) {
		if typ, ok := c.file.Sema.NodeTypes[iface]; ok {
			return typ
		}
	}

	return nil
}

func (c *completions) typeParameter(name string) types.Type {
	for n := c.node; !core.IsNil(n); n = n.Parent() {
		var params []*ast.TypeParam

		switch decl := n.(type) {
		case *ast.Struct:
			params = decl.TypeParams
		case *ast.Union:
			params = decl.TypeParams
		case *ast.Interface:
			params = decl.TypeParams
		case *ast.Impl:
			params = decl.TypeParams
		case *ast.Func:
			params = decl.TypeParams
		}

		for _, param := range params {
			if param.Name == nil || param.Name.Token.Text != name {
				continue
			}

			if typ, ok := c.file.Sema.NodeTypes[param]; ok {
				return typ
			}
		}
	}

	return nil
}

func (c *completions) scopeTypes(decl ast.Decl) {
	if core.IsNil(decl) {
		return
	}

	switch decl := decl.(type) {
	case *ast.Struct:
		c.TypeParams(decl.TypeParams)

	case *ast.Union:
		c.TypeParams(decl.TypeParams)

	case *ast.Interface:
		c.TypeParams(decl.TypeParams)
		c.Self(nil)

	case *ast.Impl:
		c.TypeParams(decl.TypeParams)
		c.Self(decl.Type)

	case *ast.Func:
		c.TypeParams(decl.TypeParams)
		c.scopeTypes(ast.GetClosestParent[*ast.Impl](decl))
	}
}

func typeSlot(n ast.Node) (typ ast.Type, name *ast.Leaf) {
	switch n := n.(type) {
	case *ast.Var:
		return n.Type, n.Name
	case *ast.Const:
		return n.Type, n.Name_
	case *ast.GlobalVar:
		return n.Type, n.Name_
	case *ast.Param:
		return n.Type, n.Name
	case *ast.Field:
		return n.Type, n.Name
	case *ast.UnionCaseField:
		return n.Type, n.Name
	case *ast.AssociatedConst:
		return n.Type, n.Name
	case *ast.AssociatedType:
		return n.Type, n.Name
	case *ast.TypeAlias:
		return n.Type, n.Name_
	case *ast.Impl:
		return n.Type, nil
	}

	return nil, nil
}

func (c *completions) emptyTypeSlot(typ ast.Type, name *ast.Leaf, declStart core.Pos) bool {
	bad, ok := typ.(*ast.BadType)
	if !ok {
		return false
	}

	// Nameless holders ('impl'): the slot is only attempted when the BadType
	// lies past the declaration keyword. Otherwise the BadType is the recovery
	// for a failed name ('const |'), which is a name position instead.
	if name == nil || name.Token.Text == "" {
		return bad.Range().Start.GreaterThan(declStart)
	}

	// The slot must have been attempted: the BadType sits after the name
	if !bad.Range().Start.GreaterThan(name.Range().End) {
		return false
	}

	return c.cursor.GreaterThan(name.Range().End)
}

// Member expression

func (c *completions) Member(m *ast.Member) {
	// Base expression type
	info, ok := c.file.Sema.ExprInfos[m.Expr]
	if !ok || info.Invalid() {
		return
	}

	// Type environment
	if c.workspace.ctx.TypeEnv == nil {
		return
	}

	// Reference / Pointer
	typ := info.Type

	if r, ok := typ.(*types.Reference); ok {
		typ = r.Pointee
	} else if p, ok := typ.(*types.Pointer); ok {
		typ = p.Pointee
	}

	// Members
	modPath := modulePath(c.file)

	switch t := typ.(type) {
	case *types.Tuple:
		c.StructMember(t.Underlying().(*types.Struct), modPath)
	case *types.Struct:
		c.StructMember(t, modPath)
	case *types.Enum:
		c.InstanceMember(t, t.ModulePath, modPath)
	case *types.Union:
		c.InstanceMember(t, t.ModulePath, modPath)
	case *types.Interface:
		c.InterfaceMember(t)
	case *types.Param:
		c.ParamMember(t)
	}
}

func (c *completions) StructMember(t *types.Struct, modPath []string) {
	// Fields
	c.Fields(t, modPath)

	// Methods
	c.InstanceMember(t, t.ModulePath, modPath)
}

func (c *completions) Fields(t *types.Struct, modPath []string) {
	for i := range t.Fields {
		field := &t.Fields[i]

		// Visibility
		if !field.Public && !slices.Equal(t.ModulePath, modPath) {
			continue
		}

		item := protocol.CompletionItem{
			Kind:   protocol.CompletionItemKindField,
			Label:  field.Name,
			Detail: protocol.NewOptional(visibleTypeString(c.file, c.root, field.Type)),
		}

		// Documentation
		lookup := t
		if lookup.Generic != nil {
			lookup = lookup.Generic
		}

		if structNode := c.workspace.ctx.TypeEnv.GetStructNode(lookup); structNode != nil {
			for _, fieldNode := range structNode.Fields {
				if fieldNode.Name.Token.Text == field.Name {
					item.Detail = protocol.NewOptional(c.s.signature(c.file, c.root, fieldNode))
					item.Documentation = c.s.completionMarkup(symbolDocumentation(fieldNode))
					item.Tags = completionTags(fieldNode)

					break
				}
			}
		}

		c.Add(item)
	}
}

func (c *completions) InstanceMember(typ types.Type, declModPath, modPath []string) {
	for member := range c.workspace.ctx.TypeEnv.InstanceMembers(typ) {
		if !member.Symbol.Public && !slices.Equal(declModPath, modPath) {
			continue
		}

		c.Func(member.Symbol.Node, protocol.CompletionItemKindMethod)
	}
}

func (c *completions) InterfaceMember(t *types.Interface) {
	// Interface node
	inNode := c.workspace.ctx.TypeEnv.GetInterfaceNode(t)
	if inNode == nil {
		return
	}

	for _, method := range t.InstanceMethods {
		// Method AST node
		var f *ast.Func

		for _, mf := range inNode.Methods {
			if mf.Name().Token.Text == method.Name {
				f = mf
				break
			}
		}

		if f == nil {
			continue
		}

		c.Func(f, protocol.CompletionItemKindMethod)
	}
}

func (c *completions) ParamMember(t *types.Param) {
	for member := range c.workspace.ctx.TypeEnv.ParamInstanceMembers(t) {
		c.Func(member.Symbol.Node, protocol.CompletionItemKindMethod)
	}
}

// Union match pattern

func (c *completions) UnionPatternFields() bool {
	init := ast.GetClosestParent[*ast.StructInitializer](c.node)
	if init == nil {
		return false
	}

	arm, ok := init.Parent().(*ast.Arm)
	if !ok {
		return false // A constructor, not a top-level arm pattern.
	}

	match, ok := arm.Parent().(*ast.Match)
	if !ok {
		return false
	}
	if _, ok := c.file.Sema.ExprInfos[match.Value].Type.(*types.Union); !ok {
		return false
	}

	field := ast.GetClosestParent[*ast.FieldInitializer](c.node)
	if field == nil || field.Parent() != init || field.Name == nil ||
		!c.cursor.GreaterThan(field.Name.Range().End) {
		return true // The left side declares a local; no field suggestions.
	}

	c.UnionInitializerFields(init, true)
	return true // Don't fall back to expression completion for an unresolved case.
}

func (c *completions) UnionPatternCasePath() bool {
	id := ast.GetClosestParent[*ast.Identifier](c.node)
	if id == nil || len(id.Path) < 2 {
		return false
	}

	arm, ok := id.Parent().(*ast.Arm)
	if !ok {
		return false
	}

	match, ok := arm.Parent().(*ast.Match)
	if !ok {
		return false
	}

	qualifier := id.Path[len(id.Path)-2]
	if !c.cursor.GreaterThan(qualifier.Range().End) {
		return false
	}

	union, ok := c.file.Sema.ExprInfos[match.Value].Type.(*types.Union)
	if !ok {
		return false
	}

	c.UnionCases(union)
	return true
}

func (c *completions) UnionCases(union *types.Union) {
	env := c.workspace.ctx.TypeEnv
	if env == nil {
		return
	}

	// Case symbols are registered on the generic declaration.
	if union.Generic != nil {
		union = union.Generic
	}

	for member := range env.StaticMembers(union) {
		if member.Symbol.Kind == symbols.UnionCase {
			c.StaticMember(member)
		}
	}
}

// Match arm patterns

func (c *completions) MatchPattern() bool {
	arm := ast.GetClosestParent[*ast.Arm](c.node)

	var match *ast.Match

	if arm != nil {
		inPattern := false

		for _, pattern := range arm.Patterns {
			if !pattern.Range().Contains(c.cursor) {
				continue
			}

			// Allow completion while typing the first segment of a pattern,
			// but leave already-qualified / complex patterns to their own
			// contexts.
			id, ok := pattern.(*ast.Identifier)
			if !ok || len(id.Path) != 1 {
				return false
			}

			inPattern = true
		}

		if !inPattern && !core.IsNil(arm.Body) && arm.Body.Range().Contains(c.cursor) {
			return false
		}

		match = ast.GetClosestParent[*ast.Match](arm)
	} else {
		match = ast.GetClosestParent[*ast.Match](c.node)
	}

	if match == nil || !c.cursor.GreaterThan(match.Value.Range().End) {
		return false
	}

	info, ok := c.file.Sema.ExprInfos[match.Value]
	if !ok || info.Invalid() {
		return false
	}

	// Hide cases that already have arms in this match.
	for name := range c.matchedCaseNames(match) {
		c.seen[name] = struct{}{}
	}

	switch typ := info.Type.(type) {
	case *types.Union:
		c.MatchUnionCases(typ)

	case *types.Enum:
		qualifier := visibleExpressionTypeName(c.file, c.root, typ)

		for _, cas := range typ.Cases {
			detail := qualifier + "::" + cas.Name

			if node := c.enumCaseNode(typ, cas.Name); node != nil {
				detail = c.s.signature(c.file, c.root, node)
			}

			c.addMatchCase(cas.Name, qualifier+"::"+cas.Name, detail, qualifier)
		}

	case *types.Primitive:
		if typ.Kind != types.Bool {
			return false
		}

		c.AddPriority(protocol.CompletionItem{
			Kind:       protocol.CompletionItemKindValue,
			Label:      "true",
			InsertText: protocol.NewOptional("true"),
		}, completionPriorityConstant)

		c.AddPriority(protocol.CompletionItem{
			Kind:       protocol.CompletionItemKindValue,
			Label:      "false",
			InsertText: protocol.NewOptional("false"),
		}, completionPriorityConstant)

	default:
		return false
	}

	c.AddPriority(protocol.CompletionItem{
		Kind:       protocol.CompletionItemKindKeyword,
		Label:      "_",
		InsertText: protocol.NewOptional("_"),
		Detail:     protocol.NewOptional("wildcard pattern"),
	}, completionPrioritySnippet)

	return true
}

func (c *completions) MatchUnionCases(union *types.Union) {
	qualifier := visibleExpressionTypeName(c.file, c.root, union)

	cases := union.Cases
	if len(cases) == 0 && union.Generic != nil {
		cases = union.Generic.Cases
	}

	for _, cas := range cases {
		detail := qualifier + "::" + cas.Name

		if node := c.unionCaseNode(union, cas.Name); node != nil {
			detail = c.s.signature(c.file, c.root, node)
		}

		c.addMatchCase(cas.Name, qualifier+"::"+cas.Name, detail, qualifier)
	}
}

func (c *completions) addMatchCase(name, insert, detail, description string) {
	item := protocol.CompletionItem{
		Kind:       protocol.CompletionItemKindEnumMember,
		Label:      name,
		Detail:     protocol.NewOptional(detail),
		InsertText: protocol.NewOptional(insert),
	}

	c.setLabelDetails(&item, "", description)
	c.AddPriority(item, completionPriorityConstant)
}

func (c *completions) unionCaseNode(union *types.Union, name string) *ast.UnionCase {
	lookup := union

	if union.Generic != nil {
		lookup = union.Generic
	}

	node := c.workspace.ctx.TypeEnv.GetUnionNode(lookup)
	if node == nil {
		return nil
	}

	for _, cas := range node.Cases {
		if cas.Name.Token.Text == name {
			return cas
		}
	}

	return nil
}

func (c *completions) enumCaseNode(enum *types.Enum, name string) *ast.EnumCase {
	node := c.workspace.ctx.TypeEnv.GetEnumNode(enum)
	if node == nil {
		return nil
	}

	for _, cas := range node.Cases {
		if cas.Name.Token.Text == name {
			return cas
		}
	}

	return nil
}

func (c *completions) matchedCaseNames(match *ast.Match) map[string]struct{} {
	names := make(map[string]struct{})

	for _, arm := range match.Arms {
		patterns := c.file.Sema.ArmPatterns[arm]

		if len(patterns) > 0 {
			for _, pattern := range patterns {
				switch p := pattern.(type) {
				case *sema.UnionPattern:
					if p.Case != nil {
						names[p.Case.Name] = struct{}{}
					}

				case *sema.ExprPattern:
					if info, ok := c.file.Sema.ExprInfos[p.Expr]; ok {
						switch node := info.Node.(type) {
						case *ast.EnumCase:
							names[node.Name.Token.Text] = struct{}{}

						case *ast.UnionCase:
							names[node.Name.Token.Text] = struct{}{}
						}
					}

					recordExprPatternName(names, p.Expr)
				}
			}

			continue
		}

		for _, pattern := range arm.Patterns {
			recordExprPatternName(names, pattern)
		}
	}

	return names
}

func recordExprPatternName(names map[string]struct{}, expr ast.Expr) {
	switch e := expr.(type) {
	case *ast.Identifier:
		if len(e.Path) > 0 {
			name := e.Path[len(e.Path)-1].Name.Token.Text
			if name != "_" {
				names[name] = struct{}{}
			}
		}

	case *ast.StructInitializer:
		if typ, ok := e.Type.(*ast.IdentifierType); ok && len(typ.Path) > 0 {
			names[typ.Path[len(typ.Path)-1].Name.Token.Text] = struct{}{}
		}

	case *ast.Bool:
		if e.Value {
			names["true"] = struct{}{}
		} else {
			names["false"] = struct{}{}
		}
	}
}

// Field lists

func (c *completions) FieldList() bool {
	// Owning field list
	var initializer *ast.StructInitializer
	var fields []*ast.FieldInitializer
	var typ types.Type

	if fi := ast.GetClosestParent[*ast.FieldInitializer](c.node); fi != nil {
		// Field name position (a real name with the cursor past it is a value position)
		if fi.Name != nil && fi.Name.Token.Text != "" && c.cursor.GreaterThan(fi.Name.Range().End) {
			return false
		}

		switch owner := fi.Parent().(type) {
		case *ast.StructInitializer:
			initializer = owner
			fields = owner.Fields
			typ = c.InitializerType(owner.Type)

		case *ast.With:
			fields = owner.Fields
			typ = c.WithType(owner)

		default:
			return false
		}
	} else {
		// Empty list zone: the node is the anchor itself
		switch anchor := c.node.(type) {
		case *ast.StructInitializer:
			initializer = anchor
			fields = anchor.Fields
			typ = c.InitializerType(anchor.Type)

		case *ast.With:
			fields = anchor.Fields
			typ = c.WithType(anchor)

		default:
			return false
		}
	}

	// Union
	if initializer != nil && c.UnionInitializerFields(initializer, false) {
		return true
	}

	// Alias
	if a, ok := typ.(*types.Alias); ok {
		typ = a.Type
	}

	// Struct type
	t, ok := typ.(*types.Struct)
	if !ok {
		return false
	}

	// Hide fields that are already initialized
	for _, field := range fields {
		if field.Name != nil && field.Name.Token.Text != "" {
			c.seen[field.Name.Token.Text] = struct{}{}
		}
	}

	// Fields
	c.Fields(t, modulePath(c.file))
	return true
}

// OffsetOfField provides field completions for the field argument of offsetof.
func (c *completions) OffsetOfField() bool {
	offset := ast.GetClosestParent[*ast.OffsetOf](c.node)
	if offset == nil || core.IsNil(offset.Type) || !c.cursor.GreaterThan(offset.Type.Range().End) {
		return false
	}

	typ, ok := c.file.Sema.NodeTypes[offset.Type]
	if !ok {
		if id, ok := offset.Type.(*ast.IdentifierType); ok {
			typ, ok = resolveIdentifierType(c.file, id)
		}
	}

	if !ok {
		return false
	}

	if alias, ok := typ.(*types.Alias); ok {
		typ = alias.Type
	}

	switch t := typ.(type) {
	case *types.Struct:
		c.Fields(t, modulePath(c.file))

	case *types.Tuple:
		c.Fields(t.Underlying().(*types.Struct), modulePath(c.file))

	default:
		return false
	}

	return true
}

func (c *completions) InitializerType(typeAst ast.Type) types.Type {
	switch t := typeAst.(type) {
	case *ast.IdentifierType:
		if typ, ok := resolveIdentifierType(c.file, t); ok {
			return typ
		}

		return nil

	case *ast.SelfType:
		return c.s.resolveSelf(c.file, t)
	}

	if core.IsNil(typeAst) {
		return nil
	}

	return c.file.Sema.NodeTypes[typeAst]
}

func (c *completions) WithType(w *ast.With) types.Type {
	info, ok := c.file.Sema.ExprInfos[w.Expr]
	if !ok || info.Invalid() {
		return nil
	}

	// Reference / Pointer (sema requires a plain struct value, completion stays forgiving)
	typ := info.Type

	if r, ok := typ.(*types.Reference); ok {
		typ = r.Pointee
	} else if p, ok := typ.(*types.Pointer); ok {
		typ = p.Pointee
	}

	return typ
}

func (c *completions) UnionInitializerFields(initializer *ast.StructInitializer, isPattern bool) bool {
	info, ok := c.file.Sema.ExprInfos[initializer]
	if !ok || info.Symbol != symbols.UnionCase {
		return false
	}

	union, ok := info.Type.(*types.Union)
	if !ok {
		return false
	}

	caseNode, ok := info.Node.(*ast.UnionCase)
	if !ok || caseNode == nil {
		return false
	}

	cas := union.Case(caseNode.Name.Token.Text)
	if cas == nil {
		return false
	}

	// Hide fields that are already initialized.
	if !isPattern {
		for _, field := range initializer.Fields {
			if field.Name != nil && field.Name.Token.Text != "" {
				c.seen[field.Name.Token.Text] = struct{}{}
			}
		}
	}

	for _, field := range cas.Fields {
		item := protocol.CompletionItem{
			Kind:   protocol.CompletionItemKindField,
			Label:  field.Name,
			Detail: protocol.NewOptional(visibleTypeString(c.file, c.root, field.Type)),
		}

		if node := caseNode.Field(field.Name); node != nil {
			item.Detail = protocol.NewOptional(c.s.signature(c.file, c.root, node))
			item.Documentation = c.s.completionMarkup(symbolDocumentation(node))
		}

		c.Add(item)
	}

	return true
}

// Enclosing declarations

func (c *completions) EnclosingDecl(decl ast.Decl) {
	if core.IsNil(decl) {
		return
	}

	switch decl := decl.(type) {
	case *ast.Struct:
		c.TypeParams(decl.TypeParams)

	case *ast.Union:
		c.TypeParams(decl.TypeParams)

	case *ast.Interface:
		c.TypeParams(decl.TypeParams)
		c.Self(nil)
		c.EnclosingAssociatedType(decl.AssociatedTypes)
		c.EnclosingAssociatedConst(decl.AssociatedConsts)

	case *ast.Impl:
		c.TypeParams(decl.TypeParams)
		c.Self(decl.Type)
		c.EnclosingAssociatedType(decl.AssociatedTypes)
		c.EnclosingAssociatedConst(decl.AssociatedConsts)

	case *ast.Func:
		if impl := ast.GetClosestParent[*ast.Impl](decl); impl != nil {
			c.EnclosingDecl(impl)
		} else if in := ast.GetClosestParent[*ast.Interface](decl); in != nil {
			c.EnclosingDecl(in)
		}

		c.TypeParams(decl.TypeParams)
		c.EnclosingReceiver(decl.Receiver)

		if block := ast.GetClosestParent[*ast.Block](c.node); block != nil {
			c.EnclosingLocalVar(c.node)
		}

		c.EnclosingParam(decl.Params)
	}
}

func (c *completions) EnclosingAssociatedType(assocTypes []*ast.AssociatedType) {
	for _, assocType := range assocTypes {
		c.AssociatedType(c.file, assocType)
	}
}

func (c *completions) EnclosingAssociatedConst(assocConsts []*ast.AssociatedConst) {
	for _, assocConst := range assocConsts {
		c.AssociatedConst(c.file, assocConst)
	}
}

func (c *completions) EnclosingLocalVar(node ast.Node) {
	var child ast.Node

	for ; !core.IsNil(node); child, node = node, node.Parent() {
		switch scope := node.(type) {
		case *ast.Block:
			// Deferred statements are analyzed at the end of their scope, so they
			// can reference locals declared later in the same block.
			_, inDefer := child.(*ast.Defer)

			for _, stmt := range scope.Stmts {
				if !inDefer && (stmt == child || stmt.Range().Start.GreaterThan(c.cursor)) {
					break
				}

				if local, ok := stmt.(*ast.Var); ok {
					c.addLocalVar(local, inDefer)
				}
			}

		case *ast.For:
			local, ok := scope.Initializer.(*ast.Var)
			if !ok {
				break
			}

			// The variable is not in scope inside its own initializer expression.
			if !core.IsNil(local.Initializer) && local.Initializer.Range().Contains(c.cursor) {
				break
			}

			c.addLocalVar(local, false)

		case *ast.ForEach:
			if child == scope.Body {
				c.addLocalVar(scope.Binding, false)
			}

		case *ast.Arm:
			if child == scope.Body {
				c.EnclosingArmBindings(scope)
			}
		}
	}
}

func (c *completions) addLocalVar(local *ast.Var, allowUndeclared bool) {
	if local == nil || local.Name == nil || local.Name.Token.Text == "" {
		return
	}
	if !allowUndeclared && !c.cursor.GreaterThan(local.Name.Range().End) {
		return
	}

	c.AddPriority(protocol.CompletionItem{
		Kind:   protocol.CompletionItemKindVariable,
		Label:  local.Name.Token.Text,
		Detail: protocol.NewOptional(c.s.signature(c.file, c.root, local)),
	}, completionPriorityLocal)
}

func (c *completions) EnclosingArmBindings(arm *ast.Arm) {
	patterns := c.file.Sema.ArmPatterns[arm]
	if len(patterns) != 1 {
		return
	}

	pattern, ok := patterns[0].(*sema.UnionPattern)
	if !ok {
		return
	}

	for _, binding := range pattern.Bindings {
		typ := c.file.Sema.NodeTypes[binding.Local]
		if typ == nil || typ == types.Invalid {
			continue
		}

		c.AddPriority(protocol.CompletionItem{
			Kind:   protocol.CompletionItemKindVariable,
			Label:  binding.Local.Token.Text,
			Detail: protocol.NewOptional(visibleTypeString(c.file, c.root, typ)),
		}, completionPriorityLocal)
	}
}

func (c *completions) EnclosingParam(params []*ast.Param) {
	for _, param := range params {
		c.AddPriority(protocol.CompletionItem{
			Kind:   protocol.CompletionItemKindVariable,
			Label:  param.Name.Token.Text,
			Detail: protocol.NewOptional(c.s.signature(c.file, c.root, param)),
		}, completionPriorityParam)
	}
}

func (c *completions) EnclosingReceiver(receiver *ast.Receiver) {
	if receiver == nil {
		return
	}

	prefix := "&"

	if receiver.Mutable {
		prefix = "mut &"
	}

	detail := ""

	if impl := ast.GetClosestParent[*ast.Impl](receiver); impl != nil {
		detail = prefix + typeString(c.file, c.root, impl, impl.Type)
	} else if in := ast.GetClosestParent[*ast.Interface](receiver); in != nil {
		if typ, ok := c.file.Sema.NodeTypes[in]; ok {
			if inTyp, ok := typ.(*types.Interface); ok && inTyp.SelfParam != nil {
				detail = prefix + visibleTypeString(c.file, c.root, inTyp.SelfParam)
			}
		}

		if detail == "" {
			detail = prefix + "Self"
		}
	} else {
		// Parse error recovery can leave a receiver without an enclosing
		// impl or interface. Don't offer 'self' in that case.
		return
	}

	c.AddPriority(protocol.CompletionItem{
		Kind:   protocol.CompletionItemKindVariable,
		Label:  "self",
		Detail: protocol.NewOptional(detail),
	}, completionPriorityParam)
}

// Utils

func (c *completions) Keywords() {
	if core.IsNil(c.node) {
		c.topLevelKeywords()
		return
	}

	inBlock := ast.GetClosestParent[*ast.Block](c.node) != nil
	inExpression := ast.GetClosestParent[ast.Expr](c.node) != nil || c.inExpressionSlot()
	impl := ast.GetClosestParent[*ast.Impl](c.node)
	iface := ast.GetClosestParent[*ast.Interface](c.node)
	inTypeBody := ast.GetClosestParent[*ast.Struct](c.node) != nil ||
		ast.GetClosestParent[*ast.Union](c.node) != nil ||
		ast.GetClosestParent[*ast.Enum](c.node) != nil

	switch {
	case inBlock:
		c.addKeyword("var", "")
		c.addKeyword("if", "if ($1)")
		c.addKeyword("match", "match ($1)")
		c.addKeyword("while", "while ($1)")
		c.addKeyword("for", "for ($1)")
		c.addKeyword("defer", "defer $1")
		c.addKeyword("return", "return $1")
		c.addKeyword("break", "")
		c.addKeyword("continue", "")

	case inExpression:
		// Expression keywords are added below.

	case impl != nil:
		c.addKeyword("pub", "")
		c.addKeyword("func", "")
		c.addKeyword("const", "")
		c.addKeyword("type", "")

	case iface != nil:
		c.addKeyword("func", "")
		c.addKeyword("const", "")
		c.addKeyword("type", "")

	case inTypeBody:
		// No declaration keywords inside struct/union/enum member lists.

	default:
		c.topLevelKeywords()
	}

	if inExpression || c.exprContext {
		c.addKeyword("true", "")
		c.addKeyword("false", "")
		c.addKeyword("null", "")
		c.addKeyword("with", "")
		c.addKeyword("as", "")
		c.addKeyword("or", "")
	}
}

func (c *completions) inExpressionSlot() bool {
	for n := c.node; !core.IsNil(n); n = n.Parent() {
		switch node := n.(type) {
		case *ast.Var:
			if !core.IsNil(node.Initializer) && c.cursor.GreaterThan(slotStart(node.Name, node.Type)) {
				return true
			}

		case *ast.Const:
			if !core.IsNil(node.Value) && c.cursor.GreaterThan(slotStart(node.Name_, node.Type)) {
				return true
			}

		case *ast.GlobalVar:
			if !core.IsNil(node.Initializer) && c.cursor.GreaterThan(slotStart(node.Name_, node.Type)) {
				return true
			}

		case *ast.AssociatedConst:
			if !core.IsNil(node.Value) && c.cursor.GreaterThan(slotStart(node.Name, node.Type)) {
				return true
			}

		case *ast.EnumCase:
			if !core.IsNil(node.Value) && c.cursor.GreaterThan(node.Name.Range().End) {
				return true
			}

		case *ast.FieldInitializer:
			if !core.IsNil(node.Value) && node.Name != nil && c.cursor.GreaterThan(node.Name.Range().End) {
				return true
			}

		case *ast.Call:
			if c.cursor.GreaterThan(node.Callee.Range().End) {
				return true
			}
		}
	}

	return false
}

func slotStart(name *ast.Leaf, typ ast.Type) core.Pos {
	if name == nil {
		return core.Pos{}
	}

	start := name.Range().End

	if !core.IsNil(typ) && typ.Range().End.GreaterThan(start) {
		start = typ.Range().End
	}

	return start
}

func (c *completions) topLevelKeywords() {
	c.addKeyword("mod", "")
	c.addKeyword("import", "")
	c.addKeyword("pub", "")
	c.addKeyword("struct", "")
	c.addKeyword("enum", "")
	c.addKeyword("union", "")
	c.addKeyword("interface", "")
	c.addKeyword("impl", "")
	c.addKeyword("type", "")
	c.addKeyword("const", "")
	c.addKeyword("var", "")
	c.addKeyword("func", "")
}

func (c *completions) addKeyword(label, snippet string) {
	item := protocol.CompletionItem{
		Kind:  protocol.CompletionItemKindKeyword,
		Label: label,
	}

	if snippet != "" && c.s.completionSnippets {
		item.InsertTextFormat = protocol.InsertTextFormatSnippet
		item.InsertText = protocol.NewOptional(snippet)
	}

	c.AddPriority(item, completionPrioritySnippet)
}

func (c *completions) ExprSnippets() {
	if !c.s.completionSnippets {
		return
	}

	c.Add(protocol.CompletionItem{
		Kind:             protocol.CompletionItemKindSnippet,
		Label:            "sizeof",
		InsertTextFormat: protocol.InsertTextFormatSnippet,
		InsertText:       protocol.NewOptional("sizeof(${1:type})"),
	})

	c.Add(protocol.CompletionItem{
		Kind:             protocol.CompletionItemKindSnippet,
		Label:            "alignof",
		InsertTextFormat: protocol.InsertTextFormatSnippet,
		InsertText:       protocol.NewOptional("alignof(${1:type})"),
	})

	c.Add(protocol.CompletionItem{
		Kind:             protocol.CompletionItemKindSnippet,
		Label:            "offsetof",
		InsertTextFormat: protocol.InsertTextFormatSnippet,
		InsertText:       protocol.NewOptional("offsetof(${1:type}, ${2:field})"),
	})

	c.Add(protocol.CompletionItem{
		Kind:             protocol.CompletionItemKindSnippet,
		Label:            "typeof",
		InsertTextFormat: protocol.InsertTextFormatSnippet,
		InsertText:       protocol.NewOptional("typeof(${1:type})"),
	})
}

func (c *completions) AssociatedConst(file *project.File, assoc *ast.AssociatedConst) {
	c.Add(protocol.CompletionItem{
		Kind:          protocol.CompletionItemKindConstant,
		Label:         assoc.Name.Token.Text,
		Detail:        protocol.NewOptional(c.s.signature(c.file, c.root, assoc)),
		Documentation: c.s.completionMarkup(symbolDocumentation(assoc)),
		Tags:          completionTags(assoc),
	})
}

func (c *completions) AssociatedType(file *project.File, assoc *ast.AssociatedType) {
	item := protocol.CompletionItem{
		Kind:          protocol.CompletionItemKindTypeParameter,
		Label:         assoc.Name.Token.Text,
		Detail:        protocol.NewOptional(c.s.signature(c.file, c.root, assoc)),
		Documentation: c.s.completionMarkup(symbolDocumentation(assoc)),
		Tags:          completionTags(assoc),
	}

	if !core.IsNil(assoc.Type) {
		item.Kind = getAstTypeCompletionKind(file, assoc.Type)
	}

	c.Add(item)
}

func (c *completions) Self(parent ast.Type) {
	detail := ""

	if !core.IsNil(parent) {
		detail = typeString(c.file, c.root, nil, parent)
	}

	c.Add(protocol.CompletionItem{
		Kind:   protocol.CompletionItemKindKeyword,
		Label:  "Self",
		Detail: protocol.NewOptional(detail),
	})
}

func (c *completions) TypeParams(params []*ast.TypeParam) {
	for _, param := range params {
		c.Add(protocol.CompletionItem{
			Kind:   protocol.CompletionItemKindTypeParameter,
			Label:  param.Name.Token.Text,
			Detail: protocol.NewOptional(c.s.signature(c.file, c.root, param)),
		})
	}
}

func (c *completions) Func(node ast.Node, kind protocol.CompletionItemKind) {
	f, ok := node.(*ast.Func)
	if !ok {
		return
	}

	// Declaration file
	declFile, locker := c.s.getFile(ast.GetFile(f).Path)
	if declFile == nil {
		return
	}

	locker.Lock()
	defer locker.Unlock()

	// Completion
	c.Decl(declFile, f, kind)
}

func (c *completions) TypeMember(typ types.Type) {
	// Alias
	if a, ok := typ.(*types.Alias); ok {
		typ = a.Type
	}

	// Type environment
	if c.workspace.ctx.TypeEnv == nil {
		return
	}

	// Constrained type parameter: merged scope of all constraints
	if tp, ok := typ.(*types.Param); ok {
		if scope, ok := c.workspace.ctx.TypeEnv.GetTypeScope(tp).(symbols.SymbolScope); ok {
			for _, symbol := range scope {
				c.StaticMember(sema.MemberSymbol{Symbol: symbol, Type: symbol.Type})
			}
		}

		return
	}

	// Interface statics are registered under the canonical variant
	if in, ok := typ.(*types.Interface); ok {
		typ = in.AsImmutable()
	}

	// Registered static members
	for member := range c.workspace.ctx.TypeEnv.StaticMembers(typ) {
		c.StaticMember(member)
	}
}

func (c *completions) StaticMember(member sema.MemberSymbol) {
	switch member.Symbol.Kind {
	// Static method
	case symbols.Func:
		c.Func(member.Symbol.Node, protocol.CompletionItemKindFunction)

	// Enum case
	case symbols.EnumCase:
		item := protocol.CompletionItem{
			Kind:          protocol.CompletionItemKindEnumMember,
			Label:         member.Symbol.Name,
			Detail:        protocol.NewOptional(c.s.signature(c.file, c.root, member.Symbol.Node)),
			Documentation: c.s.completionMarkup(symbolDocumentation(member.Symbol.Node)),
			Tags:          completionTags(member.Symbol.Node),
		}

		if cas, ok := member.Symbol.Node.(*ast.EnumCase); ok {
			item.Label = cas.Name.Token.Text
		}

		c.Add(item)

	// Union case
	case symbols.UnionCase:
		item := protocol.CompletionItem{
			Kind:          protocol.CompletionItemKindEnumMember,
			Label:         member.Symbol.Name,
			Detail:        protocol.NewOptional(c.s.signature(c.file, c.root, member.Symbol.Node)),
			Documentation: c.s.completionMarkup(symbolDocumentation(member.Symbol.Node)),
			Tags:          completionTags(member.Symbol.Node),
		}

		if cas, ok := member.Symbol.Node.(*ast.UnionCase); ok {
			item.Label = cas.Name.Token.Text
		}

		c.Add(item)

	// Associated constant
	case symbols.AssociatedConst:
		if assoc, ok := member.Symbol.Node.(*ast.AssociatedConst); ok {
			if declFile, locker := c.s.getFile(ast.GetFile(assoc).Path); declFile != nil {
				locker.Lock()
				c.AssociatedConst(declFile, assoc)
				locker.Unlock()

				return
			}
		}

		c.Add(protocol.CompletionItem{
			Kind:   protocol.CompletionItemKindConstant,
			Label:  member.Symbol.Name,
			Detail: protocol.NewOptional(visibleTypeString(c.file, c.root, member.Type)),
			Tags:   completionTags(member.Symbol.Node),
		})

	// Associated type
	case symbols.TypeParam:
		if assoc, ok := member.Symbol.Node.(*ast.AssociatedType); ok {
			if declFile, locker := c.s.getFile(ast.GetFile(assoc).Path); declFile != nil {
				locker.Lock()
				c.AssociatedType(declFile, assoc)
				locker.Unlock()

				return
			}
		}

		c.Add(protocol.CompletionItem{
			Kind:  protocol.CompletionItemKindTypeParameter,
			Label: member.Symbol.Name,
			Tags:  completionTags(member.Symbol.Node),
		})

	default:
	}
}

const (
	completionPriorityLocal    = 0
	completionPriorityParam    = 5
	completionPriorityField    = 10
	completionPriorityFunction = 20
	completionPriorityType     = 30
	completionPriorityConstant = 40
	completionPriorityModule   = 50
	completionPrioritySnippet  = 60
)

func (c *completions) Add(item protocol.CompletionItem) {
	c.AddPriority(item, completionPriorityForKind(item.Kind))
}

func (c *completions) AddPriority(item protocol.CompletionItem, priority int) {
	if _, ok := c.seen[item.Label]; ok {
		return
	}

	c.seen[item.Label] = struct{}{}
	item.SortText = protocol.NewOptional(fmt.Sprintf("%02d_%s", priority, strings.ToLower(item.Label)))

	c.setCommitCharacters(&item)
	c.items = append(c.items, item)
}

func completionPriorityForKind(kind protocol.CompletionItemKind) int {
	switch kind {
	case protocol.CompletionItemKindField, protocol.CompletionItemKindVariable:
		return completionPriorityField

	case protocol.CompletionItemKindFunction, protocol.CompletionItemKindMethod:
		return completionPriorityFunction

	case protocol.CompletionItemKindClass, protocol.CompletionItemKindStruct,
		protocol.CompletionItemKindEnum, protocol.CompletionItemKindInterface,
		protocol.CompletionItemKindTypeParameter:
		return completionPriorityType

	case protocol.CompletionItemKindConstant, protocol.CompletionItemKindEnumMember:
		return completionPriorityConstant

	case protocol.CompletionItemKindModule:
		return completionPriorityModule

	case protocol.CompletionItemKindKeyword, protocol.CompletionItemKindSnippet:
		return completionPrioritySnippet

	default:
		return completionPriorityConstant
	}
}

func (c *completions) setCommitCharacters(item *protocol.CompletionItem) {
	if !c.s.completionCommitCharacters || len(item.CommitCharacters) > 0 {
		return
	}

	switch item.Kind {
	case protocol.CompletionItemKindField, protocol.CompletionItemKindMethod,
		protocol.CompletionItemKindProperty, protocol.CompletionItemKindVariable,
		protocol.CompletionItemKindConstant, protocol.CompletionItemKindEnumMember:
		item.CommitCharacters = []string{"."}

	case protocol.CompletionItemKindFunction:
		if c.exprContext {
			if _, hasInsertText := item.InsertText.Get(); !hasInsertText {
				item.CommitCharacters = []string{"("}
			}
		}
	}
}

func (c *completions) setLabelDetails(item *protocol.CompletionItem, detail, description string) {
	if !c.s.completionLabelDetails || (detail == "" && description == "") {
		return
	}

	labelDetails := &protocol.CompletionItemLabelDetails{}

	if detail != "" {
		labelDetails.Detail = &detail
	}

	if description != "" {
		labelDetails.Description = &description
	}

	item.LabelDetails = labelDetails
}

func (c *completions) Build() *protocol.CompletionList {
	if editRange, ok := c.wordRange(); ok {
		for i := range c.items {
			if c.items[i].TextEdit != nil {
				continue
			}

			text := c.items[i].Label

			if insert, ok := c.items[i].InsertText.Get(); ok {
				text = insert
			}

			c.items[i].TextEdit = &protocol.TextEdit{
				Range:   editRange,
				NewText: text,
			}
		}
	}

	return &protocol.CompletionList{
		IsIncomplete: false,
		Items:        c.items,
	}
}

func (c *completions) wordRange() (protocol.Range, bool) {
	source, ok := c.file.Source.(*Source)
	if !ok {
		return protocol.Range{}, false
	}

	line, byteOffset, ok := sourcePos(source, c.requestCursor)
	if !ok {
		return protocol.Range{}, false
	}

	text := source.lines[line]
	start := byteOffset

	for start > 0 && isIdentifierByte(text[start-1]) {
		start--
	}

	startColumn := uint32(utf8.RuneCount(text[:start])) + 1

	return protocol.Range{
		Start: protocol.Position{
			Line:      c.requestCursor.Line - 1,
			Character: startColumn - 1,
		},
		End: toLspPos(c.requestCursor),
	}, true
}

func isIdentifierByte(b byte) bool {
	return b == '_' || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

func validLeaves(leaves []*ast.Leaf) []*ast.Leaf {
	valid := make([]*ast.Leaf, 0, len(leaves))

	for _, leaf := range leaves {
		if leaf.Token.Text != "" {
			valid = append(valid, leaf)
		}
	}

	return valid
}

func modulePath(file *project.File) []string {
	path := make([]string, 0, len(file.Ast.Mod.Path))

	for _, entry := range file.Ast.Mod.Path {
		path = append(path, entry.Token.Text)
	}

	return path
}

func moduleDetail(module *project.Module) string {
	var modules []*project.Module

	modules = append(modules, module)

	for module.Parent != nil {
		module = module.Parent
		modules = append(modules, module)
	}

	var detail strings.Builder

	for _, module := range slices.Backward(modules) {
		if detail.Len() > 0 {
			detail.WriteString("::")
		}

		detail.WriteString(module.Name)
	}

	return detail.String()
}

func snapCursorLeft(file *project.File, cursor core.Pos) core.Pos {
	source, ok := file.Source.(*Source)
	if !ok {
		return cursor
	}

	lineIdx, byteOffset, ok := sourcePos(source, cursor)
	if !ok {
		return cursor
	}

	line := source.lines[lineIdx]

	// Scan back over spaces and tabs
	whitespace := 0

	for byteOffset-whitespace > 0 {
		if ch := line[byteOffset-whitespace-1]; ch != ' ' && ch != '\t' {
			break
		}

		whitespace++
	}

	cursor.Column -= uint32(whitespace)
	return cursor
}

// sourceBetween returns the source text in [start, end).
func (c *completions) sourceBetween(start, end core.Pos) ([]byte, bool) {
	source, ok := c.file.Source.(*Source)
	if !ok {
		return nil, false
	}

	startLine, startByte, ok := sourcePos(source, start)
	if !ok {
		return nil, false
	}

	endLine, endByte, ok := sourcePos(source, end)
	if !ok || startLine > endLine || (startLine == endLine && startByte > endByte) {
		return nil, false
	}

	if startLine == endLine {
		return source.lines[startLine][startByte:endByte], true
	}

	var text []byte

	text = append(text, source.lines[startLine][startByte:]...)

	for line := startLine + 1; line < endLine; line++ {
		text = append(text, source.lines[line]...)
	}

	text = append(text, source.lines[endLine][:endByte]...)
	return text, true
}

// sourcePos converts a cursor position to a (line index, byte offset) pair.
func sourcePos(source *Source, cursor core.Pos) (int, int, bool) {
	if cursor.Line < 1 || cursor.Line > uint32(len(source.lines)) {
		return 0, 0, false
	}

	line := source.lines[cursor.Line-1]

	byteOffset := 0

	for column := uint32(1); column < cursor.Column; column++ {
		_, size := utf8.DecodeRune(line[byteOffset:])
		if size == 0 {
			return 0, 0, false
		}

		byteOffset += size
	}

	return int(cursor.Line) - 1, byteOffset, true
}

func (s *Server) completionMarkup(documentation []*ast.Leaf) *protocol.MarkupContent {
	content := s.markup(documentation)

	if s.completionDocumentationMarkdown {
		content.Kind = protocol.MarkupKindMarkdown
	}

	return content
}

func (c *completions) Decl(file *project.File, decl ast.Decl, overrideKind protocol.CompletionItemKind) {
	if decl.Name() == nil {
		return
	}

	signature := c.s.signature(c.file, c.root, decl)

	item := protocol.CompletionItem{
		Label:         decl.Name().Token.Text,
		Detail:        protocol.NewOptional(signature),
		Documentation: c.s.completionMarkup(symbolDocumentation(decl)),
		Tags:          completionTags(decl),
	}

	labelDetails := ""
	module := strings.Join(modulePath(file), "::")

	switch decl := decl.(type) {
	case *ast.TypeAlias:
		item.Kind = getAstTypeCompletionKind(file, decl.Type)
		labelDetails = typeParamsSuffix(decl.TypeParams)

	case *ast.Struct:
		item.Kind = protocol.CompletionItemKindStruct
		labelDetails = typeParamsSuffix(decl.TypeParams)

	case *ast.Enum:
		item.Kind = protocol.CompletionItemKindEnum

	case *ast.Union:
		item.Kind = protocol.CompletionItemKindEnum
		labelDetails = typeParamsSuffix(decl.TypeParams)

	case *ast.Interface:
		item.Kind = protocol.CompletionItemKindInterface
		labelDetails = typeParamsSuffix(decl.TypeParams)

	case *ast.Const:
		item.Kind = protocol.CompletionItemKindConstant
		item.CommitCharacters = []string{"."}

	case *ast.GlobalVar:
		item.Kind = protocol.CompletionItemKindVariable
		item.CommitCharacters = []string{"."}

	case *ast.Func:
		item.Kind = protocol.CompletionItemKindFunction
		labelDetails = strings.TrimPrefix(signature, "func "+item.Label)

		if text, format := c.functionInsertText(decl); text != "" {
			item.InsertText = protocol.NewOptional(text)

			if format != 0 {
				item.InsertTextFormat = format
			}
		}

	default:
		return
	}

	if overrideKind != 0 {
		item.Kind = overrideKind
	}

	c.setLabelDetails(&item, labelDetails, module)
	c.Add(item)
}

// functionInsertText returns the text inserted when a function or method is
// completed in an expression position, together with its insert-text format.
// Generic functions require explicit type arguments in Fireball, so the
// regular 'name($1)' form would produce invalid code for them.
func (c *completions) functionInsertText(decl *ast.Func) (string, protocol.InsertTextFormat) {
	if !c.exprContext {
		return "", 0
	}

	label := decl.Name().Token.Text
	generic := len(decl.TypeParams) > 0
	noArgs := len(decl.Params) == 0 && !decl.VarArgs

	if generic {
		if c.s.completionSnippets {
			if noArgs {
				return label + ":[$1]()", protocol.InsertTextFormatSnippet
			}

			return label + ":[$1]($2)", protocol.InsertTextFormatSnippet
		}

		// Without snippet support, inserting a partial type-argument list is
		// worse than leaving the name for the user to complete.
		return label, protocol.InsertTextFormatPlainText
	}

	if noArgs {
		return label + "()", protocol.InsertTextFormatPlainText
	}

	if c.s.completionSnippets {
		return label + "($1)", protocol.InsertTextFormatSnippet
	}

	return label + "()", protocol.InsertTextFormatPlainText
}

func completionTags(node ast.Node) []protocol.CompletionItemTag {
	holder, ok := node.(ast.AttributeHolder)
	if !ok || core.IsNil(holder) {
		return nil
	}

	if ast.GetAttribute[*ast.Deprecated](holder) != nil {
		return []protocol.CompletionItemTag{protocol.CompletionItemTagDeprecated}
	}

	return nil
}

func getAstTypeCompletionKind(file *project.File, typ ast.Type) protocol.CompletionItemKind {
	switch typ.(type) {
	case *ast.PrimitiveType:
		return protocol.CompletionItemKindClass
	case *ast.FuncType:
		return protocol.CompletionItemKindFunction
	case *ast.IdentifierType:
		return getTypeCompletionKind(file.Sema.NodeTypes[typ])
	case *ast.OptionType, *ast.SliceType, *ast.VariadicType:
		return protocol.CompletionItemKindStruct
	default:
		return protocol.CompletionItemKindText
	}
}

func getTypeCompletionKind(typ types.Type) protocol.CompletionItemKind {
	switch typ.(type) {
	case *types.Primitive:
		return protocol.CompletionItemKindClass
	case *types.Struct:
		return protocol.CompletionItemKindStruct
	case *types.Enum:
		return protocol.CompletionItemKindEnum
	case *types.Interface:
		return protocol.CompletionItemKindInterface
	case *types.Func:
		return protocol.CompletionItemKindFunction
	default:
		return protocol.CompletionItemKindText
	}
}
