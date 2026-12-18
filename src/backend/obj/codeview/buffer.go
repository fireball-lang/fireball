package codeview

import (
	"encoding/binary"
	"fireball/backend/obj"
)

type sectionBuilder struct {
	buf    []byte
	relocs []obj.Relocation
}

func (b *sectionBuilder) u8(v uint8)   { b.buf = append(b.buf, v) }
func (b *sectionBuilder) u16(v uint16) { b.buf = binary.LittleEndian.AppendUint16(b.buf, v) }
func (b *sectionBuilder) u32(v uint32) { b.buf = binary.LittleEndian.AppendUint32(b.buf, v) }
func (b *sectionBuilder) u64(v uint64) { b.buf = binary.LittleEndian.AppendUint64(b.buf, v) }
func (b *sectionBuilder) i16(v int16)  { b.u16(uint16(v)) }
func (b *sectionBuilder) i32(v int32)  { b.u32(uint32(v)) }
func (b *sectionBuilder) i64(v int64)  { b.u64(uint64(v)) }

func (b *sectionBuilder) str(s string) {
	b.buf = append(b.buf, s...)
	b.buf = append(b.buf, 0x00)
}

func (b *sectionBuilder) patchU16(off int, v uint16) {
	binary.LittleEndian.PutUint16(b.buf[off:off+2], v)
}

func (b *sectionBuilder) patchU32(off int, v uint32) {
	binary.LittleEndian.PutUint32(b.buf[off:off+4], v)
}

func (b *sectionBuilder) align4Zero() {
	for len(b.buf)%4 != 0 {
		b.buf = append(b.buf, 0x00)
	}
}

func (b *sectionBuilder) align4Pad() {
	if rem := len(b.buf) % 4; rem != 0 {
		for pad := 4 - rem; pad > 0; pad-- {
			b.u8(uint8(0xF0 + pad))
		}
	}
}

func (b *sectionBuilder) beginSubsection(kind uint32) int {
	b.u32(kind)
	lenOff := len(b.buf)
	b.u32(0) // payload length placeholder

	return lenOff
}

func (b *sectionBuilder) endSubsection(lenOff int) {
	payloadStart := lenOff + 4
	b.patchU32(lenOff, uint32(len(b.buf)-payloadStart))
	b.align4Zero()
}

func (b *sectionBuilder) beginRecord(kind uint16) int {
	off := len(b.buf)
	b.u16(0) // reclen placeholder
	b.u16(kind)

	return off
}

func (b *sectionBuilder) endRecord(startOff int) {
	if rem := (len(b.buf) - startOff) % 4; rem != 0 {
		for pad := 4 - rem; pad > 0; pad-- {
			b.u8(uint8(0xF0 + pad))
		}
	}

	b.patchU16(startOff, uint16(len(b.buf)-startOff-2))
}

// encodedInteger writes a CodeView numeric leaf (used for struct sizes, field offsets, enum values).
func (b *sectionBuilder) encodedUint(v uint64) {
	switch {
	case v < uint64(lfNumericThreshold):
		b.u16(uint16(v))
	case v <= 0xFFFF:
		b.u16(lfUShort)
		b.u16(uint16(v))
	case v <= 0xFFFFFFFF:
		b.u16(lfULong)
		b.u32(uint32(v))
	default:
		b.u16(lfUQuad)
		b.u64(v)
	}
}

func (b *sectionBuilder) encodedInt(v int64) {
	if v >= 0 {
		b.encodedUint(uint64(v))
		return
	}

	switch {
	case v >= -128:
		b.u16(lfChar)
		b.u8(uint8(int8(v)))
	case v >= -32768:
		b.u16(lfShort)
		b.i16(int16(v))
	case v >= -2147483648:
		b.u16(lfLong)
		b.i32(int32(v))
	default:
		b.u16(lfQuad)
		b.i64(v)
	}
}

func (b *sectionBuilder) relocSecRel32(target *obj.Symbol) {
	b.relocSecRel32Addend(target, 0)
}

func (b *sectionBuilder) relocSecRel32Addend(target *obj.Symbol, addend int64) {
	b.relocs = append(b.relocs, obj.Relocation{
		Target: target,
		Kind:   obj.RelocSecRel32,
		Offset: len(b.buf),
		Addend: addend,
	})

	b.u32(0)
}

func (b *sectionBuilder) relocSecIdx(target *obj.Symbol) {
	b.relocs = append(b.relocs, obj.Relocation{
		Target: target,
		Kind:   obj.RelocSecIdx,
		Offset: len(b.buf),
	})

	b.u16(0)
}

func (b *sectionBuilder) finish(f *obj.File, name string, associative *obj.Section) {
	f.AddSection(&obj.Section{
		Name:        name,
		Kind:        obj.SecDebug,
		Align:       4,
		Deduplicate: associative != nil,
		Associative: associative,
		Data:        b.buf,
		Relocations: b.relocs,
	})
}
