package codeview

const (
	cvSignatureC13 uint32 = 4

	// .debug$S Subsection Types
	debugSSymbols     uint32 = 0xF1
	debugSLines       uint32 = 0xF2
	debugSStringTable uint32 = 0xF3
	debugSFileChksms  uint32 = 0xF4

	// CodeView Symbol Record Types
	sEnd                     uint16 = 0x0006
	sObjName                 uint16 = 0x1101
	sBlock32                 uint16 = 0x1103
	sLProc32                 uint16 = 0x110F
	sGProc32                 uint16 = 0x1110
	sFrameProc               uint16 = 0x1012
	sCompile3                uint16 = 0x113C
	sLocal                   uint16 = 0x113E
	sDefRangeRegister        uint16 = 0x1141
	sDefRangeFramePointerRel uint16 = 0x1142
	sDefRangeRegisterRel     uint16 = 0x1145

	// S_LOCAL flags
	cvLocalIsParam uint16 = 0x0001

	// CodeView AMD64 register numbers (CV_AMD64_*)
	cvRegAMD64RSP uint16 = 335

	// S_COMPILE3 Machine & Language Constants
	cvCflC   uint32 = 0x00
	cvCflX64 uint16 = 0x00D0

	// S_FRAMEPROC flags (bits 14..15 = local base pointer = RBP (1))
	cvFrameProcLocalBaseRBP uint32 = 1 << 14

	// DEBUG_S_LINES Flags
	cvLinesHaveColumns uint16 = 0x0001
	cvLineIsStatement  uint32 = 1 << 31

	// DEBUG_S_FILECHKSMS Kind
	chksumKindNone uint8 = 0

	// CodeView Type Record Kinds (LF_*)
	lfProcedure uint16 = 0x1008
	lfPointer   uint16 = 0x1002
	lfArgList   uint16 = 0x1201
	lfFieldList uint16 = 0x1203
	lfArray     uint16 = 0x1503
	lfStructure uint16 = 0x1505
	lfEnum      uint16 = 0x1507
	lfEnumerate uint16 = 0x1502
	lfMember    uint16 = 0x150D

	// LF_POINTER attributes: ptrtype=PTR_64 (0x0C), ptrmode=normal (0)
	cvPtrAttr64 uint32 = 0x000C

	// Built-in simple type indices (T_*)
	tNotype   uint32 = 0x0000
	tVoid     uint32 = 0x0003
	tInt1     uint32 = 0x0068
	tUInt1    uint32 = 0x0069
	tInt2     uint32 = 0x0072
	tUInt2    uint32 = 0x0073
	tInt4     uint32 = 0x0074
	tUInt4    uint32 = 0x0075
	tInt8     uint32 = 0x0076
	tUInt8    uint32 = 0x0077
	tBool08   uint32 = 0x0030
	tReal32   uint32 = 0x0040
	tReal64   uint32 = 0x0041
	t64PVoid  uint32 = 0x0603
	cvFirstTI uint32 = 0x1000

	// CV_PUBSYMFLAGS / Member access (public = 3)
	cvMemberPublic uint16 = 0x0003

	// Numeric leaf threshold
	lfNumericThreshold uint16 = 0x8000
	lfChar             uint16 = 0x8000
	lfShort            uint16 = 0x8001
	lfUShort           uint16 = 0x8002
	lfLong             uint16 = 0x8003
	lfULong            uint16 = 0x8004
	lfQuad             uint16 = 0x8009
	lfUQuad            uint16 = 0x800A
)
