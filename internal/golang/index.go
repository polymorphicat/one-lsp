// Package golang implements on-demand, in-process Go navigation. Scanning
// collects outlines only. Type checking never invokes go list or runs a tool.
package golang

import (
	"bytes"
	"crypto/sha256"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"hash/fnv"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/rpc"
	"golang.org/x/mod/modfile"
)

const parseMode = parser.SkipObjectResolution | parser.AllErrors
const maxFile = 8 << 20

type imported struct{ path, root string }
type Index struct {
	plans                     workspacePlans
	reverse                   dependentsGraph
	callers                   *functionCallers
	std                       map[string]string
	broken                    map[string][]protocol.Diagnostic
	invalidConfig             map[string]bool
	sourceBytes, checkedBytes uint64
	isolated                  bool
	external                  map[string]imported
	files                     map[string]*source
	dirs                      map[string]map[string]*source
	mods                      map[string]*modfile.File
	works                     map[string]*modfile.WorkFile
	build                     build.Context
	options                   BuildOptions
	cache                     string
	fset                      *token.FileSet
	packages                  map[string]*checked
	importers                 map[string]map[string]struct{}
	loading                   map[string]bool
}
type variant int

const (
	production variant = iota
	internalTest
	externalTest
)

type source struct {
	indexBytes uint64 // immutable after publication, also used by Attach and Remove
	digest     [32]byte
	rpc        *rpc.File
	names      [32]uint64
	path       string
	variant    variant
	overlay    []byte
	imports    []string
	outline    []protocol.CallItem
}

// Toolchain contains only paths from the trusted editor process. A snapshot client can
// start the daemon before an editor with a different PATH connects.
type Toolchain struct {
	Root        string `json:"root"`
	SearchPath  string `json:"searchPath"`
	GoPath      string `json:"goPath"`
	ModuleCache string `json:"moduleCache"`
}

func New() *Index { return NewWithToolchain(Toolchain{}) }

func NewWithToolchain(tc Toolchain) *Index {
	ctx := build.Default
	// Prefer the editor's SDK to the environment inherited by the daemon.
	if filepath.IsAbs(tc.Root) {
		ctx.GOROOT = tc.Root
	} else if root := findRoot(tc.SearchPath); root != "" {
		ctx.GOROOT = root
	} else if root := os.Getenv("GOROOT"); root != "" {
		ctx.GOROOT = root
	} else if ctx.GOROOT == "" {
		ctx.GOROOT = findRoot(os.Getenv("PATH"))
	}
	cache := tc.ModuleCache
	if !filepath.IsAbs(cache) {
		cache = configuredCache(tc.GoPath)
	}
	if cache == "" && ctx.GOPATH != "" {
		cache = filepath.Join(filepath.SplitList(ctx.GOPATH)[0], "pkg", "mod")
	}
	return newIndex(ctx, cache)
}

// An earlier PATH entry can be a shim or an unrelated program named "go".
// Locate actual SDK sources without executing any candidate.
func findRoot(search string) string {
	for _, dir := range filepath.SplitList(search) {
		if !filepath.IsAbs(dir) {
			continue
		}
		bin, err := filepath.EvalSymlinks(filepath.Join(dir, "go"))
		if err != nil {
			continue
		}
		root := filepath.Dir(filepath.Dir(bin))
		if st, err := os.Stat(filepath.Join(root, "src", "runtime", "runtime.go")); err == nil && st.Mode().IsRegular() {
			return root
		}
	}
	return ""
}

// NewSnapshot accepts only supplied source bytes. It never probes PATH,
// GOROOT, the module cache, or a replacement directory on disk.
func NewSnapshot() *Index {
	ctx := build.Default
	ctx.GOROOT, ctx.GOPATH = "", ""
	idx := newIndex(ctx, "")
	idx.isolated = true
	return idx
}

func newIndex(ctx build.Context, cache string) *Index {
	return &Index{broken: map[string][]protocol.Diagnostic{}, invalidConfig: map[string]bool{},
		files: map[string]*source{}, dirs: map[string]map[string]*source{},
		mods: map[string]*modfile.File{}, works: map[string]*modfile.WorkFile{},
		build: ctx, cache: cache, fset: token.NewFileSet(), packages: map[string]*checked{},
		importers: map[string]map[string]struct{}{}, loading: map[string]bool{}, external: map[string]imported{},
	}
}
func (idx *Index) reset() {
	idx.plans = workspacePlans{}
	idx.reverse = dependentsGraph{}
	idx.callers = nil
	idx.external = map[string]imported{}
	idx.packages = map[string]*checked{}
	idx.importers = map[string]map[string]struct{}{}
	idx.checkedBytes = 0
	idx.fset = token.NewFileSet()
}

func (idx *Index) Config(path string, data []byte) {
	dir := filepath.Dir(path)
	delete(idx.invalidConfig, path)
	if filepath.Base(path) == "go.mod" {
		delete(idx.mods, dir)
		if f, err := modfile.ParseLax(path, data, nil); err == nil && f.Module != nil {
			// Parse also records local replace directives.
			if full, err := modfile.Parse(path, data, nil); err == nil {
				f = full
			} else {
				idx.invalidConfig[path] = true
			}
			idx.mods[dir] = f
		} else if data != nil {
			idx.invalidConfig[path] = true
		}
	} else if filepath.Base(path) == "go.work" {
		delete(idx.works, dir)
		if f, err := modfile.ParseWork(path, data, nil); data != nil && err == nil && f != nil {
			idx.works[dir] = f
		} else if data != nil {
			idx.invalidConfig[path] = true
		}
	}
	idx.reset()
}

func (idx *Index) matches(path string, data []byte) bool {
	ctx := idx.build
	if data != nil {
		ctx.OpenFile = func(string) (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(data)), nil }
	}
	ok, _ := ctx.MatchFile(filepath.Dir(path), filepath.Base(path))
	return ok
}
func (idx *Index) Remove(uri string) {
	path := protocol.FilePath(uri)
	delete(idx.broken, path)
	if idx.files[path] == nil {
		return
	}
	dir := filepath.Dir(path)
	src := idx.files[path]
	idx.sourceBytes -= src.indexBytes
	delete(idx.files, path)
	delete(idx.dirs[dir], path)
	if len(idx.dirs[dir]) == 0 {
		delete(idx.dirs, dir)
	}
	idx.invalidate(dir, src.variant != production && len(idx.dirs[dir]) != 0)
}

func (idx *Index) FileCount() int { return len(idx.files) }

func (idx *Index) Update(uri string, data []byte, open bool) protocol.ParseState {
	return idx.update(uri, data, open, nil, indexcache.Key{})
}

// UpdateDisk is only for bytes read from a regular workspace file.
func (idx *Index) UpdateDisk(uri string, data []byte, cache *indexcache.Cache, key indexcache.Key) protocol.ParseState {
	return idx.update(uri, data, false, cache, key)
}

func (idx *Index) update(uri string, data []byte, open bool, cache *indexcache.Cache, key indexcache.Key) protocol.ParseState {
	path := protocol.FilePath(uri)
	if path == "" {
		return protocol.Failed
	}
	if idx.isolated && data == nil {
		data = []byte{}
	}
	if !idx.matches(path, data) {
		idx.Remove(uri)
		return protocol.Excluded
	}
	if cache != nil && !idx.isolated {
		if state, ok := idx.restore(uri, path, cache, key, sha256.Sum256(data)); ok {
			return state
		}
	}
	fs := token.NewFileSet()
	mode := parseMode
	if bytes.Contains(data, []byte("one-lsp:")) {
		mode |= parser.ParseComments
	}
	file, parseErr := parser.ParseFile(fs, path, data, mode)
	if file == nil || file.Name.Name == "" {
		idx.Remove(uri)
		fs.Iterate(func(tf *token.File) bool {
			idx.broken[path] = parseProblems(parseErr, tf, columns(data), data)
			return false
		})
		return protocol.Failed
	}
	s := &source{path: path, digest: sha256.Sum256(data)}
	if strings.HasSuffix(path, "_test.go") {
		s.variant = internalTest
		if strings.HasSuffix(file.Name.Name, "_test") {
			s.variant = externalTest
		}
	}
	if open || idx.isolated {
		s.overlay = data
	}
	for _, imp := range file.Imports {
		if p, err := strconv.Unquote(imp.Path.Value); err == nil {
			s.imports = append(s.imports, p)
		}
	}
	tf := fs.File(file.Pos())
	cols := columns(data)
	s.outline = outline(uri, file, tf, cols)
	for _, group := range file.Comments {
		for _, comment := range group.List {
			if note, ok := rpc.Comment(cols.span(tf, comment), comment.Text, data[tf.Offset(comment.End()):]); ok {
				if s.rpc == nil {
					s.rpc = &rpc.File{}
				}
				s.rpc.Notes = append(s.rpc.Notes, note)
			}
		}
	}
	// A small per-file membership filter lets reference lookups skip packages
	// which never mention the name. A hit alone never identifies a symbol.
	ast.Inspect(file, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok && s.rpc != nil {
			if site, ok := rpcSite(call, tf, cols); ok {
				s.rpc.Calls = append(s.rpc.Calls, site)
			}
		}
		if id, ok := n.(*ast.Ident); ok {
			h := identifierHash(id.Name)
			s.names[(h>>6)&31] |= 1 << (h & 63)
			s.names[(h>>38)&31] |= 1 << ((h >> 32) & 63)
		}
		return true
	})

	idx.install(s)
	state := protocol.Parsed
	if parseErr != nil {
		state = protocol.Partial
	}
	if cache != nil {
		idx.Save(uri, state, cache, key)
	}
	return state
}

// The persisted membership filter and later reference queries must use
// the same bits, even after switching processes or machines.
func identifierHash(name string) uint64 {
	h := fnv.New64a()
	h.Write([]byte(name))
	return h.Sum64()
}

func (idx *Index) install(s *source) {
	if s.indexBytes == 0 {
		s.indexBytes = s.estimate()
	}
	path := s.path
	delete(idx.broken, path)
	dir := filepath.Dir(path)
	if idx.dirs[dir] == nil {
		idx.dirs[dir] = map[string]*source{}
	}
	testsOnly := s.variant != production && len(idx.dirs[dir]) != 0
	idx.dirs[dir][path] = s
	if old := idx.files[path]; old != nil {
		idx.sourceBytes -= old.indexBytes
	}
	idx.sourceBytes += s.indexBytes
	idx.files[path] = s
	idx.invalidate(dir, testsOnly)
}

func (s *source) read() []byte {
	if s.overlay != nil {
		return s.overlay
	}
	return readFile(s.path)
}
func readFile(path string) []byte {
	if st, err := os.Lstat(path); err != nil || !st.Mode().IsRegular() || st.Size() > maxFile {
		return nil
	}
	b, _ := os.ReadFile(path)
	return b
}

// Only multi-byte text needs a correction between byte and UTF-16 columns.
type corrections []int

func columns(data []byte) corrections {
	var extra corrections
	for i := 0; i < len(data); {
		r, n := utf8.DecodeRune(data[i:])
		for j := utf16.RuneLen(r); j < n; j++ {
			extra = append(extra, i+j)
		}
		i += n
	}
	return extra
}
func (c corrections) position(f *token.File, p token.Pos) protocol.Position {
	loc := f.PositionFor(p, false) // //line directives must not redirect navigation
	a, _ := slices.BinarySearch(c, loc.Offset)
	b, _ := slices.BinarySearch(c, loc.Offset-loc.Column+1)
	return protocol.Position{Line: uint32(loc.Line - 1), Character: uint32(loc.Column - 1 - a + b)}
}
func (c corrections) span(f *token.File, n ast.Node) protocol.Range {
	return protocol.Range{Start: c.position(f, n.Pos()), End: c.position(f, n.End())}
}
func baseName(x ast.Expr) *ast.Ident {
	switch n := x.(type) {
	case *ast.Ident:
		return n
	case *ast.StarExpr:
		return baseName(n.X)
	case *ast.IndexExpr:
		return baseName(n.X)
	case *ast.IndexListExpr:
		return baseName(n.X)
	case *ast.ParenExpr:
		return baseName(n.X)
	case *ast.SelectorExpr:
		return n.Sel
	}
	return nil
}
func outline(uri string, file *ast.File, tf *token.File, c corrections) []protocol.CallItem {
	var out []protocol.CallItem
	pkg := file.Name.Name
	add := func(name *ast.Ident, kind int, owner string, n ast.Node) {
		if name == nil || name.Name == "_" || !name.Pos().IsValid() {
			return
		}
		out = append(out, protocol.CallItem{Name: name.Name, Kind: kind, Detail: owner, URI: uri, Range: c.span(tf, n), Selection: c.span(tf, name)})
	}
	for _, d := range file.Decls {
		switch n := d.(type) {
		case *ast.FuncDecl:
			if n.Recv != nil && len(n.Recv.List) > 0 {
				if recv := baseName(n.Recv.List[0].Type); recv != nil {
					add(n.Name, 6, pkg+"."+recv.Name, n)
				}
			} else {
				add(n.Name, 12, pkg, n)
			}
		case *ast.GenDecl:
			for _, spec := range n.Specs {
				// Include the keyword for a single declaration. Replacing a
				// grouped spec must leave the enclosing group and siblings intact.
				var extent ast.Node = spec
				if !n.Lparen.IsValid() {
					extent = n
				}
				switch s := spec.(type) {
				case *ast.ValueSpec:
					kind := 13
					if n.Tok == token.CONST {
						kind = 14
					}
					for _, name := range s.Names {
						add(name, kind, pkg, extent)
					}
				case *ast.TypeSpec:
					kind, member := 5, 8
					var fields *ast.FieldList
					switch typ := s.Type.(type) {
					case *ast.StructType:
						kind, fields = 23, typ.Fields
					case *ast.InterfaceType:
						kind, member, fields = 11, 6, typ.Methods
					}
					add(s.Name, kind, pkg, extent)
					if fields != nil {
						for _, field := range fields.List {
							for _, name := range field.Names {
								add(name, member, pkg+"."+s.Name.Name, field)
							}
						}
					}
				}
			}
		}
	}
	return out
}
func (idx *Index) Symbols(uri, query string) []protocol.SymbolInfo {
	out := []protocol.SymbolInfo{}
	query = strings.ToLower(query)
	qualified := strings.Contains(query, ".")
	collect := func(src *source) {
		for _, d := range src.outline {
			hit := protocol.ContainsSymbol(d.Name, query) || protocol.ContainsSymbol(d.Detail, query)
			if !hit && qualified {
				hit = protocol.ContainsSymbol(d.Detail+"."+d.Name, query)
			}
			if hit {
				out = append(out, protocol.SymbolInfo{Name: d.Name, Kind: d.Kind, Container: d.Detail, Location: protocol.Location{URI: d.URI, Range: d.Selection}})
			}
		}
	}
	if uri != "" {
		if src := idx.files[protocol.FilePath(uri)]; src != nil {
			collect(src)
		}
	} else {
		for _, src := range idx.files {
			collect(src)
		}
	}
	slices.SortFunc(out, func(a, b protocol.SymbolInfo) int { return compareLoc(a.Location, b.Location) })
	return out
}
func compareLoc(a, b protocol.Location) int {
	if n := strings.Compare(a.URI, b.URI); n != 0 {
		return n
	}
	return protocol.Compare(a.Range.Start, b.Range.Start)
}
func (idx *Index) Functions(uri string) []protocol.CallItem {
	var out []protocol.CallItem
	if s := idx.files[protocol.FilePath(uri)]; s != nil {
		for _, d := range s.outline {
			if d.Kind == 6 || d.Kind == 12 {
				out = append(out, d)
			}
		}
	}
	return out
}

func (idx *Index) RPCFile(uri string) rpc.File {
	if s := idx.files[protocol.FilePath(uri)]; s != nil && s.rpc != nil {
		f := *s.rpc
		f.Functions = idx.Functions(uri)
		return f
	}
	return rpc.File{}
}

// DiskFile contains only the immutable file scan, never go/types objects,
// package state or editor text. Only disk inputs are eligible for sharing.
type DiskFile struct{ src *source }

func (d DiskFile) EstimatedBytes() uint64 {
	if d.src == nil {
		return 0
	}
	return d.src.indexBytes
}

func (idx *Index) DiskFile(uri string) DiskFile {
	return DiskFile{idx.files[protocol.FilePath(uri)]}
}
func (idx *Index) Attach(src DiskFile) { idx.install(src.src) }
