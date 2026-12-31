package lexical

import (
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

type csAccess int

const (
	csImplicitAccess csAccess = iota
	csStaticAccess
	csInstanceAccess
)

func (s csSite) accessible(owner string, visible, static bool, access csAccess) bool {
	if !visible && s.scope != owner && !strings.HasPrefix(s.scope, owner+".") {
		return false
	}
	if access == csImplicitAccess {
		return static || !s.static && (s.scope == "" || s.scope == owner)
	}
	return static == (access == csStaticAccess)
}

func (idx *Index) csMemberTarget(f *file, owner, name string, access csAccess, site csSite, args literalArguments) (protocol.Location, bool) {
	key := owner + "." + name
	root := idx.root(f.dir)
	var found, diagnostic protocol.Location
	var exists bool
	methods := 0
	for _, dep := range idx.qualified[key] {
		if dep.cs == nil || idx.root(dep.dir) != root {
			continue
		}
		exists = true
		isMethod := false
		for i := range dep.cs.methods {
			m := &dep.cs.methods[i]
			if m.name != name || m.owner != owner {
				continue
			}
			isMethod = true
			methods++
			if m.explicit || !site.accessible(owner, m.public || m.internal, m.static, access) {
				continue
			}
			shape, compatible := site.matches(m, args, false)
			if !shape {
				continue
			}
			loc := protocol.Location{URI: dep.uri, Range: m.span}
			if !compatible {
				diagnostic = loc
				continue
			}
			if found.URI != "" {
				return protocol.Location{}, true
			}
			found = loc
		}
		if isMethod {
			continue
		}
		t := dep.exports[key]
		if t.module != "" || found.URI != "" {
			return protocol.Location{}, true
		}
		if typ, ok := dep.cs.types[key]; ok {
			info := csOwnerInfo{key: key, typ: typ}
			if !site.call && access != csInstanceAccess && info.visibleFrom(site.scope) {
				found = protocol.Location{URI: dep.uri, Range: t.span}
			}
			continue
		}
		for _, v := range dep.cs.values {
			if v.owner == owner && v.name == name && (!site.call || csDelegateArity(v.typ) == site.argc) && site.accessible(owner, v.public || v.internal, v.static, access) {
				found = protocol.Location{URI: dep.uri, Range: t.span}
				break
			}
		}
	}
	// A unique method is also the diagnostic target of an invalid literal.
	// Never infer a target this way when overloaded.
	if methods == 1 && found.URI == "" {
		found = diagnostic
	}
	return found, exists
}

func (f *file) csLabelCall(r ref) (ref, bool) {
	fn, ok := f.refAt(r.target.span.Start)
	return fn, ok && fn.span == r.target.span && fn.target.module == qualified && !strings.HasPrefix(fn.target.name, csLabel) && f.cs.sites[fn.span.Start].call
}

func (idx *Index) csParameterTarget(f *file, r ref, label string) protocol.Location {
	fn, ok := f.csLabelCall(r)
	if !ok {
		return protocol.Location{}
	}
	loc := idx.csDefinition(f, fn)
	method := idx.files[protocol.FilePath(loc.URI)].csMethodAt(loc.Range)
	if method == nil {
		return protocol.Location{}
	}
	for i, name := range method.names {
		if name == label && i < len(method.parameterSpans) {
			return protocol.Location{URI: loc.URI, Range: method.parameterSpans[i]}
		}
	}
	return protocol.Location{}
}

func (idx *Index) csDefinition(f *file, r ref) protocol.Location {
	key := r.target.name
	if label, ok := strings.CutPrefix(key, csLabel+"."); ok {
		return idx.csParameterTarget(f, r, label)
	}
	if typed, ok := strings.CutPrefix(key, csTypeUse); ok {
		scope, name, _ := strings.Cut(typed, "\x00.")
		return idx.csFindOwner(f, scope, name).location
	}
	site := f.cs.sites[r.span.Start]
	if strings.HasPrefix(key, csInferred) {
		owner, static, _ := idx.csFollowPath(f, f.cs.paths[site.receiver], true)
		if owner != "" && !static {
			info, _ := idx.csDeclared(idx.root(f.dir), owner)
			return info.location
		}
		return protocol.Location{}
	}
	args := f.cs.callArguments(r.span.Start, site)
	if owner, name, ok := strings.Cut(key, "\x00."); ok {
		if site.scope == "" {
			site.scope = owner
		}
		for depth := 0; depth < 64 && owner != ""; depth++ {
			if got, exists := idx.csMemberTarget(f, owner, name, csImplicitAccess, site, args); exists {
				return got
			}
			last := strings.LastIndexByte(owner, '.')
			if last < 0 || owner[:last]+"." == f.cs.namespace {
				break
			}
			owner = owner[:last]
		}
		key = name
	}
	if site.member {
		return idx.csQualifiedMember(f, key, site, args)
	}
	if site.call {
		return idx.csStaticImport(f, key, site, args)
	}
	return idx.lookup(f, key)
}

func (idx *Index) csStaticImport(f *file, key string, site csSite, args literalArguments) protocol.Location {
	var found protocol.Location
	for _, typ := range f.cs.statics {
		owner := idx.csFindOwner(f, "", typ)
		if owner.key == "" {
			continue
		}
		loc, exists := idx.csMemberTarget(f, owner.key, key, csStaticAccess, site, args)
		if !exists {
			continue
		}
		if loc.URI == "" || found.URI != "" && found != loc {
			return protocol.Location{}
		}
		found = loc
	}
	return found
}

func (idx *Index) csQualifiedMember(f *file, key string, site csSite, args literalArguments) protocol.Location {
	key, instance := strings.CutPrefix(key, csInstance)
	dot := strings.LastIndexByte(key, '.')
	if dot < 0 {
		return protocol.Location{}
	}
	typ, name := key[:dot], key[dot+1:]
	var info csOwnerInfo
	if path, ok := f.cs.paths[site.receiver]; ok {
		owner, static, _ := idx.csFollowPath(f, path, true)
		info, _ = idx.csDeclared(idx.root(f.dir), owner)
		instance = !static
	} else {
		info, instance = idx.csReceiverType(f, site.scope, typ, instance)
	}
	if info.key == "" {
		return protocol.Location{}
	}
	access := csStaticAccess
	if instance {
		access = csInstanceAccess
	}
	// An inherited member wins over an extension. An unresolved base
	// also stops search, since it might be hiding the extension.
	for owner, depth := info, 0; owner.key != ""; depth++ {
		if loc, found := idx.csMemberTarget(f, owner.key, name, access, site, args); found {
			return loc
		}
		if depth >= 16 {
			return protocol.Location{}
		}
		next, ok := idx.csBase(owner)
		if !ok {
			return protocol.Location{}
		}
		owner = next
	}
	if !instance {
		return protocol.Location{}
	}
	return idx.csExtensionTarget(f, info, name, site, args)
}

func (idx *Index) csBase(owner csOwnerInfo) (csOwnerInfo, bool) {
	var next csOwnerInfo
	if len(owner.typ.bases) == 0 {
		return next, true
	}
	origin := idx.files[protocol.FilePath(owner.location.URI)]
	for _, typ := range owner.typ.bases {
		candidate := idx.csFindOwner(origin, owner.key, typ)
		if candidate.key == "" {
			return csOwnerInfo{}, false
		}
		if candidate.typ.contract && !owner.typ.contract {
			continue
		}
		if next.key != "" {
			return csOwnerInfo{}, false
		}
		next = candidate
	}
	return next, true
}

// A property on another partial declaration can have the same name as
// its type. Resolve an implicit receiver at query time, just like a local.
func (idx *Index) csReceiverType(f *file, scope, typ string, instance bool) (csOwnerInfo, bool) {
	if !instance && scope != "" && !strings.Contains(typ, ".") {
		key := scope + "." + typ
		loc, unique := idx.memberAt(f, idx.root(f.dir), key, protocol.Location{})
		if !unique {
			return csOwnerInfo{}, true
		}
		if dep := idx.files[protocol.FilePath(loc.URI)]; dep != nil && dep.cs != nil {
			for _, v := range dep.cs.values {
				if v.owner == scope && v.name == typ {
					return idx.csFindOwner(dep, scope, v.typ), true
				}
			}
		}
	}
	return idx.csFindOwner(f, scope, typ), instance
}

func csDelegateArity(typ string) int {
	typ = strings.TrimPrefix(strings.TrimSuffix(typ, "?"), "System.")
	if typ == "Action" {
		return 0
	}
	base, args, ok := strings.Cut(typ, "<")
	if !ok || !strings.HasSuffix(args, ">") || strings.ContainsAny(strings.TrimSuffix(args, ">"), "<>") {
		return -2
	}
	switch base {
	case "Action":
		return strings.Count(args, ",") + 1
	case "Func":
		return strings.Count(args, ",")
	}
	return -2
}
