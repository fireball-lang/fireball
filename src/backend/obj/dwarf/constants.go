package dwarf

const (
	dwarfVersion4 uint16 = 4
	addrSizeX64   uint8  = 8

	childrenNo  uint8 = 0x00
	childrenYes uint8 = 0x01

	langLoUser uint16 = 0x8000
)

type Tag uint64

const (
	TagCompileUnit Tag = 0x11
	TagSubprogram  Tag = 0x2e
	TagBaseType    Tag = 0x24
	TagPointerType Tag = 0x0f
	TagStructType  Tag = 0x13
	TagMember      Tag = 0x0d
	TagFormalParam Tag = 0x05
	TagVariable    Tag = 0x34
)

type Attr uint64

const (
	AttrName          Attr = 0x03
	AttrStmtList      Attr = 0x10
	AttrLowPC         Attr = 0x11
	AttrHighPC        Attr = 0x12
	AttrLanguage      Attr = 0x13
	AttrProducer      Attr = 0x25
	AttrRanges        Attr = 0x55
	AttrDeclFile      Attr = 0x3a
	AttrDeclLine      Attr = 0x3b
	AttrExternal      Attr = 0x3f
	AttrType          Attr = 0x49
	AttrLocation      Attr = 0x02
	AttrByteSize      Attr = 0x0b
	AttrEncoding      Attr = 0x3e
	AttrDataMemberLoc Attr = 0x38
)

type Form uint64

const (
	FormAddr        Form = 0x01
	FormData2       Form = 0x05
	FormData4       Form = 0x06
	FormData8       Form = 0x07
	FormString      Form = 0x08
	FormData1       Form = 0x0b
	FormFlag        Form = 0x0c
	FormSdata       Form = 0x0d
	FormStrp        Form = 0x0e
	FormUdata       Form = 0x0f
	FormRef4        Form = 0x13
	FormSecOffset   Form = 0x17
	FormExprloc     Form = 0x18
	FormFlagPresent Form = 0x19
)

// Standard line number opcodes
const (
	lnsCopy        uint8 = 0x01
	lnsAdvancePC   uint8 = 0x02
	lnsAdvanceLine uint8 = 0x03
	lnsSetFile     uint8 = 0x04
	lnsSetColumn   uint8 = 0x05
)

// Extended line number opcodes
const (
	lneEndSequence uint8 = 0x01
	lneSetAddress  uint8 = 0x02
)
