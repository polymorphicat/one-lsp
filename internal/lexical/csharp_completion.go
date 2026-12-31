package lexical

import (
	"strings"
	"unicode/utf16"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// Use the binding at the receiver, including when the parser recovered a
// missing name after the dot. Complex expressions are keyed by their end.
func (f *file) csReceiver(text string, at protocol.Position) (csPath, bool) {
	prefix, end, ok := protocol.CompletionPrefix(text, at)
	if !ok {
		return csPath{}, false
	}
	left, ok := strings.CutSuffix(text[:end-len(prefix)], ".")
	if !ok {
		return csPath{}, false
	}
	width := uint32(1 + len(utf16.Encode([]rune(prefix))))
	if strings.HasSuffix(left, "?") {
		width++
	}
	if width >= at.Character {
		return csPath{}, false
	}
	at.Character -= width
	if path, ok := f.cs.paths[at]; ok {
		return path, true
	}
	at.Character--
	r, ok := f.refAt(at)
	if !ok {
		return csPath{}, false
	}
	switch r.target.module {
	case qualified:
		_, name, _ := strings.Cut(r.target.name, "\x00.")
		if name == "" {
			name = r.target.name
		}
		return csPath{typ: name, static: true}, true
	case "":
		if path, ok := f.cs.paths[r.target.span.End]; ok {
			return path, true
		}
		typ := f.cs.locals[r.target.span]
		return csPath{typ: typ}, typ != "" && typ != "var"
	}
	return csPath{}, false
}

func (p csPath) hint() string {
	if p.typ == p.scope && len(p.steps) > 0 {
		return p.steps[0].name
	}
	if p.static && len(p.steps) > 0 && !p.steps[0].call {
		return p.typ + "." + p.steps[0].name
	}
	return p.typ
}

// A cold request may need the declaration of a result type in a different
// file. Return only that spelling, keeping loading in the server.
func (idx *Index) CSharpCompletionResult(path, text string, at protocol.Position) string {
	f := idx.files[path]
	if f == nil || f.cs == nil {
		return ""
	}
	p, ok := f.csReceiver(text, at)
	if !ok || len(p.steps) == 0 {
		return ""
	}
	_, _, hint := idx.csFollow(f, p)
	return hint
}

func (idx *Index) csFollow(f *file, p csPath) (string, bool, string) {
	return idx.csFollowPath(f, p, false)
}

func (idx *Index) csFollowPath(f *file, p csPath, navigation bool) (string, bool, string) {
	origin := f
	typ, scope := p.typ, p.scope
	static := p.static
	for i := 0; ; i++ {
		name := strings.TrimSuffix(typ, "?")
		info, instance := idx.csReceiverType(f, scope, name, !static)
		owner := info.key
		static = !instance
		if i == len(p.steps) {
			return owner, static, name
		}
		step, call := p.steps[i].name, p.steps[i].call
		if static && !call {
			if nested := idx.csFindOwner(f, scope, name+"."+step); nested.key != "" || owner == "" {
				typ = name + "." + step
				continue
			}
		}
		local := i == 0 && p.typ == p.scope
		if local {
			owner = scope
			for depth := 0; depth < 64 && len(idx.qualified[owner+"."+step]) == 0; depth++ {
				last := strings.LastIndexByte(owner, '.')
				if last < 0 || owner[:last]+"." == f.cs.namespace {
					break
				}
				owner = owner[:last]
			}
		}
		if owner == "" {
			return "", false, name
		}
		access := csInstanceAccess
		if static {
			access = csStaticAccess
		}
		if local {
			access = csImplicitAccess
		}
		at := p.steps[i].at
		site := origin.cs.sites[at]
		args := origin.cs.callArguments(at, site)
		if !navigation && call {
			// Completion only uses unambiguous factory declarations.
			if _, unique := idx.memberAt(f, idx.root(f.dir), owner+"."+step, protocol.Location{}); !unique {
				return "", false, ""
			}
		}
		loc, _ := idx.csMemberTarget(f, owner, step, access, site, args)
		source := idx.files[protocol.FilePath(loc.URI)]
		if source == nil || source.cs == nil {
			return "", false, ""
		}
		var result string
		if call {
			method := source.csMethodAt(loc.Range)
			if method == nil || !site.call {
				return "", false, ""
			}
			if _, valid := site.matches(method, args, false); !valid {
				return "", false, ""
			}
			result = method.result
		} else {
			for _, v := range source.cs.values {
				if v.owner == owner && v.name == step {
					result = v.typ
					break
				}
			}
		}
		if result == "" {
			return "", false, ""
		}
		f, scope, typ, static = source, owner, result, false
	}
}

func (idx *Index) completeCSharp(uri, text string, at protocol.Position) ([]protocol.Completion, bool) {
	f := idx.files[protocol.FilePath(uri)]
	if f == nil || f.cs == nil {
		return nil, false
	}
	path, ok := f.csReceiver(text, at)
	if !ok {
		return nil, false
	}
	owner, static, _ := idx.csFollow(f, path)
	if owner == "" {
		return nil, true
	}
	prefix, _, _ := protocol.CompletionPrefix(text, at)
	items := suggestions{prefix: prefix, seen: map[string]bool{}}
	add := func(m csMethod, extension bool) {
		if !m.public || !strings.HasPrefix(m.name, prefix) {
			return
		}
		start := 0
		if extension && len(m.parameters) > 0 {
			start = 1
		}
		items.add(m.name, m.result+" "+m.owner+"."+m.name+"("+strings.Join(m.parameters[start:], ", ")+")", 2)
	}
	for _, dep := range idx.qualified[owner] {
		if dep.cs == nil || idx.root(dep.dir) != idx.root(f.dir) {
			continue
		}
		for _, v := range dep.cs.values {
			if v.owner == owner && v.public && v.static == static {
				items.add(v.name, v.typ+" "+v.owner+"."+v.name, v.kind)
			}
		}
		for _, m := range dep.cs.methods {
			if m.owner == owner && m.static == static {
				add(m, false)
			}
		}
	}
	if static {
		return items.sorted(), true
	}
	for key := range idx.qualified {
		name, extension := strings.CutPrefix(key, csExtension)
		if !extension || !strings.HasPrefix(name, prefix) || items.seen[name] {
			continue
		}
		info, _ := idx.csDeclared(idx.root(f.dir), owner)
		loc := idx.csExtensionTarget(f, info, name, csSite{}, nil)
		if m := idx.files[protocol.FilePath(loc.URI)].csMethodAt(loc.Range); m != nil && m.extension {
			add(*m, true)
		}
	}
	return items.sorted(), true
}
