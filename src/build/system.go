package build

import (
	"bytes"
	"errors"
	"fireball/abi"
	"fireball/backend/amd64"
	"fireball/backend/obj/dwarf"
	"fireball/backend/obj/ehframe"
	"fireball/backend/obj/elf"
	"fireball/backend/obj/pe"
	"fireball/backend/obj/winunwind"
	"fireball/codegen"
	"fireball/core"
	"fireball/ir"
	"fireball/ir/llvm"
	"fireball/project"
	"fireball/sema"
	"fireball/toolchain"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/fatih/color"
)

type EntrypointFn func(module *ir.Module, fun *ir.Function) *project.Project

type System struct {
	toolchain toolchain.Toolchain
	target    toolchain.Target

	cfg     project.Config
	profile project.Profile

	profilePath string

	linkLibC bool

	libPaths []string
	libs     []string

	mainProjName  string
	mainBuildPath string
}

func Init(path string, cfg project.Config, profile project.Profile) (*System, error) {
	defer core.Scope()()

	tc, err := toolchain.Validate()
	if err != nil {
		return nil, err
	}

	target, err := toolchain.GetTarget()
	if err != nil {
		return nil, err
	}

	if profile.Backend == project.Fireball {
		if target.Arch != abi.AMD64 {
			return nil, errors.New("the Fireball backend only supports AMD64 architecture")
		}

		if profile.Lto {
			_, _ = color.New(color.FgYellow).Print("WARNING")
			_, _ = color.New(color.FgBlack).Print(": ")
			_, _ = fmt.Println("not using LTO, the Fireball backend doesn't support LTO")

			profile.Lto = false
		}
	}

	return &System{
		toolchain:   tc,
		cfg:         cfg,
		target:      target,
		profile:     profile,
		profilePath: filepath.Join(path, "build", target.Name, profile.Name),
		linkLibC:    false,
	}, nil
}

func (s *System) CompileProjectHierarchy(ctx *sema.Context, projMap map[string]*project.Project) ([]string, error) {
	defer core.Scope()()

	split := strings.Split(s.target.Name, "-")

	replacer := project.GetReplacer(project.Variables{
		Os:   split[0],
		Arch: split[1],
	})

	var files []*project.File
	var objFilePaths []string

	for _, proj := range projMap {
		for _, file := range proj.Files {
			files = append(files, file)
			objFilePaths = append(objFilePaths, "")
		}

		if proj.Config.LibC {
			s.linkLibC = true
		}

		for _, path := range proj.Config.LibPaths {
			s.libPaths = append(s.libPaths, filepath.Join(proj.Path, replacer.Replace(path)))
		}

		for _, lib := range proj.Config.Libs {
			s.libs = append(s.libs, replacer.Replace(lib))
		}
	}

	err := core.ParallelFor(files, func(i int, file *project.File) error {
		buildPath := filepath.Join(s.profilePath, file.Proj.Config.Name)

		objPath := filepath.Join(buildPath, "obj")
		if err := os.MkdirAll(objPath, 0750); err != nil {
			return err
		}

		irPath := ""
		if s.profile.OutputIr {
			irPath = filepath.Join(buildPath, "ir")
			if err := os.MkdirAll(irPath, 0750); err != nil {
				return err
			}
		}

		name := getBuildFileName(file)
		module := codegen.Generate(ctx, file.Ast, s.target.Arch, s.target.CallConv, file.Path, false, s.profile.NoRedZone)

		if module.IsEmpty() {
			return nil
		}

		if s.profile.Lto {
			ir.GenerateSummary(module)
		}

		objFilePath, err := s.compileModule(objPath, irPath, name, module)
		if err != nil {
			return err
		}

		objFilePaths[i] = objFilePath
		return nil
	})

	return objFilePaths, err
}

func (s *System) CompileEntrypoint(fn EntrypointFn) (string, error) {
	defer core.Scope()()

	// Create module
	module := ir.NewModule()
	module.Path = "__entrypoint"

	if strings.Contains(s.target.Name, "windows") {
		// Apparently adding a summary node for '_fltused' causes LTO to remove the global,
		// even if it is marked as "live" and referenced by the entrypoint function.
		// :shrug:
		fltused := module.NewGlobalVar("_fltused", ir.I32)
		fltused.Initializer = &ir.Integer{Typ: ir.I32, Value: core.Signed(1)}
	}

	name := "_start"
	if s.linkLibC {
		name = "main"
	}

	fun := module.NewFunction(name, &ir.Signature{Returns: ir.I32}, nil)
	fun.Flags = ir.DsoLocal
	fun.NoRedZone = s.profile.NoRedZone

	proj := fn(module, fun)

	// Get paths
	s.mainProjName = proj.Config.Name
	s.mainBuildPath = filepath.Join(s.profilePath, proj.Config.Name)

	mainObjPath := filepath.Join(s.mainBuildPath, "obj")

	mainIrPath := ""
	if s.profile.OutputIr {
		mainIrPath = filepath.Join(s.mainBuildPath, "ir")
	}

	// Compile
	if s.profile.Lto {
		ir.GenerateSummary(module)
	}

	objFilePath, err := s.compileModule(mainObjPath, mainIrPath, "__entrypoint", module)
	if err != nil {
		return "", err
	}

	return objFilePath, nil
}

func (s *System) Link(objFilePaths []string) (string, error) {
	defer core.Scope()()

	if s.mainProjName == "" {
		panic("build.System.Link() - Cannot link a binary without an entrypoint")
	}

	exeFilePath := filepath.Join(s.mainBuildPath, s.mainProjName+s.target.ExecutableFileExtension)

	objFilePaths = slices.DeleteFunc(objFilePaths, func(p string) bool { return p == "" })

	var libc *toolchain.LibC

	if s.linkLibC {
		lib, err := toolchain.FindLibC()
		if err != nil {
			return "", err
		}

		libc = new(lib)
	}

	if err := toolchain.Link(s.toolchain, objFilePaths, exeFilePath, s.profile.Opt, s.target, libc, s.libPaths, s.libs, s.cfg.LinkArgs); err != nil {
		return "", err
	}

	return exeFilePath, nil
}

func (s *System) compileModule(objPath, irPath string, name string, module *ir.Module) (string, error) {
	defer core.Scope()()

	module.DataLayout = s.target.DataLayout
	module.Triple = s.target.Triple

	codegen.AddModuleMetaFlags(module, s.profile.Lto)

	objFilePath := filepath.Join(objPath, name+s.target.ObjectFileExtension)

	// Fireball backend
	if s.profile.Backend == project.Fireball {
		// Emit IR
		if s.profile.OutputIr {
			_, err := s.writeIr(module, irPath, name)
			if err != nil {
				return "", err
			}
		}

		// Generate object file
		obj := amd64.Generate(module, s.profile.PeepholePasses)
		var err error

		switch strings.Split(s.target.Name, "-")[0] {
		case "windows":
			winunwind.Emit(obj)
			dwarf.Emit(obj) // since Fireball uses the MinGW toolchain on Windows, emit DWARF instead of CodeView
			err = pe.WriteTo(obj, objFilePath)

		case "linux":
			ehframe.Emit(obj)
			dwarf.Emit(obj)
			err = elf.WriteTo(obj, objFilePath)
		}

		return objFilePath, err
	}

	// Get IR reader
	var irReader io.Reader

	defer func() {
		if c, ok := irReader.(io.Closer); ok {
			_ = c.Close()
		}
	}()

	if s.profile.OutputIr {
		// Write into .ll file
		irFilePath, err := s.writeIr(module, irPath, name)
		if err != nil {
			return "", err
		}

		irReader, err = os.Open(irFilePath)
		if err != nil {
			return "", err
		}
	} else {
		// Write into memory
		buffer := &bytes.Buffer{}

		if err := llvm.Write(module, buffer); err != nil {
			return "", err
		}

		irReader = buffer
	}

	// Assemble to bitcode file
	if s.profile.Lto {
		bcFilePath := filepath.Join(objPath, name+".bc")

		if err := toolchain.Assemble(s.toolchain, irReader, bcFilePath); err != nil {
			return "", err
		}

		return bcFilePath, nil
	}

	// Compile to object file
	if err := toolchain.Compile(s.toolchain, irReader, objFilePath, s.profile.Opt); err != nil {
		return "", err
	}

	return objFilePath, nil
}

func (s *System) writeIr(module *ir.Module, irPath, name string) (string, error) {
	defer core.Scope()()

	irFilePath := filepath.Join(irPath, name+".ll")

	irFile, err := os.Create(irFilePath)
	if err != nil {
		return "", err
	}

	//goland:noinspection GoUnhandledErrorResult
	defer irFile.Close()

	if err := llvm.Write(module, irFile); err != nil {
		return "", err
	}

	return irFilePath, nil
}
