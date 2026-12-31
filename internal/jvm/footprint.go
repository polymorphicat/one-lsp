package jvm

import (
	"github.com/polymorphicat/one-lsp/internal/footprint"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func (idx *Index) Usage() (kotlin, java, gradle footprint.Usage) {
	return idx.kotlinUsage, idx.javaUsage, idx.gradleUsage
}

func (idx *Index) BuildUsage() footprint.Usage { return idx.buildUsage }

func (idx *Index) GroovyUsage() footprint.Usage { return idx.groovyUsage }

func (idx *Index) ScalaUsage() footprint.Usage { return idx.scalaUsage }

func (idx *Index) sourceUsage(f *file) *footprint.Usage {
	if f.build != "" {
		return &idx.buildUsage
	}
	if f.gradle {
		return &idx.gradleUsage
	}
	if f.groovy {
		return &idx.groovyUsage
	}
	if f.scala {
		return &idx.scalaUsage
	}
	if f.kotlin {
		return &idx.kotlinUsage
	}
	return &idx.javaUsage
}

// Count the file's own declarations and references without following links
// to other symbols, the shared classpath or the cross-language RPC graph.
func (f *file) estimate() uint64 {
	n := footprint.Size[file]() + uint64(len(f.uri)+len(f.pkg)+len(f.facade)+len(f.sourceSet))
	n += footprint.Entries(f.patterns) + footprint.Strings(f.scalaPackages)
	n += footprint.Entries(f.scalaTuples)
	for _, t := range f.scalaTuples {
		n += footprint.Slice(t.values)
	}
	n += footprint.Entries(f.kotlinTypeParams)
	for _, names := range f.kotlinTypeParams {
		n += footprint.Strings(names)
	}
	n += footprint.Entries(f.generics)
	for _, g := range f.generics {
		n += footprint.Strings(g.params) + footprint.Slice(g.bases)
		for _, args := range g.bases {
			n += footprint.Strings(args)
		}
	}
	for _, p := range f.patterns {
		n += uint64(len(p.constructor))
	}
	n += footprint.Slice([]protocol.Diagnostic(f.problems))
	n += footprint.Slice(f.importSites)
	for _, site := range f.importSites {
		n += uint64(len(site.path))
		if site.scoped != nil {
			n += footprint.Size[scalaImportScope]() + uint64(len(site.scoped.owner)+len(site.scoped.local))
		}
	}
	n += footprint.Slice(f.scriptRefs)
	for _, r := range f.scriptRefs {
		n += uint64(len(r.name))
	}
	n += footprint.Slice(f.notes) + footprint.Slice(f.beans) + footprint.Strings(f.stars)
	n += footprint.Entries(f.imports)
	for name, path := range f.imports {
		n += uint64(len(name) + len(path))
	}
	n += footprint.Slice(f.symbols) + uint64(len(f.symbols))*footprint.Size[symbol]()
	for _, s := range f.symbols {
		n += uint64(len(s.name) + len(s.signature) + len(s.typ) + len(s.extension) + len(s.typeArgs))
		n += footprint.Strings(s.params) + footprint.Strings(s.bases)
		n += footprint.Slice(s.formals)
		for _, param := range s.formals {
			n += uint64(len(param.name))
		}
		if a := s.spring; a != nil {
			n += footprint.Size[springInfo]() + uint64(len(a.qualifier))
			n += footprint.Strings(a.beans) + footprint.Strings(a.routes) + footprint.Strings(a.prefixes) + footprint.Strings(a.verbs)
		}
	}
	n += footprint.Slice(f.refs) + uint64(len(f.refs))*footprint.Size[reference]()
	for _, r := range f.refs {
		n += uint64(len(r.name)) + footprint.Slice(r.arguments)
		for _, arg := range r.arguments {
			n += uint64(len(arg.name))
		}
	}
	return n
}
