package lexical

import (
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// Tables without an explicit schema and the outputs of a WITH clause live
// only in the current scan. Cross-file references retain a schema/table key,
// never a path or a guess about the database search path.
type sqlScanner struct {
	*builder
	columns map[protocol.Range]*scope
}

const sqlColumn = "\x00\x00"

func (b *builder) scanSQL(root *ts.Node) {
	s := sqlScanner{builder: b, columns: make(map[protocol.Range]*scope)}
	s.statements(root)
	// An ALTER or DROP can live in a different file from both the table
	// and its users. Publish an ambiguity only if no CREATE superseded it
	// in this script. A lookup can then invalidate and restore on edits
	// without rescanning every consumer.
	for key, t := range s.top.names {
		if t.module == ambiguous && strings.ContainsRune(key, 0) {
			s.exports[key] = t
		}
	}
}

func (s *sqlScanner) statements(n *ts.Node) {
	for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
		child := n.NamedChild(i)
		switch child.Kind() {
		case "transaction":
			s.statements(child)
		case "statement":
			// The grammar can recover an unsupported join as an ERROR
			// just after an otherwise complete SELECT.
			if next := child.NextSibling(); child.HasError() || next != nil && next.IsError() {
				continue
			}
			for j, size := uint(0), child.NamedChildCount(); j < size; j++ {
				switch part := child.NamedChild(j); part.Kind() {
				case "create_table":
					s.create(part)
				case "alter_table", "drop_table", "create_view":
					s.invalidate(part)
				case "select":
					s.query(child, s.top)
				}
			}
		}
	}
}

func sqlChild(n *ts.Node, kind string) *ts.Node {
	for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
		if c := n.NamedChild(i); c.Kind() == kind {
			return c
		}
	}
	return nil
}

// Fold simple unquoted identifiers. Keep double-quoted spelling and case
// distinct. The grammar calls a quoted name in a column definition a literal.
// Other literals and dialect-specific quoting conventions are not identifiers.
func (s *sqlScanner) name(n *ts.Node) string {
	raw := s.text(n)
	if len(raw) > 2 && raw[0] == '"' && raw[len(raw)-1] == '"' && !strings.ContainsAny(raw[1:len(raw)-1], "\"\x00\r\n") {
		return raw
	}
	if raw == "" || n.Kind() != "identifier" {
		return ""
	}
	for i, r := range raw {
		if r != '_' && !(r >= 'a' && r <= 'z') && !(r >= 'A' && r <= 'Z') && !(i > 0 && (r >= '0' && r <= '9' || r == '$')) {
			return ""
		}
	}
	return strings.ToLower(raw)
}

func (s *sqlScanner) object(obj *ts.Node) (*ts.Node, string) {
	if obj == nil || obj.ChildByFieldName("database") != nil {
		return nil, ""
	}
	id := obj.ChildByFieldName("name")
	key := s.name(id)
	if schema := obj.ChildByFieldName("schema"); schema != nil {
		prefix := s.name(schema)
		if key == "" || prefix == "" {
			return nil, ""
		}
		// A quoted identifier itself can contain dots.
		key = prefix + "\x00" + key
	}
	return id, key
}

func (s *sqlScanner) identifierSpan(id *ts.Node) protocol.Range {
	span := s.span(id)
	if s.src[id.StartByte()] == '"' {
		span.Start.Character++
		span.End.Character--
	}
	return span
}

func (s *sqlScanner) link(id *ts.Node, target binding) {
	if id != nil && target != (binding{}) && target.module != ambiguous {
		s.refs = append(s.refs, ref{s.identifierSpan(id), target})
	}
}

func (s *sqlScanner) declare(id *ts.Node) binding {
	target := binding{span: s.identifierSpan(id)}
	s.refs = append(s.refs, ref{target.span, target})
	return target
}

func sqlPut(names *scope, key string, target binding) {
	if _, exists := names.names[key]; exists {
		target = binding{module: ambiguous}
	}
	names.put(key, target)
}

// Do not infer a migration order across files. Within the current script,
// a schema change makes an earlier column list unsafe to reuse.
func (s *sqlScanner) invalidate(n *ts.Node) {
	_, key := s.object(sqlChild(n, "object_reference"))
	if key == "" {
		return
	}
	if strings.ContainsRune(key, 0) {
		s.top.put(key, binding{module: ambiguous})
	} else {
		delete(s.top.names, key)
	}
}

func (s *sqlScanner) create(table *ts.Node) {
	obj := sqlChild(table, "object_reference")
	id, key := s.object(obj)
	defs := sqlChild(table, "column_definitions")
	if key == "" {
		return
	}
	if defs == nil || sqlChild(table, "keyword_temp") != nil || sqlChild(table, "keyword_temporary") != nil {
		s.invalidate(table)
		return
	}
	decl := s.declare(id)
	display := s.text(id)
	exported := strings.ContainsRune(key, 0)
	exports := scope{names: s.exports}
	fields := &scope{}
	if exported {
		delete(s.top.names, key)
		display = s.text(obj.ChildByFieldName("schema")) + "." + display
		sqlPut(&exports, key, decl)
	} else {
		sqlPut(s.top, key, decl)
		s.columns[decl.span] = fields
	}
	s.outline = append(s.outline, symbol{display, 23, decl.span})
	for i, count := uint(0), defs.NamedChildCount(); i < count; i++ {
		col := defs.NamedChild(i)
		if col.Kind() != "column_definition" {
			continue
		}
		id := col.ChildByFieldName("name")
		name := s.name(id)
		if name == "" {
			continue
		}
		field := s.declare(id)
		s.addMember(display, symbol{strings.Trim(s.text(id), "\""), 8, field.span})
		if exported {
			sqlPut(&exports, key+sqlColumn+name, field)
		} else {
			sqlPut(fields, name, field)
		}
	}
}

// Check the owner before the column. Two scripts may declare the same table
// with different columns, in which case even a unique column is inconclusive.
func (idx *Index) sqlTarget(f *file, key string) protocol.Location {
	root := idx.root(f.dir)
	if root == "" && len(idx.roots) > 0 {
		return protocol.Location{}
	}
	table, _, field := strings.Cut(key, sqlColumn)
	owner, unique := idx.memberAt(f, root, table, protocol.Location{})
	if !unique || owner.URI == "" || !field {
		return owner
	}
	decl, ok := idx.files[protocol.FilePath(owner.URI)].exports[key]
	if !ok || decl.module != "" {
		return protocol.Location{}
	}
	return protocol.Location{URI: owner.URI, Range: decl.span}
}

// A table alias is a declaration in its own right. Its columns still refer
// to the source relation, which can be a table, a CTE or a derived query.
type sqlSource struct {
	qualifier binding
	table     binding
}

type sqlQuery struct {
	*sqlScanner
	ctes     *scope
	rows     map[string]sqlSource
	sole     binding
	count    int
	output   scope
	wildcard bool
}

func (s *sqlScanner) query(n *ts.Node, outer *scope) *scope {
	selectNode := sqlChild(n, "select")
	if selectNode == nil || sqlChild(n, "keyword_recursive") != nil {
		return nil
	}
	q := sqlQuery{sqlScanner: s, ctes: &scope{parent: outer}, rows: make(map[string]sqlSource)}
	for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
		if child := n.NamedChild(i); child.Kind() == "cte" {
			q.cte(child)
		}
	}
	// FROM determines the names visible even in the preceding SELECT list.
	from := sqlChild(n, "from")
	if from != nil {
		for i, count := uint(0), from.NamedChildCount(); i < count; i++ {
			switch c := from.NamedChild(i); c.Kind() {
			case "relation":
				q.relation(c)
			case "join", "cross_join":
				q.relation(sqlChild(c, "relation"))
				q.expression(c.ChildByFieldName("predicate"))
			case "lateral_join", "lateral_cross_join":
				q.relation(c)
			}
		}
	}
	if list := sqlChild(selectNode, "select_expression"); list != nil {
		for i, count := uint(0), list.NamedChildCount(); i < count; i++ {
			if term := list.NamedChild(i); term.Kind() == "term" {
				q.project(term)
			}
		}
	}
	if from != nil {
		for i, count := uint(0), from.NamedChildCount(); i < count; i++ {
			switch c := from.NamedChild(i); c.Kind() {
			case "where", "group_by", "order_by", "having":
				q.expression(c)
			}
		}
	}
	if q.wildcard {
		return nil
	}
	return &q.output
}

func (q *sqlQuery) cte(n *ts.Node) {
	id := sqlChild(n, "identifier")
	key := q.name(id)
	if key == "" {
		return
	}
	var columns *scope
	// A nonrecursive CTE sees earlier siblings and the outer scope, but
	// does not hide the source of its own SELECT.
	if statement := sqlChild(n, "statement"); statement != nil {
		columns = q.query(statement, q.ctes)
	}
	if n.ChildByFieldName("argument") != nil {
		columns = &scope{}
		for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
			arg := n.NamedChild(i)
			if arg.Kind() == "identifier" && arg.Id() != id.Id() {
				if name := q.name(arg); name != "" {
					sqlPut(columns, name, q.declare(arg))
				}
			}
		}
	}
	table := q.declare(id)
	sqlPut(q.ctes, key, table)
	q.columns[table.span] = columns
}

func (q *sqlQuery) expose(key string, source sqlSource) {
	if key == "" {
		return
	}
	if _, exists := q.rows[key]; exists {
		source = sqlSource{}
	}
	q.rows[key] = source
}

func (q *sqlQuery) relation(n *ts.Node) {
	q.count++
	if n == nil {
		return
	}
	id, key := q.object(sqlChild(n, "object_reference"))
	if q.completionAt(id) && key != "" && !strings.ContainsAny(key, "\"\x00") {
		q.use(id, visibleNames(q.ctes), key, "")
	}
	var source sqlSource
	if key != "" {
		if local, ok := q.ctes.lookup(key); ok {
			source.table = local
		} else if strings.ContainsRune(key, 0) {
			source.table = binding{module: qualified, name: key}
		}
	}
	q.link(id, source.table)
	source.qualifier = source.table
	alias := n.ChildByFieldName("alias")
	if alias != nil {
		key = q.name(alias)
		if key != "" {
			source.qualifier = q.declare(alias)
		}
	}
	if sub := sqlChild(n, "subquery"); sub != nil {
		columns := q.query(sub, q.ctes)
		if source.qualifier != (binding{}) {
			source.table = source.qualifier
			q.columns[source.table.span] = columns
		}
	}
	// A relation column alias list can replace the source's visible names.
	if sqlChild(n, "list") != nil {
		source.table = binding{}
	}
	q.sole = source.table
	q.expose(key, source)
	if _, short, ok := strings.Cut(key, "\x00"); ok {
		q.expose(short, source)
	}
}

func (q *sqlQuery) project(term *ts.Node) {
	value := term.ChildByFieldName("value")
	if value == nil {
		return
	}
	target := q.expression(value)
	if value.Kind() == "all_fields" {
		q.wildcard = true
	}
	if alias := term.ChildByFieldName("alias"); alias != nil {
		if name := q.name(alias); name != "" {
			sqlPut(&q.output, name, q.declare(alias))
		}
	} else if value.Kind() == "field" {
		if name := q.name(value.ChildByFieldName("name")); name != "" {
			sqlPut(&q.output, name, target)
		}
	}
}

func (q *sqlQuery) expression(n *ts.Node) binding {
	if n == nil {
		return binding{}
	}
	switch n.Kind() {
	case "field", "all_fields":
		return q.field(n)
	case "subquery":
		q.query(n, q.ctes)
	default:
		for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
			q.expression(n.NamedChild(i))
		}
	}
	return binding{}
}

func (q *sqlQuery) field(n *ts.Node) binding {
	var table binding
	id := n.ChildByFieldName("name")
	name := q.name(id)
	if obj := sqlChild(n, "object_reference"); obj != nil {
		receiver, key := q.object(obj)
		source := q.rows[key]
		q.link(receiver, source.qualifier)
		table = source.table
	} else if name != "" {
		// Only a standalone ORDER BY name can select an output alias.
		if n.Parent().Kind() == "order_target" {
			if output, ok := q.output.lookup(name); ok {
				if q.wildcard {
					return binding{}
				}
				q.link(id, output)
				return output
			}
		}
		if q.count == 1 {
			table = q.sole
		}
	}
	if name == "" || table == (binding{}) || table.module == ambiguous {
		return binding{}
	}
	var target binding
	if table.module == qualified {
		target = binding{module: qualified, name: table.name + sqlColumn + name}
	} else {
		fields := q.columns[table.span]
		if q.completionAt(id) && fields != nil && !strings.HasPrefix(name, "\"") {
			q.use(id, fields, sqlColumn+name, "")
		}
		target, _ = fields.lookup(name)
	}
	q.link(id, target)
	return target
}
