package golang

import (
	"go/scanner"
	"go/token"
	"go/types"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

const maxProblems = 100

func (c *checked) incomplete(reason string) {
	if c.reason == "" {
		c.reason = reason
	}
}

// Physical positions ignore //line remapping. No filename from a directive
// gets to redirect a diagnostic into a different document.
func tokenRange(tf *token.File, cols corrections, src []byte, off int) protocol.Range {
	off = min(max(0, off), len(src))
	end := off
	if off < len(src) {
		r, size := utf8.DecodeRune(src[off:])
		switch {
		case r == '\r' || r == '\n':
		case r == '"' || r == '\x60' || r == '\'':
			end += size
			for end < len(src) && src[end] != '\n' {
				ch := src[end]
				end++
				if ch == byte(r) {
					break
				}
				if ch == '\\' && r != '\x60' && end < len(src) {
					end++
				}
			}
		case r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r):
			for end < len(src) {
				ch, n := utf8.DecodeRune(src[end:])
				if ch != '_' && !unicode.IsLetter(ch) && !unicode.IsDigit(ch) {
					break
				}
				end += n
			}
		default:
			end += size
		}
	}
	start := cols.position(tf, tf.Pos(off))
	if off == len(src) && off > 0 && src[off-1] == '\n' {
		start = protocol.Position{Line: uint32(tf.LineCount())}
		return protocol.Range{Start: start, End: start}
	}
	return protocol.Range{Start: start, End: cols.position(tf, tf.Pos(end))}
}
func parseProblems(err error, tf *token.File, cols corrections, data []byte) []protocol.Diagnostic {
	var out []protocol.Diagnostic
	if errs, ok := err.(scanner.ErrorList); ok {
		for _, e := range errs {
			if len(out) >= maxProblems {
				break
			}
			out = append(out, protocol.Diagnostic{Range: tokenRange(tf, cols, data, e.Pos.Offset), Severity: 1, Source: "one-lsp", Code: "go.syntax", Message: e.Msg})
		}
	}
	return out
}

// The collector lives for one Check. Disk source bytes used to locate tokens
// are dropped with the callback. Never cache errors on shared outlines.
func (idx *Index) collect(c *checked) func(error) {
	var last *token.File
	var data []byte
	return func(err error) {
		e, ok := err.(types.Error)
		if !ok || !e.Pos.IsValid() {
			c.incomplete("typeCheck")
			return
		}
		tf := idx.fset.File(e.Pos)
		if tf == nil {
			return
		}
		u := c.files[tf.Name()]
		if u == nil || idx.files[tf.Name()] == nil {
			return
		}
		if len(u.problems) >= maxProblems {
			c.incomplete("truncated")
			return
		}
		if last != tf {
			last = tf
			data = idx.files[tf.Name()].read()
		}
		if len(data) != tf.Size() {
			c.incomplete("sourceChanged")
			return
		}
		code := "go.type"
		if strings.HasPrefix(e.Msg, "could not import ") {
			code = "go.import"
			c.incomplete("unresolvedImport")
		}
		u.problems = append(u.problems, protocol.Diagnostic{Range: tokenRange(tf, u.cols, data, tf.Offset(e.Pos)), Severity: 1, Code: code, Source: "one-lsp", Message: e.Msg})
	}
}

func (idx *Index) Diagnostics(uri string) (protocol.Check, []protocol.Diagnostic) {
	path := protocol.FilePath(uri)
	if bad, ok := idx.broken[path]; ok {
		return protocol.Check{State: "incomplete", Reason: "syntax"}, bad
	}
	report, u := idx.checkState(path)
	if u == nil {
		return report, nil
	}
	items := slices.Clone(u.problems)
	slices.SortStableFunc(items, func(a, b protocol.Diagnostic) int { return protocol.Compare(a.Range.Start, b.Range.Start) })
	return report, items
}

func (idx *Index) checkState(path string) (protocol.Check, *unit) {
	s := idx.files[path]
	if s == nil {
		return protocol.Check{State: "notChecked", Reason: "noSource"}, nil
	}
	dir := filepath.Dir(path)
	root := idx.module(dir)
	c := idx.load(dir, idx.pkgPath(dir), root, s.variant)
	if c == nil || c.files[path] == nil {
		return protocol.Check{State: "incomplete", Reason: "packageUnavailable"}, nil
	}
	report := protocol.Check{State: "checked", Reason: c.reason}
	if m := idx.mods[root]; m != nil && m.Go != nil {
		report.GoVersion = m.Go.Version
	} else if report.Reason == "" {
		report.Reason = "missingModuleVersion"
	}
	if report.Reason != "" {
		report.State = "incomplete"
	}
	return report, c.files[path]
}
