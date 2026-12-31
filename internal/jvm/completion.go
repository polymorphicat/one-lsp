package jvm

import (
	"cmp"
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// A list belongs to one request. Resolve the receiver in a temporary parse
// but use the original file for visibility, source sets and classpath.
type completionList struct {
	idx           *Index
	from          *file
	prefix        string
	seen, visited map[string]bool
	items         []Completion
}

func (idx *Index) Complete(uri, text string, p Position) []Completion {
	f := idx.files[uri]
	prefix, end, ok := protocol.CompletionPrefix(text, p)
	if f == nil || !ok {
		return []Completion{}
	}
	const cursor = "LspCursor"
	temp, err := parseSource(uri, []byte(text[:end]+cursor+text[end:]), true)
	if err != nil {
		return []Completion{}
	}
	r := temp.at(p)
	if r == nil || !strings.Contains(r.name, cursor) {
		return []Completion{}
	}
	list := completionList{idx: idx, from: f, prefix: prefix, seen: map[string]bool{}, visited: map[string]bool{}, items: []Completion{}}
	if !r.qualified {
		list.unqualified(temp, r, p)
	} else {
		if f.gradle || f.build == "gradle" {
			if items := idx.catalogCompletions(temp, p, prefix); len(items) > 0 {
				return items
			}
		}
		if owner, static := idx.receiverInfo(temp, r.receiver, 0); owner != "" {
			if f.scala {
				list.scalaQualified(owner, static)
			} else {
				list.members(owner, static)
			}
			if f.kotlin || f.scala {
				list.extensions(owner)
			}
			if f.kotlin && !static {
				list.kotlinTextExtensions(owner)
			}
		}
	}
	slices.SortFunc(list.items, func(a, b Completion) int { return cmp.Compare(a.Label, b.Label) })
	return list.items
}

func (c *completionList) add(name string, s *symbol) {
	if c.seen[name] || !strings.HasPrefix(name, c.prefix) || !visible(c.from, s) {
		return
	}
	c.seen[name] = true
	kind := map[int]int{class: 7, iface: 8, method: 2, function: 3, field: 5, variable: 6}[s.kind]
	if name != s.name {
		kind = 2
		if c.from.kotlin {
			kind = 10
		}
	}
	c.items = append(c.items, Completion{Label: name, Kind: kind, Detail: s.signature})
}

// Java class qualifiers and static imports must exclude instance members.
// Kotlin facades and Scala objects keep their own projection rules.
func (c *completionList) staticMember(s *symbol) bool {
	if !c.from.kotlin && !c.from.scala && !s.file.kotlin && !s.file.scala && (s.kind == method || s.kind == field) {
		return s.static
	}
	return !s.needsInstance()
}

func (c *completionList) members(owner string, static bool) {
	if c.visited[owner] {
		return
	}
	c.visited[owner] = true
	f := c.from
	entries := c.idx.members[owner]
	doc := c.idx.external(f, owner)
	if doc != nil {
		entries = doc.members
	}
	for name, group := range entries {
		if doc == nil {
			group = c.idx.sourceGroup(f, owner, name)
		}
		for _, s := range group {
			if (!static || c.staticMember(s)) && accepts(s, name, -1, f) {
				c.add(name, s)
			}
		}
	}
	for _, base := range c.idx.bases(f, owner) {
		c.members(base, static)
	}
}

func (c *completionList) imports(accept func(*symbol) bool) {
	for alias, path := range c.from.imports {
		if !strings.HasPrefix(alias, c.prefix) {
			continue
		}
		for _, s := range c.idx.lookup(c.from, c.idx.importPath(c.from, path), -1) {
			if accept(s) {
				c.add(alias, s)
			}
		}
	}
}

func (c *completionList) group(entries map[string][]*symbol, accept func(*symbol) bool) {
	for name, group := range entries {
		if !strings.HasPrefix(name, c.prefix) {
			continue
		}
		for _, s := range group {
			if accept(s) {
				c.add(name, s)
			}
		}
	}
}

func (c *completionList) extensions(owner string) {
	matches := func(s *symbol) bool {
		return s.extension != "" && c.from.scala == s.file.scala && c.idx.extensionFor(s, owner)
	}
	visit := func(pkg string) {
		c.idx.packageParts(c.from, pkg, func(doc *api) { c.group(doc.members, matches) })
		c.group(c.idx.members[pkg], matches)
	}
	visit(c.from.pkg)
	for _, pkg := range c.from.stars {
		visit(c.idx.importPath(c.from, pkg))
	}
	c.imports(matches)
}

func (c *completionList) unqualified(temp *file, r *reference, p Position) {
	for i := len(temp.symbols) - 1; i >= 0; i-- {
		s := temp.symbols[i]
		if s.local && s.scope.Contains(p) && compare(s.selection.Start, p) <= 0 && (!s.scriptLocal || temp.insideScript(p)) {
			c.add(s.name, s)
		}
	}
	owner := c.idx.implicitOwner(temp, r)
	if temp.scala {
		c.scalaQualified(owner, c.idx.scalaInsideObject(temp, owner, r.span.Start))
	} else {
		c.members(owner, r.groovyStatic)
	}
	c.members(c.from.pkg, false)
	c.imports(c.staticMember)
	for _, owner := range c.from.stars {
		owner = c.idx.importPath(c.from, owner)
		c.members(owner, true)
		c.idx.packageParts(c.from, owner, func(doc *api) {
			c.group(doc.members, func(s *symbol) bool { return s.extension == "" })
		})
		if lib := c.idx.binding(c.from); lib != nil {
			lib.classes.PackageTypes(owner, c.prefix, func(name string) {
				if !c.seen[name] {
					c.add(name, &symbol{file: c.from, name: name, kind: class, signature: join(owner, name)})
				}
			})
		}
	}
}
