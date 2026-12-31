package lexical

import (
	"regexp"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

const (
	phpInstance  = "\x00php:"
	phpNamespace = "\x00phpNamespace"
	phpProperty  = "\x00phpProperty"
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
	public, static bool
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
	if alias, ok := s.lookup(base); ok && alias.module == qualified {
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
	signature := phpSignature{public: access.public, static: access.static}
	ns, class := prefix, ""
	if n.Kind() == "method_declaration" {
		class = strings.TrimSuffix(prefix, ".")
		ns = class[:strings.LastIndexByte(class, '.')+1]
		if typ := b.php.types[class]; typ != nil {
			raw := b.phpDeclaredType(n, "return_type", "return")
			typ.add(b.text(id), phpResult(raw, outer, ns, class), 2, access)
		}
		if !signature.static {
			inner.put("$this", binding{module: qualified, name: class})
		}
	}
	inner.put(phpNamespace, binding{name: ns})
	var docs map[string]string
	if doc := n.PrevNamedSibling(); doc != nil && doc.Kind() == "comment" && strings.HasPrefix(b.text(doc), "/**") {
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
		if typ == "" {
			typ = docs[b.text(name)]
		}
		result := phpResult(typ, outer, ns, class)
		if promoted && b.php.types[class] != nil {
			b.php.types[class].add(strings.TrimPrefix(b.text(name), "$"), result, 10, b.phpAccess(p))
		}
		b.phpLocal(name, result)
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
		delete(b.php.locals, bound.span)
		return
	}
	rhs := n.ChildByFieldName("right")
	if rhs == nil {
		return
	}
	if rhs.Kind() == "variable_name" {
		if other, ok := s.lookup(b.text(rhs)); ok && other.module == "" {
			b.phpLocal(left, b.php.locals[other.span].typ)
		}
		return
	}
	if rhs.Kind() != "object_creation_expression" {
		return
	}
	if ns, ok := s.lookup(phpNamespace); ok {
		prefix = ns.name
	}
	b.phpLocal(left, phpClass(b.text(rhs.NamedChild(0)), s, prefix))
}

func (b *builder) phpMember(n *ts.Node, s *scope, prefix string) {
	obj, prop := n.ChildByFieldName("object"), n.ChildByFieldName("name")
	b.namespaced(obj, s, prefix)
	b.phpReceiver(obj, prop, s, prefix, false)
	if obj != nil && obj.Kind() == "variable_name" && prop != nil && prop.Kind() == "name" {
		// An unfinished property access can trigger completion after ->.
		// A property and a method of the same name are distinct symbols.
		if n.ChildByFieldName("arguments") == nil {
			b.use(prop, s, b.text(obj), phpProperty)
		} else {
			b.use(prop, s, b.text(obj), b.text(prop))
			b.phpArguments(n, prop)
		}
	}
	b.namespaced(n.ChildByFieldName("arguments"), s, prefix)
}

func (idx *Index) phpInstanceTarget(f *file, key string) protocol.Location {
	root := idx.root(f.dir)
	if root == "" && len(idx.roots) > 0 {
		return protocol.Location{}
	}
	sep := strings.LastIndexByte(key, '.')
	if sep <= 0 {
		return protocol.Location{}
	}
	owner, unique := idx.memberAt(f, root, key[:sep], protocol.Location{})
	if !unique || owner.URI == "" {
		return protocol.Location{}
	}
	loc, unique := idx.memberAt(f, root, key, protocol.Location{})
	if !unique || loc.URI != owner.URI {
		return protocol.Location{}
	}
	decl := idx.files[protocol.FilePath(loc.URI)]
	if decl == nil || decl.php == nil || !decl.php.signatures[loc.Range].public {
		return protocol.Location{}
	}
	return loc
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
	return &protocol.Hover{Contents: "\\" + strings.ReplaceAll(local.typ, ".", "\\") + " " + local.name, Range: r.span}
}
