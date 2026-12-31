package jvm

import (
	"container/list"
	"fmt"
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/jar"
)

type library struct {
	gradleHome string
	reference  bool
	root       string
	classes    *jar.Catalog
	cache      map[string]*list.Element
	*libraryCache
}

// All module and source-set views of a workspace share a single budget.
type libraryCache struct {
	gradleDirs   map[string]*library
	gradleHomes  map[string]*library
	gradleBytes  uint64
	exports      map[string]map[string]bool
	exportWeight int
	lru          list.List
	weight       int
}
type api struct {
	uri, filename string
	checked       bool
	source        *sourceView
	lib           *library
	kt            *api
	name, text    string
	typ           *symbol
	members       map[string][]*symbol
	weight        int
}

func (idx *Index) SetClasspath(root string, classes *jar.Catalog) {
	idx.SetClasspaths(root, map[string]*jar.Catalog{root: classes})
}

func (idx *Index) SetClasspaths(root string, scopes map[string]*jar.Catalog) {
	if idx.libraries == nil {
		idx.libraries = map[string]*library{}
	}
	for prefix, lib := range idx.libraries {
		if lib.root == root {
			delete(idx.libraries, prefix)
		}
	}
	cache := &libraryCache{exports: map[string]map[string]bool{}}
	byView := map[*jar.Catalog]*library{}
	for prefix, classes := range scopes {
		lib := byView[classes]
		if lib == nil {
			lib = &library{root: root, classes: classes, libraryCache: cache, cache: map[string]*list.Element{}}
			byView[classes] = lib
		}
		idx.libraries[strings.TrimSuffix(prefix, "/")+"/"] = lib
	}
	for _, f := range idx.files {
		idx.bindings[f.uri] = idx.classpath(f.uri)
	}
}
func (idx *Index) binding(f *file) *library {
	if f == nil {
		return nil
	}
	if f.lib != nil {
		return f.lib
	} // Virtual JAR documents are session-local.
	return idx.bindings[f.uri]
}

func (idx *Index) classpath(uri string) *library {
	var match *library
	length := 0
	for root, lib := range idx.libraries {
		if len(root) > length && strings.HasPrefix(uri, root) {
			match = lib
			length = len(root)
		}
	}
	return match
}

func (idx *Index) classDocument(uri string) *api {
	if !strings.HasPrefix(uri, "one-lsp:/") {
		return nil
	}
	kotlin := strings.HasSuffix(uri, ".kt")
	if kotlin {
		uri = strings.TrimSuffix(uri, ".kt") + ".java"
	}
	for _, lib := range idx.libraries {
		if !kotlin {
			for _, sdk := range lib.gradleHomes {
				if sdk.reference {
					for _, name := range []string{gradleTest, gradlePlatform} {
						if uri == gradleRefURI(name) {
							return sdk.load(name)
						}
					}
				} else if name := sdk.classes.Name(uri); gradleTaskType(name) {
					return sdk.load(name)
				}
			}
		}
		if name := lib.classes.Name(uri); name != "" {
			doc := lib.load(name)
			if kotlin && doc != nil {
				return doc.kt
			}
			return doc
		}
	}
	return nil
}

func (idx *Index) ReadClass(uri string) (string, bool) {
	if _, view := idx.sourceDocument(uri); view != nil {
		return view.text, true
	}
	doc := idx.classDocument(uri)
	if doc == nil {
		return "", false
	}
	return doc.text, true
}

func (lib *library) load(name string) *api {
	if lib == nil || (!lib.reference && !lib.classes.Has(name)) {
		return nil
	}
	if e := lib.cache[name]; e != nil {
		lib.lru.MoveToFront(e)
		return e.Value.(*api)
	}
	var classInfo jar.Class
	var archive string
	if lib.reference {
		var ok bool
		if classInfo, ok = gradleReference(name); !ok {
			return nil
		}
		archive = gradleRef
	} else {
		var err error
		classInfo, archive, err = lib.classes.Load(name)
		if err != nil {
			return nil
		}
	}
	doc := lib.document(classInfo, archive)
	// Retain at most 64 classes. Weighting signatures and members also
	// evicts large generated APIs before they dominate the working set.
	lib.cache[name] = lib.lru.PushFront(doc)
	lib.weight += doc.weight
	lib.trim()
	return doc
}

func (lib *library) trim() {
	for lib.lru.Len() > 64 || lib.weight > 4<<20 {
		last := lib.lru.Back()
		lib.weight -= last.Value.(*api).weight
		evicted := last.Value.(*api)
		delete(evicted.lib.cache, evicted.name)
		lib.lru.Remove(last)
	}
}

func (lib *library) document(c jar.Class, archive string) *api {
	pkg, name := split(c.Name)
	f := &file{uri: lib.classes.URI(c.Name), pkg: pkg, lib: lib, archive: archive}
	if lib.reference {
		f.uri = gradleRefURI(c.Name)
	}
	filename := c.SourceFile
	if filename == "" {
		filename = name + ".java"
	}
	doc := &api{uri: f.uri, filename: filename, lib: lib, name: c.Name, members: map[string][]*symbol{}}
	var text strings.Builder
	if lib.reference {
		fmt.Fprintf(&text, "// %s\n", gradleRef)
	} else {
		fmt.Fprintf(&text, "// JVM signatures from %s (method bodies omitted)\n", archive)
	}
	line := uint32(1)
	if pkg != "" {
		fmt.Fprintf(&text, "package %s;\n\n", pkg)
		line += 2
	}
	emit := func(s *symbol, indent, end string) {
		signature := indent + s.signature
		pos := strings.LastIndex(signature, " "+s.name)
		if s.isType() {
			pos = strings.Index(signature, " "+s.name)
		}
		if s.kind == method {
			pos = strings.Index(signature, " "+s.name+"(")
		}
		selection(s, line, signature, pos+1)
		fmt.Fprintln(&text, signature+end)
		line++
	}
	t := &symbol{file: f, kind: class, owner: pkg, name: name, bases: c.Bases, signature: "public class " + name}
	if c.Interface {
		t.kind = iface
		t.signature = "public interface " + name
	}
	if c.Annotation {
		t.signature = "public @interface " + name
	} else if c.Enum {
		t.signature = "public enum " + name
	}
	t.signature += c.GenericSuffix
	doc.typ = t
	emit(t, "", " {")
	for _, ctor := range c.Constructors {
		fmt.Fprintln(&text, "    "+ctor.Signature()+";")
		line++
	}
	for _, m := range c.Members {
		kind := field
		if m.Params != nil {
			kind = method
		}
		s := &symbol{file: f, owner: c.Name, kind: kind, static: m.Static, descriptor: m.Descriptor, name: m.Name, typ: m.Type, signature: m.Signature(), params: m.Params, minArgs: len(m.Params), maxArgs: len(m.Params)}
		if strings.Contains(m.GenericType, "<") {
			s.setType(m.GenericType)
		} else if m.FormalParameters == "" {
			s.resultParam = uint16(slices.Index(c.Parameters, m.GenericType) + 1)
		}
		if m.Varargs && s.minArgs > 0 {
			s.minArgs--
			s.maxArgs = -1
		}
		s.bindings(func(_, alias string) { doc.members[alias] = append(doc.members[alias], s) })
		emit(s, "    ", ";")
	}
	text.WriteString("}\n")
	doc.text = text.String()
	doc.weight = 2*len(doc.text) + 512*(1+len(c.Members))
	doc.kt = lib.kotlinDocument(c, archive, doc)
	if doc.kt != nil {
		doc.kt.filename, doc.kt.lib = filename, lib
		doc.weight += doc.kt.weight
	}
	return doc
}

func (idx *Index) external(f *file, owner string) *api {
	lib := idx.binding(f)
	if lib == nil {
		return nil
	}
	// Sources always shadow a dependency with the same fully qualified name.
	pkg, name := split(owner)
	for _, s := range idx.members[pkg][name] {
		if s.isType() && idx.binding(s.file) == lib {
			return nil
		}
	}
	if f.gradle && gradleTaskType(owner) && !lib.classes.Has(owner) {
		lib = lib.gradleLibrary(f)
	}
	doc := lib.load(owner)
	if f.kotlin && doc != nil && doc.kt != nil && doc.kt.typ != nil {
		return doc.kt
	}
	return doc
}

// Virtual documents resolve references and incoming calls through the signature.
func (doc *api) at(p Position) *symbol {
	if doc.typ != nil && doc.typ.selection.Contains(p) {
		return doc.typ
	}
	for _, group := range doc.members {
		for _, s := range group {
			if s.selection.Contains(p) {
				return s
			}
		}
	}
	return nil
}

func (s *symbol) needsInstance() bool {
	return s.file.archive != "" && !s.isType() && !s.static
}

// SignatureBytes reuses the bounded cache's byte estimates, including Kotlin
// signatures and attached source text. All classpath views of this root share the same cache.
func (idx *Index) SignatureBytes(root string) uint64 {
	lib := idx.libraries[strings.TrimSuffix(root, "/")+"/"]
	if lib == nil || lib.root != root {
		return 0
	}
	return uint64(lib.weight+lib.exportWeight) + lib.gradleBytes
}
