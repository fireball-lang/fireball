package amd64

import (
	"fireball/backend/amd64/asm"
	"fireball/backend/obj"
	"fireball/core"
	"fireball/ir"
)

type backend struct {
	module *ir.Module
	file   *obj.File

	peepholePasses uint8

	intParamRegs []asm.Operand
	fpParamRegs  []asm.Operand

	text   *obj.Section
	data   *obj.Section
	rodata *obj.Section

	gVarSymbols map[*ir.GlobalVar]*obj.Symbol
	funSymbols  map[*ir.Function]*obj.Symbol

	symbols map[string]*obj.Symbol

	asm *asm.Emitter

	layout      frameLayout
	epilogue    asm.Label
	blockLabels map[*ir.Block]asm.Label

	types      map[ir.MetaRef]*obj.Type
	scopeIDs   map[ir.MetaRef]uint32
	pendingDbg []pendingFuncDebug
}

type frameLayout struct {
	offsets map[ir.Value]int32
	size    uint32
}

type pendingFuncDebug struct {
	fun    *ir.Function
	symbol *obj.Symbol
	layout frameLayout
}

var intParamRegsSysV = []asm.Operand{asm.RDI, asm.RSI, asm.RDX, asm.RCX, asm.R8, asm.R9}
var fpParamRegsSysV = []asm.Operand{asm.XMM0, asm.XMM1, asm.XMM2, asm.XMM3, asm.XMM4, asm.XMM5, asm.XMM6, asm.XMM7}

var intParamRegsWin = []asm.Operand{asm.RCX, asm.RDX, asm.R8, asm.R9}
var fpParamRegsWin = []asm.Operand{asm.XMM0, asm.XMM1, asm.XMM2, asm.XMM3}

func Generate(module *ir.Module, peepholePasses uint8) *obj.File {
	defer core.Scope()()

	// Create backend
	b := backend{
		module:         module,
		file:           &obj.File{Arch: obj.AMD64},
		peepholePasses: peepholePasses,
		gVarSymbols:    make(map[*ir.GlobalVar]*obj.Symbol),
		funSymbols:     make(map[*ir.Function]*obj.Symbol),
		symbols:        make(map[string]*obj.Symbol),
		asm:            asm.NewEmitter(),
		types:          make(map[ir.MetaRef]*obj.Type),
		scopeIDs:       make(map[ir.MetaRef]uint32),
	}

	switch b.module.Triple {
	case "x86_64-pc-linux-gnu":
		b.intParamRegs = intParamRegsSysV
		b.fpParamRegs = fpParamRegsSysV

	case "x86_64-pc-windows-gnu":
		b.intParamRegs = intParamRegsWin
		b.fpParamRegs = fpParamRegsWin

	default:
		panic("amd64.Generate() - Invalid target triple: " + b.module.Triple)
	}

	// Create basic sections
	b.text = b.file.AddSection(&obj.Section{
		Name:  ".text",
		Kind:  obj.SecText,
		Align: 16,
	})
	b.data = b.file.AddSection(&obj.Section{
		Name:  ".data",
		Kind:  obj.SecData,
		Align: 8,
	})
	b.rodata = b.file.AddSection(&obj.Section{
		Name:  ".rodata",
		Kind:  obj.SecReadOnly,
		Align: 8,
	})

	// Debug
	if refs := module.GetNamedMetaRefs("llvm.dbg.cu"); len(refs) == 1 {
		cu := module.GetMeta(refs[0]).(*ir.CompileUnitMeta)
		file := module.GetMeta(cu.File).(*ir.FileMeta)

		b.file.Unit = &obj.Unit{
			Producer: cu.Producer,
			File:     file.Path,
		}
	}

	// Generate
	b.CreateSymbols()
	b.GenerateSymbols()

	// Finish
	instructions := b.asm.Instructions()
	labelSymbols := b.asm.LabelSymbols()
	unwinds := b.asm.Unwinds()
	lines := b.asm.Lines()

	asm.PeepholeOptimize(instructions, b.peepholePasses)

	var unwind []obj.UnwindInfo
	var scopeRanges map[*obj.Symbol][]asm.ScopeRange
	var symbolDeclOffsets map[*obj.Symbol]map[uint32]uint64

	scopes := b.asm.Scopes()

	b.text.Data, b.text.Relocations, unwind, b.text.Lines, scopeRanges, symbolDeclOffsets = asm.Encode(instructions, b.file.Symbols, labelSymbols, unwinds, lines, scopes, b.asm.Decls())
	b.file.Unwind = append(b.file.Unwind, unwind...)

	for _, p := range b.pendingDbg {
		b.CollectFunctionDebug(p.fun, p.symbol, p.layout, scopes, scopeRanges[p.symbol], b.scopeIDs, symbolDeclOffsets[p.symbol])
	}

	return b.file
}

func (b *backend) CreateSymbols() {
	defer core.Scope()()

	for gVar := range b.module.GlobalVars() {
		b.CreateGlobalVar(gVar)
	}

	for fun := range b.module.Functions() {
		b.CreateFunction(fun)
	}
}

func (b *backend) GenerateSymbols() {
	defer core.Scope()()

	for gVar := range b.module.GlobalVars() {
		b.GenerateGlobalVar(gVar)
	}

	for fun := range b.module.Functions() {
		b.GenerateFunction(fun)
	}
}

func (b *backend) GetFuncSymbol(name string) *obj.Symbol {
	// Check cache
	if symbol, ok := b.symbols[name]; ok {
		return symbol
	}

	// Check all symbols in object file
	for _, symbol := range b.file.Symbols {
		if symbol.Name == name {
			return symbol
		}
	}

	// Add external symbol
	symbol := b.file.AddSymbol(&obj.Symbol{
		Name:  name,
		Kind:  obj.SymFunction,
		Scope: obj.ScopeGlobal,
	})

	b.symbols[name] = symbol
	return symbol
}
