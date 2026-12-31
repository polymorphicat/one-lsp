package jvm

import "github.com/polymorphicat/one-lsp/internal/indexcache"

// Restore recreates only file-local edges. The current URI, source set,
// classpath, cross-file bindings and RPC graph must belong to this workspace.
func (idx *Index) Restore(uri string, c *indexcache.Cache, key indexcache.Key) bool {
	f, err := newSourceFile(uri)
	if err != nil || !c.Load(indexcache.Source, key, f.decode) {
		return false
	}
	idx.install(f)
	return true
}
func (idx *Index) Save(uri string, c *indexcache.Cache, key indexcache.Key) {
	if f := idx.files[uri]; f != nil && f.indexBytes <= 32<<20 {
		c.Save(key, f.encode)
	}
}

// Indices start at one, zero is nil. String literals are
// synthetic receivers outside the identifier array and use a separate tag.
const literalRef = -1

func (f *file) encode(e *indexcache.Encoder) {
	e.Text(f.pkg)
	if f.scala {
		e.Strings(f.scalaPackages)
	}
	e.Text(f.facade)
	e.Bool(f.partial)
	if f.partial {
		f.problems.Save(e)
	}
	e.Count(len(f.imports))
	for name, path := range f.imports {
		e.Text(name)
		e.Text(path)
	}
	e.Strings(f.stars)
	e.Count(len(f.importSites))
	for _, site := range f.importSites {
		e.Text(site.path)
		e.Range(site.span)
		e.Range(site.name)
		e.Bool(site.star)
		if f.scala {
			e.Bool(site.qualifier)
			e.Bool(site.scoped != nil)
			if site.scoped != nil {
				e.Text(site.scoped.owner)
				e.Text(site.scoped.local)
				e.Range(site.scoped.span)
			}
		}
	}
	e.Notes(f.notes)
	e.Count(len(f.scriptRefs))
	for _, r := range f.scriptRefs {
		e.Text(r.kind)
		e.Text(r.name)
		e.Range(r.span)
	}
	symbols := make(map[*symbol]int, len(f.symbols))
	refs := make(map[*reference]int, len(f.refs))
	for i, s := range f.symbols {
		symbols[s] = i + 1
	}
	for i, r := range f.refs {
		refs[r] = i + 1
	}
	ref := func(r *reference) {
		if r == nil {
			e.Int(0)
			return
		}
		n := refs[r]
		if n == 0 {
			if r.name != "<string>" {
				e.Reject()
			}
			n = literalRef
		}
		e.Int(n)
	}
	e.Count(len(f.symbols))
	e.Count(len(f.refs))
	for _, s := range f.symbols {
		e.Text(s.name)
		e.Text(s.owner)
		e.Text(s.signature)
		e.Text(s.typ)
		e.Int(s.kind)
		e.Range(s.selection)
		e.Range(s.scope)
		e.Range(s.extent)
		e.Bool(s.local)
		e.Bool(s.mutable)
		e.Bool(s.private)
		e.Bool(s.jvmField)
		e.Bool(s.static)
		if f.groovy {
			e.Bool(s.scriptLocal)
		}
		if !f.kotlin && !f.scala && s.kind == class {
			e.Bool(s.final)
		}
		ref(s.init)
		if f.scala {
			t := f.scalaTuples[s]
			e.Count(t.width)
			if t.width > 0 {
				e.Count(len(t.values))
				for _, v := range t.values {
					ref(v)
				}
			}
		}
		if f.scala && s.local && s.kind == variable {
			pat, ok := f.patterns[s]
			e.Bool(ok)
			if ok {
				e.Text(pat.constructor)
				e.Int(pat.index)
				e.Int(pat.count)
				e.Bool(pat.callback)
			}
		}
		e.Strings(s.bases)
		if f.kotlin && (s.isType() || s.callable()) {
			e.Strings(f.kotlinTypeParams[s])
		}
		if !f.kotlin && (s.isType() || s.kind == method || (f.scala || f.groovy) && s.callable()) {
			g := f.generics[s]
			e.Strings(g.params)
			e.Count(len(g.bases))
			for _, args := range g.bases {
				e.Strings(args)
			}
		}
		e.Strings(s.params)
		if s.callable() {
			e.Int(int(s.resultInput))
			if !f.kotlin && !f.scala {
				e.Int(int(s.resultParam))
			} else {
				e.Count(len(s.formals))
				for _, p := range s.formals {
					e.Text(p.name)
					e.Bool(p.optional)
				}
			}
		}
		e.Text(s.extension)
		e.Text(s.typeArgs)
		e.Bool(s.loop)
		e.Int(s.minArgs)
		e.Int(s.maxArgs)
		e.Bool(s.spring != nil)
		if a := s.spring; a != nil {
			e.Strings(a.beans)
			e.Strings(a.routes)
			e.Strings(a.prefixes)
			e.Strings(a.verbs)
			e.Bool(a.controller)
			e.Bool(a.primary)
			e.Bool(a.injection)
			e.Text(a.qualifier)
		}
	}
	e.Count(len(f.beans))
	for _, s := range f.beans {
		e.Int(symbols[s])
	}
	for _, r := range f.refs {
		e.Text(r.name)
		e.Text(r.owner)
		e.Range(r.span)
		ref(r.receiver)
		e.Int(symbols[r.decl])
		e.Text(r.implicit)
		e.Bool(r.qualified)
		if f.groovy {
			e.Int(int(r.groovyKind))
			e.Bool(r.groovyClosure)
			e.Bool(r.groovyStatic)
		}
		if (f.kotlin || f.scala) && r.receiver != nil {
			e.Bool(r.label)
		}
		if f.scala {
			e.Bool(r.scalaTerm)
			e.Bool(r.placeholder)
		}
		e.Bool(r.arguments != nil)
		if r.arguments != nil {
			e.Count(len(r.arguments))
			for _, a := range r.arguments {
				ref(a.ref)
				e.Text(a.literal)
				if f.kotlin || f.scala {
					e.Text(a.name)
				}
			}
		}
	}
}

func (f *file) decode(d *indexcache.Decoder) {
	f.pkg = d.Text()
	if f.scala {
		f.scalaPackages = d.Strings()
	}
	f.facade = d.Text()
	f.partial = d.Bool()
	if f.partial {
		f.problems.Restore(d)
	}
	for range d.Count(2) {
		name := d.Text()
		f.imports[name] = d.Text()
	}
	f.stars = d.Strings()
	f.importSites = make([]importSite, d.Count(10))
	for i := range f.importSites {
		f.importSites[i] = importSite{path: d.Text(), span: d.Range(), name: d.Range(), star: d.Bool()}
		if f.scala {
			f.importSites[i].qualifier = d.Bool()
			if d.Bool() {
				f.importSites[i].scoped = &scalaImportScope{owner: d.Text(), local: d.Text(), span: d.Range()}
			}
		}
	}
	f.notes = d.Notes()
	f.scriptRefs = make([]scriptRef, d.Count(6))
	for i := range f.scriptRefs {
		f.scriptRefs[i] = scriptRef{kind: d.Text(), name: d.Text(), span: d.Range()}
	}
	ns, nr := d.Count(31), d.Count(11)
	f.symbols = make([]*symbol, ns)
	f.refs = make([]*reference, nr)
	// All links are file-local, so storage can be reclaimed as one unit.
	refs := make([]reference, nr)
	for i := range f.refs {
		f.refs[i] = &refs[i]
	}
	ref := func(limit int) *reference {
		n := d.Int()
		switch {
		case n == 0:
			return nil
		case n == literalRef:
			return &reference{name: "<string>"}
		case n < 0 || n > limit:
			d.Reject()
			return nil
		default:
			return f.refs[n-1]
		}
	}
	symbols := make([]symbol, ns)
	for i := range f.symbols {
		s := &symbols[i]
		s.file = f
		s.name = d.Text()
		s.owner = d.Text()
		s.signature = d.Text()
		s.typ = d.Text()
		s.kind = d.Int()
		s.selection = d.Range()
		s.scope = d.Range()
		s.extent = d.Range()
		s.local = d.Bool()
		s.mutable = d.Bool()
		s.private = d.Bool()
		s.jvmField = d.Bool()
		s.static = d.Bool()
		if f.groovy {
			s.scriptLocal = d.Bool()
		}
		if !f.kotlin && !f.scala && s.kind == class {
			s.final = d.Bool()
		}
		s.init = ref(nr)
		if f.scala {
			if width := d.Count(1); width > 0 {
				total := d.Count(1)
				if total == 0 || total > maxScalaTupleEntries || total%width != 0 {
					d.Reject()
					return
				}
				t := scalaTuple{width: width, values: make([]*reference, total)}
				for j := range t.values {
					t.values[j] = ref(nr)
				}
				if f.scalaTuples == nil {
					f.scalaTuples = make(map[*symbol]scalaTuple)
				}
				f.scalaTuples[s] = t
			}
		}
		if f.scala && s.local && s.kind == variable && d.Bool() {
			pat := scalaPattern{constructor: d.Text(), index: d.Int(), count: d.Int(), callback: d.Bool()}
			if pat.index < 0 || pat.count < 0 || pat.index >= max(1, pat.count) {
				d.Reject()
				return
			}
			if f.patterns == nil {
				f.patterns = make(map[*symbol]scalaPattern)
			}
			f.patterns[s] = pat
		}
		s.bases = d.Strings()
		if f.kotlin && (s.isType() || s.callable()) {
			n := d.Count(1)
			if n > 128 {
				d.Reject()
				return
			}
			if n != 0 {
				names := make([]string, n)
				for i := range names {
					names[i] = d.Text()
				}
				f.setKotlinTypeParameters(s, names)
			}
		}
		if !f.kotlin && (s.isType() || s.kind == method || (f.scala || f.groovy) && s.callable()) {
			g := generics{params: d.Strings()}
			n := d.Count(1)
			if n > len(s.bases) || n > 64 || len(g.params) > 128 {
				d.Reject()
				return
			}
			for range n {
				args := d.Strings()
				if len(args) > 128 {
					d.Reject()
					return
				}
				g.bases = append(g.bases, args)
			}
			if n != 0 || len(g.params) != 0 {
				f.setGenerics(s, g)
			}
		}
		s.params = d.Strings()
		if s.callable() {
			input := d.Int()
			if input < 0 || input > len(s.params) || input > 128 {
				d.Reject()
				return
			}
			s.resultInput = uint16(input)
			if !f.kotlin && !f.scala {
				slot := d.Int()
				if slot < 0 || slot > 128 {
					d.Reject()
					return
				}
				s.resultParam = uint16(slot)
			} else {
				n := d.Count(2)
				if n != 0 && n != len(s.params) {
					d.Reject()
					return
				}
				for range n {
					s.formals = append(s.formals, namedFormal{name: d.Text(), optional: d.Bool()})
				}
			}
		}
		s.extension = d.Text()
		s.typeArgs = d.Text()
		s.loop = d.Bool()
		s.minArgs = d.Int()
		s.maxArgs = d.Int()
		if d.Bool() {
			s.spring = &springInfo{beans: d.Strings(), routes: d.Strings(), prefixes: d.Strings(), verbs: d.Strings(),
				controller: d.Bool(), primary: d.Bool(), injection: d.Bool(), qualifier: d.Text()}
		}
		f.symbols[i] = s
	}
	for range d.Count(1) {
		n := d.Int()
		if n <= 0 || n > ns {
			d.Reject()
			return
		}
		f.beans = append(f.beans, f.symbols[n-1])
	}
	for i, r := range f.refs {
		r.name = d.Text()
		r.owner = d.Text()
		r.span = d.Range()
		// Receiver chains point strictly backwards. Arguments and initializers
		// may point forwards to expressions later in the file.
		r.receiver = ref(i)
		n := d.Int()
		if n < 0 || n > ns {
			d.Reject()
			return
		}
		if n != 0 {
			r.decl = f.symbols[n-1]
		}
		r.implicit = d.Text()
		r.qualified = d.Bool()
		if f.groovy {
			kind := d.Int()
			if kind < 0 || kind > int(groovyDynamic) {
				d.Reject()
				return
			}
			r.groovyKind = groovyReferenceKind(kind)
			r.groovyClosure = d.Bool()
			r.groovyStatic = d.Bool()
		}
		if (f.kotlin || f.scala) && r.receiver != nil {
			r.label = d.Bool()
		}
		if f.scala {
			r.scalaTerm = d.Bool()
			r.placeholder = d.Bool()
		}
		if d.Bool() {
			r.arguments = make([]argument, d.Count(2))
			for j := range r.arguments {
				r.arguments[j] = argument{ref: ref(nr), literal: d.Text()}
				if f.kotlin || f.scala {
					r.arguments[j].name = d.Text()
				}
			}
		}
	}
}
