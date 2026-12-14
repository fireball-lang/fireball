package winunwind

import (
	"encoding/binary"
	"fireball/backend/obj"
	"fireball/core"
	"fmt"
	"slices"
)

const (
	unwVersion1      = 1
	unwFlagNoHandler = 0x00
	unwFlagEHandler  = 0x01
	unwFlagUHandler  = 0x02
	unwFlagChainInfo = 0x04

	uwopPushNonvol    = 0
	uwopAllocLarge    = 1
	uwopAllocSmall    = 2
	uwopSetFPReg      = 3
	uwopSaveNonvol    = 4
	uwopSaveNonvolFar = 5
)

// Emit consumes f.Unwind and emits Windows x64 .pdata and .xdata sections.
func Emit(f *obj.File) {
	if f == nil || f.Arch != obj.AMD64 || len(f.Unwind) == 0 {
		return
	}

	defer core.Scope()()

	var primary []obj.UnwindInfo
	var comdatSecs []*obj.Section
	comdatUnwind := make(map[*obj.Section][]obj.UnwindInfo)

	for _, u := range f.Unwind {
		sym := u.Symbol
		// Leaf functions with no prologue unwind operations require no .pdata/.xdata entry under the Windows x64 ABI.
		if sym == nil || sym.Section == nil || sym.Size == 0 || len(u.Ops) == 0 {
			continue
		}

		if sym.Section.Deduplicate {
			if _, exists := comdatUnwind[sym.Section]; !exists {
				comdatSecs = append(comdatSecs, sym.Section)
			}
			comdatUnwind[sym.Section] = append(comdatUnwind[sym.Section], u)
		} else {
			primary = append(primary, u)
		}
	}

	if len(primary) > 0 {
		emitPair(f, primary, nil)
	}

	for _, sec := range comdatSecs {
		emitPair(f, comdatUnwind[sec], sec)
	}
}

func emitPair(f *obj.File, entries []obj.UnwindInfo, associative *obj.Section) {
	// Windows x64 requires .pdata entries to be sorted in ascending order of function start address.
	slices.SortFunc(entries, func(a, b obj.UnwindInfo) int {
		if a.Symbol.Value < b.Symbol.Value {
			return -1
		}
		if a.Symbol.Value > b.Symbol.Value {
			return 1
		}
		return 0
	})

	var xdata sectionBuilder
	var pdata sectionBuilder

	xdataSec := &obj.Section{
		Name:        ".xdata",
		Kind:        obj.SecReadOnly,
		Align:       4,
		Associative: associative,
	}

	xdataSym := f.AddSymbol(&obj.Symbol{
		Name:    ".xdata",
		Kind:    obj.SymSection,
		Scope:   obj.ScopeLocal,
		Section: xdataSec,
	})

	for _, u := range entries {
		unwindInfoOff := uint32(len(xdata.buf))
		encodeUnwindInfo(&xdata, u)

		// RUNTIME_FUNCTION (12 bytes)
		pdata.relocRVA32(u.Symbol, 0)                    // BeginAddress
		pdata.relocRVA32(u.Symbol, int64(u.Symbol.Size)) // EndAddress
		pdata.relocRVA32(xdataSym, int64(unwindInfoOff)) // UnwindInfoAddress
	}

	xdataSec.Data = xdata.buf
	xdataSec.Relocations = xdata.relocs
	f.AddSection(xdataSec)

	f.AddSection(&obj.Section{
		Name:        ".pdata",
		Kind:        obj.SecReadOnly,
		Align:       4,
		Associative: associative,
		Data:        pdata.buf,
		Relocations: pdata.relocs,
	})
}

func encodeUnwindInfo(sb *sectionBuilder, u obj.UnwindInfo) {
	var (
		prologSize  uint8
		frameReg    uint8
		frameOffset uint8
	)

	for _, op := range u.Ops {
		if op.Offset > 255 {
			panic(fmt.Sprintf("obj.winunwind.encodeUnwindInfo() - function %q prologue offset %d exceeds 255-byte Windows x64 limit", u.Symbol.Name, op.Offset))
		}

		if uint8(op.Offset) > prologSize {
			prologSize = uint8(op.Offset)
		}

		if op.Kind == obj.UnwindSetFrame {
			if op.Value%16 != 0 || op.Value > 240 {
				panic(fmt.Sprintf("obj.winunwind.encodeUnwindInfo() - invalid frame offset %d in %q (must be a multiple of 16 <= 240)", op.Value, u.Symbol.Name))
			}

			// Windows x64 UNWIND_INFO register numbering matches hardware x86-64 GPR indices (0..15).
			frameReg = op.Reg & 0x0F
			frameOffset = uint8(op.Value / 16)
		}
	}

	// UNWIND_INFO header (4 bytes)
	sb.u8((unwFlagNoHandler << 3) | unwVersion1)
	sb.u8(prologSize)
	countOff := sb.u8(0) // CountOfCodes placeholder
	sb.u8((frameOffset << 4) | frameReg)

	var codeSlots uint8

	// UNWIND_CODE entries must be emitted in reverse order of prologue execution (descending CodeOffset).
	for _, op := range slices.Backward(u.Ops) {
		codeOff := uint8(op.Offset)

		switch op.Kind {
		case obj.UnwindPushReg:
			reg := op.Reg & 0x0F
			sb.u8(codeOff)
			sb.u8((reg << 4) | uwopPushNonvol)
			codeSlots++

		case obj.UnwindSetFrame:
			sb.u8(codeOff)
			sb.u8(uwopSetFPReg)
			codeSlots++

		case obj.UnwindAllocStack:
			size := op.Value
			if size == 0 || size%8 != 0 {
				panic(fmt.Sprintf("obj.winunwind.encodeUnwindInfo() - invalid stack allocation %d in %q (must be non-zero multiple of 8)", size, u.Symbol.Name))
			}

			if size <= 128 {
				opInfo := uint8((size - 8) / 8)
				sb.u8(codeOff)
				sb.u8((opInfo << 4) | uwopAllocSmall)
				codeSlots++
			} else if size/8 <= 0xFFFF {
				sb.u8(codeOff)
				sb.u8((0 << 4) | uwopAllocLarge)
				sb.u16(uint16(size / 8))
				codeSlots += 2
			} else {
				sb.u8(codeOff)
				sb.u8((1 << 4) | uwopAllocLarge)
				sb.u16(uint16(size))
				sb.u16(uint16(size >> 16))
				codeSlots += 3
			}

		case obj.UnwindSaveReg:
			reg := op.Reg & 0x0F
			if op.Value%8 != 0 {
				panic(fmt.Sprintf("obj.winunwind.encodeUnwindInfo() - invalid register save offset %d in %q (must be multiple of 8)", op.Value, u.Symbol.Name))
			}

			if op.Value/8 <= 0xFFFF {
				sb.u8(codeOff)
				sb.u8((reg << 4) | uwopSaveNonvol)
				sb.u16(uint16(op.Value / 8))
				codeSlots += 2
			} else {
				sb.u8(codeOff)
				sb.u8((reg << 4) | uwopSaveNonvolFar)
				sb.u16(uint16(op.Value))
				sb.u16(uint16(op.Value >> 16))
				codeSlots += 3
			}
		}
	}

	sb.buf[countOff] = codeSlots

	// UNWIND_CODE array is padded to an even number of 2-byte slots (4-byte alignment).
	sb.padAlign(4)
}

type sectionBuilder struct {
	buf    []byte
	relocs []obj.Relocation
}

func (b *sectionBuilder) u8(v uint8) int {
	off := len(b.buf)
	b.buf = append(b.buf, v)
	return off
}

func (b *sectionBuilder) u16(v uint16) {
	b.buf = binary.LittleEndian.AppendUint16(b.buf, v)
}

func (b *sectionBuilder) u32(v uint32) {
	b.buf = binary.LittleEndian.AppendUint32(b.buf, v)
}

func (b *sectionBuilder) padAlign(align int) {
	for len(b.buf)%align != 0 {
		b.buf = append(b.buf, 0)
	}
}

func (b *sectionBuilder) relocRVA32(target *obj.Symbol, addend int64) {
	b.relocs = append(b.relocs, obj.Relocation{
		Target: target,
		Kind:   obj.RelocRVA32,
		Offset: len(b.buf),
		Addend: addend,
	})
	b.u32(0)
}
