package lexical

import (
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

func (b *builder) phpMember(n *ts.Node, s *scope, prefix string) {
	static := n.Kind() == "scoped_call_expression"
	obj, prop := n.ChildByFieldName("object"), n.ChildByFieldName("name")
	if static {
		obj = n.ChildByFieldName("scope")
	}
	b.namespaced(obj, s, prefix)
	args := n.ChildByFieldName("arguments")
	if prop != nil && prop.Kind() == "name" && !prop.IsMissing() {
		b.phpAccessPath(n, obj, prop, s, prefix, static, args != nil)
	}
	b.namespaced(args, s, prefix)
}

func (b *builder) phpAccessPath(n, obj, prop *ts.Node, s *scope, prefix string, static, call bool) {
	span := b.span(prop)
	complete := b.phpQuery != nil && (span.Contains(b.phpQuery.at) || span.End == b.phpQuery.at)
	if !complete && !call {
		return
	}
	q := b.phpReceiver(obj, s, prefix, static)
	if complete {
		q.at = b.phpQuery.at
		b.phpQuery = &q
	}
	// A property and a method can share a name. Only calls create a
	// method reference, even for incomplete expressions.
	if call && q.owner != "" {
		b.reference(prop, binding{module: qualified, name: q.key(b.text(prop))})
		b.phpArguments(n, prop)
	}
}

type phpRequest struct {
	at               protocol.Position
	class, owner     string
	static, relative bool
	steps            []phpStep
}

const (
	phpElement      = -1
	phpArrayParam   = -2
	phpMethodKind   = 2
	phpPropertyKind = 10
	phpPathLimit    = 24
)

type phpStep struct {
	name string
	kind int
}

// Walk back to a typed root. Keep the intermediate names, not inferred
// declarations, since a different file may change while this file stays open.
func (b *builder) phpReceiver(obj *ts.Node, s *scope, prefix string, static bool) phpRequest {
	owner, _ := s.lookup(phpOwner)
	q := phpRequest{class: owner.name, static: static}
	if ns, ok := s.lookup(phpNamespace); ok {
		prefix = ns.name
	}
	for depth := 0; obj != nil && depth < phpPathLimit; depth++ {
		if name := b.phpSubject(obj); name != "" && !q.static {
			if source, ok := s.lookup(name + phpValue); ok {
				value, _ := phpDispatch(strings.TrimPrefix(source.name, phpInstance))
				if len(q.steps)+len(value.steps) >= phpPathLimit {
					return phpRequest{}
				}
				value.steps = append(q.steps, value.steps...)
				return value
			}
		}
		switch obj.Kind() {
		case "variable_name":
			root, ok := s.lookup(b.text(obj))
			if !ok {
				return q
			}
			if root.module == qualified {
				q.owner = root.name
			} else {
				q.owner = b.php.locals[root.span].typ
			}
			return q
		case "name", "qualified_name", "relative_scope":
			if q.static {
				q.owner = phpResult(b.text(obj), s, prefix, q.class)
				if q.owner == "static" {
					q.owner = q.class
				}
				if obj.Kind() == "relative_scope" {
					q.relative = true
					if _, ok := s.lookup("$this"); ok {
						q.static = false
					}
				}
			}
			return q
		case "parenthesized_expression":
			obj = obj.NamedChild(0)
		case "object_creation_expression":
			q.owner = phpResult(b.text(obj.NamedChild(0)), s, prefix, q.class)
			if q.owner == "static" {
				q.owner = q.class
			}
			return q
		case "member_call_expression", "nullsafe_member_call_expression", "member_access_expression", "nullsafe_member_access_expression", "scoped_call_expression":
			id := obj.ChildByFieldName("name")
			if id == nil || id.Kind() != "name" || id.IsMissing() {
				return q
			}
			kind := phpPropertyKind
			if obj.ChildByFieldName("arguments") != nil {
				kind = phpMethodKind
			}
			q.steps = append(q.steps, phpStep{b.text(id), kind})
			if obj.Kind() == "scoped_call_expression" {
				q.static = true
				obj = obj.ChildByFieldName("scope")
			} else {
				obj = obj.ChildByFieldName("object")
			}
		default:
			return q
		}
	}
	return q
}

// Encode just the typed receiver and member path in a qualified reference.
// The final dotted name remains available to the candidate and reference filters.
func (q phpRequest) key(name string) string {
	var out strings.Builder
	out.WriteString(phpInstance)
	var flags byte = '0'
	if q.static {
		flags++
	}
	if q.relative {
		flags += 2
	}
	out.WriteByte(flags)
	out.WriteString(q.class)
	out.WriteByte(0)
	out.WriteString(q.owner)
	for _, step := range q.steps {
		out.WriteByte(0)
		switch step.kind {
		case phpMethodKind:
			out.WriteByte('m')
		case phpElement:
			out.WriteByte('e')
		case phpArrayParam:
			out.WriteByte('a')
		default:
			out.WriteByte('p')
		}
		out.WriteString(step.name)
	}
	out.WriteByte('.')
	out.WriteString(name)
	return out.String()
}

func phpDispatch(key string) (phpRequest, string) {
	last := strings.LastIndexByte(key, '.')
	if last < 2 || key[0] < '0' || key[0] > '3' {
		return phpRequest{}, ""
	}
	flags := key[0] - '0'
	q := phpRequest{static: flags&1 != 0, relative: flags&2 != 0}
	var parts string
	q.class, parts, _ = strings.Cut(key[1:last], "\x00")
	q.owner, parts, _ = strings.Cut(parts, "\x00")
	for parts != "" {
		var step string
		step, parts, _ = strings.Cut(parts, "\x00")
		if len(step) < 1 || len(q.steps) >= phpPathLimit {
			return phpRequest{}, ""
		}
		var kind int
		switch step[0] {
		case 'p':
			kind = phpPropertyKind
		case 'm':
			kind = phpMethodKind
		case 'e':
			kind = phpElement
		case 'a':
			kind = phpArrayParam
		default:
			return phpRequest{}, ""
		}
		q.steps = append(q.steps, phpStep{step[1:], kind})
	}
	return q, key[last+1:]
}

type phpLookup struct {
	idx     *Index
	file    *file
	current *file
	root    string
	load    func(string)
	types   map[string]*phpType
	members map[*phpType]map[phpStep]phpMemberInfo
}

func (idx *Index) phpLookup(f, current *file, load func(string)) *phpLookup {
	return &phpLookup{idx: idx, file: f, current: current, root: idx.root(f.dir), load: load, types: map[string]*phpType{}}
}

// Resolve at most 32 distinct classes across the entire path, including
// missing or ambiguous classes. Never select an owner by method spelling.
func (l *phpLookup) resolve(class string) *phpType {
	if t, ok := l.types[class]; ok {
		return t
	}
	if class == "" || len(l.types) >= 32 || (l.root == "" && len(l.idx.roots) > 0) {
		return nil
	}
	l.types[class] = nil
	if l.load != nil {
		l.load(lookupName("php", class))
	}
	loc, ok := l.idx.memberAt(l.file, l.root, class, protocol.Location{})
	if !ok || loc.URI == "" {
		return nil
	}
	decl := l.idx.files[protocol.FilePath(loc.URI)]
	if decl == l.file {
		decl = l.current
	}
	if decl != nil && decl.php != nil {
		l.types[class] = decl.php.types[class]
	}
	return l.types[class]
}

type phpMatch struct {
	class  string
	member phpMemberInfo
}

func (step phpStep) key() phpStep {
	if step.kind == phpMethodKind {
		step.name = strings.ToLower(step.name)
	}
	return step
}

// Completion asks about every candidate on a type. Build a temporary lookup
// once there; an ordinary definition needs only a single pass over the slice.
func (l *phpLookup) declared(t *phpType, step phpStep) phpMemberInfo {
	if step.kind == phpArrayParam {
		if result, ok := t.collections[step.name]; ok {
			return phpMemberInfo{name: step.name, result: result, phpAccess: phpAccess{public: true}}
		}
		return phpMemberInfo{}
	}
	if l.members != nil {
		items := l.members[t]
		if items == nil {
			items = make(map[phpStep]phpMemberInfo, len(t.members))
			for _, m := range t.members {
				key := phpStep{m.name, m.kind}.key()
				if _, duplicate := items[key]; duplicate {
					m.name = ambiguous
				}
				items[key] = m
			}
			l.members[t] = items
		}
		return items[step.key()]
	}
	var found phpMemberInfo
	for _, m := range t.members {
		if m.kind == step.kind && (m.name == step.name || m.kind == phpMethodKind && strings.EqualFold(m.name, step.name)) {
			if found.name != "" {
				return phpMemberInfo{name: ambiguous}
			}
			found = m
		}
	}
	return found
}

// A declaration on the class overrides traits. Traits override inherited
// methods. Unknown or conflicting providers at the same priority block lookup.
func (l *phpLookup) find(owner string, step phpStep) phpMatch {
	visited := map[string]phpMatch{}
	valid := true
	var visit func(string) phpMatch
	visit = func(class string) phpMatch {
		if match, seen := visited[class]; seen {
			if match.class == ambiguous {
				valid = false
			}
			return match
		}
		t := l.resolve(class)
		if t == nil {
			valid = false
			return phpMatch{}
		}
		visited[class] = phpMatch{class: ambiguous}
		var match phpMatch
		if m := l.declared(t, step); m.name != "" {
			if m.name != step.name {
				valid = false
			}
			match = phpMatch{class, m}
		}
		group := func(bases []string) {
			for _, base := range bases {
				found := visit(base)
				if found.class != "" {
					if match.class != "" && match != found {
						valid = false
					}
					match = found
				}
			}
		}
		if match.class == "" {
			group(t.bases)
		}
		if match.class == "" && t.parent != "" {
			match = visit(t.parent)
		}
		if match.class == "" && (t.abstract || step.kind == phpArrayParam) {
			group(t.interfaces)
		}
		visited[class] = match
		return match
	}
	match := visit(owner)
	if !valid {
		return phpMatch{}
	}
	return match
}

func (l *phpLookup) member(q phpRequest, step phpStep) phpMatch {
	match := l.find(q.owner, step)
	m := match.member
	if m.static != q.static && !(q.relative && !q.static) {
		return phpMatch{}
	}
	if m.public || match.class == q.class || m.protected && (q.owner == q.class || q.relative) {
		return match
	}
	return phpMatch{}
}

func (l *phpLookup) receiver(q phpRequest) phpRequest {
	for i := len(q.steps) - 1; i >= 0; i-- {
		if q.steps[i].kind == phpElement {
			var ok bool
			q.owner, ok = strings.CutPrefix(q.owner, phpCollection)
			if !ok {
				return phpRequest{}
			}
			continue
		}
		result := l.member(q, q.steps[i]).member.result
		if result == "" {
			return phpRequest{}
		}
		if result != "static" {
			q.owner = result
		}
		q.static, q.relative = false, false
	}
	return q
}

func (idx *Index) phpMethod(f *file, key string, load func(string)) protocol.Location {
	q, method := phpDispatch(key)
	l := idx.phpLookup(f, f, load)
	match := l.member(l.receiver(q), phpStep{method, phpMethodKind})
	if match.class == "" {
		return protocol.Location{}
	}
	loc, unique := idx.memberAt(f, l.root, match.class+"."+method, protocol.Location{})
	if !unique || loc.URI == "" {
		return protocol.Location{}
	}
	decl := idx.files[protocol.FilePath(loc.URI)]
	if decl == nil || decl.php == nil || decl.php.types[match.class] != l.types[match.class] {
		return protocol.Location{}
	}
	return loc
}

// PHPDispatchAt loads only the class declarations needed at the cursor.
// An unresolved receiver still counts as handled; a global name search
// cannot supply evidence about its runtime type.
func (idx *Index) PHPDispatchAt(path string, at protocol.Position, load func(string)) bool {
	f := idx.files[path]
	r, ok := f.refAt(at)
	if !ok || r.target.module != qualified {
		return false
	}
	switch {
	case strings.HasPrefix(r.target.name, phpFunction):
		return false
	case strings.HasPrefix(r.target.name, phpInstance):
		idx.phpMethod(f, strings.TrimPrefix(r.target.name, phpInstance), load)
	default:
		load(lookupName("php", r.target.name))
	}
	return true
}

// PHPMethodInputs follows callers of name, or just calls with literal
// arguments for diagnostics when name is empty.
func (idx *Index) PHPMethodInputs(path, name string, load func(string)) {
	f := idx.files[path]
	if f == nil || f.php == nil {
		return
	}
	var marked map[protocol.Range]bool
	if name == "" {
		if f.partial || len(f.php.literals) == 0 {
			return
		}
		marked = make(map[protocol.Range]bool)
		for _, arg := range f.php.literals {
			marked[arg.method] = true
		}
	}
	seen := map[string]bool{}
	for _, r := range f.refs {
		if r.target.module != qualified || (name == "" && !marked[r.span]) {
			continue
		}
		key, ok := strings.CutPrefix(r.target.name, phpInstance)
		if !ok || seen[key] || (name != "" && lookupName(f.lang, key) != name) {
			continue
		}
		seen[key] = true
		idx.phpMethod(f, key, load)
	}
}
