package lsp

import (
	"context"
	"fireball/core"
	"fireball/project"
	"log/slog"
	"reflect"
	"sync"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"
)

type Document struct {
	mu sync.Mutex

	Version int32

	lastDiagnostics []protocol.Diagnostic
}

// Diagnostics

func (s *Server) publishDiagnostics(ctx context.Context) {
	for _, workspace := range s.getWorkspaces() {
		workspace.mutex.RLock()

		for _, proj := range workspace.projMap {
			for _, file := range proj.Files {
				s.publishFileDiagnostics(ctx, file)
			}
		}

		workspace.mutex.RUnlock()
	}
}

//goland:noinspection GoPreferNilSlice
var emptyDiagnostics = []protocol.Diagnostic{}

func (s *Server) publishFileDiagnostics(ctx context.Context, file *project.File) {
	document, ok := file.Data.(*Document)
	if !ok {
		// Files without a document are skipped instead of panicking: a panic here
		// used to fail the whole jsonrpc2 connection.
		return
	}

	diagnostics := emptyDiagnostics

	for diagnostic := range file.Diagnostics() {
		var severity protocol.DiagnosticSeverity

		switch diagnostic.Kind {
		case core.Warning:
			severity = protocol.DiagnosticSeverityWarning
		case core.Error:
			severity = protocol.DiagnosticSeverityError

		default:
			slog.Error("lsp.Server.publishFileDiagnostics() - Invalid diagnostic kind", "kind", diagnostic.Kind)
			continue
		}

		var tags protocol.DiagnosticTags

		if diagnostic.Flags&core.Deprecated != 0 {
			tags = protocol.NewDiagnosticTags(protocol.DiagnosticTagDeprecated)
		}

		diagnostics = append(diagnostics, protocol.Diagnostic{
			Range:    toLspRange(diagnostic.Range),
			Severity: severity,
			Message:  protocol.String(diagnostic.Message),
			Tags:     tags,
		})
	}

	document.mu.Lock()
	defer document.mu.Unlock()

	if document.lastDiagnostics == nil || !reflect.DeepEqual(document.lastDiagnostics, diagnostics) {
		_ = s.Client.PublishDiagnostics(ctx, &protocol.PublishDiagnosticsParams{
			URI:         uri.File(file.Path),
			Version:     protocol.NewOptional(document.Version),
			Diagnostics: diagnostics,
		})

		document.lastDiagnostics = diagnostics
	}
}

func (s *Server) clearFileDiagnostics(ctx context.Context, file *project.File) {
	document, ok := file.Data.(*Document)
	if !ok {
		return
	}

	document.mu.Lock()
	defer document.mu.Unlock()

	_ = s.Client.PublishDiagnostics(ctx, &protocol.PublishDiagnosticsParams{
		URI:         uri.File(file.Path),
		Version:     protocol.NewOptional(document.Version),
		Diagnostics: emptyDiagnostics,
	})

	document.lastDiagnostics = emptyDiagnostics
}

func (s *Server) captureDocumentVersions(workspace *Workspace) map[string]int32 {
	s.documentsMutex.Lock()
	defer s.documentsMutex.Unlock()

	versions := make(map[string]int32, len(s.documents))
	for _, proj := range workspace.projMap {
		for _, file := range proj.Files {
			if document, ok := s.documents[file.Path]; ok {
				versions[file.Path] = document.version
			}
		}
	}

	return versions
}

func (s *Server) publishAnalyzedDiagnostics(ctx context.Context, workspace *Workspace, versions map[string]int32) {
	workspace.mutex.RLock()
	files := make([]*project.File, 0)
	for _, proj := range workspace.projMap {
		files = append(files, proj.Files...)
	}
	workspace.mutex.RUnlock()

	s.documentsMutex.Lock()
	current := make(map[string]int32, len(versions))
	for path := range versions {
		if document, ok := s.documents[path]; ok {
			current[path] = document.version
		}
	}
	s.documentsMutex.Unlock()

	for _, file := range files {
		version, open := versions[file.Path]
		if open {
			if currentVersion, stillOpen := current[file.Path]; !stillOpen || currentVersion != version {
				continue
			}
		}

		s.publishFileDiagnostics(ctx, file)
	}
}

type openDocument struct {
	version int32
	source  *Source
}

func (s *Server) storeOpenDocument(path, text string, version int32) *Source {
	source := NewSourceText(text)

	s.documentsMutex.Lock()
	defer s.documentsMutex.Unlock()

	if s.documents == nil {
		s.documents = make(map[string]*openDocument)
	}

	s.documents[path] = &openDocument{
		version: version,
		source:  source,
	}

	return source
}

func (s *Server) changeDocument(path string, version int32, changes []protocol.TextDocumentContentChangeEvent) (*Source, bool) {
	s.documentsMutex.Lock()
	defer s.documentsMutex.Unlock()

	document, ok := s.documents[path]
	if !ok || version <= document.version {
		return nil, false
	}

	next := document.source.Clone()
	for _, change := range changes {
		if !next.Apply(change) {
			return nil, false
		}
	}

	document.source = next
	document.version = version

	return next, true
}

func (s *Server) closeDocument(path string) {
	s.documentsMutex.Lock()
	defer s.documentsMutex.Unlock()

	delete(s.documents, path)
}

// attachOpenDocuments replaces the project files' text with the editor-owned
// document text after a workspace reload. The caller must hold the workspace
// lock.
func (s *Server) attachOpenDocuments(workspace *Workspace) {
	s.documentsMutex.Lock()
	defer s.documentsMutex.Unlock()

	for _, proj := range workspace.projMap {
		for _, file := range proj.Files {
			document, ok := s.documents[file.Path]
			if !ok {
				continue
			}

			file.Source = document.source

			if data, ok := file.Data.(*Document); ok {
				data.mu.Lock()
				data.Version = document.version
				data.mu.Unlock()
			}
		}
	}
}
