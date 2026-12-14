package codeview

import (
	"fireball/backend/obj"
	"fireball/core"
	"slices"
)

type funcDebug struct {
	fn    *obj.Function
	lines []obj.LineEntry // Offsets are relative to sym.Value
}

// Emit consumes standardised obj debug metadata and emits it into .debug$S and .debug$T sections as CodeView C13.
func Emit(f *obj.File) {
	if f.Unit == nil {
		return
	}

	defer core.Scope()()

	// Group functions by code section
	secFuncs := make(map[*obj.Section][]*obj.Function)
	var orderedSecs []*obj.Section

	for i := 0; i < len(f.Unit.Functions); i++ {
		fn := &f.Unit.Functions[i]

		sym := fn.Symbol
		if sym == nil || sym.Section == nil || sym.Section.Kind != obj.SecText || sym.Size == 0 {
			continue
		}

		if sym.Value+sym.Size > uint64(len(sym.Section.Data)) {
			continue
		}

		if _, exists := secFuncs[sym.Section]; !exists {
			orderedSecs = append(orderedSecs, sym.Section)
		}

		secFuncs[sym.Section] = append(secFuncs[sym.Section], fn)
	}

	if len(orderedSecs) == 0 {
		return
	}

	var primaryFuncs []funcDebug
	var comdatSections []*obj.Section
	comdatFuncs := make(map[*obj.Section][]funcDebug)

	for _, sec := range orderedSecs {
		funcs := secFuncs[sec]

		slices.SortFunc(funcs, func(a, b *obj.Function) int {
			if a.Symbol.Value < b.Symbol.Value {
				return -1
			}
			if a.Symbol.Value > b.Symbol.Value {
				return 1
			}
			return 0
		})

		collected := sliceFunctionLines(sec, funcs)

		if sec.Deduplicate {
			comdatSections = append(comdatSections, sec)
			comdatFuncs[sec] = collected
		} else {
			primaryFuncs = append(primaryFuncs, collected...)
		}
	}

	// Emit .debug$T (minimal C13 type signature header)
	var tb sectionBuilder
	tb.u32(cvSignatureC13)
	tb.finish(f, ".debug$T", nil)

	// Emit primary .debug$S section
	emitDebugS(f, f.Unit, primaryFuncs, nil)

	// Emit associative COMDAT .debug$S sections for deduplicated functions
	for _, sec := range comdatSections {
		emitDebugS(f, nil, comdatFuncs[sec], sec)
	}
}

func sliceFunctionLines(sec *obj.Section, funcs []*obj.Function) []funcDebug {
	result := make([]funcDebug, len(funcs))
	lineIdx := 0
	lines := sec.Lines

	for i, fn := range funcs {
		result[i].fn = fn
		fnStart := fn.Symbol.Value
		fnEnd := fnStart + fn.Symbol.Size

		for lineIdx < len(lines) && lines[lineIdx].Offset < fnStart {
			lineIdx++
		}

		var prev obj.LineEntry
		hasPrev := false

		for lineIdx < len(lines) && lines[lineIdx].Offset < fnEnd {
			e := lines[lineIdx]
			lineIdx++

			if e.File == "" || e.Line == 0 {
				continue
			}

			rel := obj.LineEntry{
				Offset: e.Offset - fnStart,
				File:   e.File,
				Line:   e.Line,
				Column: e.Column,
			}

			if hasPrev && prev.File == rel.File && prev.Line == rel.Line && prev.Column == rel.Column {
				continue
			}

			result[i].lines = append(result[i].lines, rel)
			prev = rel
			hasPrev = true
		}
	}

	return result
}

func emitDebugS(f *obj.File, unit *obj.Unit, funcs []funcDebug, associative *obj.Section) {
	var sb sectionBuilder
	sb.u32(cvSignatureC13)

	// 1. DEBUG_S_SYMBOLS
	symSub := sb.beginSubsection(debugSSymbols)

	if unit != nil {
		writeObjName(&sb, unit.File)
		writeCompile3(&sb, unit.Producer)
	}

	for _, fn := range funcs {
		writeProc(&sb, symSub, fn.fn)
	}

	sb.endSubsection(symSub)

	// Check if functions have lines
	hasLines := false

	for _, fn := range funcs {
		if len(fn.lines) > 0 {
			hasLines = true
			break
		}
	}

	if hasLines {
		// 2. DEBUG_S_STRINGTABLE & DEBUG_S_FILECHKSMS
		fileOffsets := writeStringAndChecksumTables(&sb, funcs)

		// 3. DEBUG_S_LINES (one subsection per function with line entries)
		for _, fn := range funcs {
			if len(fn.lines) > 0 {
				writeFuncLines(&sb, fn, fileOffsets)
			}
		}
	}

	sb.finish(f, ".debug$S", associative)
}

func writeObjName(sb *sectionBuilder, objName string) {
	rec := sb.beginRecord(sObjName)
	sb.u32(0) // Signature
	sb.str(objName)
	sb.endRecord(rec)
}

func writeCompile3(sb *sectionBuilder, producer string) {
	rec := sb.beginRecord(sCompile3)
	sb.u32(cvCflC)   // Source language
	sb.u16(cvCflX64) // Target CPU (AMD64)
	sb.u16(0)        // FrontendMajor
	sb.u16(1)        // FrontendMinor
	sb.u16(0)        // FrontendBuild
	sb.u16(0)        // FrontendQFE
	sb.u16(0)        // BackendMajor
	sb.u16(1)        // BackendMinor
	sb.u16(0)        // BackendBuild
	sb.u16(0)        // BackendQFE
	sb.str(producer)
	sb.endRecord(rec)
}

func writeProc(sb *sectionBuilder, symSubLenOff int, fn *obj.Function) {
	symPayloadStart := symSubLenOff + 4
	sym := fn.Symbol

	kind := sGProc32
	if sym.Scope == obj.ScopeLocal {
		kind = sLProc32
	}

	name := fn.Name
	if name == "" {
		name = sym.Name
	}

	rec := sb.beginRecord(kind)
	sb.u32(0) // Parent
	endFieldOff := len(sb.buf)
	sb.u32(0)                // End (patched below)
	sb.u32(0)                // Next
	sb.u32(uint32(sym.Size)) // CodeSize
	sb.u32(0)                // DbgStart
	sb.u32(uint32(sym.Size)) // DbgEnd
	sb.u32(0)                // FunctionType (T_NOTYPE)
	sb.relocSecRel32(sym)    // CodeOffset
	sb.relocSecIdx(sym)      // Segment
	sb.u8(0)                 // Flags
	sb.str(name)
	sb.endRecord(rec)

	endRec := sb.beginRecord(sEnd)
	sb.patchU32(endFieldOff, uint32(endRec-symPayloadStart))
	sb.endRecord(endRec)
}

// writeStringAndChecksumTables emits DEBUG_S_STRINGTABLE and DEBUG_S_FILECHKSMS,
// returning a map from file path to its byte offset inside DEBUG_S_FILECHKSMS.
func writeStringAndChecksumTables(sb *sectionBuilder, funcs []funcDebug) map[string]uint32 {
	var files []string
	strOffsets := make(map[string]uint32)
	chksumOffsets := make(map[string]uint32)

	strSub := sb.beginSubsection(debugSStringTable)
	sb.u8(0) // Offset 0 is always the empty string
	curStrOff := uint32(1)

	for _, fn := range funcs {
		for _, e := range fn.lines {
			if _, exists := strOffsets[e.File]; exists {
				continue
			}

			strOffsets[e.File] = curStrOff
			chksumOffsets[e.File] = uint32(len(files) * 8) // Each checksum entry is 8 bytes
			files = append(files, e.File)

			sb.str(e.File)
			curStrOff += uint32(len(e.File) + 1)
		}
	}

	sb.endSubsection(strSub)

	chkSub := sb.beginSubsection(debugSFileChksms)

	for _, path := range files {
		sb.u32(strOffsets[path]) // Offset into DEBUG_S_STRINGTABLE
		sb.u8(0)                 // ChecksumSize
		sb.u8(chksumKindNone)    // ChecksumKind
		sb.u16(0)                // Padding
	}

	sb.endSubsection(chkSub)

	return chksumOffsets
}

func writeFuncLines(sb *sectionBuilder, fn funcDebug, fileOffsets map[string]uint32) {
	sym := fn.fn.Symbol
	lineSub := sb.beginSubsection(debugSLines)

	// LineFragmentHeader (12 bytes)
	sb.relocSecRel32(sym)      // RelocOffset
	sb.relocSecIdx(sym)        // RelocSegment
	sb.u16(cvLinesHaveColumns) // Flags
	sb.u32(uint32(sym.Size))   // CodeSize

	// Group contiguous lines by source file into LineBlockFragmentHeader blocks
	i := 0

	for i < len(fn.lines) {
		file := fn.lines[i].File
		end := i + 1
		for end < len(fn.lines) && fn.lines[end].File == file {
			end++
		}

		block := fn.lines[i:end]
		n := uint32(len(block))
		blockSize := 12 + n*8 + n*4 // Header (12B) + LineNumberEntry[n] (8B each) + ColumnNumberEntry[n] (4B each)

		sb.u32(fileOffsets[file]) // NameIndex (byte offset in DEBUG_S_FILECHKSMS)
		sb.u32(n)                 // NumLines
		sb.u32(blockSize)         // BlockSize

		for _, e := range block {
			sb.u32(uint32(e.Offset))
			sb.u32((e.Line & 0x00FFFFFF) | cvLineIsStatement)
		}

		for _, e := range block {
			col := min(e.Column, 0xFFFF)
			sb.u16(uint16(col))
			sb.u16(0) // EndColumn
		}

		i = end
	}

	sb.endSubsection(lineSub)
}
