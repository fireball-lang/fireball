package lexer

import "fireball/core"

type TokenKind uint8

const (
	EOF TokenKind = iota
	Error

	// Literals

	BinaryInteger
	HexInteger

	UnsignedInteger
	SignedInteger

	Decimal
	Decimal32bit

	Character
	String

	// Keywords

	True
	False

	Null

	Pub
	Mut

	Mod
	Import

	Struct
	Enum
	Union
	Interface
	Impl
	Type
	Func

	Const

	Var
	If
	Else
	Match
	While
	For
	In
	Defer

	Return
	Break
	Continue

	With
	As
	Or

	Sizeof
	Alignof
	Offsetof
	Typeof

	// Misc

	Identifier

	Dot
	DotDotDot
	Comma
	Colon
	ColonColon
	Semicolon
	Hashtag
	QuestionMark
	EqualGreater

	LeftParen
	RightParen

	LeftBracket
	RightBracket

	LeftBrace
	RightBrace

	Documentation

	// Operators

	Plus
	PlusEqual
	PlusPlus

	Minus
	MinusEqual
	MinusMinus

	Star
	StarEqual

	Slash
	SlashEqual

	Percentage
	PercentageEqual

	Pipe
	PipeEqual
	PipePipe

	Caret
	CaretEqual

	Ampersand
	AmpersandEqual
	AmpersandAmpersand

	Equal
	EqualEqual

	Bang
	BangEqual

	Tilde

	Less
	LessEqual
	LessLess
	LessLessEqual

	Greater
	GreaterEqual
	GreaterGreater
	GreaterGreaterEqual
	GreaterGreaterGreater
	GreaterGreaterGreaterEqual

	// Last

	Last
)

type Token struct {
	Kind  TokenKind
	Text  string
	Range core.Range
}

func IsInteger(kind TokenKind) bool {
	return kind >= BinaryInteger && kind <= SignedInteger
}
