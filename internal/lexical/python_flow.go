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
	mutable   map[string]bool
	first     int
	steps     []pyStep
	writes    map[string]protocol.Range
	lastWrite map[string]int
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
	pyUnknown
	pyCall
	pyLoop
	pyLoopEnd
	pyBreak
	pyContinue
	pyWith
	pyRaise
	pyAlways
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

func pyRedirect(t binding) bool {
	return t.module == pyGlobal || t.module == pyNonlocal
}

const pyImmediate = "\x00python-immediate"

// Check every intervening scope for shadowing, including lambda parameters
// and comprehension targets. A read-only nonlocal still uses the outer cell.
func (f *pyFlow) capture(s *scope, name string) (visible, delayed bool) {
	for ; s != f.scope; s = s.parent {
		if s == nil {
			return false, false
		}
		if t, declared := s.names[name]; declared && (t.module != pyNonlocal || t.span != (protocol.Range{})) {
			return false, false
		}
		if _, eager := s.names[pyImmediate]; !eager {
			delayed = true
		}
	}
	return true, delayed
}

// A for or with target is assigned on entry to its suite. Other kinds of
// writes can invalidate a value, but cannot change earlier uses of that name.
func (b *builder) pyFlowWrite(id *ts.Node, s *scope, assignment *ts.Node) {
	f := b.pyFlow
	if f == nil || f.scope != s || id == nil || id.Kind() != "identifier" {
		return
	}
	if f.writes == nil {
		f.writes = make(map[string]protocol.Range)
	}
	name, span := b.text(id), b.span(id)
	prior := s.names[name]
	if pyRedirect(prior) && prior.span == (protocol.Range{}) {
		s.put(name, binding{module: prior.module, span: span})
	}
	if prior.module == pyNonlocal && prior.span == (protocol.Range{}) {
		// Once the nested function is available a call may mutate this
		// cell. Keep its lexical identity, but discard stale values.
		for outer := f.outer; outer != nil; outer = outer.outer {
			if outer.mutable == nil {
				outer.mutable = make(map[string]bool)
			}
			outer.mutable[name] = true
			if t, ok := outer.scope.names[name]; ok && !pyRedirect(t) {
				break
			}
		}
	}
	kind := pyWrite
	if assignment == nil || f.suspended != 0 {
		f.escape(name)
		parent := id.Parent()
		if f.suspended != 0 || parent == nil || parent.Kind() != "for_statement" && parent.Kind() != "as_pattern_target" {
			kind = pyUnknown
			if _, tracked := f.writes[name]; !tracked {
				return
			}
		}
	}
	_, repeated := f.writes[name]
	if !repeated {
		if prior.module != "" {
			f.escape(name)
		}
		f.writes[name] = span
	}
	if repeated || prior.module == "" && prior.span != (protocol.Range{}) {
		if f.lastWrite == nil {
			f.lastWrite = make(map[string]int)
		}
		f.lastWrite[name] = len(b.uses)
	}
	if assignment != nil && assignment.ChildByFieldName("right") == nil {
		return // An annotation declares the local without writing a value.
	}
	f.steps = append(f.steps, pyStep{end: len(b.uses), kind: kind, name: name, span: span})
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
		case pyRedirect(decl):
			// An empty range stands for a value from the enclosing scope.
			// It must not become an apparent write at the start of the file.
			state[name] = []protocol.Range{{}}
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
	type branch struct {
		entry, completed, continued pyState
		loop                        int
		repeated, with              bool
	}
	var stack []branch
	record := func(start, end int, values pyState, exits bool) {
		for i, u := range b.uses[start:end] {
			if u.member != "" || f.writes[u.name] == (protocol.Range{}) {
				continue
			}
			spans := values[u.name]
			decl := s.names[u.name]
			if u.scope != s {
				visible, delayed := f.capture(u.scope, u.name)
				if !visible {
					continue
				}
				if delayed {
					// Invocation may follow a later write or a new iteration.
					last, repeated := f.lastWrite[u.name]
					later := start+i < last
					for _, fr := range stack {
						if fr.loop != 0 && repeated && last >= f.steps[fr.loop-1].end {
							later = true
							break
						}
					}
					if f.mutable[u.name] || later && !exits {
						spans = nil
					} else if len(spans) == 0 && protocol.Compare(u.span.Start, decl.span.Start) < 0 {
						continue // one unambiguous later assignment
					}
				}
			}
			if pyRedirect(decl) && len(spans) > 0 && spans[0] == (protocol.Range{}) {
				if len(spans) == 1 {
					continue
				}
				spans = nil // a write and an unknown incoming cell value
			}
			if len(spans) == 1 && spans[0] == decl.span && !pyRedirect(decl) {
				delete(b.py.reaching, u.span)
				continue
			}
			if b.py.reaching == nil {
				b.py.reaching = make(map[protocol.Range][]protocol.Range)
			}
			b.py.reaching[u.span] = spans
		}
	}
	cursor := f.first
	// Bound the additional work for nested loops by the size of this body.
	budget := 3 * (len(f.steps) + len(b.uses) - cursor)
	for i := 0; i < len(f.steps); i++ {
		step := f.steps[i]
		record(cursor, step.end, state, step.kind == pyExit)
		cursor = step.end
		switch step.kind {
		case pyWrite, pyUnknown:
			if state != nil && f.writes[step.name] != (protocol.Range{}) {
				if step.kind == pyUnknown {
					state[step.name] = nil
				} else {
					state[step.name] = []protocol.Range{step.span}
				}
			}
		case pyCall:
			if state != nil {
				for name := range f.mutable {
					state[name] = nil
				}
			}
		case pyAlways:
			stack[len(stack)-1].entry = nil
		case pyWith:
			stack = append(stack, branch{with: true})
		case pyLoop:
			stack = append(stack, branch{entry: maps.Clone(state), loop: i + 1})
		case pyBreak, pyContinue, pyRaise:
			for j := len(stack) - 1; j >= 0; j-- {
				frame := &stack[j]
				if step.kind == pyRaise && frame.with || step.kind != pyRaise && frame.loop != 0 {
					if step.kind == pyContinue {
						frame.continued = pyMerge(frame.continued, state)
					} else {
						// break skips loop else. A context manager may
						// suppress an explicit raise on leaving its body.
						frame.completed = pyMerge(frame.completed, state)
					}
					break
				}
			}
			state = nil
		case pyLoopEnd:
			frame := &stack[len(stack)-1]
			// Each local write kills all older values. One replay with
			// the back edge added to the initial state therefore suffices.
			state = pyMerge(pyMerge(state, frame.continued), frame.entry)
			if !frame.repeated && !maps.EqualFunc(state, frame.entry, slices.Equal[[]protocol.Range]) {
				head := frame.loop - 1
				start := f.steps[head].end
				cost := i - head + cursor - start
				if cost <= budget {
					budget -= cost
					frame.entry, frame.continued, frame.repeated = maps.Clone(state), nil, true
					i, cursor = head, start
					continue
				}
				// Do not invent a single first-iteration answer.
				record(start, cursor, nil, false)
			}
			frame.entry, frame.loop = nil, 0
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
