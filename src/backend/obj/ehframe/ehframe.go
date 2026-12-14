package ehframe

import (
	"encoding/binary"
	"fireball/backend/obj"
	"fireball/core"
	"fmt"
)

// Hardware x86-64 register index -> DWARF AMD64 register number
var amd64ToDwarfReg = [16]uint8{
	0,  // RAX -> 0
	2,  // RCX -> 2
	1,  // RDX -> 1
	3,  // RBX -> 3
	7,  // RSP -> 7
	6,  // RBP -> 6
	4,  // RSI -> 4
	5,  // RDI -> 5
	8,  // R8  -> 8
	9,  // R9  -> 9
	10, // R10 -> 10
	11, // R11 -> 11
	12, // R12 -> 12
	13, // R13 -> 13
	14, // R14 -> 14
	15, // R15 -> 15
}

const (
	dwarfRegRSP = 7
	dwarfRegRIP = 16
)

// Emit consumes f.Unwind and emits DWARF .eh_frame sections for AMD64.
func Emit(f *obj.File) {
	if len(f.Unwind) == 0 {
		return
	}

	defer core.Scope()()

	var primary []obj.UnwindInfo
	var comdatSecs []*obj.Section
	comdatUnwind := make(map[*obj.Section][]obj.UnwindInfo)

	for _, u := range f.Unwind {
		sym := u.Symbol
		if sym == nil || sym.Section == nil || sym.Size == 0 {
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
		emitSection(f, primary, nil)
	}

	for _, sec := range comdatSecs {
		emitSection(f, comdatUnwind[sec], sec)
	}
}

func emitSection(f *obj.File, entries []obj.UnwindInfo, associative *obj.Section) {
	var b ehBuilder

	// 1. Common Information Entry (CIE)
	cieStart := len(b.buf)
	cieLenOff := b.u32(0) // Length placeholder
	b.u32(0)              // CIE_id = 0 (.eh_frame marker)
	b.u8(1)               // Version = 1
	b.bytes([]byte{'z', 'R', 0})
	b.uleb(1)                // code_alignment_factor = 1
	b.sleb(-8)               // data_alignment_factor = -8
	b.uleb(dwarfRegRIP)      // return_address_register = 16 (RIP)
	b.uleb(1)                // augmentation_data_length = 1
	b.u8(0x1b)               // DW_EH_PE_pcrel | DW_EH_PE_sdata4
	b.u8(0x0c)               // DW_CFA_def_cfa
	b.uleb(dwarfRegRSP)      //   reg = RSP (7)
	b.uleb(8)                //   offset = 8
	b.u8(0x80 | dwarfRegRIP) // DW_CFA_offset(RIP)
	b.uleb(1)                //   factored offset = 1 (1 * -8 = -8)
	b.padAlign(8)
	b.patchU32(cieLenOff, uint32(len(b.buf)-cieLenOff-4))

	// 2. Frame Description Entries (FDE)
	for _, u := range entries {
		fdeStart := len(b.buf)
		fdeLenOff := b.u32(0) // Length placeholder

		// CIE_pointer: backwards byte distance from this field to cieStart
		b.u32(uint32(fdeStart + 4 - cieStart))

		// initial_location (DW_EH_PE_pcrel | DW_EH_PE_sdata4; Addend: 4 cancels elf.go's -4)
		b.relocs = append(b.relocs, obj.Relocation{
			Target: u.Symbol,
			Kind:   obj.RelocPC32,
			Offset: len(b.buf),
			Addend: 4,
		})
		b.u32(0)

		b.u32(uint32(u.Symbol.Size)) // address_range
		b.uleb(0)                    // augmentation_data_length = 0

		encodeFDEOps(&b, u.Ops)

		b.padAlign(8)
		b.patchU32(fdeLenOff, uint32(len(b.buf)-fdeLenOff-4))
	}

	f.AddSection(&obj.Section{
		Name:        ".eh_frame",
		Kind:        obj.SecReadOnly,
		Align:       8,
		Associative: associative,
		Data:        b.buf,
		Relocations: b.relocs,
	})
}

func encodeFDEOps(b *ehBuilder, ops []obj.UnwindOp) {
	curPC := uint32(0)
	cfaReg := uint8(dwarfRegRSP)
	cfaOffset := uint32(8)
	rspToCfaOffset := uint32(8)

	for _, op := range ops {
		if op.Offset > curPC {
			delta := op.Offset - curPC
			switch {
			case delta <= 63:
				b.u8(0x40 | uint8(delta)) // DW_CFA_advance_loc
			case delta <= 0xff:
				b.u8(0x02) // DW_CFA_advance_loc1
				b.u8(uint8(delta))
			case delta <= 0xffff:
				b.u8(0x03) // DW_CFA_advance_loc2
				b.u16(uint16(delta))
			default:
				b.u8(0x04) // DW_CFA_advance_loc4
				b.u32(delta)
			}
			curPC = op.Offset
		}

		switch op.Kind {
		case obj.UnwindPushReg:
			dreg := amd64ToDwarfReg[op.Reg&15]
			rspToCfaOffset += 8

			if cfaReg == dwarfRegRSP {
				cfaOffset = rspToCfaOffset
				b.u8(0x0e) // DW_CFA_def_cfa_offset
				b.uleb(uint64(cfaOffset))
			}

			b.u8(0x80 | dreg) // DW_CFA_offset
			b.uleb(uint64(rspToCfaOffset / 8))

		case obj.UnwindSetFrame:
			if op.Value > rspToCfaOffset {
				panic(fmt.Sprintf("obj.ehframe.encodeFDEOps() - frame offset %d exceeds RSP-to-CFA offset %d", op.Value, rspToCfaOffset))
			}

			prevCfaReg := cfaReg
			cfaReg = amd64ToDwarfReg[op.Reg&15]
			cfaOffset = rspToCfaOffset - op.Value

			if prevCfaReg == dwarfRegRSP && op.Value == 0 {
				b.u8(0x0d) // DW_CFA_def_cfa_register
				b.uleb(uint64(cfaReg))
			} else {
				b.u8(0x0c) // DW_CFA_def_cfa
				b.uleb(uint64(cfaReg))
				b.uleb(uint64(cfaOffset))
			}

		case obj.UnwindAllocStack:
			rspToCfaOffset += op.Value

			if cfaReg == dwarfRegRSP {
				cfaOffset = rspToCfaOffset
				b.u8(0x0e) // DW_CFA_def_cfa_offset
				b.uleb(uint64(cfaOffset))
			}

		case obj.UnwindSaveReg:
			if op.Value > rspToCfaOffset || (rspToCfaOffset-op.Value)%8 != 0 {
				panic(fmt.Sprintf("obj.ehframe.encodeFDEOps() - invalid register save offset %d (RSP-to-CFA offset %d)", op.Value, rspToCfaOffset))
			}

			dreg := amd64ToDwarfReg[op.Reg&15]
			b.u8(0x80 | dreg) // DW_CFA_offset
			b.uleb(uint64((rspToCfaOffset - op.Value) / 8))
		}
	}
}

type ehBuilder struct {
	buf    []byte
	relocs []obj.Relocation
}

func (b *ehBuilder) u8(v uint8) {
	b.buf = append(b.buf, v)
}

func (b *ehBuilder) u16(v uint16) {
	b.buf = binary.LittleEndian.AppendUint16(b.buf, v)
}

func (b *ehBuilder) u32(v uint32) int {
	off := len(b.buf)
	b.buf = binary.LittleEndian.AppendUint32(b.buf, v)
	return off
}

func (b *ehBuilder) patchU32(off int, v uint32) {
	binary.LittleEndian.PutUint32(b.buf[off:], v)
}

func (b *ehBuilder) bytes(p []byte) {
	b.buf = append(b.buf, p...)
}

func (b *ehBuilder) uleb(v uint64) {
	for {
		byt := uint8(v & 0x7f)
		v >>= 7
		if v != 0 {
			byt |= 0x80
		}
		b.buf = append(b.buf, byt)
		if v == 0 {
			break
		}
	}
}

func (b *ehBuilder) sleb(v int64) {
	for {
		byt := uint8(v & 0x7f)
		v >>= 7
		done := (v == 0 && byt&0x40 == 0) || (v == -1 && byt&0x40 != 0)
		if !done {
			byt |= 0x80
		}
		b.buf = append(b.buf, byt)
		if done {
			break
		}
	}
}

func (b *ehBuilder) padAlign(align int) {
	for len(b.buf)%align != 0 {
		b.buf = append(b.buf, 0x00) // DW_CFA_nop
	}
}
