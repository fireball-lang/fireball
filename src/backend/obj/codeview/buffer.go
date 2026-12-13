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

func (b *sectionBuilder) relocSecRel32(target *obj.Symbol) {
	b.relocs = append(b.relocs, obj.Relocation{
		Target: target,
		Kind:   obj.RelocSecRel32,
		Offset: len(b.buf),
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
