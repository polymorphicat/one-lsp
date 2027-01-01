package jvm

import (
	"bytes"
	"encoding/xml"
	"io"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// BuildLanguage selects Maven and Groovy Gradle configuration files.
// Gradle Kotlin DSL and sbt are also ordinary Kotlin and Scala sources.
func BuildLanguage(path string) string {
	switch {
	case filepath.Base(path) == "pom.xml":
		return "maven"
	case strings.HasSuffix(path, ".gradle"):
		return "gradle"
	}
	return ""
}

func (b *builder) scriptSpan(start, end int) Range {
	pos := func(at int) Position {
		row := sort.SearchInts(b.lines, at+1) - 1
		col := at - b.lines[row] - sort.SearchInts(b.excess, at) + sort.SearchInts(b.excess, b.lines[row])
		return Position{Line: uint32(row), Character: uint32(col)}
	}
	return Range{Start: pos(start), End: pos(end)}
}

var pomUse = regexp.MustCompile(`\$\{([[:alnum:]_.-]+)\}`)

// Use XML token offsets into the original bytes. Decoded entities, comments
// and profile-scoped declarations must not shift or shadow global properties.
func (b *builder) pom() {
	d := xml.NewDecoder(bytes.NewReader(b.src))
	var stack []string
	for {
		start := int(d.InputOffset())
		token, err := d.Token()
		if err != nil {
			b.partial = err != io.EOF
			return
		}
		raw := b.src[start:d.InputOffset()]
		switch t := token.(type) {
		case xml.StartElement:
			name := t.Name.Local
			if len(stack) == 2 && stack[0] == "project" && stack[1] == "properties" {
				i := start + bytes.Index(raw, []byte(name))
				b.scriptRefs = append(b.scriptRefs, scriptRef{"propertyDecl", name, b.scriptSpan(i, i+len(name))})
			}
			stack = append(stack, name)
		case xml.EndElement:
			stack = stack[:len(stack)-1]
		case xml.CharData:
			if len(stack) == 3 && stack[0] == "project" && stack[1] == "modules" && stack[2] == "module" {
				part := bytes.TrimSpace(raw)
				if len(part) > 0 && !bytes.ContainsAny(part, "$&<>") {
					i := start + bytes.Index(raw, part)
					b.scriptRefs = append(b.scriptRefs, scriptRef{"pomModule", string(part), b.scriptSpan(i, i+len(part))})
				}
			}
			for _, m := range pomUse.FindAllSubmatchIndex(raw, -1) {
				b.scriptRefs = append(b.scriptRefs, scriptRef{"property", string(raw[m[2]:m[3]]), b.scriptSpan(start+m[2], start+m[3])})
			}
		}
	}
}

// Resolve only literal paths and task names in recognized Gradle calls.
// A quoted example, another object's project() or an interpolated name
// cannot establish a build edge.
func (b *builder) groovyGradleCall(n, fn, args *node, start uint) {
	callee := b.text(fn)
	var kind string
	switch callee {
	case "include", "project":
		kind = "module"
		if callee == "project" && b.field(n, "closure") != nil {
			kind = "projectDecl"
		}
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
	for i, count := start, args.NamedChildCount(); i < count; i++ {
		arg := args.NamedChild(i)
		if arg.IsExtra() {
			continue
		}
		if callee == "apply" {
			if b.kind(arg) != "named_argument" || b.text(b.field(arg, "key")) != "from" {
				continue
			}
			arg = b.field(arg, "value")
			if arg != nil && b.kind(arg) == "method_invocation" && b.text(b.field(arg, "function")) == "file" {
				list := b.field(arg, "arguments")
				if list == nil || list.NamedChildCount() != 1 {
					continue
				}
				arg = list.NamedChild(0)
			}
		} else if callee == "project" && b.kind(arg) == "named_argument" {
			if b.text(b.field(arg, "key")) != "path" {
				continue
			}
			arg = b.field(arg, "value")
		}
		if arg != nil && b.kind(arg) == "string_literal" {
			raw := b.text(arg)
			if len(raw) < 3 || raw[0] != '\'' && raw[0] != '"' || raw[len(raw)-1] != raw[0] {
				continue
			}
			name := raw[1 : len(raw)-1]
			if kind == "apply" && raw[0] == '"' && (strings.HasPrefix(name, "$rootDir/") || strings.HasPrefix(name, "${rootDir}/")) {
				kind = "rootApply"
				_, name, _ = strings.Cut(name, "/")
			}
			if name != "" && !strings.ContainsAny(name, "$\\\n\"'") {
				end := int(arg.EndByte()) - 1
				b.scriptRefs = append(b.scriptRefs, scriptRef{kind, name, b.scriptSpan(end-len(name), end)})
			}
		}
		if callee != "include" && callee != "dependsOn" {
			return
		}
	}
}

func (idx *Index) buildTarget(f *file, r scriptRef) scriptTarget {
	dir := filepath.Dir(protocol.FilePath(f.uri))
	if r.kind == "pomModule" {
		if filepath.IsLocal(r.name) {
			uri := protocol.FileURI(filepath.Join(dir, r.name, "pom.xml"))
			if child := idx.files[uri]; child != nil && child != f {
				return scriptTarget{Location{URI: uri}, r.name}
			}
		}
		return scriptTarget{}
	}
	if r.kind == "property" || r.kind == "propertyDecl" {
		var hit scriptTarget
		for _, decl := range f.scriptRefs {
			if decl.kind == "propertyDecl" && decl.name == r.name {
				if hit.loc.URI != "" {
					return scriptTarget{}
				}
				hit = scriptTarget{Location{URI: f.uri, Range: decl.span}, "Maven property " + r.name}
			}
		}
		return hit
	}
	root := idx.gradleRoot(f)
	rel := r.name
	if r.kind == "module" || r.kind == "projectDecl" {
		rel = strings.ReplaceAll(strings.TrimPrefix(rel, ":"), ":", "/")
	}
	if filepath.IsAbs(rel) {
		return scriptTarget{}
	}
	lookup := func(p string) scriptTarget {
		local, err := filepath.Rel(root, p)
		uri := protocol.FileURI(p)
		if err == nil && filepath.IsLocal(local) && idx.files[uri] != nil {
			return scriptTarget{Location{URI: uri}, filepath.ToSlash(local)}
		}
		return scriptTarget{}
	}
	if r.kind == "apply" {
		return lookup(filepath.Join(dir, rel))
	}
	if r.kind == "rootApply" {
		return lookup(filepath.Join(root, rel))
	}
	for _, name := range []string{"build.gradle", "build.gradle.kts"} {
		if hit := lookup(filepath.Join(root, rel, name)); hit.loc.URI != "" {
			return hit
		}
	}
	// Some multi-project builds configure every subproject in the root.
	if r.kind == "module" || r.kind == "projectDecl" {
		if build := idx.files[protocol.FileURI(filepath.Join(root, "build.gradle"))]; build != nil {
			var hit scriptTarget
			for _, decl := range build.scriptRefs {
				if decl.kind == "projectDecl" && strings.TrimPrefix(decl.name, ":") == strings.TrimPrefix(r.name, ":") {
					if hit.loc.URI != "" {
						return scriptTarget{}
					}
					hit = scriptTarget{Location{URI: build.uri, Range: decl.span}, "Gradle project " + r.name}
				}
			}
			return hit
		}
	}
	return scriptTarget{}
}

// A local name binds inside the script, but its type can be supplied by
// buildSrc or a sibling source file. Keep ordinary F12 on locals cheap.
func (idx *Index) LocalTypeNeedsSources(uri string, at Position) bool {
	f := idx.files[uri]
	if f == nil {
		return false
	}
	r := f.at(at)
	if r == nil {
		return false
	}
	s := r.decl
	if s == nil {
		s = f.local(r.name, at)
	}
	return s != nil && (s.typ != "" || s.init != nil)
}

// NeedsSources keeps script links, comments, declarations and local bindings
// out of the JVM-wide fallback. Both Gradle dialects can import classes.
func (idx *Index) NeedsSources(uri string, at Position) bool {
	f := idx.files[uri]
	if f == nil || f.build == "maven" || strings.HasSuffix(uri, ".sbt") {
		return false
	}
	if f.gradle || f.build == "gradle" {
		for _, r := range f.scriptRefs {
			if r.span.Contains(at) {
				return false
			}
		}
	}
	if f.importAt(at) != nil {
		return true
	}
	r := f.at(at)
	if r == nil || r.decl != nil {
		return false
	}
	if f.groovy {
		// No amount of additional source loading will establish the runtime
		// delegate of a DSL closure or the type of an untyped parameter.
		if r.groovyKind == groovyDynamic || r.qualified && r.receiver == nil {
			return false
		}
		// A constructor names a type even in a closure or top-level script.
		// Only bare calls may depend on the runtime delegate.
		if r.groovyKind != groovyType && !r.qualified && r.arity() >= 0 &&
			(r.owner == f.pkg || r.groovyClosure) && f.imports[r.name] == "" && len(f.stars) == 0 {
			return false
		}
		if recv := r.receiver; recv != nil && !recv.qualified && recv.arity() < 0 && recv.groovyKind == groovyValue {
			if s := f.local(recv.name, recv.span.Start); s != nil && s.typ == "" && s.init == nil {
				return false
			}
		}
	}
	return r.qualified || r.groovyKind == groovyType || f.local(r.name, at) == nil
}
