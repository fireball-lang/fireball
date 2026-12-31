package lsp

import (
	"context"
	"fireball/project"
	"log/slog"
	"sync"
)

type pendingParse struct {
	all   bool
	files map[*project.File]struct{}
	gen   uint64
}

type parseWorker struct {
	server *Server

	mu       sync.Mutex
	cond     *sync.Cond
	pending  map[*Workspace]*pendingParse
	latest   map[*Workspace]uint64
	analyzed map[*Workspace]uint64
	wake     chan struct{}
}

func newParseWorker(server *Server) *parseWorker {
	worker := &parseWorker{
		server:   server,
		pending:  make(map[*Workspace]*pendingParse),
		latest:   make(map[*Workspace]uint64),
		analyzed: make(map[*Workspace]uint64),
		wake:     make(chan struct{}, 1),
	}
	worker.cond = sync.NewCond(&worker.mu)

	go worker.run()

	return worker
}

func (w *parseWorker) schedule(workspace *Workspace, all bool, files ...*project.File) {
	w.mu.Lock()

	job, ok := w.pending[workspace]
	if !ok {
		job = &pendingParse{files: make(map[*project.File]struct{})}
		w.pending[workspace] = job
	}

	job.all = job.all || all
	for _, file := range files {
		job.files[file] = struct{}{}
	}

	w.latest[workspace]++
	job.gen = w.latest[workspace]
	w.mu.Unlock()

	select {
	case w.wake <- struct{}{}:
	default:
	}
}

func (w *parseWorker) wait(workspace *Workspace) {
	w.mu.Lock()
	defer w.mu.Unlock()

	target := w.latest[workspace]
	for w.analyzed[workspace] < target {
		w.cond.Wait()
	}
}

// invalidate drops queued work for workspace and prevents an in-flight parse
// from publishing results for the previous project model.
func (w *parseWorker) invalidate(workspace *Workspace) {
	w.mu.Lock()
	defer w.mu.Unlock()

	delete(w.pending, workspace)
	w.latest[workspace]++
	w.analyzed[workspace] = w.latest[workspace]
	w.cond.Broadcast()
}

func (w *parseWorker) completed(workspace *Workspace, gen uint64) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if gen > w.analyzed[workspace] {
		w.analyzed[workspace] = gen
	}

	w.cond.Broadcast()
}

func (w *parseWorker) run() {
	for range w.wake {
		for {
			jobs := w.take()
			if len(jobs) == 0 {
				break
			}

			for workspace, job := range jobs {
				w.runJob(workspace, job)
			}
		}
	}
}

func (w *parseWorker) take() map[*Workspace]*pendingParse {
	w.mu.Lock()
	defer w.mu.Unlock()

	if len(w.pending) == 0 {
		return nil
	}

	jobs := w.pending
	w.pending = make(map[*Workspace]*pendingParse)

	return jobs
}

func (w *parseWorker) runJob(workspace *Workspace, job *pendingParse) (completed bool) {
	defer func() {
		if recovered := recover(); recovered != nil {
			slog.Error("Recovered panic in parse worker", "panic", recovered)
		}

		if completed {
			w.completed(workspace, job.gen)
		}
	}()

	w.mu.Lock()
	skip := w.analyzed[workspace] >= job.gen
	w.mu.Unlock()
	if skip {
		completed = false
		return
	}

	completed = true

	var files []*project.File
	if !job.all {
		files = make([]*project.File, 0, len(job.files))
		for file := range job.files {
			files = append(files, file)
		}
	}

	workspace.mutex.Lock()
	versions := w.server.captureDocumentVersions(workspace)
	workspace.parseFiles(files)
	workspace.mutex.Unlock()

	w.server.publishAnalyzedDiagnostics(context.Background(), workspace, versions)
	completed = true
	return
}

func (s *Server) scheduleParse(workspace *Workspace, files ...*project.File) {
	if workspace == nil || s.parseWorker == nil {
		return
	}

	s.parseWorker.schedule(workspace, false, files...)
}

func (s *Server) scheduleFullParse(workspace *Workspace) {
	if workspace == nil || s.parseWorker == nil {
		return
	}

	s.parseWorker.schedule(workspace, true)
}

func (s *Server) waitForParse(workspace *Workspace) {
	if workspace != nil && s.parseWorker != nil {
		s.parseWorker.wait(workspace)
	}
}
