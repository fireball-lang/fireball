package lexer

import (
	"fireball/core"
	"fmt"
	"strconv"
)

// ParseInteger parses token as an integer. It panics on invalid input: callers
// that handle user input must use ParseIntegerChecked instead.
func ParseInteger(token Token) core.Integer {
	val, err := ParseIntegerChecked(token)
	if err != nil {
		panic("lexer.ParseInteger() - " + err.Error())
	}

	return val
}

// ParseIntegerChecked parses token as an integer, reporting overflow and
// malformed literals instead of panicking.
func ParseIntegerChecked(token Token) (core.Integer, error) {
	switch token.Kind {
	case BinaryInteger:
		return parseInteger(token.Text[2:], 2)
	case HexInteger:
		return parseInteger(token.Text[2:], 16)
	case UnsignedInteger:
		return parseInteger(token.Text[:len(token.Text)-1], 10)
	case SignedInteger:
		return parseInteger(token.Text, 10)
	default:
		return core.Integer{}, fmt.Errorf("invalid integer token")
	}
}

func ParseDecimal(token Token) (float64, error) {
	var buffer []byte

	for _, ch := range token.Text {
		if ch != '_' {
			buffer = append(buffer, byte(ch))
		}
	}

	text := string(buffer)

	switch token.Kind {
	case Decimal32bit:
		return strconv.ParseFloat(text[:len(text)-1], 32)
	case Decimal:
		return strconv.ParseFloat(text, 64)

	default:
		panic("lexer.ParseDecimal() - Invalid token kind")
	}
}

func parseInteger(str string, base int) (core.Integer, error) {
	if str == "" {
		return core.Integer{}, strconv.ErrSyntax
	}

	// Negative
	negative := false

	if str[0] == '-' {
		negative = true
		str = str[1:]
	}

	// Value
	var buffer []byte

	for _, ch := range str {
		if ch != '_' {
			buffer = append(buffer, byte(ch))
		}
	}

	value, err := strconv.ParseUint(string(buffer), base, 64)
	return core.Unsigned(negative, value), err
}
