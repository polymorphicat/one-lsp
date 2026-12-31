package jvm

import (
	"slices"
	"strings"
)

// Without a JDK classpath the usual signature lookup cannot tell us that
// e.g. Map.Entry<K, V>.getValue() returns V. Project only well-known JDK
// accessors on declared values. Never guess from simple names or recurse
// through unresolved calls.
func (idx *Index) javaUtilResult(f *file, r *reference, depth int) string {
	if r.receiver.arity() >= 0 || r.receiver.qualified && (r.receiver.receiver == nil || r.receiver.receiver.name != "this") {
		return ""
	}
	switch r.name {
	case "get", "getKey", "getValue", "next":
	default:
		return ""
	}
	values := idx.resolve(f, r.receiver, depth+1)
	if len(values) != 1 || values[0].typeArgs == "" {
		return ""
	}
	value := values[0]
	slot := 0
	switch idx.javaUtilType(value) {
	case "java.util.Map.Entry":
		if r.arity() != 0 || r.name != "getKey" && r.name != "getValue" {
			return ""
		}
		if r.name == "getValue" {
			slot = 1
		}
	case "java.util.Map", "java.util.HashMap", "java.util.LinkedHashMap", "java.util.TreeMap":
		if r.name != "get" || r.arity() != 1 {
			return ""
		}
		slot = 1
	case "java.util.List", "java.util.ArrayList", "java.util.LinkedList":
		if r.name != "get" || r.arity() != 1 {
			return ""
		}
	case "java.util.Iterator":
		if r.name != "next" || r.arity() != 0 {
			return ""
		}
	case "java.util.Optional":
		if r.name != "get" || r.arity() != 0 {
			return ""
		}
	default:
		return ""
	}
	return idx.typePath(value.file, value.typeArgument(slot), false)
}

// Temporary parses may contain a newly declared type that is not in the
// shared index yet. Java's wildcard import has lower priority than it.
func (idx *Index) javaUtilType(value *symbol) string {
	f := value.file
	if path := idx.typePath(f, value.typ, false); path != "" {
		return path
	}
	if strings.HasPrefix(value.typ, "java.util.") {
		return value.typ
	}
	if len(f.stars) != 1 || f.stars[0] != "java.util" {
		return ""
	}
	head, _, _ := strings.Cut(value.typ, ".")
	if slices.ContainsFunc(f.symbols, func(s *symbol) bool { return s.isType() && s.name == head }) {
		return ""
	}
	return "java.util." + value.typ
}
