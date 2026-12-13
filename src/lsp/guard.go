package lsp

import (
	"context"
	"fmt"
	"log/slog"
	"path"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"go.lsp.dev/protocol"
)

const (
	// panicCooldown is how long an identical panic message is suppressed after it
	// was last shown to the user.
	panicCooldown = 30 * time.Second

	// panicMessageMaxLen limits how much of a panic value ends up in a toast.
	panicMessageMaxLen = 300

	// panicSiteMaxLen limits the stack frame shown in a toast.
	panicSiteMaxLen = 120
)

// panicReporter decides whether a recovered panic should be surfaced to the user
// and reports it through the LSP window messages.
type panicReporter struct {
	mu sync.Mutex

	lastMessage string
	lastShown   time.Time
}

// shouldShow reports whether message should be shown again. Identical messages
// are suppressed for panicCooldown, different ones are shown immediately.
func (r *panicReporter) shouldShow(message string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	if message == r.lastMessage && time.Since(r.lastShown) < panicCooldown {
		return false
	}

	r.lastMessage = message
	r.lastShown = time.Now()

	return true
}

// guard recovers panics thrown by LSP handlers. Without it a single panic (for
// example an internal compiler panic while parsing half typed code) is caught by
// the jsonrpc2 connection, which then fails the whole connection and leaves the
// editor with a server that never answers again.
func guard[T any](ctx context.Context, reporter *panicReporter, method string, notification bool, fn func() (T, error)) (result T, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			var zero T
			result = zero

			failure := reportPanic(ctx, reporter, method, recovered)

			if !notification {
				err = failure
			}
		}
	}()

	return fn()
}

// guardErr is guard for handlers that only return an error.
func guardErr(ctx context.Context, reporter *panicReporter, method string, notification bool, fn func() error) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			failure := reportPanic(ctx, reporter, method, recovered)

			if !notification {
				err = failure
			}
		}
	}()

	return fn()
}

// reportPanic logs a recovered panic and surfaces it to the user and the editor's
// LSP log.
func reportPanic(ctx context.Context, reporter *panicReporter, method string, recovered any) error {
	stack := string(debug.Stack())

	slog.Error("Recovered panic in LSP handler", "method", method, "panic", recovered, "stack", stack)

	message := fmt.Sprintf("Fireball: internal error in %s: %s", method, truncatePanic(recovered))
	if site := panicSite(stack); site != "" {
		message += " (" + site + ")"
	}
	message += " (see the LSP log for details)"

	// Reporting is best effort: a missing or unreachable client must not turn a
	// recovered panic into a new failure. Only a single window/showMessage is sent:
	// some clients surface window/logMessage through the same notification UI,
	// which would show the panic twice. The full stack is already in the log above.
	if client, ok := protocol.ClientFromContext(ctx); ok && client != nil && reporter.shouldShow(message) {
		_ = client.ShowMessage(ctx, &protocol.ShowMessageParams{
			Type:    protocol.MessageTypeError,
			Message: message,
		})
	}

	return fmt.Errorf("fireball: internal error in %s: %v", method, recovered)
}

func truncatePanic(recovered any) string {
	message := fmt.Sprint(recovered)

	if runes := []rune(message); len(runes) > panicMessageMaxLen {
		return string(runes[:panicMessageMaxLen]) + "…"
	}

	return message
}

// panicSite returns the first stack frame that is not part of the panic recovery
// machinery, formatted as "func @ file:line". It lets the toast point at the
// panic site without shipping the whole stack to the client.
func panicSite(stack string) string {
	// Frames are two lines: the function and an indented "file.go:line +0x…".
	fn := ""

	for _, line := range strings.Split(stack, "\n") {
		if !strings.HasPrefix(line, "\t") {
			fn = strings.TrimSpace(line)
			continue
		}

		location := strings.TrimSpace(line)
		if !strings.Contains(location, ".go:") || isMachineryFrame(fn) {
			continue
		}

		site := shortFunc(fn) + " @ " + shortLocation(location)
		if runes := []rune(site); len(runes) > panicSiteMaxLen {
			return string(runes[:panicSiteMaxLen]) + "…"
		}

		return site
	}

	return ""
}

func isMachineryFrame(fn string) bool {
	return strings.HasPrefix(fn, "runtime/") ||
		strings.HasPrefix(fn, "panic(") ||
		strings.HasPrefix(fn, "fireball/lsp.reportPanic") ||
		strings.HasPrefix(fn, "fireball/lsp.guard")
}

// shortFunc strips the package path and arguments from a stack frame function,
// e.g. "fireball/sema.(*analyzer).VisitX(0x1, 0x2)" -> "sema.(*analyzer).VisitX".
func shortFunc(fn string) string {
	if i := strings.LastIndexByte(fn, '/'); i >= 0 {
		fn = fn[i+1:]
	}
	if i := strings.LastIndexByte(fn, '('); i > 0 {
		fn = fn[:i]
	}

	return fn
}

// shortLocation turns "/path/to/file.go:123 +0x4d" into "file.go:123".
func shortLocation(location string) string {
	if i := strings.IndexByte(location, ' '); i >= 0 {
		location = location[:i]
	}

	if i := strings.LastIndexByte(location, ':'); i >= 0 {
		return path.Base(location[:i]) + location[i:]
	}

	return path.Base(location)
}

// Guarded wraps server so that every implemented handler recovers panics instead
// of failing the connection, and reports them to the user.
func Guarded(server protocol.Server) protocol.Server {
	return &guardedServer{
		Server:   server,
		reporter: &panicReporter{},
	}
}

type guardedServer struct {
	protocol.Server

	reporter *panicReporter
}

// Lifecycle

func (g *guardedServer) Initialize(ctx context.Context, params *protocol.InitializeParams) (*protocol.InitializeResult, error) {
	return guard(ctx, g.reporter, "initialize", false, func() (*protocol.InitializeResult, error) {
		return g.Server.Initialize(ctx, params)
	})
}

func (g *guardedServer) Shutdown(ctx context.Context) error {
	return guardErr(ctx, g.reporter, "shutdown", false, func() error {
		return g.Server.Shutdown(ctx)
	})
}

// Workspace

func (g *guardedServer) DidChangeWorkspaceFolders(ctx context.Context, params *protocol.DidChangeWorkspaceFoldersParams) error {
	return guardErr(ctx, g.reporter, "workspace/didChangeWorkspaceFolders", true, func() error {
		return g.Server.DidChangeWorkspaceFolders(ctx, params)
	})
}

func (g *guardedServer) DidCreateFiles(ctx context.Context, params *protocol.CreateFilesParams) error {
	return guardErr(ctx, g.reporter, "workspace/didCreateFiles", true, func() error {
		return g.Server.DidCreateFiles(ctx, params)
	})
}

func (g *guardedServer) DidRenameFiles(ctx context.Context, params *protocol.RenameFilesParams) error {
	return guardErr(ctx, g.reporter, "workspace/didRenameFiles", true, func() error {
		return g.Server.DidRenameFiles(ctx, params)
	})
}

func (g *guardedServer) DidDeleteFiles(ctx context.Context, params *protocol.DeleteFilesParams) error {
	return guardErr(ctx, g.reporter, "workspace/didDeleteFiles", true, func() error {
		return g.Server.DidDeleteFiles(ctx, params)
	})
}

// Text document sync

func (g *guardedServer) DidOpen(ctx context.Context, params *protocol.DidOpenTextDocumentParams) error {
	return guardErr(ctx, g.reporter, "textDocument/didOpen", true, func() error {
		return g.Server.DidOpen(ctx, params)
	})
}

func (g *guardedServer) DidChange(ctx context.Context, params *protocol.DidChangeTextDocumentParams) error {
	return guardErr(ctx, g.reporter, "textDocument/didChange", true, func() error {
		return g.Server.DidChange(ctx, params)
	})
}

func (g *guardedServer) DidClose(ctx context.Context, params *protocol.DidCloseTextDocumentParams) error {
	return guardErr(ctx, g.reporter, "textDocument/didClose", true, func() error {
		return g.Server.DidClose(ctx, params)
	})
}

// Language features

func (g *guardedServer) Definition(ctx context.Context, params *protocol.DefinitionParams) (protocol.DefinitionResult, error) {
	return guard(ctx, g.reporter, "textDocument/definition", false, func() (protocol.DefinitionResult, error) {
		return g.Server.Definition(ctx, params)
	})
}

func (g *guardedServer) References(ctx context.Context, params *protocol.ReferenceParams) ([]protocol.Location, error) {
	return guard(ctx, g.reporter, "textDocument/references", false, func() ([]protocol.Location, error) {
		return g.Server.References(ctx, params)
	})
}

func (g *guardedServer) Hover(ctx context.Context, params *protocol.HoverParams) (*protocol.Hover, error) {
	return guard(ctx, g.reporter, "textDocument/hover", false, func() (*protocol.Hover, error) {
		return g.Server.Hover(ctx, params)
	})
}

func (g *guardedServer) DocumentSymbol(ctx context.Context, params *protocol.DocumentSymbolParams) (protocol.DocumentSymbolResult, error) {
	return guard(ctx, g.reporter, "textDocument/documentSymbol", false, func() (protocol.DocumentSymbolResult, error) {
		return g.Server.DocumentSymbol(ctx, params)
	})
}

func (g *guardedServer) SemanticTokensFull(ctx context.Context, params *protocol.SemanticTokensParams) (*protocol.SemanticTokens, error) {
	return guard(ctx, g.reporter, "textDocument/semanticTokens/full", false, func() (*protocol.SemanticTokens, error) {
		return g.Server.SemanticTokensFull(ctx, params)
	})
}

func (g *guardedServer) Completion(ctx context.Context, params *protocol.CompletionParams) (protocol.CompletionResult, error) {
	return guard(ctx, g.reporter, "textDocument/completion", false, func() (protocol.CompletionResult, error) {
		return g.Server.Completion(ctx, params)
	})
}

func (g *guardedServer) SignatureHelp(ctx context.Context, params *protocol.SignatureHelpParams) (*protocol.SignatureHelp, error) {
	return guard(ctx, g.reporter, "textDocument/signatureHelp", false, func() (*protocol.SignatureHelp, error) {
		return g.Server.SignatureHelp(ctx, params)
	})
}

func (g *guardedServer) Rename(ctx context.Context, params *protocol.RenameParams) (*protocol.WorkspaceEdit, error) {
	return guard(ctx, g.reporter, "textDocument/rename", false, func() (*protocol.WorkspaceEdit, error) {
		return g.Server.Rename(ctx, params)
	})
}

func (g *guardedServer) PrepareRename(ctx context.Context, params *protocol.PrepareRenameParams) (protocol.PrepareRenameResult, error) {
	return guard(ctx, g.reporter, "textDocument/prepareRename", false, func() (protocol.PrepareRenameResult, error) {
		return g.Server.PrepareRename(ctx, params)
	})
}

func (g *guardedServer) Symbols(ctx context.Context, params *protocol.WorkspaceSymbolParams) (protocol.WorkspaceSymbolResult, error) {
	return guard(ctx, g.reporter, "workspace/symbol", false, func() (protocol.WorkspaceSymbolResult, error) {
		return g.Server.Symbols(ctx, params)
	})
}
