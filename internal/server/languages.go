package server

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/jvm"
	"github.com/polymorphicat/one-lsp/internal/lexical"
	"github.com/polymorphicat/one-lsp/internal/rust"
)

// The source language selects a parser and controls client filtering. The
// family returned by language selects the shared index for navigation.
func sourceLanguage(path string) string {
	switch filepath.Ext(path) {
	case ".go":
		return "go"
	case ".java":
		return "java"
	case ".scala", ".sbt":
		return "scala"
	case ".kt", ".kts":
		return "kotlin"
	}
	if kind := jvm.BuildLanguage(path); kind != "" {
		return kind
	}
	if jvm.GroovySource(path) {
		return "groovy"
	}
	return lexical.Language(path)
}

// Discovery, on-demand traversal and snapshots must agree on file kinds.
func language(path string) string {
	id := sourceLanguage(path)
	switch id {
	case "maven", "gradle", "java", "kotlin", "scala", "groovy":
		return "jvm"
	}
	if id != "" && id != "go" {
		return "lexical"
	}
	return id
}

func source(path string) bool { return sourceLanguage(path) != "" }

// An omitted list enables every supported source language. Keep an explicit
// list, including an empty one, authoritative for discovery and navigation.
// Build files are enabled through their owning languages in accepts.
func (w *workspace) enabled(language string) bool {
	if w.languages != nil {
		return slices.Contains(w.languages, language)
	}
	switch language {
	case "go", "java", "kotlin", "groovy", "scala", "javascript", "typescript",
		"c", "cpp", "csharp", "python", "php", "rust", "shellscript", "dart",
		"lua", "zig", "clojure", "elixir", "haskell", "julia", "perl",
		"powershell", "r", "ruby", "sql", "swift":
		return true
	}
	return false
}

// Several languages share a declaration site with a definition. Engines
// with distinct semantics (C/C++, Rust) keep dedicated handlers. Mixed
// sessions must still reject requests for disabled document languages.
func (w *workspace) providesDeclaration() bool {
	if w.jvmEnabled() || w.enabled("go") {
		return true
	}
	if w.enabled("c") || w.enabled("cpp") || w.enabled("haskell") || w.enabled("python") || w.enabled("javascript") || w.enabled("typescript") {
		return true
	}
	for _, lang := range definitionAsDeclaration {
		if w.enabled(lang) {
			return true
		}
	}
	return w.enabled("rust") && rust.Available
}

func (w *workspace) jvmEnabled() bool {
	return w.enabled("java") || w.enabled("kotlin") || w.enabled("scala") || w.enabled("groovy")
}

func (w *workspace) accepts(path string) bool {
	if id := sourceLanguage(path); id != "" {
		if id == "maven" || id == "gradle" {
			return w.jvmEnabled()
		}
		if id == "cmake" {
			return w.enabled("c") || w.enabled("cpp")
		}
		return w.enabled(id) || (filepath.Ext(path) == ".h" && w.enabled("cpp"))
	}
	return gradleCatalog(path) && (w.enabled("kotlin") || w.enabled("groovy"))
}

func dartConfig(path string) bool {
	return filepath.Base(path) == "pubspec.yaml" ||
		filepath.Base(path) == "package_config.json" && filepath.Base(filepath.Dir(filepath.FromSlash(path))) == ".dart_tool"
}
func cargoConfig(path string) bool {
	return filepath.Base(path) == "Cargo.lock" || filepath.Base(path) == "Cargo.toml"
}
func (w *workspace) tracks(path string) bool {
	return w.accepts(path) ||
		dartConfig(path) && w.enabled("dart") ||
		tsConfig(path) && (w.enabled("typescript") || w.enabled("javascript")) ||
		cargoConfig(path) && w.enabled("rust") ||
		goConfig(path) && w.enabled("go")
}

func gradleCatalog(path string) bool {
	return filepath.Base(path) == "libs.versions.toml" && filepath.Base(filepath.Dir(path)) == "gradle"
}

func goConfig(path string) bool {
	switch filepath.Base(path) {
	case "go.mod", "go.work", "go.sum", "go.work.sum":
		return true
	}
	return false
}
func tsConfig(path string) bool {
	base := filepath.Base(path)
	if base == "tsconfig.json" || base == "jsconfig.json" {
		return true
	}
	// Additional files can participate in extends, never in automatic
	// project selection. Keep other JSON files outside the compiler view.
	variant, ok := strings.CutPrefix(base, "tsconfig.")
	if !ok {
		return false
	}
	variant, ok = strings.CutSuffix(variant, ".json")
	if !ok || variant == "" {
		return false
	}
	for part := range strings.SplitSeq(variant, ".") {
		if part == "" {
			return false
		}
		for _, ch := range part {
			if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '-' || ch == '_') {
				return false
			}
		}
	}
	return true
}

func typedSource(path string) bool {
	switch sourceLanguage(path) {
	case "go", "typescript", "javascript", "kotlin", "java", "scala", "groovy", "c", "cpp", "csharp", "python", "php", "dart":
		return true
	}
	return tsConfig(path) || dartConfig(path) || filepath.Base(path) == compileCommands
}

// These static resolvers have a single binding site for both requests.
// Keep capability advertisement and dispatch in sync for these languages.
var definitionAsDeclaration = []string{
	"clojure", "csharp", "dart", "elixir", "julia", "lua", "perl",
	"php", "powershell", "r", "ruby", "shellscript", "sql", "swift", "zig",
}

func sameDeclaration(id string) bool {
	// CMake files belong to the C and C++ sessions. They use definition
	// locations, but "cmake" is not a standalone language selection.
	return id == "cmake" || slices.Contains(definitionAsDeclaration, id)
}
