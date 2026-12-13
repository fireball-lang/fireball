package codeview

const (
	cvSignatureC13 uint32 = 4

	// .debug$S Subsection Types
	debugSSymbols     uint32 = 0xF1
	debugSLines       uint32 = 0xF2
	debugSStringTable uint32 = 0xF3
	debugSFileChksms  uint32 = 0xF4

	// CodeView Symbol Record Types
	sEnd      uint16 = 0x0006
	sObjName  uint16 = 0x1101
	sLProc32  uint16 = 0x110F
	sGProc32  uint16 = 0x1110
	sCompile3 uint16 = 0x113C

	// S_COMPILE3 Machine & Language Constants
	cvCflC   uint32 = 0x00
	cvCflX64 uint16 = 0x00D0

	// DEBUG_S_LINES Flags
	cvLinesHaveColumns uint16 = 0x0001
	cvLineIsStatement  uint32 = 1 << 31

	// DEBUG_S_FILECHKSMS Kind
	chksumKindNone uint8 = 0
)
