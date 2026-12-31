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

// BuildLanguage selects configuration files that only carry script links.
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

// Only recognize literal Gradle paths. Consume comments and quoted strings
// as single tokens, so a pasted example cannot create a navigation edge.
var groovyTokens = regexp.MustCompile(`(?s)/\*.*?(?:\*/|$)|//[^\n]*|""".*?(?:"""|$)|'''.*?(?:'''|$)|"(?:[^"\\\n]|\\.)*"|'(?:[^'\\\n]|\\.)*'|[[:alnum:]_$]+|[^\s]`)

func (b *builder) groovy() {
	var tokens [5]string
	var project *scriptRef
	var inIncludes bool
	// Keep at most five preceding tokens, even in generated build scripts.
	for offset := 0; offset < len(b.src); {
		pair := groovyTokens.FindIndex(b.src[offset:])
		if pair == nil {
			break
		}
		raw := string(b.src[offset+pair[0] : offset+pair[1]])
		offset += pair[1]
		if strings.HasPrefix(raw, "//") || strings.HasPrefix(raw, "/*") {
			continue
		}
		if project != nil {
			if raw == "{" && tokens[4] == ")" {
				project.kind = "projectDecl"
			}
			if raw != ")" {
				project = nil
			}
		}
		if raw != "," && tokens[4] != "," {
			inIncludes = false
		}
		if len(raw) > 2 && (raw[0] == '\'' || raw[0] == '"') {
			name := raw[1 : len(raw)-1]
			kind := ""
			switch {
			case tokens[3] == "project" && tokens[4] == "(":
				kind = "module"
			case tokens[4] == "include" || tokens[3] == "include" && tokens[4] == "(" || inIncludes && tokens[4] == ",":
				inIncludes = true
				kind = "module"
			case tokens[4] == "includeBuild" || tokens[3] == "includeBuild" && tokens[4] == "(":
				kind = "build"
			case tokens[2] == "apply" && tokens[3] == "from" && tokens[4] == ":" ||
				tokens == [5]string{"apply", "from", ":", "file", "("}:
				kind = "apply"
				if raw[0] == '"' && (strings.HasPrefix(name, "$rootDir/") || strings.HasPrefix(name, "${rootDir}/")) {
					kind = "rootApply"
					_, name, _ = strings.Cut(name, "/")
				}
			case tokens[1] == "tasks" && tokens[2] == "." && tokens[4] == "(":
				switch tokens[3] {
				case "register", "create":
					kind = "taskDecl"
				case "named":
					kind = "task"
				}
			}
			if kind != "" && name != "" && !strings.ContainsAny(name, "$\\\n\"'") {
				span := b.scriptSpan(offset-1-len(name), offset-1)
				b.scriptRefs = append(b.scriptRefs, scriptRef{kind, name, span})
				if kind == "module" && tokens[3] == "project" {
					project = &b.scriptRefs[len(b.scriptRefs)-1]
				}
			}
		}
		copy(tokens[:], tokens[1:])
		tokens[4] = raw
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
			for _, decl := range build.scriptRefs {
				if decl.kind == "projectDecl" && strings.TrimPrefix(decl.name, ":") == strings.TrimPrefix(r.name, ":") {
					return scriptTarget{Location{URI: build.uri, Range: decl.span}, "Gradle project " + r.name}
				}
			}
		}
	}
	return scriptTarget{}
}

// NeedsSources keeps script links, comments, declarations and local bindings
// out of the JVM-wide fallback. Gradle Kotlin files can still import classes.
func (idx *Index) NeedsSources(uri string, at Position) bool {
	f := idx.files[uri]
	if f == nil || f.build != "" || strings.HasSuffix(uri, ".sbt") {
		return false
	}
	if f.gradle {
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
	return r != nil && r.decl == nil && (r.qualified || f.local(r.name, at) == nil)
}
