package lexical

import (
	"context"
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// CPPBodyCandidate is only a spelling filter. Caller and implementation
// must both see the same header, and their complete signatures must agree.
func (idx *Index) CPPBodyCandidate(path, name string) bool {
	f := idx.files[path]
	if f == nil || f.lang != "cpp" || !cppImplementation(path) {
		return false
	}
	_, found := f.exports[name]
	return found
}

func (h *file) cppFreePrototype(decl protocol.Location) bool {
	return h != nil && !cppImplementation(protocol.FilePath(decl.URI)) && slices.ContainsFunc(h.outline, func(sym symbol) bool {
		return sym.kind == 12 && sym.span == decl.Range
	})
}

// A class name may be relative to the namespace containing the call.
// Compare lookup candidates to the complete owner, never just a suffix.
func (f *file) cppQualifiedName(use ref, name string) bool {
	for candidate := range f.nativeUse(use).names() {
		if candidate == name {
			return true
		}
	}
	return false
}

// If the implementation cannot be proven unique, the visible prototype
// remains a usable destination. Never substitute an unrelated translation
// unit merely because it contains a matching spelling.
func (idx *Index) cppCallTarget(ctx context.Context, caller *file, use ref, decl protocol.Location, definition bool, read func(string) []byte, load CPPBodySearch) protocol.Location {
	path := protocol.FilePath(decl.URI)
	h := idx.files[path]
	direct := caller == h && use.span == decl.Range
	free := h.cppFreePrototype(decl)
	if h == nil || cppImplementation(path) || free && !direct && use.target.module != included {
		return decl
	}
	if a, ok := caller.arity(use.span.Start); ok && a.template && !direct {
		if !definition || !free {
			return decl
		}
		return idx.cppInstantiatedBody(ctx, caller, use, decl, read, load)
	}
	u := &cppUnit{file: h, src: read(path)}
	remaining := 4<<20 - len(u.src)
	if len(u.src) == 0 || remaining < 0 {
		return decl
	}
	q := cppCompletion{nativeLookup: nativeLookup{Index: idx, edges: map[*file][]*file{}}, ctx: ctx, budget: 4096}
	id := q.identifierAt(u, decl.Range.Start)
	if u.tree != nil {
		defer u.tree.Close()
	}
	key := q.prototypeKey(u, id, false)
	name, _, ok := strings.Cut(key, "\x00")
	if !ok && direct && free && definition && cppExternTemplate.Match(u.src) {
		return idx.cppInstantiatedBody(ctx, caller, use, decl, read, load)
	}
	if !ok || id == nil || u.span(id) != decl.Range {
		return decl
	}
	fn := u.signature(id.Parent())
	if !free {
		// The qualified call already passed member access and overload
		// checks. A prototype by itself cannot prove the call's owner.
		if id.Kind() != "field_identifier" || fn == nil || fn.owner == "" || fn.virtual || fn.static && fn.constMethod ||
			fn.unsupported || fn.classTemplate || fn.parameter != "" || cppChildKind(id.Parent().Parent(), "delete_method_clause") {
			return decl
		}
	} else if id.Kind() != "identifier" {
		return decl
	}
	// At the prototype itself the declarator identifies the overload.
	// A caller must independently supply the exact argument types.
	exact := direct
	var incompatible bool
	if !exact {
		switch {
		case free:
			exact, incompatible = q.bodyArguments(caller, use, u, fn, read, load)
		case fn.static && strings.Contains(use.target.name, "::"):
			if !idx.cppClassQualifier(caller, use) || !caller.cppQualifiedName(use, name) {
				return decl
			}
			exact, incompatible = q.bodyArguments(caller, use, u, fn, read, load)
		case definition:
			exact = idx.cppMethodArguments(ctx, caller, use.span.Start, decl, read)
		}
	}
	if incompatible {
		// Ordinary C declarations have no competing overloads. Keep their
		// navigation independent of native.argument diagnostics.
		if h.lang == "c" && !strings.Contains(name, "::") {
			return decl
		}
		return protocol.Location{}
	}
	word := u.src[id.StartByte():id.EndByte()]
	if !definition || !exact || load != nil && !load(path, name, CPPFunctionBodies) {
		return decl
	}
	match := q.separateBody(decl, name, remaining, read, func(body *cppUnit) (protocol.Location, bool) {
		if q.parse(body) == nil {
			return protocol.Location{}, false
		}
		var hit protocol.Location
		unique := q.matchingSignature(body, word, key, true, &hit)
		return hit, unique
	})
	// Multiple headers can declare classes with the same spelling.
	// Check the reverse binding from the selected member definition.
	if match != decl && !free && idx.cppPrototype(ctx, idx.files[protocol.FilePath(match.URI)], match.Range.Start, read) != decl {
		return decl
	}
	return match
}

// Both ordinary functions and explicitly instantiated templates require
// a unique definition with a definite include path to this declaration.
func (q *cppCompletion) separateBody(decl protocol.Location, name string, remaining int, read func(string) []byte, check func(*cppUnit) (protocol.Location, bool)) protocol.Location {
	path := protocol.FilePath(decl.URI)
	h := q.files[path]
	related := q.RelatedFiles(path)
	var match protocol.Location
	for candidate, f := range q.files {
		if q.ctx != nil && q.ctx.Err() != nil {
			return decl
		}
		if !q.CPPBodyCandidate(candidate, name) || !related(candidate) || !slices.Contains(q.headers(f), h) {
			continue
		}
		src := read(candidate)
		remaining -= len(src)
		if len(src) == 0 || remaining < 0 {
			return decl
		}
		body := &cppUnit{file: f, src: src}
		hit, unique := check(body)
		if body.tree != nil {
			body.tree.Close()
		}
		if !unique {
			return decl
		}
		if hit.URI == "" {
			continue
		}
		visible := f.visibleImports(hit.Range.Start)
		headers := q.headersThrough(f, visible)
		if !slices.Contains(headers, h) {
			continue
		}
		if match.URI != "" || !q.definiteHeader(f, h, visible, headers) {
			return decl
		}
		match = hit
	}
	if match.URI != "" {
		return match
	}
	return decl
}

// A field call may lack an indexed reference. A bare call can also be
// inherited through an implicit object. Repeat member lookup in the same
// request-local projection and verify the exact parameter types before
// using a separate body. No location may be selected by spelling alone.
func (idx *Index) cppMethodArguments(ctx context.Context, f *file, at protocol.Position, decl protocol.Location, read func(string) []byte) bool {
	q, u, id := idx.cppMemberSite(ctx, f, at, read)
	defer q.close()
	if id == nil {
		return false
	}
	a, typ := q.accessAt(u, id)
	if typ == "" || len(typ) > 512 || a.args == nil || a.explicit != nil || a.args.HasError() {
		return false
	}
	record, _, _ := strings.Cut(strings.TrimPrefix(typ, "::"), "<")
	hit := q.resolveAccess(record, a, id.StartByte())
	if hit.kind != 2 || hit.owner.u.uri != decl.URI || hit.owner.u.span(hit.id) != decl.Range {
		return false
	}
	_, params := declarator(hit.d)
	return q.exactArguments(hit.owner.u, params, a.args, 0)
}

// A unique header can still bind a call that needs a conversion. Require
// exact argument types before proceeding to a separate body. When an edit
// removes one overload, do not redirect the call to an incompatible one.
func (q *cppCompletion) bodyArguments(f *file, use ref, header *cppUnit, fn *cppFunction, read func(string) []byte, load CPPBodySearch) (exact, incompatible bool) {
	if fn == nil || fn.unsupported || !fn.static && (fn.unavailable || fn.owner != "") || fn.parameter != "" {
		return false, false
	}
	v := newCPPView(q.ctx, q.Index, read)
	v.recoverCalls = f.partial
	defer v.close()
	u := v.load(f)
	if u == nil || v.incomplete {
		return false, false
	}
	id := q.identifierAt(u, use.span.Start)
	if id == nil || u.text(id) != fn.name || unknownNativeCondition(id, u.src, nil) {
		return false, false
	}
	expr := nativeQualifiedName(id).Parent()
	if expr == nil || expr.HasError() {
		return false, false
	}
	if f.partial {
		// A projected namespace marker may be unrelated to this call.
		// Do not infer arguments from a damaged enclosing function.
		for p := expr.Parent(); p != nil; p = p.Parent() {
			if p.IsError() || p.HasError() && (p.Kind() == "function_definition" || p.Kind() == "lambda_expression") {
				// The callee's spelling filter can skip a header defining an
				// annotation elsewhere in this function. Retry the projection
				// once with the caller's own imports, keeping all syntax checks.
				before := len(q.files)
				if load != nil && load(protocol.FilePath(f.uri), "", CPPArgumentHeaders) && len(q.files) > before {
					return q.bodyArguments(f, use, header, fn, read, nil)
				}
				return false, false
			}
		}
	}
	scope := cppScope{lookup: v.nativeLookup, local: u, units: []*cppUnit{u}}
	call := scope.call(expr, 0)
	if call.id == nil || call.name != fn.name || call.owner != "" || call.expansion != "" || len(call.args) != len(fn.types) {
		return false, false
	}
	if fn.static {
		if strings.TrimPrefix(use.target.name, "::") != call.namespace+fn.name {
			return false, false
		}
	} else if call.namespace != fn.namespace {
		return false, false
	}
	args := expr.ChildByFieldName("arguments")
	if args != nil {
		q.bodyArgumentTypes(u, header, args, call.args, fn, read, load)
	}
	if _, match := fn.match(call); match {
		return true, false
	}
	if args == nil || int(args.NamedChildCount()) != len(fn.types) {
		return false, false
	}
	for i, want := range fn.types {
		got := call.args[i]
		from, gotPointer := strings.CutSuffix(got, "*")
		to, wantPointer := strings.CutSuffix(want, "*")
		if gotPointer && wantPointer {
			from, fromConst := strings.CutPrefix(from, "const ")
			to, toConst := strings.CutPrefix(to, "const ")
			// Qualification conversions can add const. Arithmetic conversions
			// do not apply through a pointer.
			if fromConst && !toConst {
				return false, true
			}
			if a, b := cArithmeticFamily(from), cArithmeticFamily(to); a != "" && b != "" && a != b {
				return false, true
			}
		}
		if gotPointer && numericType(want) {
			return false, true
		}
		if wantPointer && numericType(got) {
			arg := args.NamedChild(uint(i))
			// Zero can be a null pointer constant.
			if arg.Kind() == "identifier" || arg.Kind() == "number_literal" && cNonzeroInteger(u.text(arg)) {
				return false, true
			}
		}
	}
	return false, false
}
