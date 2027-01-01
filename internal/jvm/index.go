package jvm

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/polymorphicat/one-lsp/internal/footprint"
)

// DiskFile is an opaque, immutable scan. Classpath bindings stay in Index.
type DiskFile struct{ f *file }

func (d DiskFile) EstimatedBytes() uint64 {
	if d.f == nil {
		return 0
	}
	return d.f.indexBytes
}

func (idx *Index) DiskFile(uri string) DiskFile { return DiskFile{idx.files[uri]} }
func (idx *Index) Attach(src DiskFile)          { idx.install(src.f) }

// Index is owned by the server's ordered message loop.
type Index struct {
	lastRefs                                        *referenceCandidates
	needed                                          map[string]bool
	groovyUsage                                     footprint.Usage
	buildUsage                                      footprint.Usage
	bindings                                        map[string]*library
	catalogs                                        map[string]*versionCatalog
	kotlinUsage, javaUsage, gradleUsage, scalaUsage footprint.Usage
	libraries                                       map[string]*library
	files                                           map[string]*file
	members                                         map[string]map[string][]*symbol
}

func New() *Index {
	return &Index{bindings: map[string]*library{}, files: map[string]*file{}, members: map[string]map[string][]*symbol{}}
}

func (idx *Index) FileCount() int { return len(idx.files) }

func (idx *Index) Partial(uri string) bool {
	f := idx.files[uri]
	return f != nil && f.partial
}

func (idx *Index) Update(uri string, src []byte) error {
	f, err := parse(uri, src)
	if err != nil {
		return err
	}
	idx.install(f)
	return nil
}

func (idx *Index) install(f *file) {
	uri := f.uri
	idx.Remove(uri)
	idx.files[uri] = f
	if f.indexBytes == 0 {
		f.indexBytes = f.estimate()
	}
	usage := idx.sourceUsage(f)
	usage.Files++
	usage.Bytes += f.indexBytes
	idx.bindings[uri] = idx.classpath(uri)
	for _, s := range f.symbols {
		if s.local {
			continue
		}
		s.bindings(func(owner, name string) {
			if idx.members[owner] == nil {
				idx.members[owner] = map[string][]*symbol{}
			}
			idx.members[owner][name] = append(idx.members[owner][name], s)
		})
	}
}

func (idx *Index) Remove(uri string) {
	f := idx.files[uri]
	if f == nil {
		return
	}
	for _, s := range f.symbols {
		if s.local {
			continue
		}
		s.bindings(func(owner, name string) {
			m := idx.members[owner]
			m[name] = slices.DeleteFunc(m[name], func(v *symbol) bool { return v == s })
			if len(m[name]) == 0 {
				delete(m, name)
			}
			if len(m) == 0 {
				delete(idx.members, owner)
			}
		})
	}
	usage := idx.sourceUsage(f)
	usage.Files--
	usage.Bytes -= f.indexBytes
	if idx.lastRefs != nil {
		delete(idx.lastRefs.files, f)
	}
	delete(idx.files, uri)
	delete(idx.bindings, uri)
}

func prefixed(name, prefix string) bool {
	rest, ok := strings.CutPrefix(name, prefix)
	r, _ := utf8.DecodeRuneInString(rest)
	return ok && unicode.IsUpper(r)
}

// All JVM spellings refer to one source symbol. Generated accessors and file
// facades do not create duplicate document/workspace symbols.
func (s *symbol) bindings(add func(string, string)) {
	add(s.owner, s.name)
	if s.file.kotlin || s.file.groovy && s.kind == field {
		jvmOwner := s.owner
		if s.file.kotlin && s.owner == s.file.pkg && !s.isType() {
			jvmOwner = join(s.owner, s.file.facade)
			add(jvmOwner, s.name)
		}
		if s.kind == field && !s.jvmField {
			suffix := firstCase(s.name, true)
			if s.file.kotlin && prefixed(s.name, "is") {
				suffix = s.name[2:]
			} else {
				add(jvmOwner, "get"+suffix)
			}
			if s.mutable {
				add(jvmOwner, "set"+suffix)
			}
		}
	} else if !s.file.scala && s.kind == method && s.maxArgs == 0 && s.typ != "void" && prefixed(s.name, "get") {
		add(s.owner, firstCase(s.name[3:], false))
	}
}

func accepts(s *symbol, name string, args int, f *file) bool {
	kotlin := f.kotlin
	if s.private && s.file.kotlin != kotlin {
		return false
	}
	if s.isType() {
		return true
	}
	if name != s.name {
		if s.file.kotlin || s.file.groovy && s.kind == field {
			if kotlin {
				return false
			}
			if strings.HasPrefix(name, "set") {
				return args < 0 || args == 1
			}
			return args < 1
		}
		return (kotlin || f.groovy) && args < 0
	}
	if !kotlin && !f.groovy && s.file.groovy && s.kind == field && !s.jvmField {
		return false
	}
	if !kotlin && !f.groovy && s.file.kotlin && s.kind == field {
		return s.jvmField || prefixed(s.name, "is")
	}

	if args < 0 || s.kind == field || s.kind == variable {
		return true
	}
	if s.extension != "" && !s.file.scala && !kotlin {
		args--
	}
	return args >= s.minArgs && (s.maxArgs < 0 || args <= s.maxArgs)
}

// Java can address Kotlin top-level functions only through a file facade.
// A same-package Kotlin function must not hide a Java static wildcard import.
func accessible(f *file, owner string, s *symbol) bool {
	return f.kotlin || !s.file.kotlin || s.isType() || owner != s.file.pkg
}

// Prefer the calling root's source declarations, then its own libraries.
// A sibling source root can still supply a missing project dependency.
func (idx *Index) sourceGroup(f *file, owner, name string) []*symbol {
	list := idx.members[owner][name]
	if idx.needed != nil && len(list) == 0 {
		pkg, typ := split(owner)
		// A Scala class and its companion share a compilation unit.
		// Looking for an absent member on a known type in this
		// source index should not pull in every unrelated same-named class.
		// member() still follows its bases and traces their missing types.
		knownType := f.scala && slices.ContainsFunc(idx.members[pkg][typ], func(s *symbol) bool {
			return s.file.scala && s.isType()
		})
		if !knownType {
			idx.needed[typ] = true
		}
		idx.needed[name] = true
	}
	lib := idx.binding(f)
	if len(list) == 0 || lib == nil || len(idx.libraries) < 2 {
		return list
	}
	var local []*symbol
	for _, s := range list {
		if idx.binding(s.file) == lib {
			local = append(local, s)
		}
	}
	if len(local) > 0 || lib.classes.Has(owner) || lib.classes.Has(join(owner, name)) {
		return local
	}
	pkg, typ := split(owner)
	for _, s := range idx.members[pkg][typ] {
		if s.isType() && idx.binding(s.file) == lib {
			return nil
		}
	}
	return list
}

func (idx *Index) lookup(f *file, path string, args int) []*symbol {
	owner, name := split(path)
	list := idx.sourceGroup(f, owner, name)
	if len(list) == 0 {
		if doc := idx.external(f, path); doc != nil {
			return []*symbol{doc.typ}
		}
		if doc := idx.external(f, owner); doc != nil {
			list = doc.members[name]
		} else {
			list = idx.packageMembers(f, owner, name)
		}
	}
	var out []*symbol
	for _, s := range list {
		if accessible(f, owner, s) && accepts(s, name, args, f) {
			out = append(out, s)
		}
	}
	return out
}

// Resolve imports in the declaring file, even when the consumer is in
// another package. Never fall back to a global match by simple name.
func (idx *Index) paths(f *file, name string) []string {
	head, tail, dotted := strings.Cut(name, ".")
	if imported, ok := f.imports[head]; ok {
		imported = idx.importPath(f, imported)
		if dotted {
			imported = join(imported, tail)
		}
		return []string{imported}
	}
	if dotted && idx.known(f, name) {
		return []string{name}
	}
	local := join(f.pkg, name)
	if idx.known(f, local) {
		return []string{local}
	}
	var out []string
	for _, star := range f.stars {
		p := join(idx.importPath(f, star), name)
		if idx.known(f, p) {
			out = append(out, p)
		} else if doc := idx.external(f, star); doc != nil && len(doc.members[name]) > 0 {
			out = append(out, p)
		}
	}
	// Sequential package clauses also bring the enclosing package's
	// declarations into scope, including base traits in sibling files.
	if f.scala && len(out) == 0 {
		for i := len(f.scalaPackages) - 1; i >= 0; i-- {
			p := join(f.scalaPackages[i], name)
			if idx.known(f, p) {
				return []string{p}
			}
		}
	}
	if len(out) == 0 && f.gradle && name == "Test" && idx.binding(f) != nil {
		return []string{gradleTest}
	}
	return out
}
func (idx *Index) known(f *file, path string) bool {
	owner, name := split(path)
	lib := idx.binding(f)
	return idx.members[path] != nil || lib != nil && (lib.classes.Has(path) || f.gradle && gradleTaskType(path)) ||
		slices.ContainsFunc(idx.sourceGroup(f, owner, name), func(s *symbol) bool { return accessible(f, owner, s) }) || len(idx.packageMembers(f, owner, name)) > 0
}

func (idx *Index) bases(f *file, owner string) []string {
	var out []string
	for _, s := range idx.lookup(f, owner, -1) {
		if s.isType() {
			for _, base := range s.bases {
				out = append(out, idx.paths(s.file, base)...)
			}
		}
	}
	return out
}

func (idx *Index) member(f *file, owner, name string, args int, seen map[string]bool) []*symbol {
	if seen[owner] {
		return nil
	}
	seen[owner] = true
	if direct := idx.lookup(f, join(owner, name), args); len(direct) > 0 {
		return idx.inheritedOverloads(f, owner, name, args, seen, direct)
	}
	var result []*symbol
	for _, base := range idx.bases(f, owner) {
		result = append(result, idx.member(f, base, name, args, seen)...)
	}
	return result
}

func (f *file) local(name string, p Position) *symbol {
	for i := len(f.symbols) - 1; i >= 0; i-- {
		s := f.symbols[i]
		if s.local && s.name == name && s.scope.Contains(p) && compare(s.selection.Start, p) <= 0 {
			if s.scriptLocal && !f.insideScript(p) {
				continue
			}
			return s
		}
	}
	return nil
}

// Bound recursion for partially written or cyclic inferred initializers.
const maxDepth = 32

func (idx *Index) receiver(f *file, r *reference, depth int) string {
	name, _ := idx.receiverInfo(f, r, depth)
	return name
}

func (idx *Index) receiverInfo(f *file, r *reference, depth int) (string, bool) {
	if r == nil || depth > maxDepth {
		return "", false
	}
	if f.kotlinCompletion {
		// Generic fallbacks may revisit the same receiver as normal lookup.
		// Bound total work as well as depth on long or cyclic chains.
		if f.kotlinSteps >= 128 {
			return "", false
		}
		f.kotlinSteps++
		if r.name == "<index>" || r.name == "<element>" {
			return idx.kotlinElement(f, r.receiver, r.name == "<index>", depth+1), false
		}
	}
	if r.name == "<string>" {
		if f.groovy {
			return "java.lang.String", false
		}
		return "kotlin.String", false
	}
	if f.gradle && f.testProviderGet(r) {
		return gradleTest, false
	}
	if r.name == "this" {
		owner := idx.implicitOwner(f, r)
		object := f.scala && idx.scalaInsideObject(f, owner, r.span.Start)
		if f.scala && r.arity() >= 0 {
			return idx.scalaApplyResult(f, owner, object, r, depth), false
		}
		return owner, object || r.groovyStatic
	}
	if r.name == "super" {
		if bases := idx.bases(f, r.owner); len(bases) > 0 && (!f.groovy || len(bases) == 1) {
			return bases[0], false
		}
		return "", false
	}
	if r.receiver != nil && !f.kotlin && (r.name == "Companion" || r.name == "INSTANCE") {
		return idx.receiver(f, r.receiver, depth+1), false
	}
	matches := idx.resolve(f, r, depth)
	if len(matches) == 1 {
		s := matches[0]
		if s.isType() {
			return s.path(), r.arity() < 0
		}
		if _, ok := s.file.scalaTuples[s]; ok && !s.callable() {
			return idx.scalaTupleType(s, 0, 1, depth+1), false
		}
		if pat, ok := s.file.patterns[s]; ok {
			return idx.scalaPatternType(s, pat, depth+1), false
		}
		if s.loop {
			for _, collection := range idx.resolve(s.file, s.init, depth+1) {
				if element := collection.elementType(); element != "" {
					if paths := idx.paths(collection.file, element); len(paths) == 1 {
						return paths[0], false
					}
				}
			}
			return "", false
		}
		if !f.kotlin && !f.scala && s.javaMethod() && s.file.archive == "" {
			if s.resultParam > 0 {
				return idx.javaGenericResult(f, r, s, depth, idx.javaConcreteArgument), false
			}
			if slices.Contains(s.file.generics[s].params, s.typ) {
				return "", false // a method type variable shadows a same-named class
			}
		}
		if s.resultParam > 0 && r.receiver != nil {
			// Box<Foo>.get() returns Foo even when its JVM descriptor
			// contains only Object. Resolve Foo in the caller's imports.
			if recv := idx.resolve(f, r.receiver, depth+1); len(recv) == 1 &&
				(s.file.archive != "" || idx.typePath(recv[0].file, recv[0].typ, false) == s.owner) {
				arg := recv[0].typeArgument(int(s.resultParam) - 1)
				if result := idx.typePath(recv[0].file, arg, f.kotlin); result != "" {
					return result, false
				}
			}
		}
		if f.scala && s.file.scala && s.typ != "" {
			typ := idx.scalaReceiverType(s, depth)
			if !s.callable() && r.arity() >= 0 {
				return idx.scalaApplyResult(f, typ, false, r, depth), false
			}
			return typ, false
		}
		if s.file.groovy && s.typ != "" && s.file.javaTypeVariable(s.selection.Start, s.typ) {
			return "", false
		}
		if result := idx.typePath(s.file, s.typ, f.kotlin); result != "" {
			return result, false
		}
		return idx.receiver(s.file, s.init, depth+1), false
	}
	if len(matches) != 0 {
		return "", false
	}
	if f.kotlinCompletion && r.arity() >= 0 {
		if result := idx.kotlinBuiltinResult(f, r, depth); result != "" {
			return result, false
		}
	}
	if f.groovy {
		// An unresolved expression is not evidence for a static receiver.
		return "", false
	}
	if !f.kotlin && !f.scala && r.receiver != nil && r.arity() >= 0 {
		if result := idx.javaUtilResult(f, r, depth); result != "" {
			return result, false
		}
	}
	// An unresolved prefix can be a package or a generated Kotlin file class.
	name := r.name
	for prev := r.receiver; prev != nil; prev = prev.receiver {
		if prev.arity() >= 0 {
			return "", false
		}
		name = join(prev.name, name)
	}
	if paths := idx.paths(f, name); len(paths) == 1 {
		lib := idx.binding(f)
		return paths[0], r.arity() < 0 && lib != nil && lib.classes.Has(paths[0])
	}
	if idx.members[name] != nil {
		return name, false
	}
	return "", false
}

func (idx *Index) typePath(f *file, typ string, kotlin bool) string {
	if typ == "" {
		return ""
	}
	if kotlin {
		switch typ {
		case "String", "kotlin.String", "java.lang.String":
			return "kotlin.String"
		case "Int", "Boolean", "Char", "Double", "Float", "Short", "Long", "Byte":
			return "kotlin." + typ
		}
	}
	if paths := idx.paths(f, typ); len(paths) == 1 {
		return paths[0]
	}
	if f.scala && literalFamily(typ) != "" {
		return typ
	}
	return ""
}

// SourceHints reports candidate source packages and owners. These are hints
// only: Kotlin packages need not match their directories or file names.
func (idx *Index) SourceHints(uri string) (packages, names []string) {
	f := idx.files[uri]
	if f == nil {
		return
	}
	if f.pkg != "" {
		packages = append(packages, f.pkg)
	}
	if !f.scala {
		packages = append(packages, f.stars...)
	}
	// A Scala star can name an object whose extensions are declared in a
	// differently named file. Include the enclosing package in the walk.
	if f.scala {
		for _, star := range f.stars {
			star = strings.TrimPrefix(star, "_root_.")
			packages = append(packages, star)
			pkg, name := split(star)
			if r, _ := utf8.DecodeRuneInString(name); unicode.IsUpper(r) {
				if pkg != "" {
					packages = append(packages, pkg)
				}
				names = append(names, name)
			}
		}
	}
	for _, path := range f.imports {
		if f.scala {
			path = strings.TrimPrefix(path, "_root_.")
		}
		for {
			pkg, name := split(path)
			if pkg != "" {
				packages = append(packages, pkg)
			}
			if name != "" {
				names = append(names, name)
			}
			if pkg == "" {
				break
			}
			_, parent := split(pkg)
			if r, _ := utf8.DecodeRuneInString(parent); !unicode.IsUpper(r) {
				break
			}
			path = pkg
		}
	}
	return
}

// DirectImport returns an imported or same-package Java type candidate. A filename
// alone is never proof of a binding. Confirm the package and resolved symbol
// before skipping the transitive walk (Kotlin and Scala allow arbitrary names).
func (idx *Index) DirectImport(uri string, at Position) (path, name string) {
	f := idx.files[uri]
	if f == nil {
		return
	}
	if site := f.importAt(at); site != nil && !site.star {
		path = site.path
	} else if r := f.at(at); r != nil {
		if r.qualified {
			r = r.receiver
		}
		if r != nil && !r.qualified && r.decl == nil && f.local(r.name, r.span.Start) == nil {
			path = f.imports[r.name]
			// A same-package type needs no import. Groovy constructors
			// attach their argument list to the explicit type token.
			if path == "" && !f.kotlin && !f.scala && (r.arity() < 0 || r.groovyKind == groovyType) {
				path = join(f.pkg, r.name)
			}
		}
	}
	_, name = split(path)
	if r, _ := utf8.DecodeRuneInString(name); !unicode.IsUpper(r) {
		return "", ""
	}
	return
}

func (idx *Index) DirectSourceHit(uri string, at Position, path string) bool {
	_, hits := idx.target(uri, at)
	if scalaImportPair(hits) {
		return hits[0].file.archive == "" && hits[0].path() == path
	}
	if len(hits) != 1 || hits[0].file.archive != "" {
		return false
	}
	s := hits[0]
	return s.isType() && s.path() == path || s.owner == path && s.extension == ""
}
