package lexical

import (
	"maps"
	"slices"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// Python if suites share the function's variable. Keep one lexical binding for
// references and rename, but report the writes reaching each read for F12.
// The normal tree walk supplies both evaluation order and scope boundaries.
type pyFlow struct {
	scope     *scope
	outer     *pyFlow
	escaped   map[string]bool
	first     int
	steps     []pyStep
	writes    map[string]protocol.Range
	suspended int
}

type pyStep struct {
	end  int // index just past the uses evaluated before this step
	kind pyAction
	name string
	span protocol.Range
}

type pyAction uint8

const (
	pyWrite pyAction = iota
	pyIf
	pyElif
	pyElse
	pyEnd
	pyExit
	pyFinish
)

func (b *builder) pyStep(s *scope, kind pyAction) {
	if f := b.pyFlow; f != nil && f.scope == s && f.suspended == 0 {
		f.steps = append(f.steps, pyStep{end: len(b.uses), kind: kind})
	}
}

func (f *pyFlow) escape(name string) {
	if f.escaped == nil {
		f.escaped = make(map[string]bool)
	}
	f.escaped[name] = true
}

// Only model ordinary assignments. A loop target, context manager, named
// expression or other unmodelled write disqualifies this name in this scope.
func (b *builder) pyFlowWrite(id *ts.Node, s *scope, assignment *ts.Node) {
	f := b.pyFlow
	if f == nil || f.scope != s || id == nil || id.Kind() != "identifier" {
		return
	}
	if f.writes == nil {
		f.writes = make(map[string]protocol.Range)
	}
	name, span := b.text(id), b.span(id)
	if assignment == nil || f.suspended != 0 {
		f.writes[name] = protocol.Range{}
		return
	}
	if _, ok := f.writes[name]; !ok {
		if s.names[name].module != "" {
			f.escape(name)
		}
		f.writes[name] = span
	}
	if assignment.ChildByFieldName("right") == nil {
		return // An annotation declares the local without writing a value.
	}
	f.steps = append(f.steps, pyStep{end: len(b.uses), kind: pyWrite, name: name, span: span})
}

// A nil state means no path can continue. A missing key in a live state
// denotes a variable that has not been assigned on that path.
type pyState map[string][]protocol.Range

// Bound the number of destinations per use, including in the serialized
// index. An over-budget join has no answer until an unconditional write.
const pyMaxWrites = 32

func pyMerge(a, b pyState) pyState {
	if a == nil {
		return b
	}
	for name, values := range b {
		prev, seen := a[name]
		if !seen {
			a[name] = values
			continue
		}
		if slices.Equal(prev, values) {
			continue
		}
		if len(prev) == 0 || len(values) == 0 {
			a[name] = nil
			continue
		}
		// A previous read or a sibling branch may share either slice.
		joined := slices.Concat(prev, values)
		slices.SortFunc(joined, func(a, b protocol.Range) int { return protocol.Compare(a.Start, b.Start) })
		joined = slices.Compact(joined)
		if len(joined) > pyMaxWrites {
			joined = nil
		}
		a[name] = joined
	}
	return a
}

func (b *builder) pyFunctionBody(body *ts.Node, s *scope) {
	if b.pyCursor != nil || b.partial || body == nil {
		b.python(body, s)
		return
	}
	outer := b.pyFlow
	f := &pyFlow{scope: s, first: len(b.uses), outer: outer}
	b.pyFlow = f
	b.python(body, s)
	b.pyStep(s, pyFinish)
	b.pyFlow = outer
	if len(f.writes) == 0 {
		return
	}
	state := make(pyState)
	start := b.span(body).Start
	for name, first := range f.writes {
		decl := s.names[name]
		switch {
		case first == (protocol.Range{}) || decl.module != "" || decl.span == (protocol.Range{}):
			delete(f.writes, name)
		case protocol.Compare(decl.span.Start, start) < 0: // parameter
			state[name] = []protocol.Range{decl.span}
		case decl.span != first:
			delete(f.writes, name)
		case !f.escaped[name]:
			b.py.localBindings = append(b.py.localBindings, decl.span)
		}
	}
	if len(f.writes) == 0 {
		return
	}
	// Each arm starts with the state before the if. The original state
	// can also reach the join when there is no final else.
	type branch struct{ entry, completed pyState }
	var stack []branch
	cursor := f.first
	for _, step := range f.steps {
		for _, u := range b.uses[cursor:step.end] {
			if u.scope != s || u.member != "" || f.writes[u.name] == (protocol.Range{}) {
				continue
			}
			spans := state[u.name]
			if len(spans) == 1 && spans[0] == s.names[u.name].span {
				continue
			}
			if b.py.reaching == nil {
				b.py.reaching = make(map[protocol.Range][]protocol.Range)
			}
			b.py.reaching[u.span] = spans
		}
		cursor = step.end
		switch step.kind {
		case pyWrite:
			if state != nil && f.writes[step.name] != (protocol.Range{}) {
				state[step.name] = []protocol.Range{step.span}
			}
		case pyExit:
			state = nil
		case pyIf:
			stack = append(stack, branch{entry: maps.Clone(state)})
		case pyElif, pyElse:
			frame := &stack[len(stack)-1]
			frame.completed = pyMerge(frame.completed, state)
			state = maps.Clone(frame.entry)
			if step.kind == pyElse {
				frame.entry = nil
			}
		case pyEnd:
			frame := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			state = pyMerge(pyMerge(frame.completed, state), frame.entry)
		}
	}
}

// PythonFunctionLocal requires a direct lexical binding to a function-local
// assignment. A captured read in a nested function has the same declaration.
// Parameters, imports and nonlocal or global names are not eligible.
func (idx *Index) PythonFunctionLocal(path string, at protocol.Position) bool {
	f := idx.files[path]
	r, ok := f.refAt(at)
	return ok && f.py != nil && !f.partial && r.target.module == "" &&
		slices.Contains(f.py.localBindings, r.target.span)
}
