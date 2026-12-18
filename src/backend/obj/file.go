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
	RelocRVA32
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

	Unwind []UnwindInfo
	Unit   *Unit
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

// Unwind

type UnwindOpKind uint8

const (
	UnwindPushReg UnwindOpKind = 1 + iota
	UnwindSetFrame
	UnwindAllocStack
	UnwindSaveReg
)

type UnwindOp struct {
	Offset uint32 // Byte offset from Symbol.Value after the instruction completes
	Kind   UnwindOpKind
	Reg    uint8
	Value  uint32
}

type UnwindInfo struct {
	Symbol *Symbol
	Ops    []UnwindOp
}

// Debug

type LineEntry struct {
	Offset uint64

	File   string
	Line   uint32
	Column uint32
}

type TypeKind uint8

const (
	TypeVoid TypeKind = iota
	TypeBool
	TypeUInt
	TypeInt
	TypeFloat
	TypePointer
	TypeArray
	TypeEnum
	TypeStruct
	TypeFunc
)

type Type struct {
	Name string
	Kind TypeKind

	Size  uint32
	Align uint32

	Element *Type
	Len     uint64

	Enumerators []Enumerator
	Fields      []Field

	Params  []*Type
	Returns *Type
}

type Enumerator struct {
	Name  string
	Value int64
}

type Field struct {
	Name   string
	Type   *Type
	Offset uint32
}

type LocKind uint8

const (
	LocNone LocKind = iota
	LocReg
	LocFrameOff
	LocStackOff
)

type Location struct {
	Kind   LocKind
	Reg    uint8
	Offset int64

	Start uint64
	End   uint64
}

type Scope struct {
	Parent uint32 // 0 = function scope, otherwise 1-based index into Function.Scopes
	Start  uint64
	End    uint64
}

type Variable struct {
	Name string
	Type *Type

	File string
	Line uint32

	ScopeID   uint32 // 0 = function scope, otherwise 1-based index into Function.Scopes
	Locations []Location
}

type Function struct {
	Symbol *Symbol

	Name string
	File string
	Line uint32

	ReturnType *Type
	Params     []Variable
	Locals     []Variable
	Scopes     []Scope
}

type Unit struct {
	Producer string
	File     string

	Functions []Function
}
