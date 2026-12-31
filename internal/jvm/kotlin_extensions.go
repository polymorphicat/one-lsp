package jvm

import (
	"slices"
	"strings"
)

// A top-level Kotlin extension is selected statically. Prove a unique receiver
// class from the declaration's imports before separating same-name extensions.
// A generic parameter, type alias or unloaded dependency is not such a proof.
func (idx *Index) extensionClass(s *symbol) string {
	if s.extension == "" || !s.file.kotlin || s.kind != function || s.local || s.owner != s.file.pkg ||
		s.file.archive != "" || strings.Contains(s.signature, "JvmName") || strings.Contains(s.signature, "<") {
		return ""
	}
	name := typeName(s.extension)
	path := idx.typePath(s.file, name, true)
	if path == "" {
		return ""
	}
	if strings.HasPrefix(path, "kotlin.") && literalFamily(strings.TrimPrefix(path, "kotlin.")) != "" {
		return path
	}
	types := idx.lookup(s.file, path, -1)
	if len(types) != 1 || !types[0].isType() || types[0].file.partial || strings.Contains(types[0].signature, "typealias") {
		return ""
	}
	return path
}

func (idx *Index) independentExtensions(a, b *symbol) bool {
	x, y := idx.extensionClass(a), idx.extensionClass(b)
	return x != "" && y != "" && x != y && !idx.derives(a.file, x, y, map[string]bool{}) &&
		!idx.derives(b.file, y, x, map[string]bool{})
}

func (s *symbol) availableExtension(f *file, direct bool) bool {
	return s.extension != "" && f.kotlin && visible(f, s) && (direct || f.pkg == s.file.pkg || slices.Contains(f.stars, s.file.pkg))
}
