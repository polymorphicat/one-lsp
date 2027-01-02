// Package lexical indexes source declarations and static import edges. Its only
// inputs are supplied by the session. Imports never access the filesystem.
package lexical

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	tsbridge "github.com/microsoft/typescript-go/one-lsp-bridge"
	"github.com/polymorphicat/one-lsp/internal/footprint"
	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
	ts "github.com/tree-sitter/go-tree-sitter"
)

type Index struct {
	native        *nativeFlags
	compilations  map[string]*compilationDatabase
	guard         *renameGuard
	manifestKnown func(string) bool
	includePaths  map[string][]string
	crates        map[string]map[string]string
	dartPackages  map[string]map[string]string
	files         map[string]*file
	roots         []string
	scriptRoots   bool
	usage         map[string]footprint.Usage
	qualified     map[string][]*file
}

func New(roots ...string) *Index {
	return &Index{files: map[string]*file{}, roots: roots, usage: map[string]footprint.Usage{}, qualified: map[string][]*file{}}
}
func (idx *Index) AddRoot(root string) {
	if !slices.Contains(idx.roots, root) {
		idx.roots = append(idx.roots, root)
		idx.includePaths = nil
	}
}
func (idx *Index) Remove(uri string) {
	path := protocol.FilePath(uri)
	if filepath.Base(path) == "CMakeLists.txt" {
		idx.includePaths = nil
	} else {
		delete(idx.includePaths, filepath.Dir(path))
	}
	if f := idx.files[path]; f != nil {
		u := idx.usage[f.lang]
		u.Files--
		u.Bytes -= f.bytes
		idx.usage[f.lang] = u
		for key := range f.namespaceKeys() {
			idx.qualified[key] = slices.DeleteFunc(idx.qualified[key], func(candidate *file) bool { return candidate == f })
			if len(idx.qualified[key]) == 0 {
				delete(idx.qualified, key)
			}
		}
		delete(idx.files, path)
	}
}

func (idx *Index) Usage(lang string) footprint.Usage {
	if idx == nil {
		return footprint.Usage{}
	}
	return idx.usage[lang]
}

func (idx *Index) install(uri string, f *file) {
	path := protocol.FilePath(uri)
	f.uri, f.dir, f.lang = uri, filepath.Dir(path), Language(path)
	f.bytes = footprint.Size[file]() + footprint.Size[string]() + footprint.Size[*file]() + uint64(len(path)+len(uri))
	f.bytes += footprint.Strings(f.spaces) + footprint.Strings(f.imports) + footprint.Entries(f.exports)
	f.bytes += footprint.Strings(f.includeDirs)
	if f.ecma != nil {
		f.bytes += footprint.Size[ecmaExports]() + footprint.Strings(f.ecma.stars)
		f.bytes += footprint.Slice(f.ecma.keys) + footprint.Entries(f.ecma.properties)
		for name := range f.ecma.properties {
			f.bytes += uint64(len(name))
		}
	}
	if f.c != nil {
		f.bytes += f.c.size()
	}
	if f.cs != nil {
		f.bytes += f.cs.size()
	}
	if f.py != nil {
		f.bytes += f.py.size()
	}
	if f.dart != nil {
		f.bytes += f.dart.size()
	}
	if f.php != nil {
		f.bytes += f.php.size()
	}
	if f.zig != nil {
		f.bytes += f.zig.size()
	}
	if f.lua != nil {
		f.bytes += f.lua.size()
	}
	f.bytes += footprint.Slice([]protocol.Diagnostic(f.problems))
	if f.nativeDirectives != nil {
		f.bytes += f.nativeDirectives.size()
	}
	f.bytes += footprint.Slice(f.refs) + symbolBytes(f.outline) + footprint.Slice(f.members)
	// Rebuild on both parses and SQLite hits before sharing the immutable file.
	// Other providers may synthesize names from additional tables at query time.
	if len(f.members) != 0 && f.py == nil && f.lua == nil {
		f.search = new(protocol.SymbolFilter)
		f.bytes += footprint.Size[protocol.SymbolFilter]()
		for _, item := range f.outline {
			f.search.Add(item.name)
		}
	}
	for _, group := range f.members {
		f.bytes += uint64(len(group.container)) + symbolBytes(group.items)
		if f.search != nil {
			for _, item := range group.items {
				f.search.Add(item.name)
			}
		}
	}
	for key := range f.namespaceKeys() {
		f.bytes += footprint.Size[*file]() + footprint.Size[[]*file]() + footprint.Size[string]()
		if f.lang == "julia" {
			f.bytes += uint64(len(key)) // session-local, absolute include key
		}
	}
	for name, b := range f.exports {
		f.bytes += uint64(len(name) + len(b.module) + len(b.name))
	}
	for _, r := range f.refs {
		f.bytes += uint64(len(r.target.module) + len(r.target.name))
		if f.py != nil && r.target.module != "" {
			f.py.noteExternal(r.target.name)
		}
	}
	idx.Attach(DiskFile{f})
}

// DiskFile holds an immutable, path-bound scan. Cross-file resolution always
// uses the attaching session's own index, including its unsaved edits.
type DiskFile struct{ f *file }

func (d DiskFile) EstimatedBytes() uint64 {
	if d.f == nil {
		return 0
	}
	return d.f.bytes
}

func (idx *Index) DiskFile(uri string) DiskFile { return DiskFile{idx.files[protocol.FilePath(uri)]} }
func (idx *Index) Attach(src DiskFile) {
	idx.Remove(src.f.uri)
	idx.files[protocol.FilePath(src.f.uri)] = src.f
	f := src.f
	u := idx.usage[f.lang]
	u.Files++
	u.Bytes += f.bytes
	idx.usage[f.lang] = u
	for key := range f.namespaceKeys() {
		idx.qualified[key] = append(idx.qualified[key], f)
	}
}

func (idx *Index) Partial(uri string) bool {
	f := idx.files[protocol.FilePath(uri)]
	return f != nil && f.partial
}

type binding struct {
	span         protocol.Range
	module, name string
}
type scope struct {
	template bool
	parent   *scope
	names    map[string]binding
}

func (s *scope) lookup(name string) (binding, bool) {
	for ; s != nil; s = s.parent {
		if b, ok := s.names[name]; ok {
			return b, true
		}
		// PHP function variables never implicitly capture script globals.
		if strings.HasPrefix(name, "$") {
			if _, function := s.names[phpNamespace]; function {
				break
			}
		}
	}
	return binding{}, false
}

type use struct {
	span         protocol.Range
	scope        *scope
	name, member string
}
type ref struct {
	span   protocol.Range
	target binding
}
type symbol struct {
	name string
	kind int
	span protocol.Range
}
type file struct {
	lua         *luaFile
	zig         *zigFile
	c           *cFile
	cs          *csFile
	py          *pyFile
	php         *phpFile
	dart        *dartFile
	ecma        *ecmaExports
	includeDirs []string
	*nativeDirectives
	problems       syntax.Problems
	partial        bool
	bytes          uint64
	uri, dir, lang string
	spaces         []string
	exports        map[string]binding
	refs           []ref
	imports        []string
	outline        []symbol
	members        []memberGroup
	search         *protocol.SymbolFilter
}
type builder struct {
	luaQuery    *luaCompletion
	phpQuery    *phpRequest
	pyCursor    *protocol.Position
	pyFlow      *pyFlow
	pyReturn    pyHint
	pyExits     int
	pyPaths     map[protocol.Range]pyPath
	pyLate      map[protocol.Range]*scope
	cReceivers  map[protocol.Range]string
	unknownC    bool
	guard       *renameGuard
	cmakeTarget string
	targetDirs  []string
	calls       []rustCall
	generators  map[protocol.Range]int
	*file
	top  *scope
	uses []use
	src  []byte
	// Extra UTF-8 bytes that do not contribute to UTF-16 columns.
	extra []int
}

func (idx *Index) Update(uri string, src []byte) error {
	return ScriptIndex{Index: idx}.Update(uri, src)
}

// ScriptIndex makes a completed program available for one file update.
// Only compact bindings reach the underlying index or the shared disk scan.
type ScriptIndex struct {
	*Index
	Project *tsbridge.ReferenceProject
}

func (idx ScriptIndex) Update(uri string, src []byte) error {
	b, err := idx.scanSource(protocol.FilePath(uri), src)
	if err != nil {
		return err
	}
	idx.finish(uri, b)
	return nil
}

// Keep transient scopes separate from the compact, shareable file index.
func (idx ScriptIndex) scanSource(path string, src []byte) (*builder, error) {
	if Family(path) == "ecma" {
		if b := idx.scanECMA(path, src); b != nil {
			return b, nil
		}
	}
	return idx.scanTree(path, src)
}

func (idx *Index) scanTree(path string, src []byte) (*builder, error) {
	return idx.scanTreeAt(path, src, nil)
}

func (idx *Index) scanTreeAt(path string, src []byte, cursor *protocol.Position) (*builder, error) {
	lang := Grammar(path)
	if lang == nil {
		return nil, fmt.Errorf("unsupported language: %s", path)
	}
	p := ts.NewParser()
	defer p.Close()
	if err := p.SetLanguage(lang); err != nil {
		return nil, err
	}
	var tree *ts.Tree
	active := src
	if lang := Language(path); lang == "shellscript" {
		tree = syntax.ParseShell(p, src)
	} else if lang == "csharp" {
		tree = parseCSharp(p, src)
	} else {
		tree, active = idx.parseTree(p, src, lang, path)
	}
	if tree == nil {
		return nil, fmt.Errorf("could not parse %s", path)
	}
	if filepath.Ext(path) == ".h" {
		tree = parseHeader(p, tree, active)
	}
	defer tree.Close()
	f := &file{lang: Language(path), partial: tree.RootNode().HasError(), exports: map[string]binding{}}
	if f.partial && f.lang == "powershell" && powerShellTriviaOnly(active) {
		f.partial = false
	}
	b := builder{pyCursor: cursor, file: f, top: &scope{}, src: active, guard: idx.guard}
	if f.lang == "c" {
		b.c = &cFile{heads: map[string]cHead{}}
	}
	if f.lang == "lua" && cursor != nil {
		b.luaQuery = &luaCompletion{at: *cursor}
	}
	if f.lang == "php" && cursor != nil {
		b.phpQuery = &phpRequest{at: *cursor}
	}
	for i := 0; i < len(src); {
		r, n := utf8.DecodeRune(src[i:])
		for j := utf16.RuneLen(r); j < n; j++ {
			b.extra = append(b.extra, i+j)
		}
		i += n
	}
	if f.lang == "cpp" || f.lang == "c" {
		b.nativeDirectives = &nativeDirectives{}
		if repaired := b.nativeUses(tree.RootNode()); repaired != nil && p.SetLanguage(lang) == nil {
			if retry := retryNativeTree(p, tree, repaired); retry != nil {
				defer retry.Close()
				tree = retry
				f.partial = tree.RootNode().HasError()
			} else {
				b.uses = nil
				b.refs = nil
			}
		}
	}
	if f.partial {
		f.problems = syntax.Collect(tree.RootNode(), b.span)
	}
	b.scan(tree.RootNode(), path)
	return &b, nil
}

// These scanners bind reads in source order. Their recorded uses only
// serve completion. Binding them again could see a later declaration.
func (f *file) boundDuringScan() bool {
	switch f.lang {
	case "shellscript", "ruby", "r", "powershell", "perl", "julia":
		return true
	}
	return f.nativeDirectives != nil
}

func (idx *Index) finish(uri string, b *builder) {
	f := b.file
	// Resolve lexical scopes once after all declarations are known. Retain
	// relative imports as names so changing another file needs no reparse.
	for name, target := range f.exports {
		if target.module == "" && target.name != "" {
			if local, ok := b.top.lookup(target.name); ok {
				f.exports[name] = local
			} else {
				delete(f.exports, name)
			}
		}
	}
	if f.boundDuringScan() {
		b.uses = nil
	}
	for _, u := range b.uses {
		target, ok := b.bind(u)
		if !ok {
			continue
		}
		f.refs = append(f.refs, ref{u.span, target})
	}
	if f.py != nil {
		f.py.paths = b.pyPaths
	}
	idx.install(uri, f)
}

func (b *builder) text(n *ts.Node) string {
	if n == nil {
		return ""
	}
	return n.Utf8Text(b.src)
}
func (b *builder) point(pt ts.Point, offset uint) protocol.Position {
	extra := sort.SearchInts(b.extra, int(offset)) - sort.SearchInts(b.extra, int(offset-pt.Column))
	return protocol.Position{Line: uint32(pt.Row), Character: uint32(int(pt.Column) - extra)}
}
func (b *builder) span(n *ts.Node) protocol.Range {
	return protocol.Range{Start: b.point(n.StartPosition(), n.StartByte()), End: b.point(n.EndPosition(), n.EndByte())}
}
func (b *builder) use(n *ts.Node, s *scope, name, member string) {
	if n != nil && !n.IsMissing() {
		b.recordUse(use{b.span(n), s, name, member})
	}
}

// Keep the scopes for completion. C and C++ bind as we walk: a later declaration
// cannot shadow a use earlier in the block, even within the same statement.
func (b *builder) recordUse(u use) {
	if b.unknownC {
		name := u.name
		if u.member != "" {
			name = u.member
		} else if _, tag, ok := strings.Cut(name, "."); ok {
			name = tag
		} else if i := strings.LastIndex(name, "::"); i >= 0 {
			name = name[i+2:]
		}
		b.pending = append(b.pending, name)
		return
	}
	b.uses = append(b.uses, u)
	if b.nativeDirectives != nil {
		if target, ok := b.bind(u); ok {
			b.refs = append(b.refs, ref{u.span, target})
		}
	}
}
func (idx *Index) FileCount() int {
	if idx == nil {
		return 0
	}
	return len(idx.files)
}

// Keep display-only declarations separate from bindings used for imports,
// references and rename. Each group retains its container name only once.
type memberGroup struct {
	container string
	items     []symbol
}

func (f *file) addMember(container string, item symbol) {
	n := len(f.members)
	if n == 0 || f.members[n-1].container != container {
		f.members = append(f.members, memberGroup{container: strings.Clone(container)})
	}
	group := &f.members[len(f.members)-1]
	group.items = append(group.items, item)
}

func symbolBytes(items []symbol) uint64 {
	n := footprint.Slice(items)
	for _, item := range items {
		n += uint64(len(item.name))
	}
	return n
}

func (idx *Index) Symbols(uri, query string) []protocol.SymbolInfo {
	out := []protocol.SymbolInfo{}
	query = strings.ToLower(query)
	add := func(f *file) {
		if !f.search.MayContain(query) {
			return
		}
		start := len(out)
		emit := func(container string, items []symbol) {
			for _, sym := range items {
				if protocol.ContainsSymbol(sym.name, query) {
					out = append(out, protocol.SymbolInfo{Name: sym.name, Kind: sym.kind, Container: container,
						Location: protocol.Location{URI: f.uri, Range: sym.span}})
				}
			}
		}
		emit("", f.outline)
		afterTop := len(out)
		for _, group := range f.members {
			emit(group.container, group.items)
		}
		if f.py != nil {
			out = f.appendPythonMembers(out, query)
		}
		if f.lua != nil {
			out = f.appendLuaFields(out, query)
		}
		if uri != "" && len(out) > afterTop {
			slices.SortFunc(out[start:], func(a, b protocol.SymbolInfo) int {
				return protocol.Compare(a.Location.Range.Start, b.Location.Range.Start)
			})
		}
	}
	if uri != "" {
		if f := idx.files[protocol.FilePath(uri)]; f != nil {
			add(f)
		}
		return out
	}
	for _, f := range idx.files {
		add(f)
	}
	slices.SortFunc(out, func(a, b protocol.SymbolInfo) int {
		if n := strings.Compare(a.Location.URI, b.Location.URI); n != 0 {
			return n
		}
		return protocol.Compare(a.Location.Range.Start, b.Location.Range.Start)
	})
	return out
}

// Dependencies includes re-exports. Like resolution, it only considers
// candidates supplied by the current revision or workspace.
func (idx *Index) Dependencies(path string, known func(string) bool) []string {
	var paths []string
	if f := idx.files[path]; f != nil {
		for _, spec := range f.imports {
			if dep := idx.modulePath(f, spec, known); dep != "" {
				paths = append(paths, dep)
			}
		}
	}
	return paths
}

// LookupScope describes the files a single definition query can need.
// A local lookup must not mark all future queries in this file as prepared.
type LookupScope int

const (
	Local LookupScope = iota
	Imports
	Namespace
)

func (f *file) refAt(at protocol.Position) (ref, bool) {
	if f != nil {
		for _, r := range f.refs {
			if r.span.Contains(at) {
				return r, true
			}
		}
	}
	return ref{}, false
}

func (idx *Index) ScopeAt(path string, at protocol.Position) LookupScope {
	f := idx.files[path]
	r, ok := f.refAt(at)
	if ok && f.cppBody(path, r) {
		return Imports
	}
	if !ok || r.target.module == "" {
		return Local
	}
	if r.target.module == qualified || r.target.module == psModuleCommand {
		return Namespace
	}
	return Imports
}

func (idx *Index) Definition(uri string, at protocol.Position) []protocol.Location {
	f := idx.files[protocol.FilePath(uri)]
	if r, ok := f.refAt(at); ok {
		if f.lua != nil && strings.Contains(r.target.name, luaEach) {
			return idx.luaIteration(f, r.target)
		}
		if f.nativeDirectives != nil && r.target.module == included {
			lookup := nativeLookup{Index: idx}
			if hits := lookup.nativeDefinitions(f, f.nativeUse(r)); len(hits) > 0 && f.validCPPCall(r.span.Start, idx.files[protocol.FilePath(hits[0].URI)], hits[0].Range.Start) {
				return hits
			}
			return []protocol.Location{}
		}
		if loc := idx.resolve(f, r); loc.URI != "" && (loc.URI != f.uri || f.validCPPCall(r.span.Start, f, loc.Range.Start)) {
			if f.lua != nil {
				return idx.luaBranchTargets(f, r, loc)
			}
			return []protocol.Location{loc}
		}
	}
	return []protocol.Location{}
}

func (idx *Index) References(ctx context.Context, uri string, at protocol.Position, include bool) []protocol.Location {
	return idx.references(ctx, uri, at, include, false)
}
func (idx *Index) Highlights(ctx context.Context, uri string, at protocol.Position) []protocol.Location {
	return idx.references(ctx, uri, at, true, true)
}
func (idx *Index) references(ctx context.Context, uri string, at protocol.Position, include, local bool) []protocol.Location {
	defs := idx.Definition(uri, at)
	if len(defs) == 1 && !local && Language(protocol.FilePath(uri)) == "python" && idx.PythonFunctionLocal(protocol.FilePath(uri), at) {
		local = true
	}
	if len(defs) == 1 && !local && Language(protocol.FilePath(uri)) == "c" {
		defs = idx.cReferenceGroup(ctx, defs)
	}
	if len(defs) == 1 && Language(protocol.FilePath(uri)) == "csharp" {
		defs, _ = idx.csDispatch(ctx, defs[0])
	}
	if len(defs) == 1 && Language(protocol.FilePath(uri)) == "dart" {
		return idx.dartReferences(ctx, uri, at, defs[0], include, local)
	}
	return idx.referencesTo(ctx, uri, defs, include, local)
}

func (idx *Index) referencesTo(ctx context.Context, uri string, defs []protocol.Location, include, local bool) []protocol.Location {
	out := []protocol.Location{}
	if len(defs) == 0 {
		return out
	}
	related := idx.RelatedFiles(protocol.FilePath(uri))
	dst := idx.files[protocol.FilePath(defs[0].URI)]
	// A namespace lookup must end in the declared identifier, even when
	// the source spells its container through an alias.
	var leaf string
	imported := idx.imported
	if dst != nil && dst.dart != nil {
		imported = cacheDartModules(imported)
		leaf = dst.dart.spelling(defs[0].Range)
	}
	if NeedsNamespace(protocol.FilePath(uri)) || dst != nil && (dst.lang == "lua" || dst.lang == "ruby" || dst.lang == "julia") {
		leaf = idx.LookupName(protocol.FilePath(defs[0].URI), defs[0].Range.Start)
	}
	if dst != nil && dst.lang == "lua" && leaf == "" && defs[0].Range != (protocol.Range{}) {
		// An unexported local has no importers.
		local = true
	}
	// An interface may have many implementations. Test membership once
	// per reference without scanning the entire group for every token.
	var linked map[protocol.Location]bool
	if len(defs) > 1 {
		linked = make(map[protocol.Location]bool, len(defs))
		for _, decl := range defs {
			linked[decl] = true
		}
	}
	contains := func(loc protocol.Location) bool { return loc == defs[0] || linked != nil && linked[loc] }
	lookup := nativeLookup{Index: idx}
	var importNames map[string]bool
	if dst != nil && dst.py != nil {
		importNames = idx.pythonSpellings(defs[0], related)
	} else if dst != nil && len(defs) == 1 && (dst.lang == "typescript" || dst.lang == "javascript") {
		importNames = idx.ecmaSpellings(ctx, dst, defs[0].Range)
	}
	var nativeNames []string
	var psCallers func(string) bool
	for path, f := range idx.files {
		if local && uri != f.uri || !related(path) {
			continue
		}
		// Local bindings in a different file cannot reach a single Python
		// declaration. Keep the defining file and all import aliases.
		if importNames != nil && f.py != nil && f != dst && len(defs) == 1 && !f.py.mayUseAny(importNames) {
			continue
		}
		// Only names exported by the selected header/script could reach it
		// via an include. Avoid walking the include graph for every token.
		var native func(ref) bool
		if f.lang == "c" || f.lang == "cpp" {
			if lookup.edges == nil {
				lookup.edges = make(map[*file][]*file)
				nativeNames = nativeSpellings(dst, defs[0].Range)
			}
			native = lookup.nativeReferences(f, defs, nativeNames)
		}
		resolved := make(map[binding]protocol.Location)
		for i, r := range f.refs {
			if i%128 == 0 && ctx.Err() != nil {
				return nil
			}
			if native != nil {
				if native(r) {
					loc := protocol.Location{URI: f.uri, Range: r.span}
					if include || !contains(loc) {
						out = append(out, loc)
					}
				}
				continue
			}
			if r.target.module == "" && len(defs) == 1 && f.uri != defs[0].URI {
				continue
			}
			if r.target.module == dartName && leaf != "" && dartLeaf(r.target.name) != leaf {
				continue
			}
			if importNames != nil && r.target.module != "" && !importNames[r.target.name] {
				continue
			}
			// These bindings preserve the exported leaf across aliases.
			// Rule out unrelated members before walking their import chains.
			preservesLeaf := r.target.module == qualified || f.lang == "lua" || f.lang == "ruby" ||
				f.lang == "julia" && r.target.module == included
			if leaf != "" && r.target.module != "" && preservesLeaf && lookupName(f.lang, r.target.name) != leaf {
				continue
			}
			if (r.target.module == included || r.target.module == psModuleCommand) && f.lang != "julia" && f.lang != "ruby" {
				if dst == nil {
					continue
				}
				if t, ok := dst.exports[r.target.name]; !ok || t.span != defs[0].Range {
					continue
				}
			}
			target, ok := resolved[r.target]
			if !ok && r.target.module == psModuleCommand {
				if psCallers == nil {
					psCallers = idx.psModuleCallers(dst, r.target.name, defs[0])
				}
				if f != dst && psCallers(path) {
					resolved[r.target] = defs[0]
				} else {
					resolved[r.target] = protocol.Location{}
				}
				target = resolved[r.target]
			} else if !ok {
				target = idx.resolveWith(f, r, imported)
				// Calls with the same spelling can select different C# overloads.
				if r.target.module != "" && f.cs == nil {
					resolved[r.target] = target
				}
			}
			loc := protocol.Location{URI: f.uri, Range: r.span}
			match := contains(target)
			if !match && f.lua != nil && luaImported(r.target) {
				match = contains(idx.luaAlternative(f, r.target, target, imported))
			}
			if match && (include || !contains(loc)) {
				out = append(out, loc)
			}
		}
	}
	sortLocations(out)
	return out
}

func sortLocations(out []protocol.Location) {
	slices.SortFunc(out, func(a, b protocol.Location) int {
		if n := strings.Compare(a.URI, b.URI); n != 0 {
			return n
		}
		return protocol.Compare(a.Range.Start, b.Range.Start)
	})
}

func (idx *Index) Problems(uri string) []protocol.Diagnostic {
	if f := idx.files[protocol.FilePath(uri)]; f != nil {
		return f.problems
	}
	return nil
}
