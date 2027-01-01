package jvm

import (
	"bytes"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/pelletier/go-toml/v2/unstable"
	"github.com/polymorphicat/one-lsp/internal/footprint"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// Script references retain source ranges, not paths to be read from disk.
// Resolutions use the current workspace indexes including unsaved overlays.
type scriptRef struct {
	kind, name string
	span       Range
}

type catalogKey struct {
	span   Range
	detail string
}

type versionCatalog struct {
	keys map[string]catalogKey
	size uint64
}

var aliasDots = strings.NewReplacer("-", ".", "_", ".")

func (idx *Index) UpdateCatalog(uri string, src []byte) protocol.ParseState {
	idx.RemoveCatalog(uri)
	c := &versionCatalog{keys: map[string]catalogKey{}}
	var p unstable.Parser
	p.Reset(src)
	var section string
	var line uint32
	prev := 0
	for p.NextExpression() {
		n := p.Expression()
		if n.Kind != unstable.KeyValue && n.Kind != unstable.Table {
			section = ""
			continue
		}
		it := n.Key()
		if !it.Next() {
			continue
		}
		k := it.Node()
		if n.Kind == unstable.Table {
			section = string(k.Data)
			if it.Next() {
				section = ""
			}
			continue
		}
		if it.Next() {
			continue
		}
		prefix := "libs."
		switch section {
		case "versions", "plugins", "bundles":
			prefix += section + "."
		case "libraries":
		default:
			continue
		}
		name := prefix + aliasDots.Replace(string(k.Data))
		start := int(k.Raw.Offset)
		line += uint32(bytes.Count(src[prev:start], []byte("\n")))
		prev = start
		head := bytes.LastIndexByte(src[:start], '\n') + 1
		col := uint32(len(utf16.Encode([]rune(string(src[head:start])))))
		width := uint32(len(utf16.Encode([]rune(string(p.Raw(k.Raw))))))
		span := Range{Start: Position{Line: line, Character: col}, End: Position{Line: line, Character: col + width}}
		detail, _, _ := bytes.Cut(src[start:min(len(src), start+512)], []byte("\n"))
		if _, duplicate := c.keys[name]; duplicate {
			c.keys[name] = catalogKey{} // Don't guess between colliding accessors.
		} else {
			c.keys[name] = catalogKey{span, strings.TrimSpace(string(detail))}
		}
	}
	c.size = footprint.Size[versionCatalog]() + footprint.Entries(c.keys)
	for name, k := range c.keys {
		c.size += uint64(len(name) + len(k.detail))
	}
	if idx.catalogs == nil {
		idx.catalogs = map[string]*versionCatalog{}
	}
	idx.catalogs[uri] = c
	idx.gradleUsage.Bytes += c.size
	if p.Error() != nil {
		return protocol.Partial
	}
	return protocol.Parsed
}

func (idx *Index) RemoveCatalog(uri string) {
	if c := idx.catalogs[uri]; c != nil {
		idx.gradleUsage.Bytes -= c.size
		delete(idx.catalogs, uri)
	}
}

func (b *builder) gradleNode(n *node) {
	switch n.Kind() {
	case "navigation_expression", "field_access":
		if parent := n.Parent(); parent != nil && parent.Kind() == n.Kind() {
			return
		}
		raw := b.text(n)
		if !strings.HasPrefix(raw, "libs.") || strings.ContainsAny(raw, "()[] \n\r\t") {
			return
		}
		key := strings.TrimSuffix(raw, ".get")
		span := b.span(n)
		// A variable, parameter or explicit import can shadow Gradle's
		// generated accessor, including inside a single function or lambda.
		if b.imports["libs"] != "" || b.local("libs", span.Start) != nil {
			return
		}
		for _, s := range b.symbols {
			if s.name == "libs" && !s.local && s.owner == b.pkg && s.kind == field {
				return
			}
		}
		span.End.Character -= uint32(len(raw) - len(key))
		b.scriptRefs = append(b.scriptRefs, scriptRef{"catalog", key, span})
	case "call_expression":
		args := child(n, "value_arguments")
		if args == nil {
			return
		}
		fn := n.NamedChild(0)
		callee := b.text(fn)
		var kind string
		switch callee {
		case "project", "include":
			kind = "module"
		case "includeBuild":
			kind = "build"
		case "apply":
			kind = "apply"
		case "tasks.register", "tasks.create":
			kind = "taskDecl"
		case "tasks.named", "dependsOn":
			kind = "task"
		default:
			return
		}
		receiver, _, _ := strings.Cut(callee, ".")
		if b.scriptShadow(receiver, b.span(fn).Start) {
			return
		}
		first := true
		for i := uint(0); i < args.NamedChildCount(); i++ {
			arg := args.NamedChild(i)
			if arg.Kind() != "value_argument" {
				continue
			}
			// A task constructor may itself take string arguments. Only the
			// first argument to register, create or named identifies the task.
			if !first && receiver == "tasks" {
				return
			}
			first = false
			if kind == "apply" && b.text(child(arg, "identifier")) != "from" {
				continue
			}
			if kind == "module" && child(arg, "identifier") != nil && b.text(child(arg, "identifier")) != "path" {
				continue
			}
			str := child(arg, "string_literal")
			if str == nil {
				continue
			}
			raw := b.text(str)
			if len(raw) < 3 || raw[0] != '"' || raw[len(raw)-1] != '"' || strings.ContainsAny(raw[1:len(raw)-1], "$\\\"\n") {
				continue
			}
			span := b.span(str)
			span.Start.Character++
			span.End.Character--
			b.scriptRefs = append(b.scriptRefs, scriptRef{kind, raw[1 : len(raw)-1], span})
		}
	}
}

// The closest settings file starts a separate Gradle build (including
// composite builds). A standalone script falls back to its workspace root.
func (idx *Index) gradleRoot(f *file) string {
	dir := filepath.Dir(protocol.FilePath(f.uri))
	root := dir
	limit := ""
	if lib := idx.binding(f); lib != nil {
		root = protocol.FilePath(lib.root)
		limit = root
	}
	for {
		if idx.files[protocol.FileURI(filepath.Join(dir, "settings.gradle.kts"))] != nil || idx.files[protocol.FileURI(filepath.Join(dir, "settings.gradle"))] != nil {
			return dir
		}
		if dir == limit || filepath.Dir(dir) == dir {
			return root
		}
		dir = filepath.Dir(dir)
	}
}

func (idx *Index) catalog(f *file) (string, *versionCatalog) {
	uri := protocol.FileURI(filepath.Join(idx.gradleRoot(f), "gradle", "libs.versions.toml"))
	return uri, idx.catalogs[uri]
}

type scriptTarget struct {
	loc    Location
	detail string
}

func (idx *Index) scriptDefinition(f *file, r scriptRef) scriptTarget {
	switch r.kind {
	case "catalog":
		uri, c := idx.catalog(f)
		if c != nil {
			if k := c.keys[r.name]; k.detail != "" {
				return scriptTarget{Location{URI: uri, Range: k.span}, k.detail}
			}
		}
	case "taskDecl", "task":
		var hit scriptTarget
		for _, decl := range f.scriptRefs {
			if decl.kind == "taskDecl" && decl.name == r.name {
				if hit.loc.URI != "" {
					return scriptTarget{}
				}
				hit = scriptTarget{Location{URI: f.uri, Range: decl.span}, "Gradle task " + r.name}
			}
		}
		return hit
	case "module", "build", "apply", "rootApply", "projectDecl", "property", "propertyDecl", "pomModule":
		return idx.buildTarget(f, r)
	}
	return scriptTarget{}
}

func (idx *Index) scriptAt(uri string, p Position) (scriptTarget, Range) {
	if c := idx.catalogs[uri]; c != nil {
		for _, k := range c.keys {
			if k.detail != "" && k.span.Contains(p) {
				return scriptTarget{Location{URI: uri, Range: k.span}, k.detail}, k.span
			}
		}
	}
	if f := idx.files[uri]; f != nil {
		for _, r := range f.scriptRefs {
			if r.span.Contains(p) {
				return idx.scriptDefinition(f, r), r.span
			}
		}
	}
	return scriptTarget{}, Range{}
}

func (idx *Index) scriptReferences(loc Location, include bool) []Location {
	refs := []Location{}
	if include && loc.Range != (Range{}) {
		refs = append(refs, loc)
	}
	for _, f := range idx.files {
		for _, r := range f.scriptRefs {
			if r.kind == "taskDecl" || r.kind == "propertyDecl" || f.uri == loc.URI && r.span == loc.Range {
				continue
			}
			if r.kind == "property" && f.uri != loc.URI {
				continue
			}
			if idx.scriptDefinition(f, r).loc == loc {
				refs = append(refs, Location{URI: f.uri, Range: r.span})
			}
		}
	}
	slices.SortFunc(refs, compareLocations)
	return refs
}

func (idx *Index) catalogCompletions(f *file, p Position, prefix string) []Completion {
	// Use the same temporary parse as ordinary Kotlin completion. Looking for
	// "libs." in the text also matches strings, comments and unrelated receivers.
	var path string
	for _, ref := range f.scriptRefs {
		if ref.kind == "catalog" && ref.span.Contains(p) {
			before, _, ok := strings.Cut(ref.name, "LspCursor")
			if ok {
				path = strings.TrimSuffix(before, prefix)
			}
			break
		}
	}
	if !strings.HasSuffix(path, ".") {
		return nil
	}
	_, c := idx.catalog(f)
	if c == nil {
		return nil
	}
	seen := map[string]bool{}
	var out []Completion
	for name, k := range c.keys {
		rest, ok := strings.CutPrefix(name, path)
		part, _, more := strings.Cut(rest, ".")
		if !ok || k.detail == "" || seen[part] || !strings.HasPrefix(part, prefix) {
			continue
		}
		seen[part] = true
		detail := k.detail
		if more {
			detail = "Gradle version catalog"
		}
		out = append(out, Completion{Label: part, Kind: 10, Detail: detail})
	}
	slices.SortFunc(out, func(a, b Completion) int { return strings.Compare(a.Label, b.Label) })
	return out
}
