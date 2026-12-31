package lexical

import (
	"bytes"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// A completion made inside #if FEATURE has a lexical context even when
// no build profile tells us the value of FEATURE. Use just the arm being
// edited, and only for matching guards in already visible headers.
type cppCompletionArm struct {
	name, value string
	owner       *file
	line        uint32
}

func (q *cppCompletion) inEditedArm(u *cppUnit, id *ts.Node) *ts.Node {
	start := id.StartByte()
	group := id.Parent()
	for group != nil && group.Kind() != "preproc_if" {
		group = group.Parent()
	}
	if group == nil || unknownNativeCondition(group, u.src, nil) {
		return nil
	}
	cond := group.ChildByFieldName("condition")
	if cond == nil || cond.Kind() != "identifier" || cond.IsMissing() || cond.HasError() || cond.EndByte()-cond.StartByte() > 256 {
		return nil
	}
	arm := &cppCompletionArm{name: u.text(cond), value: "1"}
	if !macroIdentifier(arm.name) || q.blocked[arm.name] {
		return nil
	}
	if next := group.ChildByFieldName("alternative"); next != nil {
		if next.Kind() != "preproc_else" {
			return nil
		}
		if next.StartByte() < start {
			arm.value = "0"
		}
	}
	// Never override an explicit build flag or propagate a locally
	// redefined feature back into an earlier header.
	for _, unit := range q.units {
		def, ok := unit.exports[arm.name]
		if !ok {
			continue
		}
		if unit == u || def.module != ambiguous || arm.owner != nil {
			return nil
		}
		// A feature may have a conditional default in a header. Only
		// apply it inside that header, after the last possible write.
		for _, s := range unit.outline {
			if s.name != arm.name {
				continue
			}
			if s.kind != 14 {
				return nil
			}
			arm.owner = unit.file
			arm.line = max(arm.line, s.span.Start.Line)
		}
		if arm.owner == nil {
			return nil
		}
	}
	pp := arm.conditions(u.src)
	pp.selectBranch(group)
	if pp.active == nil || pp.active[start] != u.src[start] {
		return nil
	}

	// The shared file intentionally has no bindings for an unresolved
	// branch. Keep the rebuilt local scopes and receiver in this request.
	b, err := q.scanTree(protocol.FilePath(u.uri), pp.active)
	if err != nil {
		return nil
	}
	temporary := New()
	temporary.finish(u.uri, b)
	u.tree.Close()
	u.tree = nil
	u.file, u.src = b.file, pp.active
	root := q.parse(u)
	if root == nil {
		return nil
	}
	q.arm = arm
	return root.NamedDescendantForByteRange(start, start+1)
}

func (arm *cppCompletionArm) conditions(src []byte) nativeConditions {
	return nativeConditions{src: src, local: map[string]macroSetting{arm.name: {defined: true, value: arm.value}}}
}

// Check real directive nodes, never occurrences in strings or comments.
// Matching a bare #if is intentional. It cannot prove #ifdef, comparisons,
// compound expressions or conditions using another macro.
func (arm *cppCompletionArm) projectHeader(f *file, root *ts.Node, src []byte) []byte {
	key := []byte(arm.name)
	if arm.owner != nil && arm.owner != f || !bytes.Contains(src, key) {
		return nil
	}
	pp := arm.conditions(src)
	for pos, budget := 0, 256; pos < len(src); {
		i := bytes.Index(src[pos:], key)
		if i < 0 {
			break
		}
		budget--
		if budget < 0 {
			return nil
		}
		start := pos + i
		pos = start + len(key)
		id := root.NamedDescendantForByteRange(uint(start), uint(pos))
		if id == nil || id.Kind() != "identifier" || id.StartByte() != uint(start) || id.EndByte() != uint(pos) {
			continue
		}
		group := id.Parent()
		if group == nil || group.Kind() != "preproc_if" || arm.owner != nil && group.StartPosition().Row <= uint(arm.line) {
			continue
		}
		cond := group.ChildByFieldName("condition")
		if next := group.ChildByFieldName("alternative"); next != nil && next.Kind() != "preproc_else" {
			continue
		}
		if cond != nil && cond.Id() == id.Id() {
			pp.selectBranch(group)
		}
	}
	return pp.active
}
