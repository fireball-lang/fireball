package ast

import (
	"fireball/types"
	"iter"
)

type Attribute interface {
	Node

	_isAttribute()
}

// Required

type Required struct {
	baseNode
}

func (r *Required) Children() iter.Seq[Node] {
	return func(yield func(Node) bool) {}
}

func (r *Required) _isAttribute() {}

// Init

type Init struct {
	baseNode
}

func (i *Init) Children() iter.Seq[Node] {
	return func(yield func(Node) bool) {}
}

func (i *Init) _isAttribute() {}

// Test

type Test struct {
	baseNode

	Name *String // optional
}

func (t *Test) Children() iter.Seq[Node] {
	return func(yield func(Node) bool) {
		if t.Name != nil && !yield(t.Name) {
			return
		}
	}
}

func (t *Test) _isAttribute() {}

// Extern

type Extern struct {
	baseNode
}

func (e *Extern) Children() iter.Seq[Node] {
	return func(yield func(Node) bool) {}
}

func (e *Extern) _isAttribute() {}

// LinkName

type LinkName struct {
	baseNode

	Name *String
}

func (l *LinkName) Children() iter.Seq[Node] {
	return func(yield func(Node) bool) {
		if !yield(l.Name) {
			return
		}
	}
}

func (l *LinkName) _isAttribute() {}

// Intrinsic

type IntrinsicKind uint8

const (
	Syscall IntrinsicKind = iota
	Memcpy
	Memmove
	Memset
	VolatileRead
	VolatileWrite
)

func (i IntrinsicKind) String() string {
	switch i {
	case Syscall:
		return "syscall"
	case Memcpy:
		return "memcpy"
	case Memmove:
		return "memmove"
	case Memset:
		return "memset"
	case VolatileRead:
		return "volatile_read"
	case VolatileWrite:
		return "volatile_write"

	default:
		panic("ast.IntrinsicKind.String() - Invalid intrinsic")
	}
}

type Intrinsic struct {
	baseNode

	Kind IntrinsicKind
}

func (i *Intrinsic) Children() iter.Seq[Node] {
	return func(yield func(Node) bool) {}
}

func (i *Intrinsic) _isAttribute() {}

// Repr

type Repr struct {
	baseNode

	Layout types.Layout
}

func (r *Repr) Children() iter.Seq[Node] {
	return func(yield func(Node) bool) {}
}

func (r *Repr) _isAttribute() {}

// Cfg

type Cfg struct {
	baseNode

	Predicate CfgPredicate
}

func (c *Cfg) Children() iter.Seq[Node] {
	return func(yield func(Node) bool) {
		if !yield(c.Predicate) {
			return
		}
	}
}

func (c *Cfg) _isAttribute() {}

// Deprecated

type Deprecated struct {
	baseNode

	Message *String // optional
}

func (d *Deprecated) Children() iter.Seq[Node] {
	return func(yield func(Node) bool) {
		if d.Message != nil && !yield(d.Message) {
			return
		}
	}
}

func (d *Deprecated) _isAttribute() {}

// Derive

type Derive struct {
	baseNode

	Interfaces []*Leaf
}

func (d *Derive) Children() iter.Seq[Node] {
	return func(yield func(Node) bool) {
		for _, in := range d.Interfaces {
			if !yield(in) {
				return
			}
		}
	}
}

func (d *Derive) _isAttribute() {}

// Bad

type BadAttribute struct {
	baseNode
}

func (b *BadAttribute) Children() iter.Seq[Node] {
	return func(yield func(Node) bool) {}
}

func (b *BadAttribute) _isAttribute() {}
