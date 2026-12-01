package types

import "strings"

type Func struct {
	TypeParams []*Param

	HasReceiver bool
	Params      []Type

	Variadic bool
	VarArgs  bool

	Returns Type

	Generic       *Func
	Substitutions []Substitution
}

var funcType = &Pointer{Pointee: PrimitiveVoid}

func (f *Func) VariadicElement() Type {
	if !f.Variadic || len(f.Params) == 0 {
		return Invalid
	}

	slice, ok := f.Params[len(f.Params)-1].(*Struct)
	if !ok || len(slice.Substitutions) != 1 {
		return Invalid
	}

	return slice.Substitutions[0].Type
}

func (f *Func) GetTypeParams() []*Param {
	return f.TypeParams
}

func (f *Func) GetGeneric() Generic {
	if f.Generic == nil {
		return nil
	}

	return f.Generic
}

func (f *Func) GetSubstitutions() []Substitution {
	return f.Substitutions
}

func (f *Func) Underlying() Type {
	return funcType
}

func (f *Func) Equals(other Type) bool {
	if other, ok := other.(*Func); ok {
		return typeSliceEquals(f.Params, other.Params) && f.Variadic == other.Variadic && f.VarArgs == other.VarArgs && f.Returns.Equals(other.Returns)
	}

	return false
}

func (f *Func) String() string {
	var sb strings.Builder

	// Header
	sb.WriteString("func")

	// Substitutions
	if f.Generic != nil {
		// Instantiation
		sb.WriteRune('[')

		for i, sub := range f.Substitutions {
			if i > 0 {
				sb.WriteString(", ")
			}

			sb.WriteString(sub.Type.String())
		}

		sb.WriteRune(']')
	} else if len(f.TypeParams) > 0 {
		// Generic template
		sb.WriteRune('[')

		for i, param := range f.TypeParams {
			if i > 0 {
				sb.WriteString(", ")
			}

			sb.WriteString(param.Name)
		}

		sb.WriteRune(']')
	}

	// Parameters
	sb.WriteRune('(')

	for i, param := range f.Params {
		if i > 0 {
			sb.WriteString(", ")
		}

		if f.Variadic && i == len(f.Params)-1 {
			sb.WriteString("...")
			sb.WriteString(f.VariadicElement().String())
		} else {
			sb.WriteString(param.String())
		}
	}

	if f.VarArgs {
		if len(f.Params) > 0 {
			sb.WriteString(", ")
		}
		sb.WriteString("...")
	}

	sb.WriteRune(')')

	// Returns
	if !f.Returns.Equals(PrimitiveVoid) {
		sb.WriteRune(' ')
		sb.WriteString(f.Returns.String())
	}

	return sb.String()
}
