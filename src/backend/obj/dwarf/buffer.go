package dwarf

import (
	"encoding/binary"
	"fireball/backend/obj"
)

type sectionBuilder struct {
	buf    []byte
	relocs []obj.Relocation
}

func (b *sectionBuilder) offset() int { return len(b.buf) }

func (b *sectionBuilder) u8(v uint8)   { b.buf = append(b.buf, v) }
func (b *sectionBuilder) u16(v uint16) { b.buf = binary.LittleEndian.AppendUint16(b.buf, v) }
func (b *sectionBuilder) u32(v uint32) { b.buf = binary.LittleEndian.AppendUint32(b.buf, v) }
func (b *sectionBuilder) u64(v uint64) { b.buf = binary.LittleEndian.AppendUint64(b.buf, v) }

func (b *sectionBuilder) bytes(p []byte) { b.buf = append(b.buf, p...) }

func (b *sectionBuilder) str(s string) {
	b.buf = append(b.buf, s...)
	b.buf = append(b.buf, 0x00)
}

func (b *sectionBuilder) uleb(v uint64) {
	for {
		c := byte(v & 0x7f)
		v >>= 7
		if v != 0 {
			c |= 0x80
		}
		b.buf = append(b.buf, c)
		if v == 0 {
			return
		}
	}
}

func (b *sectionBuilder) sleb(v int64) {
	for {
		c := byte(v & 0x7f)
		v >>= 7

		if (v == 0 && (c&0x40) == 0) || (v == -1 && (c&0x40) != 0) {
			b.buf = append(b.buf, c)
			return
		}

		b.buf = append(b.buf, c|0x80)
	}
}

func (b *sectionBuilder) patchU32(off int, v uint32) {
	binary.LittleEndian.PutUint32(b.buf[off:off+4], v)
}

func (b *sectionBuilder) relocAbs64(target *obj.Symbol) {
	b.relocs = append(b.relocs, obj.Relocation{
		Target: target,
		Kind:   obj.RelocAbs64,
		Offset: len(b.buf),
	})

	b.u64(0)
}

func (b *sectionBuilder) relocSecRel32(target *obj.Symbol) {
	b.relocs = append(b.relocs, obj.Relocation{
		Target: target,
		Kind:   obj.RelocSecRel32,
		Offset: len(b.buf),
	})

	b.u32(0)
}

func (b *sectionBuilder) relocAbs64Addend(target *obj.Symbol, addend int64) {
	b.relocs = append(b.relocs, obj.Relocation{
		Target: target,
		Kind:   obj.RelocAbs64,
		Offset: len(b.buf),
		Addend: addend,
	})

	b.u64(0)
}

func (b *sectionBuilder) finish(f *obj.File, name string) *obj.Symbol {
	sec := f.AddSection(&obj.Section{
		Name:        name,
		Kind:        obj.SecDebug,
		Align:       1,
		Data:        b.buf,
		Relocations: b.relocs,
	})

	return ensureSectionSymbol(f, sec)
}
