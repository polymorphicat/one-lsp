package lexical

import (
	"math"
	"path/filepath"
	"slices"
	"strings"

	dart "github.com/UserNobody14/tree-sitter-dart/bindings/go"
	tsclojure "github.com/alexaandru/go-sitter-forest/clojure"
	tsperl "github.com/alexaandru/go-sitter-forest/perl"
	tspowershell "github.com/alexaandru/go-sitter-forest/powershell"
	tssql "github.com/alexaandru/go-sitter-forest/sql"
	tsswift "github.com/alexaandru/go-sitter-forest/swift"
	"github.com/polymorphicat/one-lsp/internal/syntax"
	tsr "github.com/r-lib/tree-sitter-r/bindings/go"
	lua "github.com/tree-sitter-grammars/tree-sitter-lua/bindings/go"
	zig "github.com/tree-sitter-grammars/tree-sitter-zig/bindings/go"
	ts "github.com/tree-sitter/go-tree-sitter"
	bash "github.com/tree-sitter/tree-sitter-bash/bindings/go"
	cs "github.com/tree-sitter/tree-sitter-c-sharp/bindings/go"
	c "github.com/tree-sitter/tree-sitter-c/bindings/go"
	cpp "github.com/tree-sitter/tree-sitter-cpp/bindings/go"
	tselixir "github.com/tree-sitter/tree-sitter-elixir/bindings/go"
	tshaskell "github.com/tree-sitter/tree-sitter-haskell/bindings/go"
	js "github.com/tree-sitter/tree-sitter-javascript/bindings/go"
	tsjulia "github.com/tree-sitter/tree-sitter-julia/bindings/go"
	php "github.com/tree-sitter/tree-sitter-php/bindings/go"
	py "github.com/tree-sitter/tree-sitter-python/bindings/go"
	tsruby "github.com/tree-sitter/tree-sitter-ruby/bindings/go"
	rust "github.com/tree-sitter/tree-sitter-rust/bindings/go"
	typescript "github.com/tree-sitter/tree-sitter-typescript/bindings/go"
	cmake "github.com/uyha/tree-sitter-cmake/bindings/go"
)

func Language(path string) string {
	if filepath.Base(path) == "CMakeLists.txt" || filepath.Ext(path) == ".cmake" {
		return "cmake"
	}
	switch filepath.Ext(path) {
	case ".ts", ".tsx", ".mts", ".cts":
		return "typescript"
	case ".js", ".jsx", ".mjs", ".cjs":
		return "javascript"
	case ".py", ".pyi":
		return "python"
	case ".c", ".h":
		return "c"
	case ".cpp", ".cc", ".cxx", ".hpp", ".hh", ".hxx", ".C", ".H":
		return "cpp"
	case ".rs":
		return "rust"
	case ".cs":
		return "csharp"
	case ".php":
		return "php"
	case ".dart":
		return "dart"
	case ".lua":
		return "lua"
	case ".zig":
		return "zig"
	case ".rb":
		return "ruby"
	case ".R", ".r":
		return "r"
	case ".swift":
		return "swift"
	case ".sql":
		return "sql"
	case ".ps1", ".psm1":
		return "powershell"
	case ".pl", ".pm":
		return "perl"
	case ".t":
		// Other tools also use .t files. Restrict Perl tests to the
		// conventional test trees, including nested test directories.
		for part := range strings.SplitSeq(filepath.ToSlash(filepath.Dir(path)), "/") {
			if part == "t" || part == "xt" {
				return "perl"
			}
		}
		return ""
	case ".ex", ".exs":
		return "elixir"
	case ".hs":
		return "haskell"
	case ".jl":
		return "julia"
	case ".clj", ".cljc":
		return "clojure"
	case ".sh", ".bash":
		return "shellscript"
	}
	return ""
}

// Family bounds the search for references. C and C++ share headers, and
// JavaScript and TypeScript modules can import each other.
func Family(path string) string {
	switch id := Language(path); id {
	case "javascript", "typescript":
		return "ecma"
	case "c", "cpp":
		return "native"
	default:
		return id
	}
}

func NeedsNamespace(path string) bool {
	return usesNamespace(Language(path))
}

func usesNamespace(lang string) bool {
	switch lang {
	case "csharp", "php", "swift", "sql", "elixir", "clojure":
		return true
	}
	return false
}

func Grammar(path string) *ts.Language {
	switch Language(path) {
	case "typescript":
		if filepath.Ext(path) == ".tsx" {
			return ts.NewLanguage(typescript.LanguageTSX())
		}
		return ts.NewLanguage(typescript.LanguageTypescript())
	case "javascript":
		return ts.NewLanguage(js.Language())
	case "python":
		return ts.NewLanguage(py.Language())
	case "c":
		if filepath.Ext(path) == ".h" {
			return ts.NewLanguage(cpp.Language())
		}
		return ts.NewLanguage(c.Language())
	case "cmake":
		return ts.NewLanguage(cmake.Language())
	case "cpp":
		return ts.NewLanguage(cpp.Language())
	case "rust":
		return ts.NewLanguage(rust.Language())
	case "csharp":
		return ts.NewLanguage(cs.Language())
	case "php":
		return ts.NewLanguage(php.LanguagePHP())
	case "dart":
		return ts.NewLanguage(dart.Language())
	case "lua":
		return ts.NewLanguage(lua.Language())
	case "zig":
		return ts.NewLanguage(zig.Language())
	case "ruby":
		return ts.NewLanguage(tsruby.Language())
	case "r":
		return ts.NewLanguage(tsr.Language())
	case "swift":
		return ts.NewLanguage(tsswift.GetLanguage())
	case "sql":
		return ts.NewLanguage(tssql.GetLanguage())
	case "powershell":
		return ts.NewLanguage(tspowershell.GetLanguage())
	case "perl":
		return ts.NewLanguage(tsperl.GetLanguage())
	case "elixir":
		return ts.NewLanguage(tselixir.Language())
	case "haskell":
		return ts.NewLanguage(tshaskell.Language())
	case "julia":
		return ts.NewLanguage(tsjulia.Language())
	case "clojure":
		return ts.NewLanguage(tsclojure.GetLanguage())
	case "shellscript":
		return ts.NewLanguage(bash.Language())
	}
	return nil
}

func (b *builder) scan(root *ts.Node, path string) {
	switch b.lang {
	case "zig":
		b.scanZig(root)
	case "dart":
		b.scanDart(root)
	case "cmake":
		b.cmake(root, b.top)
		if b.cmakeTarget != "" && b.cmakeTarget != ambiguous {
			b.includeDirs = append(b.includeDirs, b.targetDirs...)
		}
	case "javascript", "typescript":
		b.walk(root, b.top, "")
	case "python":
		b.py = newPythonFile()
		b.python(root, b.top)
		b.pyResolveLate()
	case "c", "cpp":
		b.native(root, b.top, "")
		slices.SortFunc(b.arities, cppArity.compare)
		if len(b.pending) > 1 {
			slices.Sort(b.pending)
			b.pending = slices.Compact(b.pending)
		}
		if b.c != nil && len(b.c.untyped) > 1 {
			slices.Sort(b.c.untyped)
			b.c.untyped = slices.Compact(b.c.untyped)
		}
	case "rust":
		b.rust(root, b.top)
		b.rustMemberSymbols(root)
		b.checkRustCalls(root)
	case "lua":
		b.lua(root)
	case "ruby":
		b.scanRuby(root)
	case "r":
		b.scanR(root)
	case "swift":
		b.scanSwift(root)
	case "sql":
		b.scanSQL(root)
	case "powershell":
		b.scanPowerShell(root, path)
	case "perl":
		b.scanPerl(root)
	case "elixir":
		b.scanElixir(root)
	case "haskell":
		b.scanHaskell(root)
	case "julia":
		b.scanJulia(root)
	case "clojure":
		b.scanClojure(root)
	case "shellscript":
		b.shell(root, b.top)
	case "csharp", "php":
		if b.lang == "csharp" {
			b.cs = &csFile{types: map[string]csType{}}
		} else {
			b.php = &phpFile{}
		}
		b.namespaced(root, b.top, "")
	}
}

func (s *scope) put(key string, target binding) {
	if s.names == nil {
		s.names = map[string]binding{}
	}
	s.names[key] = target
}

func (b *builder) reference(n *ts.Node, to binding) {
	if n != nil && !n.IsMissing() {
		b.refs = append(b.refs, ref{b.span(n), to})
	}
}

func (b *builder) define(n *ts.Node, s *scope, kind int, export string) {
	if n == nil || n.IsMissing() {
		return
	}
	b.defineKey(n, s, kind, b.text(n), export)
}
func (b *builder) defineKey(n *ts.Node, s *scope, kind int, key, export string) {
	name := b.text(n)
	target := binding{span: b.span(n)}
	if b.unknownC {
		target.module = ambiguous
		b.pending = append(b.pending, name)
	} else {
		b.reference(n, target)
	}
	b.declareBinding(s, key, target.span, target)
	if s == b.top {
		b.outline = append(b.outline, symbol{name, kind, target.span})
	} else if export != "" {
		b.outline = append(b.outline, symbol{export, kind, target.span})
	}
	if export != "" {
		if _, ok := b.exports[export]; ok {
			// Overloads and conflicting declarations need type information.
			b.exports[export] = binding{module: ambiguous}
		} else {
			b.exports[export] = target
		}
	}
}

func (b *builder) module(n *ts.Node, spec string) {
	if spec == "" {
		return
	}
	if b.nativeDirectives != nil {
		if b.unknownC {
			b.optional = append(b.optional, len(b.file.imports))
		}
		b.includeLines = append(b.includeLines, uint32(n.StartPosition().Row))
	}
	b.file.imports = append(b.file.imports, spec)
	if !b.unknownC {
		b.reference(n, binding{module: spec})
	}
}

func (b *builder) alias(s *scope, id, original *ts.Node, to binding) {
	if id == nil {
		return
	}
	key := b.text(id)
	if b.guard != nil {
		b.guard.check(s, key, b.span(id).Start)
	}
	s.put(key, to)
	b.reference(id, to)
	b.reference(original, to)
}

const (
	commonDefault = "\x00commonDefault"
	included      = "\x00include"
	qualified     = "\x00qualified"
	partialOwner  = "\x00partial"
	ambiguous     = "\x00ambiguous"
)

func (b *builder) bind(u use) (binding, bool) {
	if b.dart != nil {
		return dartBind(u.scope, u.member), true
	}
	if b.php != nil {
		return b.bindPHP(u)
	}
	if b.c != nil && u.member != "" {
		u.name += "." + u.member
		u.member = ""
	}
	t, ok := u.scope.lookup(u.name)
	if b.nativeDirectives != nil && strings.HasPrefix(u.name, "::") {
		t, ok = b.top.lookup(u.name[2:])
	}
	if b.py != nil {
		return b.bindPython(u, t, ok)
	}
	if ok {
		if b.cs != nil && t.module == "" {
			if _, static := u.scope.lookup(csStaticContext); static {
				if field, ok := u.scope.lookup(csInstance + u.name); ok && field.span == t.span {
					return binding{}, false
				}
			}
		}
		if u.member != "" {
			switch {
			case t.name == "*" || t.name == commonDefault:
				t.name = u.member
			case t.module == qualified:
				t.name += "." + u.member
			case b.cs != nil && t.module == "":
				if _, ok := b.cs.paths[t.span.End]; ok {
					site := b.cs.sites[u.span.Start]
					site.receiver = t.span.End
					b.cs.sites[u.span.Start] = site
				}
				return binding{module: qualified, name: csInstance + b.cs.locals[t.span] + "." + u.member}, true
			default:
				return binding{}, false
			}
		}
		return t, true
	}
	switch b.lang {
	case "cmake", "c", "cpp":
		return binding{module: included, name: u.name}, true
	case "csharp":
		name := u.name
		if u.member != "" {
			name += "." + u.member
		}
		if strings.HasPrefix(name, "$") {
			return binding{}, false
		}
		if u.member == "" && !strings.Contains(name, ".") {
			// A nested class can call a member of the outer partial type
			// declared in a different file. Preserve the lexical owner only.
			if owner, ok := u.scope.lookup(partialOwner); ok {
				name = owner.name + "\x00." + name
			}
		}
		return binding{module: qualified, name: name}, true
	}
	return binding{}, false
}

// Split a static import into an original identifier and an optional alias.
func named(n *ts.Node) (id, original *ts.Node) {
	if n.Kind() == "aliased_import" || n.Kind() == "use_as_clause" {
		return n.ChildByFieldName("alias"), n.NamedChild(0)
	}
	return n, nil
}

// C and C++ both use .h. The C grammar can silently accept a namespace as
// a function, so try C++ first. C handles some macro-wrapped prototypes better.
// The decision depends only on file content, never on the importing window.
func parseHeader(p *ts.Parser, tree *ts.Tree, src []byte) *ts.Tree {
	if !tree.RootNode().HasError() || hasCPPNamespace(tree.RootNode()) || p.SetLanguage(ts.NewLanguage(c.Language())) != nil {
		return tree
	}
	other := syntax.Parse(p, src)
	if other == nil {
		return tree
	}
	if errors := headerErrors(tree.RootNode()); headerErrorsUntil(other.RootNode(), errors) < errors {
		tree, other = other, tree
	}
	other.Close()
	return tree
}

func headerErrors(n *ts.Node) int {
	return headerErrorsUntil(n, math.MaxInt)
}

// Once the alternative grammar cannot win, avoid traversing any remaining
// recovery nodes. HasError also covers missing nodes inserted by the parser.
func headerErrorsUntil(n *ts.Node, limit int) int {
	if !n.HasError() {
		return 0
	}
	if n.IsError() || n.IsMissing() {
		return 1
	}
	count := 0
	for i, size := uint(0), n.ChildCount(); i < size && count < limit; i++ {
		count += headerErrorsUntil(n.Child(i), limit-count)
	}
	return count
}
