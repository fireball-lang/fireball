package project

import (
	"fireball/ast"
	"fireball/comptime"
	"fireball/core"
	"fireball/sema"
	"fireball/symbols"
	"fireball/types"
	"io/fs"
	"path/filepath"
	"slices"
)

type Project struct {
	Path string

	Config Config
	Files  []*File

	Module *Module
}

type Method struct {
	Ast  *ast.File
	Type *types.Func
}

func Open(path string) (*Project, error) {
	defer core.Scope()()

	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}

	config, err := readConfig(filepath.Join(path, "project.toml"))
	if err != nil {
		return nil, err
	}

	project := &Project{
		Path:   path,
		Config: config,
		Files:  nil,
		Module: nil,
	}

	if err := filepath.WalkDir(filepath.Join(path, "src"), func(path string, d fs.DirEntry, err error) error {
		if !d.IsDir() && filepath.Ext(path) == ".fb" {
			project.Files = append(project.Files, newFile(project, path))
		}

		return err
	}); err != nil {
		return nil, err
	}

	return project, nil
}

func (p *Project) AddFile(fullPath string) *File {
	if !core.IsFilepathInside(filepath.Join(p.Path, "src"), fullPath) {
		return nil
	}

	for _, file := range p.Files {
		if file.Path == fullPath {
			return file
		}
	}

	file := newFile(p, fullPath)
	p.Files = append(p.Files, file)

	return file
}

func (p *Project) RemoveFile(fullPath string) bool {
	index := slices.IndexFunc(p.Files, func(file *File) bool {
		return file.Path == fullPath
	})

	if index == -1 {
		return false
	}

	p.Files = slices.Delete(p.Files, index, index+1)

	return true
}

func (p *Project) AssignFilesToModules() {
	p.Module = &Module{Name: p.Config.Name}

	for _, file := range p.Files {
		p.assignFileToModule(file)
	}
}

func (p *Project) Resolve(ctx *sema.Context, depMap map[Dependency]*Project) {
	defer core.Scope()()

	root := p.GetRootScope(depMap)

	for _, file := range p.Files {
		file.resolve(ctx, root)
	}

	for _, file := range p.Files {
		file.resolveDerives(ctx, root)
	}
}

func (p *Project) Analyze(ctx *sema.Context, depMap map[Dependency]*Project) {
	defer core.Scope()()

	root := p.GetRootScope(depMap)

	for _, file := range p.Files {
		file.buildDerives(ctx)
	}

	for _, file := range p.Files {
		file.analyze(ctx, root)
	}
}

func EvalCompTime(ctx *sema.Context, projects []*Project) {
	defer core.Scope()()

	// Clear previous results first: evaluation can be skipped below, and stale
	// diagnostics must not survive.
	for _, proj := range projects {
		for _, file := range proj.Files {
			file.compTimeDiagnostics = nil
		}
	}

	// Compile-time evaluation lowers code, so only run it on a clean pipeline.
	// Invalid code (which the LSP sees constantly while typing) must not reach
	// codegen through this path.
	if hasErrors(projects) {
		return
	}

	evaluator := comptime.NewEvaluator(ctx)

	for _, proj := range projects {
		for _, file := range proj.Files {
			evaluator.EvaluateFile(file.Ast)
		}
	}

	for _, proj := range projects {
		for _, file := range proj.Files {
			file.compTimeDiagnostics = evaluator.Diagnostics(file.Ast)
		}
	}
}

func hasErrors(projects []*Project) bool {
	for _, proj := range projects {
		for _, file := range proj.Files {
			for diagnostic := range file.Diagnostics() {
				if diagnostic.Kind == core.Error {
					return true
				}
			}
		}
	}

	return false
}

func (p *Project) GetRootScope(depMap map[Dependency]*Project) symbols.Scope {
	modules := make([]*Module, 0, 2+len(p.Config.Dependencies))
	modules = append(modules, p.Module)

	for _, dep := range p.Config.Dependencies {
		proj, ok := depMap[dep]
		if !ok {
			panic("project.Project.getRootScope() - Missing dependency project")
		}

		modules = append(modules, proj.Module)
	}

	return &rootScope{
		modules: modules,
		core:    depMap[Dependency{Path: "core"}].Module,
	}
}

func (p *Project) assignFileToModule(file *File) {
	// Get ast.Mod
	path := file.Ast.Mod.Path

	if len(path) == 0 || path[0].Token.Text != p.Config.Name {
		return
	}

	// Assign to module
	mod := p.Module

	for _, leaf := range path[1:] {
		mod = mod.getOrCreateChild(leaf.Token.Text)
	}

	mod.Files = append(mod.Files, file)
}

// rootScope

type rootScope struct {
	modules []*Module
	core    *Module
}

func (r *rootScope) GetScope(name string) (symbols.Scope, bool) {
	for _, module := range r.modules {
		if module.Name == name {
			return module, true
		}
	}

	if r.core.Name == name {
		return r.core, true
	}

	return nil, false
}

func (r *rootScope) GetSymbol(domain symbols.Domain, name string) (symbols.Symbol, bool) {
	return r.core.GetSymbol(domain, name)
}
