package jvm

import (
	"slices"
	"strings"
	"unicode"
)

// Spring metadata is extracted from declaration annotations only. No class
// loading, build scripts, or application code are needed to answer a query.
type springInfo struct {
	beans, routes                  []string
	prefixes, verbs                []string
	controller, primary, injection bool
	qualifier                      string
}

type annotation struct {
	name string
	args map[string][]string
}

var springPackages = map[string]string{
	"Controller": "stereotype", "Service": "stereotype", "Repository": "stereotype", "Component": "stereotype",
	"RestController": "web.bind.annotation", "RequestMapping": "web.bind.annotation",
	"GetMapping": "web.bind.annotation", "PostMapping": "web.bind.annotation", "PutMapping": "web.bind.annotation",
	"PatchMapping": "web.bind.annotation", "DeleteMapping": "web.bind.annotation",
	"Configuration": "context.annotation", "Bean": "context.annotation", "Primary": "context.annotation",
	"Autowired": "beans.factory.annotation", "Qualifier": "beans.factory.annotation",
}

func (b *builder) springName(raw string) string {
	full := raw
	if imported := b.imports[raw]; imported != "" {
		full = imported
	}
	pkg, name := split(full)
	suffix, known := springPackages[name]
	if !known {
		return ""
	}
	expected := "org.springframework." + suffix
	if pkg == expected || pkg == "" && slices.Contains(b.stars, expected) {
		return name
	}
	return ""
}

func (b *builder) annotationValues(n *node, key string) []string {
	if n == nil {
		return nil
	}
	switch n.Kind() {
	case "string_literal":
		return []string{strings.Trim(b.text(n), "\"")}
	case "element_value_array_initializer", "collection_literal":
		var values []string
		for i := uint(0); i < n.NamedChildCount(); i++ {
			values = append(values, b.annotationValues(n.NamedChild(i), key)...)
		}
		return values
	case "field_access", "navigation_expression", "identifier":
		if key == "method" {
			_, verb := split(b.text(n))
			switch verb {
			case "GET", "POST", "PUT", "DELETE", "PATCH", "HEAD", "OPTIONS", "TRACE":
				return []string{verb}
			}
		}
	}
	return nil
}

func (b *builder) springAnnotation(n *node) annotation {
	var name, args *node
	if b.kotlin {
		if call := child(n, "constructor_invocation"); call != nil {
			n = call
		}
		name = child(n, "user_type")
		args = child(n, "value_arguments")
		if args == nil && n.Kind() == "annotation" {
			if next := n.NextNamedSibling(); next != nil && next.Kind() == "parenthesized_expression" {
				args = next
			}
		}
	} else {
		name = n.ChildByFieldName("name")
		args = n.ChildByFieldName("arguments")
	}
	a := annotation{name: b.springName(b.text(name))}
	if args == nil || a.name == "" {
		return a
	}
	a.args = map[string][]string{}
	for i := uint(0); i < args.NamedChildCount(); i++ {
		arg := args.NamedChild(i)
		if arg.IsExtra() {
			continue
		}
		key := "value"
		switch arg.Kind() {
		case "element_value_pair":
			key = b.text(arg.ChildByFieldName("key"))
			arg = arg.ChildByFieldName("value")
		case "value_argument":
			if arg.NamedChildCount() == 0 {
				continue
			}
			if childToken(arg, "=") {
				key = b.text(arg.NamedChild(0))
			}
			arg = arg.NamedChild(arg.NamedChildCount() - 1)
		}
		a.args[key] = append(a.args[key], b.annotationValues(arg, key)...)
	}
	return a
}

func (a annotation) values(keys ...string) []string {
	for _, k := range keys {
		if v, ok := a.args[k]; ok {
			return v
		}
	}
	return nil
}

func (a annotation) mapping() ([]string, []string) {
	paths := a.values("path", "value")
	_, hasPath := a.args["path"]
	_, hasValue := a.args["value"]
	if !hasPath && !hasValue {
		paths = []string{""}
	}
	if a.name == "RequestMapping" {
		return paths, a.args["method"]
	}
	return paths, []string{strings.ToUpper(strings.TrimSuffix(a.name, "Mapping"))}
}

func beanName(name string) string {
	chars := []rune(name)
	if len(chars) > 1 && unicode.IsUpper(chars[0]) && unicode.IsUpper(chars[1]) {
		return name
	}
	return firstCase(name, false)
}

// Following a top-level property the Kotlin grammar can detach a chain
// of annotations as a sibling expression. Accept only an adjacent chain
// ending in a parenthesized argument, never a preceding annotated call.
func (b *builder) detachedAnnotations(n *node) []annotation {
	prev := n.PrevNamedSibling()
	if prev == nil || prev.Kind() != "annotated_expression" || strings.TrimSpace(string(b.src[prev.EndByte():n.StartByte()])) != "" {
		return nil
	}
	var result []annotation
	for prev != nil && prev.Kind() == "annotated_expression" {
		a := child(prev, "annotation")
		if a == nil {
			return nil
		}
		result = append(result, b.springAnnotation(a))
		prev = a.NextNamedSibling()
	}
	if prev == nil || prev.Kind() != "parenthesized_expression" {
		return nil
	}
	return result
}

func (b *builder) springDeclaration(s *symbol, n, mods *node) {
	var annotations []annotation
	if b.kotlin && s.isType() {
		annotations = b.detachedAnnotations(n)
	}
	if mods != nil {
		for i := uint(0); i < mods.NamedChildCount(); i++ {
			m := mods.NamedChild(i)
			if m.Kind() == "annotation" || m.Kind() == "marker_annotation" {
				annotations = append(annotations, b.springAnnotation(m))
			}
		}
	}
	for _, a := range annotations {
		if a.name == "" {
			continue
		}
		if s.spring == nil {
			s.spring = &springInfo{}
		}
		info := s.spring
		switch a.name {
		case "Controller", "RestController", "Component", "Service", "Repository", "Configuration", "Bean":
			info.beans = a.values("name", "value")
			if len(info.beans) == 0 {
				name := s.name
				if s.isType() {
					name = beanName(name)
				}
				info.beans = []string{name}
			}
			if a.name == "Controller" || a.name == "RestController" {
				info.controller = true
			}
		case "Qualifier":
			if v := a.values("value"); len(v) > 0 {
				info.qualifier = v[0]
			}
		case "Autowired":
			info.injection = true
		case "Primary":
			info.primary = true
		default:
			paths, verbs := a.mapping()
			if s.isType() {
				info.prefixes, info.verbs = append([]string{}, paths...), verbs
				continue
			}
			parent := b.components[s.owner]
			if parent == nil || !parent.controller {
				continue
			}
			if len(verbs) == 0 {
				verbs = parent.verbs
			}
			if len(verbs) == 0 {
				verbs = []string{"ANY"}
			}
			for _, prefix := range parent.prefixes {
				for _, suffix := range paths {
					route := prefix
					if suffix != "" {
						route = strings.TrimRight(prefix, "/") + "/" + strings.TrimLeft(suffix, "/")
					}
					route = "/" + strings.TrimLeft(route, "/")
					for _, verb := range verbs {
						info.routes = append(info.routes, verb+" "+route)
					}
				}
			}
		}
	}
	if s.isType() && s.spring != nil && len(s.spring.beans) > 0 {
		if s.spring.prefixes == nil {
			s.spring.prefixes = []string{""}
		}
		if b.components == nil {
			b.components = map[string]*springInfo{}
		}
		b.components[s.path()] = s.spring
	}
}

func (s *symbol) springLabels() []string {
	if s.spring == nil {
		return nil
	}
	labels := s.spring.routes
	for _, name := range s.spring.beans {
		labels = append(labels, "Bean "+name)
	}
	return labels
}

// Return all statically eligible declarations when the active profile or
// runtime conditions are unknown. A qualifier is stronger than @Primary.
func (idx *Index) injected(s *symbol) []*symbol {
	if s.kind != field && s.kind != variable {
		return nil
	}
	if s.spring == nil || !s.spring.injection {
		return nil
	}
	var candidates, primary, named []*symbol
	for _, want := range idx.paths(s.file, s.typ) {
		for _, f := range idx.files {
			for _, bean := range f.beans {
				info := bean.spring
				if s.spring != nil && s.spring.qualifier != "" && info.qualifier != s.spring.qualifier && !slices.Contains(info.beans, s.spring.qualifier) {
					continue
				}
				types := []string{bean.path()}
				if !bean.isType() {
					types = idx.paths(f, bean.typ)
					if bean.typ == "" && bean.init != nil {
						types = []string{idx.receiver(f, bean.init, 0)}
					}
				}
				for _, t := range types {
					if t == "" || t != want && !idx.derives(f, t, want, map[string]bool{}) {
						continue
					}
					candidates = append(candidates, bean)
					if info.primary {
						primary = append(primary, bean)
					}
					if slices.Contains(info.beans, s.name) {
						named = append(named, bean)
					}
					break
				}
			}
		}
	}
	if len(primary) > 0 {
		return primary
	}
	if len(named) > 0 {
		return named
	}
	return candidates
}

// Spring Data creates the implementation at runtime. Its interface is the
// navigable declaration even without an explicit @Repository annotation.
func (b *builder) springRepository(s *symbol) {
	if s.kind != iface || s.spring != nil && len(s.spring.beans) > 0 {
		return
	}
	for _, base := range s.bases {
		full := base
		if name := b.imports[base]; name != "" {
			full = name
		}
		if strings.HasPrefix(full, "org.springframework.data.") && strings.HasSuffix(full, "Repository") {
			s.spring = &springInfo{beans: []string{beanName(s.name)}}
			b.beans = append(b.beans, s)
			return
		}
	}
}

// Only constructors and framework-created arguments are injection sites.
// In particular, ordinary controller parameters may represent request data.
func (b *builder) springParameter(s *symbol, n, scope *node) {
	switch n.Kind() {
	case "class_parameter":
		if b.components[s.owner] == nil {
			return
		}
	case "parameter", "formal_parameter":
		if scope == nil {
			return
		}
		if scope.Kind() == "constructor_declaration" {
			if b.components[s.owner] == nil {
				return
			}
		} else {
			id := scope.ChildByFieldName("name")
			if id == nil {
				return
			}
			fn := b.declarations[id.StartByte()]
			if fn == nil || fn.spring == nil || !fn.spring.injection && len(fn.spring.beans) == 0 {
				return
			}
		}
	default:
		return
	}
	if s.spring == nil {
		s.spring = &springInfo{}
	}
	s.spring.injection = true
}

type injectedField struct {
	owner, name, qualifier string
}

func (b *builder) recordAssignment(n *node, owner string) {
	left, right := n.ChildByFieldName("left"), n.ChildByFieldName("right")
	if left == nil || right == nil || right.Kind() != "identifier" {
		return
	}
	if left.Kind() == "field_access" {
		if b.text(left.ChildByFieldName("object")) != "this" {
			return
		}
		left = left.ChildByFieldName("field")
	}
	if left == nil || left.Kind() != "identifier" {
		return
	}
	param := b.local(b.text(right), b.position(right.StartPosition()))
	if param != nil && param.spring != nil && param.spring.injection {
		b.injections = append(b.injections, injectedField{owner, b.text(left), param.spring.qualifier})
	}
}

func (b *builder) linkInjections() {
	for _, link := range b.injections {
		for _, s := range b.symbols {
			if s.owner == link.owner && s.kind == field && s.name == link.name {
				if s.spring == nil {
					s.spring = &springInfo{}
				}
				s.spring.injection = true
				s.spring.qualifier = link.qualifier
			}
		}
	}
}
