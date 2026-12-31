package server

import (
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	tsbridge "github.com/microsoft/typescript-go/one-lsp-bridge"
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
	path := filePath(uri)
	lang := sourceLanguage(path)
	q.JavaScript = lang == "javascript" && q.Method == "textDocument/completion"
	if !v.manifest.known(path) || lang != "typescript" && !q.JavaScript {
		return empty, false
	}
	at := protocol.Position(q.At)
	if q.Method != "textDocument/completion" {
		if defs := v.syntax.Definition(uri, at); len(defs) > 0 {
			// A lexical lookup points at the implementation. An overloaded
			// call should instead select the signature for these arguments.
			if q.Method != "textDocument/definition" || len(defs) != 1 {
				return empty, false
			}
			if _, overloaded := v.syntax.TSFunction(defs[0]); !overloaded {
				return empty, false
			}
		}
	}
	text := string(v.read(path))
	offset, ok := protocol.Offset(text, at)
	if !ok || !possibleMember(text, offset, q.Method == "textDocument/completion") {
		return empty, false
	}
	q.Offset = offset
	if q.Method == "textDocument/completion" {
		left := strings.TrimRightFunc(text[:offset], tsIdentifierPart)
		q.Prefix = text[len(left):offset]
		q.Contextual = !strings.HasSuffix(strings.TrimRightFunc(left, unicode.IsSpace), ".")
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
	navigation := q.Method == "textDocument/definition" || q.Method == "textDocument/references"
	if navigation && len(v.manifest.files) >= tsFileLimit {
		v.preferTSImports(path, in, text[:offset])
	}
	roots := []string{name}
	if q.Method == "textDocument/references" || q.NewName != "" {
		roots = in.tsReverseRoots(name, text, offset, q.NewName != "")
		if roots == nil {
			return empty, false
		}
	}
	if q.Method == "textDocument/completion" || navigation {
		q.Cache = v.tsParseCache(path, in)
	}
	result, ok := tsbridge.Members(in.ctx, roots, in.config, in.files, in.read, q)
	if !ok || in.unavailable || (in.limited && !navigation) || in.ctx.Err() != nil {
		return empty, false
	}
	if q.Method == "textDocument/completion" {
		v.manifest.storeCompletion(rememberTSCompletion(in, name, offset, result), q.Cache != nil)
	}
	return result, true
}

// Share one bounded parse cache across interactive queries in this session.
func (v *typeView) tsParseCache(path string, in *tsInput) *tsbridge.CompletionCache {
	if v.isOpen == nil || !v.isOpen(path) {
		return nil
	}
	if e := v.manifest.tsEditor; e == nil || e.files != in.files {
		v.manifest.tsEditor = &tsEditor{root: in.root, roots: slices.Clone(v.roots), configs: in.configs, files: in.files}
	}
	return &v.manifest.tsEditor.cache
}

func tsIdentifierPart(r rune) bool {
	return r == '_' || r == '$' || unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r)
}

func possibleMember(text string, offset int, completion bool) bool {
	left := strings.TrimRightFunc(strings.TrimRightFunc(text[:offset], tsIdentifierPart), unicode.IsSpace)
	if strings.HasSuffix(left, ".") {
		return true
	}
	if completion {
		// The compiler distinguishes object literals, binding patterns and
		// import clauses from ordinary code blocks and argument lists.
		return strings.HasSuffix(left, "{") || strings.HasSuffix(left, ",")
	}
	// Include property and method declarations. The compiler makes the final
	// decision after this inexpensive prefilter.
	right := strings.TrimLeftFunc(strings.TrimLeftFunc(text[offset:], tsIdentifierPart), unicode.IsSpace)
	return len(right) > 0 && strings.ContainsRune(":(?", rune(right[0]))
}

func (s *session) tsMemberQuery(method, uri string, p params) (any, bool) {
	switch method {
	case "textDocument/definition", "textDocument/references", "textDocument/completion":
	default:
		return nil, false
	}
	v := s.typeView()
	r, ok := v.tsMember(uri, tsbridge.MemberQuery{Method: method, At: tsbridge.Position(p.Position), IncludeDeclaration: p.Context.IncludeDeclaration})
	if !ok {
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

// Read the closest edges first, before a deep side import can exhaust the
// compiler budget. Only the compiler resolves names. A matching import hint
// merely reserves a slot for an input from the same workspace revision.
func (v *typeView) preferTSImports(path string, in *tsInput, before string) {
	const limit = tsFileLimit * 3 / 4
	fields := tsRecentProperties(before)
	// Follow imports of modules that mention nearby property names first.
	// Ignore a term common to many dependencies. Limit speculative reads to
	// leave room for tsconfig, ambient declarations, and module resolution.
	queue := v.syntax.Dependencies(path, v.manifest.known)
	var deferred []string
	for len(queue) > 0 && len(in.loaded) < limit {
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
			if in.ctx.Err() != nil || len(in.loaded) >= limit {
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

// Never turn partial reference coverage into edits. For read-only member
// searches above the reverse graph limit, ask the checker about the forward
// graph and nearby callers rather than treating a spelling as a binding.
func (in *tsInput) tsReverseRoots(name, text string, offset int, edit bool) []string {
	roots := []string{name}
	for other := range in.files.Paths() {
		if other == name || tsConfig(other) {
			continue
		}
		if len(roots) == tsFileLimit {
			if edit {
				return nil
			}
			return in.nearbyTSRoots(name, text, offset)
		}
		roots = append(roots, other)
	}
	slices.Sort(roots[1:])
	return roots
}

func (in *tsInput) nearbyTSRoots(name, text string, offset int) []string {
	// Keep at least a quarter of the file budget for resolving dependencies.
	roots := []string{name}
	start := len(strings.TrimRightFunc(text[:offset], tsIdentifierPart))
	end := len(text) - len(strings.TrimLeftFunc(text[offset:], tsIdentifierPart))
	if start == end {
		return roots
	}
	word := text[start:end]
	var adjacent []string
	dir := path.Dir(name)
	for other := range in.files.Paths() {
		if other != name && path.Dir(other) == dir && !tsConfig(other) {
			adjacent = append(adjacent, other)
		}
	}
	slices.Sort(adjacent)
	for _, other := range adjacent {
		if len(in.loaded) >= tsFileLimit*7/8 || in.ctx.Err() != nil {
			break
		}
		if src, ok := in.read(other); ok && strings.Contains(src, word) {
			roots = append(roots, other)
		}
	}
	return roots
}
