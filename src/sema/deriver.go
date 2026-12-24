package sema

import (
	"fireball/ast"
	"fireball/types"
	"iter"
)

func (t DeriveTarget) Fields() iter.Seq[DeriveField] {
	return func(yield func(DeriveField) bool) {
		for _, c := range t.Cases() {
			for _, field := range c.Fields {
				if !yield(field) {
					return
				}
			}
		}
	}
}

type DeriveCase struct {
	Case   *types.UnionCase // nil for structs
	Fields []DeriveField
}

func (t DeriveTarget) Cases() []DeriveCase {
	switch decl := t.Decl.(type) {
	case *ast.Struct:
		typ, ok := t.Type.(*types.Struct)
		if !ok {
			return nil
		}

		c := DeriveCase{}
		for _, field := range decl.Fields {
			name := field.Name.Token.Text

			resolved := typ.Field(name)
			if resolved == nil || resolved.Type == types.Invalid {
				continue
			}

			c.Fields = append(c.Fields, DeriveField{Name: resolved.Name, Type: resolved.Type})
		}

		return []DeriveCase{c}

	case *ast.Union:
		typ, ok := t.Type.(*types.Union)
		if !ok {
			return nil
		}

		var cases []DeriveCase

		for _, cas := range decl.Cases {
			resolvedCase := typ.Case(cas.Name.Token.Text)
			if resolvedCase == nil {
				continue
			}

			c := DeriveCase{Case: resolvedCase}

			for _, field := range cas.Fields {
				name := field.Name.Token.Text

				resolved := resolvedCase.Field(name)
				if resolved == nil || resolved.Type == types.Invalid {
					continue
				}

				c.Fields = append(c.Fields, DeriveField{
					Name: resolved.Name,
					Type: resolved.Type,
					Case: resolvedCase,
				})
			}

			cases = append(cases, c)
		}

		return cases

	case *ast.Enum:
		return nil

	default:
		panic("sema.DeriveTarget.Cases() - Invalid declaration")
	}
}

type DeriveTarget struct {
	File  *ast.File
	Decl  ast.Decl
	Type  types.Type
	Token *ast.Leaf
}

type DeriveField struct {
	Name string
	Type types.Type
	Case *types.UnionCase // nil for struct fields
}

func (f DeriveField) DisplayName() string {
	if f.Case != nil {
		return f.Case.Name + "::" + f.Name
	}

	return f.Name
}

type Deriver interface {
	Supports(decl ast.Decl) bool

	Interface(b *DeriveBuilder) *ast.IdentifierType

	Validate(ctx *Context, t DeriveTarget) []string

	BuildBodies(ctx *Context, b *DeriveBuilder)
}

var derivers = map[string]Deriver{
	"Eq":   &eq{},
	"Drop": &drop{},
}
