package ir

import (
	"fireball/core"
	"iter"
	"maps"
	"slices"
)

type namedMetaRefs struct {
	name string
	refs []MetaRef
}

type Module struct {
	Path       string
	DataLayout string
	Triple     string

	namedStructs        []*RefStructType
	namedStructsNameMap map[string]*RefStructType

	globalVars       []*GlobalVar
	globalVarNameMap map[string]*GlobalVar

	functions       []*Function
	functionNameMap map[string]*Function

	namedMetaRefs        []namedMetaRefs
	namedMetaRefsNameMap map[string][]MetaRef

	metaNodes []MetaNode

	headSummary  Summary
	tailSummary  Summary
	summaryCount uint32
}

func NewModule() *Module {
	return &Module{
		namedStructsNameMap:  make(map[string]*RefStructType),
		namedMetaRefsNameMap: make(map[string][]MetaRef),
		functionNameMap:      make(map[string]*Function),
		globalVarNameMap:     make(map[string]*GlobalVar),
	}
}

func (m *Module) IsEmpty() bool {
	return len(m.functions) == 0 && len(m.globalVars) == 0
}

// Clone

type CloneParts uint8

const (
	Structs CloneParts = 1 << iota
	GlobalVariables
	Functions
	Metas
	Summaries
	All = Structs | GlobalVariables | Functions | Metas | Summaries
)

func (m *Module) ShallowClone(parts CloneParts) *Module {
	n := &Module{
		Path:       m.Path,
		DataLayout: m.DataLayout,
		Triple:     m.Triple,
	}

	if parts&Structs != 0 {
		n.namedStructs = m.namedStructs
		n.namedStructsNameMap = maps.Clone(m.namedStructsNameMap)
	}

	if parts&GlobalVariables != 0 {
		n.globalVars = m.globalVars
		n.globalVarNameMap = maps.Clone(m.globalVarNameMap)
	}

	if parts&Functions != 0 {
		n.functions = m.functions
		n.functionNameMap = maps.Clone(m.functionNameMap)
	}

	if parts&Metas != 0 {
		n.namedMetaRefs = m.namedMetaRefs
		n.namedMetaRefsNameMap = maps.Clone(m.namedMetaRefsNameMap)
		n.metaNodes = m.metaNodes
	}

	if parts&Summaries != 0 {
		n.headSummary = m.headSummary
		n.tailSummary = m.tailSummary
		n.summaryCount = m.summaryCount
	}

	return n
}

// Named structs

func (m *Module) NamedStruct(name string, s StructType) *RefStructType {
	if m.SymbolExists(name) {
		panic("ir.Module.NamedStruct() - Symbol with the name '" + name + "' already exists")
	}

	ref := &RefStructType{
		Name:   name,
		Struct: s,
	}

	m.namedStructs = append(m.namedStructs, ref)
	m.namedStructsNameMap[name] = ref

	return ref
}

func (m *Module) NamedStructs() iter.Seq2[string, StructType] {
	return func(yield func(string, StructType) bool) {
		for _, ref := range m.namedStructs {
			if !yield(ref.Name, ref.Struct) {
				return
			}
		}
	}
}

// Global variables

func (m *Module) NewGlobalVar(name string, typ Type) *GlobalVar {
	if m.SymbolExists(name) {
		panic("ir.Module.NewGlobalVar() - Symbol with the name '" + name + "' already exists")
	}

	gVar := &GlobalVar{
		Module: m,
		Name:   name,
		Typ:    typ,
	}

	m.globalVars = append(m.globalVars, gVar)
	m.globalVarNameMap[name] = gVar

	return gVar
}

func (m *Module) GetGlobalVar(name string) *GlobalVar {
	return m.globalVarNameMap[name]
}

func (m *Module) GlobalVars() iter.Seq[*GlobalVar] {
	return slices.Values(m.globalVars)
}

// Functions

func (m *Module) NewFunction(name string, sig *Signature, params []Param) *Function {
	if m.SymbolExists(name) {
		panic("ir.Module.NewFunction() - Symbol with the name '" + name + "' already exists")
	}

	if len(sig.Params) != len(params) {
		panic("ir.Module.NewFunction() - Count of parameter types and params does not match")
	}

	paramValues := make([]Value, len(sig.Params))

	for i, param := range sig.Params {
		paramValues[i] = &ParamValue{
			Typ:  param,
			Name: params[i].Name,
		}
	}

	fun := &Function{
		Module:      m,
		Name:        name,
		Signature:   sig,
		Params:      params,
		ParamValues: paramValues,
	}

	m.functions = append(m.functions, fun)
	m.functionNameMap[name] = fun

	return fun
}

func (m *Module) AddFunction(fun *Function) {
	if m.SymbolExists(fun.Name) {
		panic("ir.Module.NewFunction() - Symbol with the name '" + fun.Name + "' already exists")
	}

	m.functions = append(m.functions, fun)
	m.functionNameMap[fun.Name] = fun
}

func (m *Module) GetFunction(name string) *Function {
	return m.functionNameMap[name]
}

func (m *Module) Functions() iter.Seq[*Function] {
	return slices.Values(m.functions)
}

// Named meta nodes

func (m *Module) AddNamedMetaRefs(name string, refs ...MetaRef) {
	if _, ok := m.namedMetaRefsNameMap[name]; ok {
		panic("ir.Module.AddNamedMetaRefs() - Meta node with name '" + name + "' already exists")
	}

	m.namedMetaRefs = append(m.namedMetaRefs, namedMetaRefs{name: name, refs: refs})
	m.namedMetaRefsNameMap[name] = refs
}

func (m *Module) GetNamedMetaRefs(name string) []MetaRef {
	if refs, ok := m.namedMetaRefsNameMap[name]; ok {
		return refs
	}

	return nil
}

func (m *Module) NamedMetaRefs() iter.Seq2[string, []MetaRef] {
	return func(yield func(string, []MetaRef) bool) {
		for _, refs := range m.namedMetaRefs {
			if !yield(refs.name, refs.refs) {
				return
			}
		}
	}
}

// Meta nodes

func (m *Module) AddMeta(node MetaNode) MetaRef {
	m.metaNodes = append(m.metaNodes, node)
	return MetaRef(len(m.metaNodes))
}

func (m *Module) AddMetas(nodes []MetaNode) []MetaRef {
	refs := make([]MetaRef, len(nodes))

	for i := range nodes {
		refs[i] = MetaRef(len(m.metaNodes) + i + 1)
	}

	m.metaNodes = append(m.metaNodes, nodes...)

	return refs
}

func (m *Module) GetMeta(ref MetaRef) MetaNode {
	return m.metaNodes[ref.Value()]
}

func (m *Module) MetaNodes() iter.Seq[MetaNode] {
	return slices.Values(m.metaNodes)
}

// Summaries

func (m *Module) AddSummary(summary Summary) SummaryRef {
	if core.IsNil(m.tailSummary) {
		m.headSummary = summary
	} else {
		m.tailSummary.setNext(summary)
	}

	m.tailSummary = summary

	ref := SummaryRef(m.summaryCount + 1)
	m.summaryCount++

	return ref
}

func (m *Module) GetSummary(ref SummaryRef) Summary {
	i := uint32(0)

	for summary := range m.Summaries() {
		if i == ref.Value() {
			return summary
		}

		i++
	}

	panic("ir.Module.GetSummary() - Invalid summary reference")
}

func (m *Module) Summaries() iter.Seq2[Summary, SummaryRef] {
	return func(yield func(Summary, SummaryRef) bool) {
		node := m.headSummary
		i := uint64(1)

		for !core.IsNil(node) {
			if !yield(node, SummaryRef(i)) {
				return
			}

			node = node.next()
			i++
		}
	}
}

// Utils

func (m *Module) SymbolExists(name string) bool {
	if _, ok := m.namedStructsNameMap[name]; ok {
		return true
	}

	if _, ok := m.globalVarNameMap[name]; ok {
		return true
	}

	if _, ok := m.functionNameMap[name]; ok {
		return ok
	}

	return false
}
