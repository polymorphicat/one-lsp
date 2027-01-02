package lexical

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// ExportRenameOnly limits the first rename providers to declarations whose
// identity is preserved by the module index and can be checked after a reparse.
func ExportRenameOnly(lang string) bool {
	switch lang {
	case "ruby", "r", "swift", "sql", "powershell", "perl", "elixir", "haskell", "julia", "clojure":
		return true
	}
	return false
}

// BareExportName accepts a portable subset of unquoted names. Changes of
// identifier class (e.g. a Haskell variable to a constructor) are unsafe.
func BareExportName(lang, name string) bool {
	if name == "" || len(name) > 128 || !asciiLetter(name[0]) {
		return false
	}
	switch lang {
	case "powershell":
		// Avoid the built-in aliases that take precedence over functions.
		if strings.Count(name, "-") != 1 {
			return false
		}
	case "perl":
		switch name {
		case "import", "unimport", "AUTOLOAD", "DESTROY", "BEGIN", "CHECK", "UNITCHECK", "INIT", "END":
			return false
		}
	case "ruby", "elixir", "haskell":
		if name[0] < 'a' {
			return false
		}
	}
	for i := 1; i < len(name); i++ {
		b := name[i]
		if asciiLetter(b) || (b >= '0' && b <= '9') || b == '_' {
			continue
		}
		separator := lang == "r" && b == '.' || lang == "powershell" && b == '-' || lang == "clojure" && b == '-'
		if !separator || i+1 >= len(name) || !asciiLetter(name[i+1]) {
			return false
		}
	}
	return true
}

func asciiLetter(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// Use the export entry as evidence of ownership. The symbol kind narrows
// that binding to free functions, a static module member or a relation.
// A local parameter, overload set or a column is never sufficient.
func (f *file) renameExport(span protocol.Range, name string) string {
	if !BareExportName(f.lang, name) {
		return ""
	}
	if !f.exportKindAt(span) {
		return ""
	}
	for key, b := range f.exports {
		if b.module == "" && b.span == span && exportMatches(f.lang, key, name) {
			return key
		}
	}
	return ""
}

func (f *file) exportKindAt(span protocol.Range) bool {
	kind := 12
	match := func(s symbol) bool { return s.span == span && s.kind == kind }
	switch f.lang {
	case "powershell":
		if !strings.EqualFold(filepath.Ext(protocol.FilePath(f.uri)), ".ps1") {
			return false
		}
	case "sql":
		kind = 23
	case "ruby", "perl", "elixir", "julia":
		if f.lang == "ruby" {
			kind = 6
		}
		return slices.ContainsFunc(f.members, func(g memberGroup) bool { return slices.ContainsFunc(g.items, match) })
	}
	return slices.ContainsFunc(f.outline, match)
}

func exportMatches(lang, key, name string) bool {
	switch lang {
	case "ruby":
		return strings.HasSuffix(key, "."+name) && !strings.Contains(key, "#.")
	case "r":
		return key == rCallPrefix+name
	case "powershell":
		return key == strings.ToLower(name)
	case "swift":
		return key == name
	case "sql":
		return !strings.ContainsRune(key, '"') && strings.Count(key, "\x00") == 1 && strings.HasSuffix(key, "\x00"+strings.ToLower(name))
	case "haskell", "julia", "perl":
		return strings.HasSuffix(key, "."+name)
	case "clojure":
		return strings.HasSuffix(key, "/"+name)
	case "elixir":
		return strings.Contains(key, "\x00"+name+"/")
	}
	return false
}

func quotedExport(lang, text string, start int) bool {
	return start > 0 && (strings.ContainsRune("\"'`", rune(text[start-1])) || lang == "sql" && text[start-1] == '[')
}

// A successful reference lookup does not show that *every* use was indexed.
// Require each spelling in this root to be an exact edit or a separately
// owned declaration. Decline collisions, strings, unindexed imports, mixed
// spellings and dynamic uses. This scan never adds a site to the edit set.
func (p *renamePlan) checkExportUses(ctx context.Context, idx *Index, read func(string) (string, error), refs []protocol.Location) error {
	def := p.defs[0]
	path := protocol.FilePath(def.URI)
	target := idx.files[path]
	if !ExportRenameOnly(target.lang) {
		return nil
	}
	if !BareExportName(target.lang, p.next) {
		return fmt.Errorf("expected a bare export name")
	}
	pattern := regexp.QuoteMeta(p.old) + "|" + regexp.QuoteMeta(p.next)
	if target.lang == "sql" || target.lang == "powershell" {
		pattern = "(?i)" + pattern
		if strings.EqualFold(p.old, p.next) {
			return fmt.Errorf("cannot verify a case-only rename")
		}
	}
	re := regexp.MustCompile(pattern)
	re.Longest()
	byURI := map[string][]protocol.Range{}
	for _, loc := range refs {
		byURI[loc.URI] = append(byURI[loc.URI], loc.Range)
	}
	related := idx.RelatedFiles(path)
	check := exportUseCheck{target: target, def: def, name: p.old, key: target.renameExport(def.Range, p.old), pattern: re}
	if target.lang == "r" || target.lang == "powershell" {
		check.linked = idx.sourceLinks(ctx, related)
	}
	for candidate, f := range idx.files {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !related(candidate) {
			continue
		}
		if f.partial {
			return fmt.Errorf("incomplete export index for %s", f.uri)
		}
		text, err := read(f.uri)
		if err != nil {
			return err
		}
		if !check.covers(ctx, f, text, byURI[f.uri]) {
			return fmt.Errorf("cannot verify all uses of %q or exclude a conflict with %q in %s", p.old, p.next, f.uri)
		}
	}
	return ctx.Err()
}

// Collect incoming and outgoing source edges once. A standalone script can
// contain an unrelated function of the same name.
func (idx *Index) sourceLinks(ctx context.Context, related func(string) bool) map[*file]bool {
	linked := map[*file]bool{}
	for path, f := range idx.files {
		if ctx.Err() != nil {
			break
		}
		if !related(path) {
			continue
		}
		for _, spec := range f.imports {
			linked[f] = true
			if dep := idx.imported(f, spec); dep != nil {
				linked[dep] = true
			}
		}
	}
	return linked
}

type exportUseCheck struct {
	target    *file
	def       protocol.Location
	name, key string
	pattern   *regexp.Regexp
	linked    map[*file]bool
}

func (c exportUseCheck) covers(ctx context.Context, f *file, text string, spans []protocol.Range) bool {
	if f.lang == "r" && (strings.Contains(text, "UseMethod") || strings.Contains(text, "NextMethod")) {
		return false
	}
	cursor := protocol.IdentifierCursor{Text: text}
	independent := len(spans) == 0
	seen := false
	at := 0
	for ctx.Err() == nil {
		next := c.pattern.FindStringIndex(text[at:])
		if next == nil {
			return len(spans) == 0
		}
		start := at + next[0]
		at += next[1]
		if !exportBoundary(f.lang, text, start, at) {
			continue
		}
		if text[start:at] != c.name || quotedExport(f.lang, text, start) {
			return false
		}
		if independent {
			if seen {
				return false
			}
			span, ok := c.otherDeclaration(f)
			if !ok {
				return false
			}
			spans = []protocol.Range{span}
		}
		if len(spans) == 0 {
			return false
		}
		name, offset, ok := cursor.Read(spans[0])
		if !ok || offset != start || name != c.name {
			return false
		}
		if !independent && (f != c.target || spans[0] != c.def.Range) && !directExportUse(f.lang, text, start, at) {
			return false
		}
		seen = true
		spans = spans[1:]
	}
	return false
}

func exportBoundary(lang, text string, start, end int) bool {
	before, _ := utf8.DecodeLastRuneInString(text[:start])
	after, _ := utf8.DecodeRuneInString(text[end:])
	part := func(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }
	// A numeric literal may multiply an identifier by juxtaposition in Julia.
	return !part(after) && (!part(before) || lang == "julia" && unicode.IsDigit(before))
}

// Name lookup alone cannot distinguish a quoted expression or data-masked
// argument from an ordinary reference. Only accept the narrow static forms.
func directExportUse(lang, text string, start, end int) bool {
	switch lang {
	case "r":
		return strings.HasPrefix(strings.TrimLeft(text[end:], " \t"), "(")
	case "clojure":
		before := strings.TrimRight(text[max(0, start-512):start], " \t\r\n,")
		if strings.HasSuffix(before, "(") {
			return true
		}
		if strings.HasSuffix(before, "/") {
			i := strings.LastIndexAny(before, "()[]{} \t\r\n,")
			return i >= 0 && before[i] == '('
		}
		last := strings.LastIndexAny(before, "[](){}")
		return last >= 0 && before[last] == '[' && strings.HasSuffix(strings.TrimSpace(before[:last]), ":refer")
	}
	return true
}

func (c exportUseCheck) otherDeclaration(f *file) (protocol.Range, bool) {
	var span protocol.Range
	for key, b := range f.exports {
		if b.module != "" || !exportMatches(f.lang, key, c.name) {
			continue
		}
		if span != (protocol.Range{}) || key == c.key && !c.separateOwner(f) {
			return protocol.Range{}, false
		}
		span = b.span
	}
	return span, span != (protocol.Range{}) && f.exportKindAt(span)
}

func (c exportUseCheck) separateOwner(f *file) bool {
	switch f.lang {
	case "swift":
		a, b := swiftTargetOf(c.target.dir), swiftTargetOf(f.dir)
		return a.name != "" && b.name != "" && a != b
	case "r", "powershell":
		return !c.linked[f]
	}
	return false
}
