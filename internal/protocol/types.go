// Package protocol contains the LSP shapes shared by all language engines.
package protocol

import (
	"cmp"
	"net/url"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// LSP positions are zero-based UTF-16 code units, including for Java files.
type Position struct {
	Line      uint32 `json:"line"`
	Character uint32 `json:"character"`
}
type Range struct {
	Start Position `json:"start"`
	End   Position `json:"end"`
}
type Location struct {
	URI   string `json:"uri"`
	Range Range  `json:"range"`
}

func Compare(a, b Position) int {
	if n := cmp.Compare(a.Line, b.Line); n != 0 {
		return n
	}
	return cmp.Compare(a.Character, b.Character)
}
func (r Range) Contains(p Position) bool {
	return Compare(r.Start, p) <= 0 && Compare(p, r.End) < 0
}

// Offset returns a byte offset in an open editor buffer.
func Offset(text string, p Position) (int, bool) {
	i := 0
	for line := uint32(0); line < p.Line; line++ {
		n := strings.IndexByte(text[i:], '\n')
		if n < 0 {
			return 0, false
		}
		i += n + 1
	}
	for col := uint32(0); col < p.Character; {
		if i >= len(text) || text[i] == '\n' || text[i] == '\r' {
			return 0, false
		}
		r, n := utf8.DecodeRuneInString(text[i:])
		col += uint32(utf16.RuneLen(r))
		if col > p.Character {
			return 0, false
		}
		i += n
	}
	return i, true
}

// CompletionPrefix returns the identifier before the UTF-16 cursor and
// its end byte offset. A dot, whitespace or punctuation starts a new prefix.
func CompletionPrefix(text string, p Position) (string, int, bool) {
	end, ok := Offset(text, p)
	if !ok {
		return "", 0, false
	}
	start := end
	for start > 0 {
		r, n := utf8.DecodeLastRuneInString(text[:start])
		if r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			break
		}
		start -= n
	}
	return text[start:end], end, true
}

type Hover struct {
	Contents string `json:"contents"`
	Range    Range  `json:"range"`
}

type SymbolInfo struct {
	Name      string   `json:"name"`
	Kind      int      `json:"kind"`
	Location  Location `json:"location"`
	Container string   `json:"containerName"`
}

type Completion struct {
	FilterText          string     `json:"filterText,omitempty"`
	TextEdit            *TextEdit  `json:"textEdit,omitempty"`
	SortText            string     `json:"sortText,omitempty"`
	AdditionalTextEdits []TextEdit `json:"additionalTextEdits,omitempty"`
	Label               string     `json:"label"`
	Kind                int        `json:"kind"`
	Detail              string     `json:"detail"`
}

type CallItem struct {
	Name      string `json:"name"`
	Kind      int    `json:"kind"`
	Detail    string `json:"detail"`
	URI       string `json:"uri"`
	Range     Range  `json:"range"`
	Selection Range  `json:"selectionRange"`
}

type Call struct {
	From   *CallItem `json:"from,omitempty"`
	To     *CallItem `json:"to,omitempty"`
	Ranges []Range   `json:"fromRanges"`
}

func FilePath(uri string) string {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" || (u.Host != "" && u.Host != "localhost") {
		return ""
	}
	path := u.Path
	if runtime.GOOS == "windows" {
		path = strings.TrimPrefix(path, "/")
	}
	path = filepath.FromSlash(path)
	if !filepath.IsAbs(path) {
		return ""
	}
	return filepath.Clean(path)
}

func FileURI(path string) string {
	path = filepath.ToSlash(path)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return (&url.URL{Scheme: "file", Path: path}).String()
}

// ParseState describes the syntax tree built for a specific editor version.
// It does not imply that type checking or dependency resolution has finished.
type ParseState string

const (
	Parsed   ParseState = "parsed"
	Partial  ParseState = "partial"
	Excluded ParseState = "excluded"
	Failed   ParseState = "failed"
)

// GradleScript covers settings, build and convention plugins as well as a
// file literally named gradle.kts. Other Kotlin scripts remain Kotlin.
func GradleScript(uri string) bool {
	return strings.HasSuffix(uri, ".gradle.kts") || strings.HasSuffix(uri, "/gradle.kts") || uri == "gradle.kts"
}

type TextEdit struct {
	Range   Range  `json:"range"`
	NewText string `json:"newText"`
}
