package lexical

import (
	"bytes"
	"regexp"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// A declaration annotation can expand differently on different platforms.
// Ignore it only when every indexed variant leaves the declaration intact.
// Never select an expansion or pass these facts back to the shared index.
type cppAnnotation struct {
	owner     *file
	line      uint32
	namespace bool
}
type cppAnnotationVariants struct {
	cppAnnotation
	bodies []string
}
type cppAnnotations map[string]cppAnnotationVariants

var cppUndefDirective = regexp.MustCompile(`^[ \t]*#[ \t]*undef[ \t]+([A-Za-z_]\w*)\b`)
var cppSimpleAnnotation = regexp.MustCompile(`^(?:constexpr|consteval|constinit|inline(?:[ \t]+__attribute__\(\(always_inline\)\))?|__declspec\((?:dllexport|dllimport)\))?$`)
var cppVisibilityUse = regexp.MustCompile(`^([A-Za-z_]\w*)\("(?:default|hidden|protected|internal)"\)$`)
var cppVisibilityWrapper = regexp.MustCompile(`^\(([A-Za-z_]\w*)\)(?:[ \t]+__attribute__\(\(visibility\(([A-Za-z_]\w*)\)\)\))?$`)

func (q *cppCompletion) collectAnnotations() {
	defs := cppAnnotations{}
	for _, u := range q.units {
		defs.add(u, q.blocked)
		if flags := q.flagsFor(protocol.FilePath(u.uri)); flags != nil {
			for name := range flags.macros {
				q.blocked[name] = true
			}
		}
	}
	for name := range q.blocked {
		delete(defs, name)
	}
	for name, variants := range defs {
		if variants.visible(name) && (variants.namespace || defs.safe(variants)) {
			q.annotations[name] = variants.cppAnnotation
		}
	}
}

func (d cppAnnotations) add(u *cppUnit, blocked map[string]bool) {
	byLine := map[uint32]symbol{}
	for _, s := range u.outline {
		if s.kind == 14 {
			byLine[s.span.Start.Line] = s
		}
	}
	if len(byLine) == 0 && !bytes.Contains(u.src, []byte("undef")) {
		return
	}
	var row uint32
	for line := range bytes.Lines(u.src) {
		if bytes.Contains(line, []byte("undef")) {
			if m := cppUndefDirective.FindSubmatch(line); m != nil {
				blocked[string(m[1])] = true
			}
		}
		s, ok := byLine[row]
		row++
		if !ok {
			continue
		}
		// Macro names follow ASCII directive tokens. Do not guess byte
		// offsets if recovery has moved the identifier.
		start := int(s.span.Start.Character)
		if start >= len(line) || !bytes.HasPrefix(line[start:], []byte(s.name)) {
			d[s.name] = cppAnnotationVariants{}
			continue
		}
		value, _, _ := bytes.Cut(line[start+len(s.name):], []byte("//"))
		v, seen := d[s.name]
		if !seen {
			v.owner = u.file
		}
		if v.owner != u.file || len(v.bodies) >= 16 || len(value) > 256 {
			d[s.name] = cppAnnotationVariants{}
			continue
		}
		v.line = row - 1
		body := strings.TrimSpace(string(value))
		if strings.HasPrefix(body, "(") && value[0] != '(' {
			d[s.name] = cppAnnotationVariants{}
			continue
		}
		v.bodies = append(v.bodies, body)
		d[s.name] = v
	}
	// Namespace events remember historical definitions even after a
	// redefinition. Accept just a single, live namespace wrapper and
	// only blank standalone uses, never e.g. "class BEGIN Item".
	for _, e := range u.nativeEvents {
		if e.value == "" {
			continue
		}
		v := d[e.name]
		if v.owner == u.file && len(v.bodies) == 1 && int(v.line) == e.line {
			v.namespace = true
			d[e.name] = v
		}
	}
}

func (v cppAnnotationVariants) visible(name string) bool {
	if v.owner == nil {
		return false
	}
	binding, ok := v.owner.exports[name]
	return ok && (binding.module == "" || len(v.bodies) > 1)
}

func (d cppAnnotations) safe(v cppAnnotationVariants) bool {
	for _, value := range v.bodies {
		if cppSimpleAnnotation.MatchString(value) {
			continue
		}
		match := cppVisibilityUse.FindStringSubmatch(value)
		if match == nil || !d.visibility(match[1], v) {
			return false
		}
	}
	return true
}

// Recognize a one-argument visibility attribute wrapper only if each
// variant either passes its parameter through verbatim or expands to nothing.
func (d cppAnnotations) visibility(name string, use cppAnnotationVariants) bool {
	wrapper := d[name]
	if !wrapper.visible(name) || wrapper.owner != use.owner || wrapper.line >= use.line {
		return false
	}
	for _, body := range wrapper.bodies {
		m := cppVisibilityWrapper.FindStringSubmatch(body)
		if m == nil || m[2] != "" && m[1] != m[2] {
			return false
		}
	}
	return true
}
