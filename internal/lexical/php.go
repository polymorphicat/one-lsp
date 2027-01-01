package lexical

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

const (
	phpInstance  = "\x00php:"
	phpNamespace = "\x00phpNamespace"
	phpParent    = "\x00phpParent"
)

type phpFile struct {
	types      map[string]*phpType
	locals     map[protocol.Range]phpLocal
	signatures map[protocol.Range]phpSignature
	literals   literalArguments
	strict     bool
}

type phpLocal struct {
	typ, name string
}

type phpSignature struct {
	callSignature
	public, static, method bool
	body, valid            bool
}

func phpNonNull(raw string) string {
	raw = strings.TrimPrefix(raw, "?")
	if strings.Contains(raw, "|") {
		raw = strings.Join(strings.Fields(raw), "")
	}
	if strings.HasPrefix(raw, "null|") {
		raw = raw[5:]
	} else {
		raw = strings.TrimSuffix(raw, "|null")
	}
	return raw
}

// Bind a class in its declaring namespace without loading the defining file.
func phpClass(raw string, s *scope, namespace string) string {
	raw = phpNonNull(raw)
	if !phpClassName.MatchString(raw) {
		return ""
	}
	switch strings.ToLower(raw) {
	case "void", "null", "false", "true", "array", "bool", "boolean", "callable", "float", "int", "integer", "iterable", "mixed", "never", "object", "parent", "resource", "self", "static", "string":
		return ""
	}
	name := namespaceName(raw)
	if strings.HasPrefix(raw, "\\") {
		return name
	}
	base, suffix, _ := strings.Cut(name, ".")
	if alias, ok := s.lookup(phpAlias + strings.ToLower(base)); ok {
		if alias.module != qualified {
			return ""
		}
		if suffix == "" {
			return alias.name
		}
		return alias.name + "." + suffix
	}
	return namespace + name
}

var phpClassName = regexp.MustCompile(`^\\?[\pL_][\pL_0-9]*(?:\\[\pL_][\pL_0-9]*)*$`)
var phpParam = regexp.MustCompile(`(?m)^[ \t]*(?:/\*\*|\*)[ \t]*@(?:(?:phpstan|psalm)-)?param[ \t]+([^ \t\r\n]+)[ \t]+(\$[\pL_][\pL_0-9]*)(?:[ \t\r\n*]|$)`)
var strictTypes = regexp.MustCompile(`(?i)^strict_types\s*=\s*1$`)

func (b *builder) phpSignature(n, id *ts.Node, outer, inner *scope, prefix string) {
	params := n.ChildByFieldName("parameters")
	if id == nil || params == nil {
		return
	}
	access := b.phpAccess(n)
	signature := phpSignature{public: access.public, static: access.static, method: n.Kind() == "method_declaration"}
	ns, class := prefix, ""
	if n.Kind() == "method_declaration" {
		class = strings.TrimSuffix(prefix, ".")
		ns = class[:strings.LastIndexByte(class, '.')+1]
		if typ := b.php.types[class]; typ != nil {
			raw := b.phpDeclaredType(n, "return_type", "return")
			typ.add(b.text(id), phpResult(raw, outer, ns, class), phpMethodKind, access)
		}
		if !signature.static {
			inner.put("$this", binding{module: qualified, name: class})
		}
	}
	inner.put(phpNamespace, binding{name: ns})
	var docs map[string]string
	inherit := false
	if doc := n.PrevNamedSibling(); doc != nil && doc.Kind() == "comment" && strings.HasPrefix(b.text(doc), "/**") {
		inherit = strings.Contains(strings.ToLower(b.text(doc)), "@inheritdoc")
		docs = map[string]string{}
		for _, m := range phpParam.FindAllStringSubmatch(b.text(doc), 128) {
			docs[m[2]] = m[1]
		}
	}
	valid := true
	for i := uint(0); i < params.NamedChildCount(); i++ {
		p := params.NamedChild(i)
		if p.IsExtra() {
			continue
		}
		name := p.ChildByFieldName("name")
		promoted := p.Kind() == "property_promotion_parameter"
		if name == nil || (p.Kind() != "simple_parameter" && !promoted) {
			valid = false
			continue
		}
		typ := b.text(p.ChildByFieldName("type"))
		// PHPDoc assists navigation, never strict argument errors.
		declared := strings.ToLower(typ)
		def := p.ChildByFieldName("default_value")
		if def == nil {
			signature.required = len(signature.parameters) + 1
		} else if def.Kind() == "null" && declared != "" && !strings.HasPrefix(declared, "?") {
			declared += "|null"
		}
		signature.names = append(signature.names, strings.TrimPrefix(b.text(name), "$"))
		signature.parameters = append(signature.parameters, declared)
		if docType := docs[b.text(name)]; typ == "" || phpCollectionDoc(typ, docType) {
			typ = docType
		}
		result := phpResult(typ, outer, ns, class)
		if t := b.php.types[class]; t != nil && phpNonNull(declared) == "array" {
			slot := b.text(id) + "#" + strconv.Itoa(len(signature.names)-1)
			if inherit && result == "" && docs[b.text(name)] == "" {
				inner.phpRemember(b.text(name), phpRequest{owner: class, class: class, steps: []phpStep{{name: slot, kind: phpArrayParam}}})
			} else {
				if t.collections == nil {
					t.collections = map[string]string{}
				}
				t.collections[slot] = result
			}
		}
		if promoted && b.php.types[class] != nil {
			b.php.types[class].add(strings.TrimPrefix(b.text(name), "$"), result, phpPropertyKind, b.phpAccess(p))
		}
		b.phpLocal(name, result)
	}
	signature.valid = valid
	if body := n.ChildByFieldName("body"); body != nil && !body.IsMissing() {
		signature.body = true
	}
	if !valid {
		signature.callSignature = callSignature{}
	}
	if b.php.signatures == nil {
		b.php.signatures = make(map[protocol.Range]phpSignature)
	}
	b.php.signatures[b.span(id)] = signature
}

func (b *builder) phpLocal(name *ts.Node, typ string) {
	if typ == "" {
		return
	}
	if b.php.locals == nil {
		b.php.locals = make(map[protocol.Range]phpLocal)
	}
	b.php.locals[b.span(name)] = phpLocal{typ, b.text(name)}
}

func (b *builder) phpAssignment(n, left *ts.Node, s *scope, prefix string) {
	bound, ok := s.lookup(b.text(left))
	if !ok {
		return
	}
	if bound.span != b.span(left) {
		// A second assignment can change the object type. Do not assume
		// the parameter's original class throughout an arbitrary branch.
		b.phpForget(s, b.text(left))
		return
	}
	rhs := n.ChildByFieldName("right")
	if rhs == nil {
		return
	}
	q := b.phpReceiver(rhs, s, prefix, false)
	if len(q.steps) != 0 {
		s.phpRemember(b.text(left), q)
	} else {
		b.phpLocal(left, q.owner)
	}
}

func (idx *Index) PHPHover(uri string, at protocol.Position) *protocol.Hover {
	f := idx.files[protocol.FilePath(uri)]
	if f == nil || f.php == nil {
		return nil
	}
	r, ok := f.refAt(at)
	if !ok || r.target.module != "" {
		return nil
	}
	local, ok := f.php.locals[r.target.span]
	if !ok {
		return nil
	}
	typ, collection := strings.CutPrefix(local.typ, phpCollection)
	if collection {
		typ += "[]"
	}
	return &protocol.Hover{Contents: "\\" + strings.ReplaceAll(typ, ".", "\\") + " " + local.name, Range: r.span}
}
