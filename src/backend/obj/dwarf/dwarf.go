package dwarf

import (
	"fireball/backend/obj"
	"fireball/core"
)

const (
	abbrevCompileUnitSingle  = 1
	abbrevCompileUnitRanges  = 2
	abbrevSubprogram         = 3
	abbrevSubprogramExternal = 4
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

	if hasFuncs {
		writeAbbrev(&sb, abbrevSubprogram, TagSubprogram, false,
			abbrevAttr{AttrName, FormString},
			abbrevAttr{AttrDeclFile, FormData2},
			abbrevAttr{AttrDeclLine, FormData4},
			abbrevAttr{AttrLowPC, FormAddr},
			abbrevAttr{AttrHighPC, FormData8},
		)

		writeAbbrev(&sb, abbrevSubprogramExternal, TagSubprogram, false,
			abbrevAttr{AttrName, FormString},
			abbrevAttr{AttrDeclFile, FormData2},
			abbrevAttr{AttrDeclLine, FormData4},
			abbrevAttr{AttrLowPC, FormAddr},
			abbrevAttr{AttrHighPC, FormData8},
			abbrevAttr{AttrExternal, FormFlagPresent},
		)
	}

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
	if len(funcs) > 0 {
		for _, fn := range funcs {
			if fn.Symbol.Scope == obj.ScopeGlobal {
				sb.uleb(abbrevSubprogramExternal)
			} else {
				sb.uleb(abbrevSubprogram)
			}

			name := fn.Name
			if name == "" {
				name = fn.Symbol.Name
			}

			sb.str(name)
			sb.u16(uint16(fileIndex[fn.File]))
			sb.u32(fn.Line)
			sb.relocAbs64(fn.Symbol) // DW_AT_low_pc
			sb.u64(fn.Symbol.Size)   // DW_AT_high_pc (byte length)
		}

		sb.u8(0) // End of DW_TAG_compile_unit children
	}

	sb.patchU32(unitLenOff, uint32(sb.offset()-unitLenOff-4))
	sb.finish(f, ".debug_info")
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
