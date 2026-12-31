package lexical

import (
	"slices"

	ts "github.com/tree-sitter/go-tree-sitter"
)

const (
	zigChoice     = "|"
	zigTupleValue = "{"
)

func (z *zigScanner) pathList(kind string, paths []string) string {
	key := zigStepIndex(kind, len(z.zig.pathLists))
	z.zig.pathLists = append(z.zig.pathLists, paths)
	return key
}

// Preserve all possible paths. Distinct spellings can refer to the same
// type, but only the resolver can prove that against the current suppliers.
func (z *zigScanner) choice(paths []string) string {
	if len(paths) == 0 || len(paths) > maxCallArgs || slices.Contains(paths, "") {
		return ""
	}
	paths = slices.Compact(paths)
	if len(paths) == 1 {
		return paths[0]
	}
	return z.pathList(zigChoice, paths)
}

// A return or an unconditional transfer of control supplies no value.
// An unresolved expression, in contrast, must prevent a guess.
func zigExits(n *ts.Node) bool {
	for n != nil {
		switch n.Kind() {
		case "return_expression", "continue_expression", "break_expression", "unreachable":
			return true
		case "expression_statement", "block":
			last := n.NamedChildCount()
			for last > 0 && n.NamedChild(last-1).IsExtra() {
				last--
			}
			if last == 0 {
				return false
			}
			n = n.NamedChild(last - 1)
		default:
			return false
		}
	}
	return false
}

func (z *zigScanner) switchPath(n *ts.Node, s zigScope, expected string) string {
	var subject string
	var paths []string
	for i := uint(0); i < n.NamedChildCount(); i++ {
		child := n.NamedChild(i)
		switch {
		case child.IsExtra(), child.Kind() == "block_label":
		case child.Kind() == "switch_case":
			body, branch := z.switchCase(child, s, subject)
			path := z.walk(body, branch, expected)
			if !zigExits(body) && len(paths) <= maxCallArgs {
				paths = append(paths, path)
			}
		default:
			subject = z.walk(child, s, "")
		}
	}
	return z.choice(paths)
}

// The selector of each .tag is the switch subject. Multiple tags can
// supply a single payload only when their field types agree.
func (z *zigScanner) switchCase(n *ts.Node, s zigScope, subject string) (*ts.Node, zigScope) {
	arrow := zigChild(n, "=>")
	if arrow == nil {
		return nil, s
	}
	body := zigAfter(arrow)
	var tags []string
	for i := uint(0); i < n.ChildCount(); i++ {
		tag := n.Child(i)
		if tag.Id() == arrow.Id() {
			break
		}
		if tag.IsExtra() || tag.Kind() == "," || tag.Kind() == "inline" {
			continue
		}
		path := z.walk(tag, s, subject)
		if tag.Kind() != "field_expression" || tag.ChildByFieldName("object") != nil {
			path = ""
		}
		if len(tags) <= maxCallArgs {
			tags = append(tags, path)
		}
	}
	if body != nil && body.Kind() == "payload" {
		s = s.child()
		path := z.choice(tags)
		for i := uint(0); i < body.NamedChildCount(); i++ {
			z.local(body.NamedChild(i), s, path)
			path = "" // an optional second capture is the tag
		}
		body = zigAfter(body)
	}
	return body, s
}

func (z *zigScanner) catchPath(n *ts.Node, s zigScope, expected string) string {
	success := z.walk(n.NamedChild(0), s, expected)
	fallback := zigAfter(zigChild(n, "catch"))
	if fallback != nil && fallback.Kind() == "payload" {
		s = s.child()
		z.local(fallback.NamedChild(0), s, "")
		fallback = zigAfter(fallback)
	}
	other := z.walk(fallback, s, expected)
	if zigExits(fallback) {
		return success
	}
	return z.choice([]string{success, other})
}

// Each labeled block owns the values from all its breaks, including
// conditional breaks nested inside other blocks.
type zigLabel struct {
	name   string
	parent *zigLabel
	paths  []string
}

func (z *zigScanner) labeledPath(n *ts.Node, s zigScope) string {
	label := zigChild(n, "block_label")
	if label == nil {
		return ""
	}
	s.label = &zigLabel{name: z.text(label.NamedChild(0)), parent: s.label}
	body := zigChild(n, "block")
	z.walk(body, s, "")
	if !zigExits(body) {
		return ""
	}
	return z.choice(s.label.paths)
}

func (z *zigScanner) breakValue(n *ts.Node, s zigScope) {
	label := zigChild(n, "break_label")
	if label == nil {
		z.walk(zigAfter(zigChild(n, "break")), s, "")
		return
	}
	name := z.text(label.NamedChild(0))
	path := z.walk(zigAfter(label), s, "")
	for target := s.label; target != nil; target = target.parent {
		if target.name == name {
			if len(target.paths) <= maxCallArgs {
				target.paths = append(target.paths, path)
			}
			return
		}
	}
}

// Keep tuple elements independent. A scalar such as true in an unrelated
// position must not hide a resolvable member in the selected slot.
func (z *zigScanner) tupleValue(n *ts.Node, s zigScope) string {
	list := zigChild(n, "initializer_list")
	if list == nil {
		return ""
	}
	var paths []string
	var named bool
	for i := uint(0); i < list.ChildCount(); i++ {
		item := list.Child(i)
		if item.IsExtra() || item.Kind() == "," || item.Kind() == "{" || item.Kind() == "}" {
			continue
		}
		named = named || item.Kind() == "field_initializer"
		path := z.walk(item, s, "")
		if len(paths) <= maxCallArgs {
			paths = append(paths, path)
		}
	}
	if named || len(paths) == 0 || len(paths) > maxCallArgs {
		return ""
	}
	return z.pathList(zigTupleValue, paths)
}
