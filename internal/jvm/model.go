package jvm

import (
	"github.com/polymorphicat/one-lsp/internal/syntax"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/rpc"
)

type Position = protocol.Position
type Range = protocol.Range
type Location = protocol.Location
type Hover = protocol.Hover
type SymbolInfo = protocol.SymbolInfo
type Completion = protocol.Completion
type CallItem = protocol.CallItem
type Call = protocol.Call

func compare(a, b Position) int { return protocol.Compare(a, b) }

const (
	class    = 5
	method   = 6
	field    = 8
	iface    = 11
	function = 12
	variable = 13
)

// A file owns its symbols and references. Links between files are resolved on
// demand so replacing an editor buffer never leaves stale cross-file pointers.
type file struct {
	scalaTuples                 map[*symbol]scalaTuple
	scalaPackages               []string // enclosing packages introduced by successive Scala clauses
	patterns                    map[*symbol]scalaPattern
	generics                    map[*symbol]generics
	kotlinTypeParams            map[*symbol][]string
	problems                    syntax.Problems
	importSites                 []importSite
	scriptRefs                  []scriptRef
	gradle                      bool
	build                       string
	indexBytes                  uint64
	notes                       []rpc.Note
	archive                     string
	lib                         *library
	beans                       []*symbol
	uri, pkg, facade, sourceSet string
	kotlin, scala, partial      bool
	groovy                      bool
	kotlinCompletion            bool // only set on the transient completion parse
	kotlinSteps                 uint8
	imports                     map[string]string
	stars                       []string
	symbols                     []*symbol
	refs                        []*reference
}

type symbol struct {
	link                                             *symbol
	descriptor                                       string
	resultParam                                      uint16 // 1-based class type parameter returned by a member
	resultInput                                      uint16 // 1-based source parameter for an unambiguous generic identity
	formals                                          []namedFormal
	spring                                           *springInfo
	file                                             *file
	name, owner, signature, typ                      string
	kind                                             int
	selection, scope, extent                         Range
	local, mutable, private, jvmField, static, final bool
	scriptLocal                                      bool // Groovy run() local, visible to closures in the script
	init                                             *reference
	bases                                            []string
	params                                           []string
	extension                                        string // Kotlin/Scala extension receiver, resolved in the declaration's imports
	typeArgs                                         string
	loop                                             bool
	minArgs, maxArgs                                 int
}

func (s *symbol) location() Location { return Location{URI: s.file.uri, Range: s.selection} }
func (s *symbol) isType() bool       { return s.kind == class || s.kind == iface }
func (s *symbol) path() string       { return join(s.owner, s.name) }

type reference struct {
	name, owner   string
	span          Range
	receiver      *reference
	decl          *symbol
	arguments     []argument // nil for a non-call
	implicit      string     // receiver type inside a Kotlin extension
	placeholder   bool       // field projection from a Scala placeholder argument
	scalaTerm     bool       // Scala term identifiers prefer a companion object over the type.
	qualified     bool       // preserve explicit receivers even when expression analysis fails
	groovyKind    groovyReferenceKind
	groovyClosure bool
	groovyStatic  bool
	label         bool // named argument: receiver is the callee, not the supplied value
}

type argument struct {
	ref     *reference
	literal string
	name    string
}

type namedFormal struct {
	name     string
	optional bool
}

func (r *reference) arity() int {
	if r.arguments == nil {
		return -1
	}
	return len(r.arguments)
}

func (f *file) at(p Position) *reference {
	i, _ := slices.BinarySearchFunc(f.refs, p, func(r *reference, p Position) int { return compare(r.span.Start, p) })
	if i < len(f.refs) && f.refs[i].span.Start == p {
		return f.refs[i]
	}
	if i > 0 && compare(p, f.refs[i-1].span.End) <= 0 {
		return f.refs[i-1]
	}
	return nil
}

func join(owner, name string) string {
	if owner == "" {
		return name
	}
	return owner + "." + name
}

func split(path string) (string, string) {
	i := strings.LastIndexByte(path, '.')
	if i < 0 {
		return "", path
	}
	return path[:i], path[i+1:]
}

func firstCase(name string, upper bool) string {
	if name == "" {
		return ""
	}
	r, n := utf8.DecodeRuneInString(name)
	if upper {
		r = unicode.ToUpper(r)
	} else {
		r = unicode.ToLower(r)
	}
	return string(r) + name[n:]
}

func (idx *Index) Problems(uri string) []protocol.Diagnostic {
	if f := idx.files[uri]; f != nil {
		return f.problems
	}
	return nil
}
