package obj

type SectionKind uint8

const (
	SecText SectionKind = iota
	SecData
	SecReadOnly
	SecBSS
	SecDebug
)

type SymbolScope uint8

const (
	ScopeLocal SymbolScope = 1 + iota
	ScopeGlobal
)

type SymbolKind uint8

const (
	SymNone SymbolKind = iota
	SymFunction
	SymData
	SymSection
)

type RelocationKind uint8

const (
	RelocAbs64 RelocationKind = 1 + iota
	RelocAbs32
	RelocSigned32
	RelocPC32
	RelocSecRel32
	RelocSecIdx
)

type Arch uint8

const (
	AMD64 Arch = 1 + iota
)

type Symbol struct {
	ID   uint32
	Name string

	Kind  SymbolKind
	Scope SymbolScope

	Section *Section

	Value uint64
	Size  uint64
}

type Relocation struct {
	Target *Symbol

	Kind   RelocationKind
	Offset int

	Addend        int64
	TrailingBytes int
}

type Section struct {
	Name string
	Kind SectionKind

	Align       uint64
	Deduplicate bool
	Associative *Section

	Data []byte
	Size uint64

	Relocations []Relocation

	Lines []LineEntry
}

type File struct {
	Arch Arch

	Sections []*Section
	Symbols  []*Symbol

	Unit *Unit
}

func (f *File) AddSection(section *Section) *Section {
	f.Sections = append(f.Sections, section)
	return section
}

func (f *File) AddSymbol(symbol *Symbol) *Symbol {
	f.Symbols = append(f.Symbols, symbol)
	symbol.ID = uint32(len(f.Symbols))
	return symbol
}

// Debug

type LineEntry struct {
	Offset uint64

	File   string
	Line   uint32
	Column uint32
}

type Function struct {
	Symbol *Symbol

	Name string
	File string
	Line uint32
}

type Unit struct {
	Producer string
	File     string

	Functions []Function
}
