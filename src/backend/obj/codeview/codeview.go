package codeview

import (
	"cmp"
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

	te := newTypeEmitter()

	// Emit primary .debug$S section
	emitDebugS(f, te, f.Unit, primaryFuncs, nil)

	// Emit associative COMDAT .debug$S sections for deduplicated functions
	for _, sec := range comdatSections {
		emitDebugS(f, te, nil, comdatFuncs[sec], sec)
	}

	// Emit .debug$T after all types referenced in .debug$S have been registered
	te.finish(f)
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

func emitDebugS(f *obj.File, te *typeEmitter, unit *obj.Unit, funcs []funcDebug, associative *obj.Section) {
	var sb sectionBuilder
	sb.u32(cvSignatureC13)

	// 1. DEBUG_S_SYMBOLS
	symSub := sb.beginSubsection(debugSSymbols)

	if unit != nil {
		writeObjName(&sb, unit.File)
		writeCompile3(&sb, unit.Producer)
	}

	for _, fn := range funcs {
		writeProc(&sb, te, symSub, fn.fn)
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

func writeProc(sb *sectionBuilder, te *typeEmitter, symSubLenOff int, fn *obj.Function) {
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

	// Build function type index
	paramTypes := make([]*obj.Type, len(fn.Params))
	for i, p := range fn.Params {
		paramTypes[i] = p.Type
	}
	funcTI := te.ref(&obj.Type{
		Kind:    obj.TypeFunc,
		Params:  paramTypes,
		Returns: fn.ReturnType,
	})

	rec := sb.beginRecord(kind)
	procOff := uint32(rec - symPayloadStart)
	sb.u32(0) // Parent
	endFieldOff := len(sb.buf)
	sb.u32(0)                // End (patched below)
	sb.u32(0)                // Next
	sb.u32(uint32(sym.Size)) // CodeSize
	sb.u32(0)                // DbgStart
	sb.u32(uint32(sym.Size)) // DbgEnd
	sb.u32(funcTI)           // FunctionType
	sb.relocSecRel32(sym)    // CodeOffset
	sb.relocSecIdx(sym)      // Segment
	sb.u8(0)                 // Flags
	sb.str(name)
	sb.endRecord(rec)

	// S_FRAMEPROC: tells CodeView that frame-pointer-relative offsets use RBP
	writeFrameProc(sb)

	// Parameters
	for _, p := range fn.Params {
		writeLocal(sb, te, sym, p, true)
	}

	// Locals, grouped by lexical scope and emitted in deterministic order.
	scopeCount := len(fn.Scopes) + 1
	children := make([][]uint32, scopeCount)
	localsByScope := make([][]obj.Variable, scopeCount)

	for _, v := range fn.Locals {
		id := int(v.ScopeID)
		if id < 0 || id >= scopeCount {
			id = 0
		}
		localsByScope[id] = append(localsByScope[id], v)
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

	for _, v := range localsByScope[0] {
		writeLocal(sb, te, sym, v, false)
	}

	var writeBlocks func(parentID uint32, parentOff uint32)
	writeBlocks = func(parentID uint32, parentOff uint32) {
		for _, child := range children[parentID] {
			scope := fn.Scopes[child-1]

			blkRec := sb.beginRecord(sBlock32)
			blkOff := uint32(blkRec - symPayloadStart)
			sb.u32(parentOff) // Parent
			blkEndOff := len(sb.buf)
			sb.u32(0) // End (patched below)
			if scope.End > scope.Start {
				sb.u32(uint32(scope.End - scope.Start)) // Length
			} else {
				sb.u32(0)
			}
			sb.relocSecRel32Addend(sym, int64(scope.Start)) // Offset
			sb.relocSecIdx(sym)                             // Segment
			sb.u8(0)                                        // empty name
			sb.endRecord(blkRec)

			for _, v := range localsByScope[child] {
				writeLocal(sb, te, sym, v, false)
			}
			writeBlocks(child, blkOff)

			blkEndRec := sb.beginRecord(sEnd)
			sb.patchU32(blkEndOff, uint32(blkEndRec-symPayloadStart))
			sb.endRecord(blkEndRec)
		}
	}

	writeBlocks(0, procOff)

	endRec := sb.beginRecord(sEnd)
	sb.patchU32(endFieldOff, uint32(endRec-symPayloadStart))
	sb.endRecord(endRec)
}

func writeFrameProc(sb *sectionBuilder) {
	rec := sb.beginRecord(sFrameProc)
	sb.u32(0)                       // FrameSize
	sb.u32(0)                       // PadSize
	sb.u32(0)                       // OffsetOfPad
	sb.u32(0)                       // SizeOfCalleeSaveRegisters
	sb.u32(0)                       // OffsetOfExceptionHandler
	sb.u16(0)                       // SectionOfExceptionHandler
	sb.u32(cvFrameProcLocalBaseRBP) // Flags: local base pointer = RBP
	sb.endRecord(rec)
}

// dwarfToCodeViewRegister maps AMD64 DWARF register numbers, which obj.Location
// uses, to CodeView CV_AMD64_* register numbers.
func dwarfToCodeViewRegister(reg uint8) uint16 {
	switch {
	case reg <= 15:
		return [16]uint16{
			328, // RAX
			331, // RDX
			330, // RCX
			329, // RBX
			332, // RSI
			333, // RDI
			334, // RBP
			335, // RSP
			336, // R8
			337, // R9
			338, // R10
			339, // R11
			340, // R12
			341, // R13
			342, // R14
			343, // R15
		}[reg]
	case reg == 16:
		return 33 // RIP
	case reg >= 17 && reg <= 24:
		return 154 + uint16(reg-17) // XMM0..XMM7
	case reg >= 25 && reg <= 32:
		return 252 + uint16(reg-25) // XMM8..XMM15
	default:
		panic("backend.obj.codeview.dwarfToCodeViewRegister() - Invalid DWARF register")
	}
}

func writeLocal(sb *sectionBuilder, te *typeEmitter, fnSym *obj.Symbol, v obj.Variable, isParam bool) {
	ti := te.ref(v.Type)

	var flags uint16
	if isParam {
		flags |= cvLocalIsParam
	}

	rec := sb.beginRecord(sLocal)
	sb.u32(ti)
	sb.u16(flags)
	sb.str(v.Name)
	sb.endRecord(rec)

	for _, loc := range v.Locations {
		start := loc.Start
		end := loc.End
		if end == 0 {
			end = fnSym.Size
		}
		if end <= start {
			continue
		}

		for cur := start; cur < end; {
			chunk := min(end-cur, 0xFFFF)

			var dr int
			switch loc.Kind {
			case obj.LocFrameOff:
				dr = sb.beginRecord(sDefRangeFramePointerRel)
				sb.i32(int32(loc.Offset)) // Offset from RBP

			case obj.LocStackOff:
				dr = sb.beginRecord(sDefRangeRegisterRel)
				sb.u16(cvRegAMD64RSP)     // Base register
				sb.u16(0)                 // Flags
				sb.i32(int32(loc.Offset)) // Offset from RSP

			case obj.LocReg:
				dr = sb.beginRecord(sDefRangeRegister)
				sb.u16(dwarfToCodeViewRegister(loc.Reg)) // Register
				sb.u16(0)                                // MayHaveNoName

			default:
				panic("backend.obj.codeview.writeLocal() - Invalid location kind")
			}

			sb.relocSecRel32Addend(fnSym, int64(cur)) // Range start
			sb.relocSecIdx(fnSym)                     // Range segment
			sb.u16(uint16(chunk))                     // Range length
			sb.endRecord(dr)

			cur += chunk
		}
	}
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
