package server

import (
	"context"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	tsbridge "github.com/microsoft/typescript-go/one-lsp-bridge"
	"github.com/polymorphicat/one-lsp/internal/lexical"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func tsRange(span tsbridge.Range) protocol.Range {
	return protocol.Range{Start: protocol.Position(span.Start), End: protocol.Position(span.End)}
}

func tsSites(result tsbridge.MemberResult) []protocol.Location {
	sites := make([]protocol.Location, 0, len(result.Sites))
	for _, site := range result.Sites {
		sites = append(sites, protocol.Location{URI: fileURI(filepath.FromSlash(site.Path)), Range: tsRange(site.Range)})
	}
	return sites
}

// Locals and simple symbol queries stay on the index. Member and contextual
// completions use a request-local compiler for both JavaScript and TypeScript.
func (v *typeView) tsMember(uri string, q tsbridge.MemberQuery) (tsbridge.MemberResult, bool) {
	var empty tsbridge.MemberResult
	original := q
	path := filePath(uri)
	lang := sourceLanguage(path)
	q.JavaScript = lang == "javascript" && q.Method != "textDocument/rename"
	if !v.manifest.known(path) || lang != "typescript" && !q.JavaScript {
		return empty, false
	}
	at := protocol.Position(q.At)
	var namespaceCandidate bool
	implementation := q.Method == "textDocument/implementation"
	typed := q.Method == "textDocument/typeDefinition"
	if (implementation || typed) && v.syntax.ConflictingECMAImport(uri, at) {
		return empty, false
	}
	if q.Method != "textDocument/completion" && !implementation && !typed {
		if defs := v.syntax.Definition(uri, at); len(defs) > 0 {
			if len(defs) != 1 {
				return empty, false
			}
			def := defs[0]
			switch {
			case q.Method == "textDocument/references" && lang == "typescript" && def.URI == uri:
				// A locally declared namespace function may have external
				// callers that the lexical scope alone cannot enumerate.
				namespaceCandidate = true
				at = def.Range.Start
				q.At = tsbridge.Position(at)
			case q.Method == "textDocument/definition":
				if result, ok := v.tsDisplayDefinition(path, at, def); ok {
					return result, true
				}
				// A lexical lookup points at the implementation. An overloaded
				// call should select the signature for these arguments.
				if _, overloaded := v.syntax.TSFunction(def); !overloaded {
					q.MergedDeclaration, q.CallableBinding = v.syntax.TSDefinitionCheck(def)
					if !q.MergedDeclaration && !q.CallableBinding {
						return empty, false
					}
				}
			default:
				return empty, false
			}
		} else if v.syntax.ConflictingECMAImport(uri, at) {
			// The compiler can recover a conflicting export * by picking
			// the first declaration. Its source order does not resolve it.
			return empty, false
		}
	}
	text := string(v.read(path))
	offset, ok := protocol.Offset(text, at)
	if !ok || namespaceCandidate && !tsbridge.NamespaceFunctionAt(path, text, offset) {
		return empty, false
	}
	left := strings.TrimRightFunc(text[:offset], tsIdentifierPart)
	previous := strings.TrimRightFunc(left, unicode.IsSpace)
	access := strings.HasSuffix(previous, ".")
	// In @param {NS.Item}, the cursor may be on the namespace itself.
	// Only ask the checker for a known local import at that position.
	if !access && q.JavaScript && q.Method == "textDocument/definition" && strings.HasSuffix(previous, "{") &&
		strings.HasPrefix(strings.TrimLeftFunc(text[offset:], tsIdentifierPart), ".") && v.syntax.ECMAImportAt(path, at) != "" {
		access = true
	}
	if q.CallableBinding {
		// Keep ordinary variable reads, type annotations and reassignment
		// on the index. The compiler verifies the actual call or new node.
		right := strings.TrimLeftFunc(strings.TrimLeftFunc(text[offset:], tsIdentifierPart), unicode.IsSpace)
		if !strings.HasSuffix(previous, "new") && !strings.HasPrefix(right, "?.(") &&
			!strings.HasPrefix(right, "(") && !strings.HasPrefix(right, "<") {
			return empty, false
		}
	} else if !access && !implementation && !typed && !q.MergedDeclaration && !possibleMember(previous, text[len(left):], q.Method) {
		if q.Method != "textDocument/definition" || lang != "typescript" || !tsbridge.MayMergeAt(path, text, offset) {
			return empty, false
		}
		q.MergedDeclaration = true
	}
	q.Offset = offset
	if q.Method == "textDocument/completion" {
		q.Prefix = text[len(left):offset]
		q.Contextual = !access
	}
	name := filepath.ToSlash(path)
	if q.Method == "textDocument/completion" {
		if hit := v.manifest.recentCompletion(v, name, offset, text, q.JavaScript); hit != nil {
			return tsbridge.MemberResult{Items: hit.ranked(q.Prefix)}, true
		}
	}
	in, _ := v.tsInput(path, q.JavaScript, text)
	if in == nil {
		return empty, false
	}
	if q.Method == "textDocument/definition" && v.isOpen != nil && v.isOpen(path) {
		if hit, found := v.manifest.tsEditor.definition(v, in, name, q.At); found {
			return hit, true
		}
	}
	if q.Method == "textDocument/references" {
		c := v.cachedTSReferences(func(c *tsReferenceCache) bool {
			return c.active == name && c.at == q.At && c.valid(v, in, c.target, q.IncludeDeclaration)
		})
		if c != nil {
			sites := mergeTSSites(append(slices.Clone(c.sites), c.primary...))
			sites = v.tsProjectReferences(in, sites)
			return tsbridge.MemberResult{ReferenceTarget: c.target, Sites: sites}, len(sites) > 0 && in.ctx.Err() == nil
		}
	}
	if q.Method == "textDocument/definition" && !q.JavaScript && v.manifest.tsProject == nil &&
		v.projectReader != nil && in.config != "" && len(v.manifest.files) >= tsProjectMinCallers && v.isOpen != nil && v.isOpen(path) {
		if v.manifest.tsDemand.ready(in.config) {
			v.tsParseCache(path, in)
			v.buildTSProject(in, "")
		}
		defer v.recordTSDefinition(in)
	}
	// A rejected build can invalidate already loaded receiver inputs.
	// Recreate the graph once with only the bounded reader. This disables
	// both early and late project admission on the retry.
	retryBounded := func() (tsbridge.MemberResult, bool) {
		bounded := *v
		bounded.projectReader = nil
		return bounded.tsMember(uri, original)
	}
	var admissionWord string
	if v.manifest.tsProject != nil {
		if result, found := v.hotTSNavigation(in, name, q); found {
			return result, true
		}
	} else if access && !q.JavaScript && q.Method == "textDocument/references" {
		admissionWord = v.tsAccessAdmission(in, path, text, offset)
		if admissionWord != "" {
			if p := v.buildTSProject(in, admissionWord); p != nil {
				if result, found := v.navigateTSProject(p, in, name, q); found {
					return result, true
				}
			}
		}
	}
	if in.staleProject && v.projectReader != nil && q.Method == "textDocument/references" && in.ctx.Err() == nil {
		return retryBounded()
	}
	reverse := q.Method == "textDocument/references" || implementation
	navigation := q.Method == "textDocument/definition" || typed || reverse
	// From a declaration the needed receiver types belong to its callers.
	// Don't spend their budget on the declaration's outbound imports.
	forward := !reverse || access
	if navigation && len(v.manifest.files) >= tsFileLimit {
		// A direct call or constructor can depend on an imported value,
		// even though there is no property receiver at the query site.
		if implementation && !access {
			forward = tsbridge.DirectCall(path, text, offset, true)
		}
		if forward {
			v.preferTSImports(path, in, text[:offset])
		}
	}
	roots := []string{name}
	if reverse || q.Method == "textDocument/rename" {
		roots = v.tsReverseRoots(in, name, text, offset, q.Method == "textDocument/rename")
		if roots == nil {
			return empty, false
		}
	}
	if reverse && in.large && v.betweenBatches != nil {
		v.betweenBatches()
	}
	if q.Method == "textDocument/completion" || navigation {
		q.Cache = v.tsParseCache(path, in)
	}
	result, ok := tsbridge.Members(in.ctx, roots, in.config, in.files, in.read, q)
	if !ok && in.limited && !in.unavailable && access && !q.JavaScript && q.Method == "textDocument/definition" {
		end := len(text) - len(strings.TrimLeftFunc(text[offset:], tsIdentifierPart))
		return v.retryTSDefinition(in, name, text, text[len(left):end], q)
	}
	if reverse && !ok && in.limited && len(roots) > 1 && in.ctx.Err() == nil {
		// A few large sources can exhaust the byte budget before the file
		// limit. Resolve the receiver alone and batch the callers as usual.
		in, _ = v.tsGraph(in, name, text)
		if in == nil {
			return empty, false
		}
		in.large = true
		if forward {
			v.preferTSImports(path, in, text[:offset])
		}
		result, ok = tsbridge.Members(in.ctx, []string{name}, in.config, in.files, in.read, q)
	}
	if in.unavailable || (in.limited && !navigation) || in.ctx.Err() != nil {
		return empty, false
	}
	if reverse && in.large && result.ReferenceTarget.Path != "" {
		q.IncludeDeclaration = q.IncludeDeclaration || result.OmitDeclaration.Path != ""
		result.Sites = v.tsReferenceBatches(in, name, q, result, admissionWord)
		if in.staleProject && v.projectReader != nil && in.ctx.Err() == nil {
			return retryBounded()
		}
		ok = len(result.Sites) > 0
	}
	if !ok || in.ctx.Err() != nil {
		return empty, false
	}
	if reverse {
		if selected := result.OmitDeclaration; selected.Path != "" {
			result.Sites = slices.DeleteFunc(result.Sites, func(site tsbridge.Site) bool { return site == selected })
		}
		result.Sites = v.tsProjectReferences(in, result.Sites)
	}
	if q.Method == "textDocument/completion" {
		v.manifest.storeCompletion(rememberTSCompletion(in, name, offset, result), q.Cache != nil)
	} else if q.Method == "textDocument/definition" && q.Cache != nil {
		v.manifest.tsEditor.storeDefinition(in, name, q.At, result)
	}
	return result, true
}

func (v *typeView) tsDisplayDefinition(path string, at protocol.Position, def protocol.Location) (tsbridge.MemberResult, bool) {
	if def.Range == (protocol.Range{}) {
		if span, ok := v.syntax.ECMANamespaceAlias(path, at); ok {
			site := tsbridge.Site{Path: filepath.ToSlash(path), Range: tsbridge.Range{
				Start: tsbridge.Position(span.Start), End: tsbridge.Position(span.End),
			}}
			return tsbridge.MemberResult{Sites: []tsbridge.Site{site}}, true
		}
	}
	statement, arrow, ok := v.syntax.ECMADefaultRanges(def)
	if !ok {
		statement, ok = v.syntax.CommonJSPropertyRange(path, at, def)
		if !ok {
			return tsbridge.MemberResult{}, false
		}
	}
	if arrow != (protocol.Range{}) {
		text := string(v.read(path))
		if offset, valid := protocol.Offset(text, at); valid && tsbridge.DirectCall(path, text, offset, false) {
			statement = arrow
		}
	}
	site := tsbridge.Site{Path: filepath.ToSlash(filePath(def.URI)), Range: tsbridge.Range{
		Start: tsbridge.Position(statement.Start), End: tsbridge.Position(statement.End),
	}}
	return tsbridge.MemberResult{Sites: []tsbridge.Site{site}}, true
}

// Share one bounded parse cache across interactive queries in this session.
func (v *typeView) tsParseCache(path string, in *tsInput) *tsbridge.CompletionCache {
	if v.isOpen == nil || !v.isOpen(path) {
		return nil
	}
	if e := v.manifest.tsEditor; e == nil || e.files != in.files {
		v.manifest.releaseTSProject()
		v.manifest.tsEditor = &tsEditor{root: in.root, roots: slices.Clone(v.roots), configs: in.configs, files: in.files}
	}
	return &v.manifest.tsEditor.cache
}

func tsIdentifierPart(r rune) bool {
	return r == '_' || r == '$' || unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r)
}

func possibleMember(left, rest, method string) bool {
	if method == "textDocument/completion" {
		// The compiler distinguishes object literals, binding patterns and
		// import clauses from ordinary code blocks and argument lists.
		return strings.HasSuffix(left, "{") || strings.HasSuffix(left, ",")
	}
	// Include generic methods and fields with an initializer, type or
	// definite assignment assertion. The checker decides the node kind.
	tail := strings.TrimLeftFunc(rest, tsIdentifierPart)
	if method == "textDocument/definition" {
		if rest[:len(rest)-len(tail)] == "super" {
			return true
		}
		// Only the checker can validate that this is a real JSDoc name.
		for _, tag := range []string{"@see", "{@link", "{@linkcode", "{@linkplain"} {
			if strings.HasSuffix(left, tag) {
				return true
			}
		}
	}
	right := strings.TrimLeftFunc(tail, unicode.IsSpace)
	return len(right) > 0 && strings.ContainsRune(":(?<=!", rune(right[0]))
}

func (s *session) tsMemberQuery(method, uri string, p params, navigation *lexical.Index) (any, bool) {
	declaration := method == "textDocument/declaration"
	switch method {
	case "textDocument/declaration":
		method = "textDocument/definition"
	case "textDocument/definition", "textDocument/references", "textDocument/completion", "textDocument/typeDefinition", "textDocument/implementation":
	default:
		return nil, false
	}
	v := s.typeView()
	v.syntax = navigation
	r, ok := v.tsMember(uri, tsbridge.MemberQuery{Method: method, At: tsbridge.Position(p.Position), IncludeDeclaration: p.Context.IncludeDeclaration})
	if !ok {
		if declaration {
			return s.syntax.Definition(uri, p.Position), true
		}
		if method == "textDocument/typeDefinition" || method == "textDocument/implementation" {
			return []protocol.Location{}, true
		}
		return nil, false
	}
	switch method {
	case "textDocument/completion":
		items := make([]protocol.Completion, 0, len(r.Items))
		for i, item := range r.Items {
			// Preserve the compiler bridge's prefix-first ranking when the
			// client sorts by sortText. The result is capped at 256 entries.
			items = append(items, protocol.Completion{Label: item.Label, Kind: item.Kind, SortText: strconv.Itoa(1000 + i)})
		}
		return items, true
	}
	return tsSites(r), true
}

const tsImportHintLimit = tsFileLimit * 3 / 4

// Read the closest edges first, before a deep side import can exhaust the
// compiler budget. Only the compiler resolves names. A matching import hint
// merely reserves a slot for an input from the same workspace revision.
func (v *typeView) preferTSImports(path string, in *tsInput, before string) {
	fields := tsRecentProperties(before)
	// Follow imports of modules that mention nearby property names first.
	// Ignore a term common to many dependencies. Limit speculative reads to
	// leave room for tsconfig, ambient declarations, and module resolution.
	queue := v.syntax.Dependencies(path, v.manifest.known)
	var deferred []string
	for len(queue) > 0 && len(in.loaded) < tsImportHintLimit {
		type mention struct {
			files   int
			imports []string
		}
		mentions := make([]mention, len(fields))
		for _, dep := range queue {
			name := filepath.ToSlash(dep)
			if _, seen := in.loaded[name]; seen {
				continue
			}
			if in.ctx.Err() != nil || len(in.loaded) >= tsImportHintLimit {
				return
			}
			src, ok := in.read(name)
			if !ok {
				continue
			}
			more, _ := v.syntax.ECMAImportHints(dep, []byte(src))
			if len(more) == 0 {
				continue
			}
			deferred = append(deferred, more...)
			for i, word := range fields {
				m := &mentions[i]
				if m.files < 3 && strings.Contains(src, word) {
					m.files++
					if m.files <= 2 {
						m.imports = append(m.imports, more...)
					}
				}
			}
		}
		queue = nil
		for _, m := range mentions {
			if m.files <= 2 {
				queue = append(queue, m.imports...)
			}
		}
		if len(queue) == 0 {
			queue, deferred = deferred, nil
		}
	}
}

func tsRecentProperties(text string) []string {
	text = text[max(len(text)-1024, 0):]
	var words []string
	for len(words) < 8 {
		dot := strings.LastIndexByte(text, '.')
		if dot < 0 {
			break
		}
		rest := text[dot+1:]
		word := rest[:len(rest)-len(strings.TrimLeftFunc(rest, tsIdentifierPart))]
		if len(word) >= 4 && !slices.Contains(words, word) {
			words = append(words, word)
		}
		text = text[:dot]
	}
	return words
}

// The lexical index intentionally excludes comments. Supplement navigation
// only, leaving rename and edits on their own verified path.
func (s *session) addLocalDocReferences(index *lexical.Index, uri string, at protocol.Position, refs []protocol.Location) []protocol.Location {
	defs := index.Definition(uri, at)
	if len(defs) != 1 {
		return refs
	}
	def := defs[0]
	path := filePath(def.URI)
	if sourceLanguage(path) != "typescript" || !s.accepts(path) || !s.inScope(path) || !s.manifest.known(path) {
		return refs
	}
	text := string(s.typeView().read(path))
	if !strings.Contains(text, "@link") && !strings.Contains(text, "@see") {
		return refs
	}
	start, ok := protocol.Offset(text, def.Range.Start)
	end, valid := protocol.Offset(text, def.Range.End)
	if !ok || !valid {
		return refs
	}
	ctx := s.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	docs := tsbridge.LocalDocReferences(ctx, filepath.ToSlash(path), text, start, end)
	if len(docs) == 0 {
		return refs
	}
	for _, site := range docs {
		refs = append(refs, protocol.Location{URI: def.URI, Range: tsRange(site.Range)})
	}
	slices.SortFunc(refs, func(a, b protocol.Location) int {
		if d := strings.Compare(a.URI, b.URI); d != 0 {
			return d
		}
		return protocol.Compare(a.Range.Start, b.Range.Start)
	})
	return slices.Compact(refs)
}
