package dwarf

import (
	"cmp"
	"fireball/backend/obj"
	"fireball/core"
	"slices"
)

const (
	abbrevCompileUnitSingle = 1
	abbrevCompileUnitRanges = 2

	abbrevSubprogram         = 3
	abbrevSubprogramExternal = 4

	abbrevSubprogramRet         = 5
	abbrevSubprogramExternalRet = 6

	abbrevBaseType        = 7
	abbrevPointerType     = 8
	abbrevPointerTypeVoid = 9
	abbrevArrayType       = 10
	abbrevSubrange        = 11
	abbrevStructType      = 12
	abbrevMember          = 13
	abbrevEnumType        = 14
	abbrevEnumerator      = 15
	abbrevSubroutineType  = 16
	abbrevSubroutineRet   = 17
	abbrevSubroutineParam = 18

	abbrevFormalParam        = 19
	abbrevVariable           = 20
	abbrevLexBlock           = 21
	abbrevFormalParamLocList = 22
	abbrevVariableLocList    = 23

	abbrevSubprogramNoChildren            = 24
	abbrevSubprogramExternalNoChildren    = 25
	abbrevSubprogramRetNoChildren         = 26
	abbrevSubprogramExternalRetNoChildren = 27
)

type abbrevAttr struct {
	attr Attr
	form Form
}

// Emit consumes standardised obj debug metadata and emits it into sections as DWARF 4
func Emit(f *obj.File) {
	if f.Unit == nil {
		return
	}

	defer core.Scope()()

	// Find code sections
	var codeSecs []*obj.Section
	codeSecSet := make(map[*obj.Section]struct{})
	hasLines := false

	for _, sec := range f.Sections {
		if sec.Kind == obj.SecText && len(sec.Data) > 0 {
			codeSecs = append(codeSecs, sec)
			codeSecSet[sec] = struct{}{}

			if len(sec.Lines) > 0 {
				hasLines = true
			}
		}
	}

	if len(codeSecs) == 0 {
		return
	}

	// Collect functions
	funcs := collectFunctions(f.Unit, codeSecSet)
	if !hasLines && len(funcs) == 0 {
		return
	}

	// Build file table
	files, fileIndex := buildFileTable(f.Unit, codeSecs)
	if len(files) == 0 {
		return
	}

	// Encode abbreviations
	abbrevSym := encodeAbbrevs(f, len(funcs) > 0)

	// Encode lines
	lineSym := encodeLines(f, codeSecs, files, fileIndex)

	// Encode ranges
	var rangesSym *obj.Symbol

	if len(codeSecs) > 1 {
		rangesSym = encodeRanges(f, codeSecs)
	}

	// Encode info
	encodeInfo(f, abbrevSym, lineSym, rangesSym, codeSecs, funcs, fileIndex, files[0])
}

func collectFunctions(u *obj.Unit, codeSecSet map[*obj.Section]struct{}) []*obj.Function {
	var funcs []*obj.Function

	for i := 0; i < len(u.Functions); i++ {
		fn := &u.Functions[i]

		sym := fn.Symbol
		if sym == nil || sym.Section == nil || sym.Size == 0 {
			continue
		}
		if _, ok := codeSecSet[sym.Section]; !ok {
			continue
		}

		if sym.Value+sym.Size > uint64(len(sym.Section.Data)) {
			continue
		}

		funcs = append(funcs, fn)
	}

	return funcs
}

func buildFileTable(u *obj.Unit, codeSecs []*obj.Section) (files []string, index map[string]uint32) {
	index = make(map[string]uint32)

	add := func(path string) {
		if path == "" {
			return
		}

		if _, ok := index[path]; !ok {
			files = append(files, path)
			index[path] = uint32(len(files))
		}
	}

	add(u.File)

	for _, fun := range u.Functions {
		for _, param := range fun.Params {
			add(param.File)
		}
		for _, local := range fun.Locals {
			add(local.File)
		}
	}

	for _, sec := range codeSecs {
		for _, entry := range sec.Lines {
			if entry.Line > 0 {
				add(entry.File)
			}
		}
	}

	return
}

func encodeAbbrevs(f *obj.File, hasFuncs bool) *obj.Symbol {
	var sb sectionBuilder

	writeAbbrev(&sb, abbrevCompileUnitSingle, TagCompileUnit, hasFuncs,
		abbrevAttr{AttrProducer, FormString},
		abbrevAttr{AttrLanguage, FormData2},
		abbrevAttr{AttrName, FormString},
		abbrevAttr{AttrStmtList, FormSecOffset},
		abbrevAttr{AttrLowPC, FormAddr},
		abbrevAttr{AttrHighPC, FormData8},
	)

	writeAbbrev(&sb, abbrevCompileUnitRanges, TagCompileUnit, hasFuncs,
		abbrevAttr{AttrProducer, FormString},
		abbrevAttr{AttrLanguage, FormData2},
		abbrevAttr{AttrName, FormString},
		abbrevAttr{AttrStmtList, FormSecOffset},
		abbrevAttr{AttrRanges, FormSecOffset},
	)

	writeAbbrev(&sb, abbrevSubprogram, TagSubprogram, true,
		abbrevAttr{AttrName, FormString},
		abbrevAttr{AttrDeclFile, FormData2},
		abbrevAttr{AttrDeclLine, FormData4},
		abbrevAttr{AttrLowPC, FormAddr},
		abbrevAttr{AttrHighPC, FormData8},
		abbrevAttr{AttrFrameBase, FormExprloc},
	)
	writeAbbrev(&sb, abbrevSubprogramExternal, TagSubprogram, true,
		abbrevAttr{AttrName, FormString},
		abbrevAttr{AttrDeclFile, FormData2},
		abbrevAttr{AttrDeclLine, FormData4},
		abbrevAttr{AttrLowPC, FormAddr},
		abbrevAttr{AttrHighPC, FormData8},
		abbrevAttr{AttrFrameBase, FormExprloc},
		abbrevAttr{AttrExternal, FormFlagPresent},
	)
	writeAbbrev(&sb, abbrevSubprogramRet, TagSubprogram, true,
		abbrevAttr{AttrName, FormString},
		abbrevAttr{AttrDeclFile, FormData2},
		abbrevAttr{AttrDeclLine, FormData4},
		abbrevAttr{AttrLowPC, FormAddr},
		abbrevAttr{AttrHighPC, FormData8},
		abbrevAttr{AttrFrameBase, FormExprloc},
		abbrevAttr{AttrType, FormRef4},
	)
	writeAbbrev(&sb, abbrevSubprogramExternalRet, TagSubprogram, true,
		abbrevAttr{AttrName, FormString},
		abbrevAttr{AttrDeclFile, FormData2},
		abbrevAttr{AttrDeclLine, FormData4},
		abbrevAttr{AttrLowPC, FormAddr},
		abbrevAttr{AttrHighPC, FormData8},
		abbrevAttr{AttrFrameBase, FormExprloc},
		abbrevAttr{AttrType, FormRef4},
		abbrevAttr{AttrExternal, FormFlagPresent},
	)

	// Subprograms without children use separate abbreviations so they do not
	// falsely advertise DW_CHILDREN_yes followed by an immediate NULL child.
	writeAbbrev(&sb, abbrevSubprogramNoChildren, TagSubprogram, false,
		abbrevAttr{AttrName, FormString},
		abbrevAttr{AttrDeclFile, FormData2},
		abbrevAttr{AttrDeclLine, FormData4},
		abbrevAttr{AttrLowPC, FormAddr},
		abbrevAttr{AttrHighPC, FormData8},
		abbrevAttr{AttrFrameBase, FormExprloc},
	)
	writeAbbrev(&sb, abbrevSubprogramExternalNoChildren, TagSubprogram, false,
		abbrevAttr{AttrName, FormString},
		abbrevAttr{AttrDeclFile, FormData2},
		abbrevAttr{AttrDeclLine, FormData4},
		abbrevAttr{AttrLowPC, FormAddr},
		abbrevAttr{AttrHighPC, FormData8},
		abbrevAttr{AttrFrameBase, FormExprloc},
		abbrevAttr{AttrExternal, FormFlagPresent},
	)
	writeAbbrev(&sb, abbrevSubprogramRetNoChildren, TagSubprogram, false,
		abbrevAttr{AttrName, FormString},
		abbrevAttr{AttrDeclFile, FormData2},
		abbrevAttr{AttrDeclLine, FormData4},
		abbrevAttr{AttrLowPC, FormAddr},
		abbrevAttr{AttrHighPC, FormData8},
		abbrevAttr{AttrFrameBase, FormExprloc},
		abbrevAttr{AttrType, FormRef4},
	)
	writeAbbrev(&sb, abbrevSubprogramExternalRetNoChildren, TagSubprogram, false,
		abbrevAttr{AttrName, FormString},
		abbrevAttr{AttrDeclFile, FormData2},
		abbrevAttr{AttrDeclLine, FormData4},
		abbrevAttr{AttrLowPC, FormAddr},
		abbrevAttr{AttrHighPC, FormData8},
		abbrevAttr{AttrFrameBase, FormExprloc},
		abbrevAttr{AttrType, FormRef4},
		abbrevAttr{AttrExternal, FormFlagPresent},
	)

	// Types
	writeAbbrev(&sb, abbrevBaseType, TagBaseType, false,
		abbrevAttr{AttrName, FormString},
		abbrevAttr{AttrEncoding, FormData1},
		abbrevAttr{AttrByteSize, FormData4},
	)
	writeAbbrev(&sb, abbrevPointerType, TagPointerType, false,
		abbrevAttr{AttrByteSize, FormData4},
		abbrevAttr{AttrType, FormRef4},
	)
	writeAbbrev(&sb, abbrevPointerTypeVoid, TagPointerType, false,
		abbrevAttr{AttrByteSize, FormData4},
	)
	writeAbbrev(&sb, abbrevArrayType, TagArrayType, true,
		abbrevAttr{AttrType, FormRef4},
	)
	writeAbbrev(&sb, abbrevSubrange, TagSubrangeType, false,
		abbrevAttr{AttrUpperBound, FormData8},
	)
	writeAbbrev(&sb, abbrevStructType, TagStructType, true,
		abbrevAttr{AttrName, FormString},
		abbrevAttr{AttrByteSize, FormData4},
	)
	writeAbbrev(&sb, abbrevMember, TagMember, false,
		abbrevAttr{AttrName, FormString},
		abbrevAttr{AttrType, FormRef4},
		abbrevAttr{AttrDataMemberLoc, FormData4},
	)
	writeAbbrev(&sb, abbrevEnumType, TagEnumType, true,
		abbrevAttr{AttrName, FormString},
		abbrevAttr{AttrByteSize, FormData4},
		abbrevAttr{AttrType, FormRef4},
	)
	writeAbbrev(&sb, abbrevEnumerator, TagEnumerator, false,
		abbrevAttr{AttrName, FormString},
		abbrevAttr{AttrConstValue, FormSdata},
	)
	writeAbbrev(&sb, abbrevSubroutineType, TagSubroutineType, true)
	writeAbbrev(&sb, abbrevSubroutineRet, TagSubroutineType, true,
		abbrevAttr{AttrType, FormRef4},
	)
	writeAbbrev(&sb, abbrevSubroutineParam, TagFormalParam, false,
		abbrevAttr{AttrType, FormRef4},
	)

	// Variables & Scopes
	writeAbbrev(&sb, abbrevFormalParam, TagFormalParam, false,
		abbrevAttr{AttrName, FormString},
		abbrevAttr{AttrDeclFile, FormData2},
		abbrevAttr{AttrDeclLine, FormData4},
		abbrevAttr{AttrType, FormRef4},
		abbrevAttr{AttrLocation, FormExprloc},
	)
	writeAbbrev(&sb, abbrevVariable, TagVariable, false,
		abbrevAttr{AttrName, FormString},
		abbrevAttr{AttrDeclFile, FormData2},
		abbrevAttr{AttrDeclLine, FormData4},
		abbrevAttr{AttrType, FormRef4},
		abbrevAttr{AttrLocation, FormExprloc},
	)
	writeAbbrev(&sb, abbrevLexBlock, TagLexicalBlock, true,
		abbrevAttr{AttrLowPC, FormAddr},
		abbrevAttr{AttrHighPC, FormData8},
	)
	writeAbbrev(&sb, abbrevFormalParamLocList, TagFormalParam, false,
		abbrevAttr{AttrName, FormString},
		abbrevAttr{AttrDeclFile, FormData2},
		abbrevAttr{AttrDeclLine, FormData4},
		abbrevAttr{AttrType, FormRef4},
		abbrevAttr{AttrLocation, FormSecOffset},
	)
	writeAbbrev(&sb, abbrevVariableLocList, TagVariable, false,
		abbrevAttr{AttrName, FormString},
		abbrevAttr{AttrDeclFile, FormData2},
		abbrevAttr{AttrDeclLine, FormData4},
		abbrevAttr{AttrType, FormRef4},
		abbrevAttr{AttrLocation, FormSecOffset},
	)

	sb.u8(0)

	return sb.finish(f, ".debug_abbrev")
}

func writeAbbrev(sb *sectionBuilder, code uint64, tag Tag, hasChildren bool, attrs ...abbrevAttr) {
	sb.uleb(code)
	sb.uleb(uint64(tag))

	if hasChildren {
		sb.u8(childrenYes)
	} else {
		sb.u8(childrenNo)
	}

	for _, a := range attrs {
		sb.uleb(uint64(a.attr))
		sb.uleb(uint64(a.form))
	}

	sb.u8(0)
	sb.u8(0)
}

func encodeInfo(f *obj.File, abbrevSym, lineSym, rangesSym *obj.Symbol, codeSecs []*obj.Section, funcs []*obj.Function, fileIndex map[string]uint32, mainFile string) {
	var sb sectionBuilder

	// Compilation Unit Header
	unitLenOff := sb.offset()

	sb.u32(0) // unit_length placeholder
	sb.u16(dwarfVersion4)
	sb.relocSecRel32(abbrevSym)
	sb.u8(addrSizeX64)

	// DW_TAG_compile_unit
	if len(codeSecs) == 1 {
		sb.uleb(abbrevCompileUnitSingle)
	} else {
		sb.uleb(abbrevCompileUnitRanges)
	}

	sb.str(f.Unit.Producer)
	sb.u16(langLoUser)
	sb.str(mainFile)
	sb.relocSecRel32(lineSym)

	if len(codeSecs) == 1 {
		textSym := ensureSectionSymbol(f, codeSecs[0])
		sb.relocAbs64(textSym)                // DW_AT_low_pc
		sb.u64(uint64(len(codeSecs[0].Data))) // DW_AT_high_pc (byte length)
	} else {
		sb.relocSecRel32(rangesSym) // DW_AT_ranges
	}

	// Child DIEs: DW_TAG_subprogram
	var locSB sectionBuilder
	var locFixups []locFixup

	if len(funcs) > 0 {
		te := typeEmitter{sb: &sb, offsets: make(map[*obj.Type]uint32)}

		for _, fn := range funcs {
			hasRet := fn.ReturnType != nil
			isGlobal := fn.Symbol.Scope == obj.ScopeGlobal
			hasChildren := len(fn.Params) > 0 || len(fn.Locals) > 0

			switch {
			case isGlobal && hasRet && hasChildren:
				sb.uleb(abbrevSubprogramExternalRet)
			case isGlobal && hasChildren:
				sb.uleb(abbrevSubprogramExternal)
			case hasRet && hasChildren:
				sb.uleb(abbrevSubprogramRet)
			case hasChildren:
				sb.uleb(abbrevSubprogram)
			case isGlobal && hasRet:
				sb.uleb(abbrevSubprogramExternalRetNoChildren)
			case isGlobal:
				sb.uleb(abbrevSubprogramExternalNoChildren)
			case hasRet:
				sb.uleb(abbrevSubprogramRetNoChildren)
			default:
				sb.uleb(abbrevSubprogramNoChildren)
			}

			name := fn.Name
			if name == "" {
				name = fn.Symbol.Name
			}

			sb.str(name)
			sb.u16(uint16(fileIndex[fn.File]))
			sb.u32(fn.Line)
			sb.relocAbs64(fn.Symbol) // DW_AT_low_pc
			sb.u64(fn.Symbol.Size)   // DW_AT_high_pc

			// DW_AT_frame_base: DW_OP_reg6 (RBP on AMD64)
			sb.uleb(1)
			sb.u8(opReg0 + 6)

			if hasRet {
				te.ref(fn.ReturnType)
			}

			// Parameters
			for _, p := range fn.Params {
				emitVariable(&sb, &locSB, &locFixups, &te, fn.Symbol, abbrevFormalParam, abbrevFormalParamLocList, p, fileIndex)
			}

			// Locals, grouped by lexical scope and emitted in deterministic order.
			scopeCount := len(fn.Scopes) + 1
			children := make([][]uint32, scopeCount)
			varsByScope := make([][]obj.Variable, scopeCount)

			for _, v := range fn.Locals {
				id := int(v.ScopeID)
				if id < 0 || id >= scopeCount {
					id = 0
				}
				varsByScope[id] = append(varsByScope[id], v)
			}

			for i, scope := range fn.Scopes {
				parent := int(scope.Parent)
				if parent < 0 || parent >= scopeCount {
					parent = 0
				}
				children[parent] = append(children[parent], uint32(i+1))
			}

			for _, ids := range children {
				slices.SortFunc(ids, func(a, b uint32) int {
					sa, sb := fn.Scopes[a-1], fn.Scopes[b-1]
					if c := cmp.Compare(sa.Start, sb.Start); c != 0 {
						return c
					}
					if c := cmp.Compare(sa.End, sb.End); c != 0 {
						return c
					}
					return cmp.Compare(a, b)
				})
			}

			var emitScope func(id uint32)
			emitScope = func(id uint32) {
				for _, v := range varsByScope[id] {
					emitVariable(&sb, &locSB, &locFixups, &te, fn.Symbol, abbrevVariable, abbrevVariableLocList, v, fileIndex)
				}

				for _, child := range children[id] {
					scope := fn.Scopes[child-1]
					sb.uleb(abbrevLexBlock)
					sb.relocAbs64Addend(fn.Symbol, int64(scope.Start))
					if scope.End > scope.Start {
						sb.u64(scope.End - scope.Start)
					} else {
						sb.u64(0)
					}

					emitScope(child)
					sb.u8(0) // end DW_TAG_lexical_block children
				}
			}

			if hasChildren {
				emitScope(0)
				sb.u8(0) // end DW_TAG_subprogram children
			}
		}

		te.flush()
		sb.u8(0) // end DW_TAG_compile_unit children
	}

	if len(locFixups) > 0 {
		locSym := locSB.finish(f, ".debug_loc")

		for _, fx := range locFixups {
			sb.relocs = append(sb.relocs, obj.Relocation{
				Target: locSym,
				Kind:   obj.RelocSecRel32,
				Offset: fx.off,
				Addend: fx.addend,
			})
		}
	}

	sb.patchU32(unitLenOff, uint32(sb.offset()-unitLenOff-4))
	sb.finish(f, ".debug_info")
}

type locFixup struct {
	off    int
	addend int64
}

func emitVariable(
	sb *sectionBuilder,
	locSB *sectionBuilder,
	locFixups *[]locFixup,
	te *typeEmitter,
	fnSym *obj.Symbol,
	inlineAbbrev uint64,
	listAbbrev uint64,
	v obj.Variable,
	fileIndex map[string]uint32,
) {
	useList := needsLocList(v.Locations)
	if useList {
		sb.uleb(listAbbrev)
	} else {
		sb.uleb(inlineAbbrev)
	}

	sb.str(v.Name)
	sb.u16(uint16(fileIndex[v.File]))
	sb.u32(v.Line)
	te.ref(v.Type)

	if useList {
		listOff := emitLocationList(locSB, fnSym, v.Locations)
		*locFixups = append(*locFixups, locFixup{off: sb.offset(), addend: int64(listOff)})
		sb.u32(0)
	} else {
		emitLocationExpr(sb, v.Locations)
	}
}

func emitLocationExpr(sb *sectionBuilder, locs []obj.Location) {
	if len(locs) == 0 {
		sb.uleb(0)
		return
	}

	expr := buildLocationExpr(locs[0])
	sb.uleb(uint64(len(expr)))
	sb.bytes(expr)
}

func encodeRanges(f *obj.File, codeSecs []*obj.Section) *obj.Symbol {
	var sb sectionBuilder

	for _, cs := range codeSecs {
		csSym := ensureSectionSymbol(f, cs)
		sb.u64(^uint64(0))           // Base address selection entry
		sb.relocAbs64(csSym)         // Section base address
		sb.u64(0)                    // Start offset relative to base
		sb.u64(uint64(len(cs.Data))) // End offset relative to base
	}

	sb.u64(0) // End-of-list marker
	sb.u64(0)

	return sb.finish(f, ".debug_ranges")
}

func encodeLines(f *obj.File, codeSecs []*obj.Section, files []string, fileIndex map[string]uint32) *obj.Symbol {
	const (
		lineBase   int8  = -5
		lineRange  uint8 = 14
		opcodeBase uint8 = 13
	)

	var sb sectionBuilder

	unitLenOff := sb.offset()
	sb.u32(0) // unit_length placeholder
	sb.u16(dwarfVersion4)
	headerLenOff := sb.offset()
	sb.u32(0) // header_length placeholder

	headerStart := sb.offset()
	sb.u8(1)                                             // minimum_instruction_length
	sb.u8(1)                                             // maximum_operations_per_instruction
	sb.u8(1)                                             // default_is_stmt
	sb.u8(byte(256 + int(lineBase)))                     // line_base (-5)
	sb.u8(lineRange)                                     // line_range (14)
	sb.u8(opcodeBase)                                    // opcode_base (13)
	sb.bytes([]byte{0, 1, 1, 1, 1, 0, 0, 0, 1, 0, 0, 1}) // standard_opcode_lengths[1..12]

	sb.u8(0) // Empty include_directories table

	for _, path := range files {
		sb.str(path)
		sb.u8(0) // dir_index = 0
		sb.u8(0) // mtime = 0
		sb.u8(0) // size = 0
	}
	sb.u8(0) // End of file_names table

	sb.patchU32(headerLenOff, uint32(sb.offset()-headerStart))

	for _, cs := range codeSecs {
		if len(cs.Lines) == 0 {
			continue
		}

		csSym := ensureSectionSymbol(f, cs)
		sb.u8(0)
		sb.u8(9)
		sb.u8(lneSetAddress)
		sb.relocAbs64(csSym)

		var (
			curPC   uint64 = 0
			curFile uint32 = 1
			curLine        = 1
			curCol  uint32 = 0
			hasRow         = false
		)

		for _, e := range cs.Lines {
			if e.File == "" || e.Line == 0 {
				continue
			}

			fileID := fileIndex[e.File]

			if hasRow && fileID == curFile && int(e.Line) == curLine && e.Column == curCol {
				continue
			}

			if fileID != curFile {
				sb.u8(lnsSetFile)
				sb.uleb(uint64(fileID))
				curFile = fileID
			}

			if e.Column != curCol {
				sb.u8(lnsSetColumn)
				sb.uleb(uint64(e.Column))
				curCol = e.Column
			}

			addrDelta := e.Offset - curPC
			lineDelta := int(e.Line) - curLine
			inLineRange := lineDelta >= int(lineBase) && lineDelta < int(lineBase)+int(lineRange)

			var op int
			if inLineRange && addrDelta <= 255 {
				op = (lineDelta - int(lineBase)) + int(lineRange)*int(addrDelta) + int(opcodeBase)
			}

			if op >= int(opcodeBase) && op <= 255 {
				sb.u8(uint8(op))
			} else {
				if addrDelta > 0 {
					sb.u8(lnsAdvancePC)
					sb.uleb(addrDelta)
				}

				if lineDelta != 0 {
					sb.u8(lnsAdvanceLine)
					sb.sleb(int64(lineDelta))
				}

				sb.u8(lnsCopy)
			}

			curPC = e.Offset
			curLine = int(e.Line)
			hasRow = true
		}

		if endPC := uint64(len(cs.Data)); endPC > curPC {
			sb.u8(lnsAdvancePC)
			sb.uleb(endPC - curPC)
		}

		sb.u8(0)
		sb.u8(1)
		sb.u8(lneEndSequence)
	}

	sb.patchU32(unitLenOff, uint32(sb.offset()-unitLenOff-4))

	return sb.finish(f, ".debug_line")
}

func ensureSectionSymbol(f *obj.File, sec *obj.Section) *obj.Symbol {
	for _, sym := range f.Symbols {
		if sym.Kind == obj.SymSection && sym.Section == sec {
			return sym
		}
	}

	return f.AddSymbol(&obj.Symbol{
		Name:    sec.Name,
		Kind:    obj.SymSection,
		Scope:   obj.ScopeLocal,
		Section: sec,
	})
}

func needsLocList(locs []obj.Location) bool {
	if len(locs) == 0 {
		return false
	}

	if len(locs) > 1 {
		return true
	}

	return locs[0].Start != 0 || locs[0].End != 0
}

func emitLocationList(locSB *sectionBuilder, fnSym *obj.Symbol, locs []obj.Location) uint32 {
	offset := uint32(locSB.offset())

	// Base address selection entry (relative to fnSym)
	locSB.u64(^uint64(0))
	locSB.relocAbs64(fnSym)

	for _, loc := range locs {
		if loc.End <= loc.Start {
			continue
		}

		expr := buildLocationExpr(loc)
		locSB.u64(loc.Start)
		locSB.u64(loc.End)
		locSB.u16(uint16(len(expr)))
		locSB.bytes(expr)
	}

	// End-of-list marker
	locSB.u64(0)
	locSB.u64(0)

	return offset
}

func buildLocationExpr(loc obj.Location) []byte {
	var expr sectionBuilder

	switch loc.Kind {
	case obj.LocFrameOff:
		expr.u8(opFbreg)
		expr.sleb(loc.Offset)

	case obj.LocStackOff:
		expr.u8(opBreg0 + 7) // RSP = DWARF reg 7 on AMD64
		expr.sleb(loc.Offset)

	case obj.LocReg:
		if loc.Reg < 32 {
			expr.u8(opReg0 + loc.Reg)
		} else {
			expr.u8(opRegx)
			expr.uleb(uint64(loc.Reg))
		}

	default:
		panic("backend.obj.dwarf.buildLocationExpr() - Invalid location kind")
	}

	return expr.buf
}
