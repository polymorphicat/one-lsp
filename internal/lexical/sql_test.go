package lexical

import (
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestSQLSchemaNavigation(t *testing.T) {
	const catalog = "file:///src/ddl/catalog.sql"
	const query = "file:///src/queries/orders.sql"
	const archive = "file:///src/ddl/archive.sql"
	files := map[string]string{
		catalog: `CREATE TABLE Sales.Orders (
    Order_Id INTEGER PRIMARY KEY,
    total NUMERIC(12,2)
);`,
		archive:                         `CREATE TABLE archive.orders (order_id INT, retired INT);`,
		"file:///other/ddl/catalog.sql": `CREATE TABLE sales.orders (order_id INT);`,
		query: `SELECT /* 😀 */ o.ORDER_ID AS code, a.retired
FROM SALES.orders AS o
JOIN archive.orders a ON o.order_id = a.order_id
WHERE o.Order_Id > 0
ORDER BY code;`,
	}
	at := func(uri, needle string) protocol.Position {
		t.Helper()
		before, _, ok := strings.Cut(files[uri], needle)
		if !ok {
			t.Fatal("missing test position", needle)
		}
		return renamePosition(before)
	}
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, files, cached)
		for _, tc := range []struct{ use, uri, decl string }{
			{"ORDER_ID AS", catalog, "Order_Id"},
			{"orders AS", catalog, "Orders"},
			{"retired", archive, "retired"},
			{"o.ORDER_ID", query, "o\nJOIN"},
			{"code;", query, "code,"},
		} {
			got := idx.Definition(query, at(query, tc.use))
			if len(got) != 1 || got[0].URI != tc.uri || got[0].Range.Start != at(tc.uri, tc.decl) {
				t.Errorf("%q: got %v, want %s %q", tc.use, got, tc.uri, tc.decl)
			}
		}
		checkMember(t, idx, files, memberCase{catalog, "total", "Sales.Orders", 8})
		if scope := idx.ScopeAt(protocol.FilePath(query), at(query, "ORDER_ID AS")); scope != Namespace {
			t.Fatalf("expected a namespace lookup, got %v", scope)
		}
		refs := idx.References(t.Context(), catalog, at(catalog, "Order_Id"), false)
		if len(refs) != 3 {
			t.Fatalf("unexpected references %v", refs)
		}
		for i, needle := range []string{"ORDER_ID AS", "order_id =", "Order_Id >"} {
			if refs[i].URI != query || refs[i].Range.Start != at(query, needle) {
				t.Errorf("wrong reference for %s: %v", needle, refs[i])
			}
		}
		// A second declaration invalidates the owner, even when it lacks
		// the selected column. Removing it must not require a caller reparse.
		const duplicate = "file:///src/ddl/other.sql"
		if err := idx.Update(duplicate, []byte("CREATE TABLE sales.orders (different INT);")); err != nil {
			t.Fatal(err)
		}
		for _, use := range []string{"orders AS", "ORDER_ID AS"} {
			if got := idx.Definition(query, at(query, use)); len(got) != 0 {
				t.Errorf("ambiguous table %q: %v", use, got)
			}
		}
		idx.Remove(duplicate)
		if got := idx.References(t.Context(), query, at(query, "ORDER_ID AS"), false); !slices.Equal(got, refs) {
			t.Errorf("references after removing duplicate: %v", got)
		}
		if err := idx.Update(catalog, []byte("CREATE TABLE Sales.Orders (changed INT);")); err != nil {
			t.Fatal(err)
		}
		if got := idx.Definition(query, at(query, "ORDER_ID AS")); len(got) != 0 {
			t.Errorf("stale column %v", got)
		}
	}
}

func TestSQLScopes(t *testing.T) {
	const uri = "file:///src/query.sql"
	// @ marks a use. ~ marks its definition in the same file, if any.
	for _, tc := range []struct{ name, sql string }{
		{"file local table", `CREATE TABLE ~items(id INT); SELECT id FROM @ITEMS;`},
		{"bare column", `CREATE TABLE items(~id INT); SELECT @id FROM items;`},
		{"qualified column", `CREATE TABLE shop.items(~id INT); SELECT shop.items.@id FROM shop.items;`},
		{"qualified wildcard", `SELECT @i.* FROM shop.items AS ~i;`},
		{"nested alias", `SELECT i.id FROM items i WHERE EXISTS (SELECT @i.id FROM other AS ~i);`},
		{"derived output", `SELECT r.@cost FROM (SELECT price AS ~cost FROM products) AS r;`},
		{"cte shadows table", `CREATE TABLE items(id INT); WITH ~items AS (SELECT id FROM items) SELECT * FROM @items;`},
		{"cte input", `CREATE TABLE ~items(id INT); WITH items AS (SELECT id FROM @items) SELECT * FROM items;`},
		{"cte output", `WITH items AS (SELECT 1 AS ~sku) SELECT i.@sku FROM items i;`},
		{"cte argument", `WITH items(~sku) AS (SELECT 1) SELECT @sku FROM items;`},
		{"cte chain", `CREATE TABLE items(~id INT); WITH x AS (SELECT id FROM items), y AS (SELECT x.id FROM x) SELECT y.@id FROM y;`},
		{"cte statement boundary", `CREATE TABLE ~items(id INT); WITH items AS (SELECT 1 AS id) SELECT * FROM items; SELECT * FROM @items;`},
		{"quote exact", `CREATE TABLE app."Items" ("~Key" INT); SELECT i."@Key" FROM app."Items" i;`},
		{"quote dot", `CREATE TABLE "one.two"."items" ("~a.b" INT); SELECT x."@a.b" FROM "one.two"."items" x;`},
		{"quote case", `CREATE TABLE app."Items" ("Key" INT); SELECT i."@key" FROM app."Items" i;`},
		{"quote mode", `CREATE TABLE app."items" (id INT); SELECT i.@id FROM app.items i;`},
		{"literal", `CREATE TABLE items(id INT); SELECT '@id' FROM items;`},
		{"function", `CREATE TABLE items(id INT); SELECT @id(1) FROM items;`},
		{"search path", `CREATE TABLE shop.items(id INT); SELECT * FROM @items;`},
		{"other schema", `CREATE TABLE shop.items(id INT); SELECT i.@id FROM store.items AS i;`},
		{"database qualifier", `CREATE TABLE shop.items(id INT); SELECT i.@id FROM db.shop.items AS i;`},
		{"alias hides table", `CREATE TABLE items(id INT); SELECT items.@id FROM items AS i;`},
		{"alias leakage", `CREATE TABLE items(id INT); SELECT i.id FROM items i; SELECT @i.id FROM items;`},
		{"cte hides columns", `CREATE TABLE items(id INT); WITH items AS (SELECT 1 AS sku) SELECT i.@id FROM items i;`},
		{"duplicate columns", `CREATE TABLE items(id INT, ID INT); SELECT @id FROM items;`},
		{"duplicate alias", `CREATE TABLE items(id INT); SELECT i.@id FROM items i JOIN other i ON 1 = 1;`},
		{"ambiguous join", `CREATE TABLE items(id INT); SELECT @id FROM items i JOIN unknown_table j ON i.id = j.id;`},
		{"cross join", `CREATE TABLE items(id INT); SELECT @id FROM items CROSS JOIN other;`},
		{"lateral join", `CREATE TABLE items(id INT); SELECT @id FROM items CROSS JOIN LATERAL fn(1) t;`},
		{"changed schema", `CREATE TABLE items(id INT); ALTER TABLE items DROP COLUMN id; SELECT @id FROM items;`},
		{"dropped table", `CREATE TABLE shop.items(id INT); DROP TABLE shop.items; SELECT * FROM shop.@items;`},
		{"wildcard conflict", `CREATE TABLE items(id INT, total INT); SELECT id AS total, * FROM items ORDER BY @total;`},
		{"recursive cte", `CREATE TABLE items(id INT); WITH RECURSIVE items AS (SELECT id FROM items) SELECT @id FROM items;`},
		{"set operation", `CREATE TABLE items(id INT); SELECT @id FROM items UNION SELECT id FROM others;`},
		{"renamed columns", `CREATE TABLE items(id INT); SELECT i.@id FROM items AS i(sku);`},
		{"backticks", "CREATE TABLE items(id INT); SELECT t.@id FROM `items` t;"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			position := func(marker string) protocol.Position {
				before, _, _ := strings.Cut(tc.sql, marker)
				return renamePosition(strings.NewReplacer("@", "", "~", "").Replace(before))
			}
			text := strings.NewReplacer("@", "", "~", "").Replace(tc.sql)
			idx := namespaceProject(t, map[string]string{
				uri:                         text,
				"file:///src/unrelated.sql": "CREATE TABLE items(id INT);",
			}, false)
			use := position("@")
			got := idx.Definition(uri, use)
			if !strings.Contains(tc.sql, "~") {
				if len(got) != 0 {
					t.Fatalf("unexpected jump %v", got)
				}
				return
			}
			want := position("~")
			if len(got) != 1 || got[0].URI != uri || got[0].Range.Start != want {
				t.Fatalf("got %v, want %v", got, want)
			}
			refs := idx.References(t.Context(), uri, want, false)
			if !slices.ContainsFunc(refs, func(r protocol.Location) bool { return r.URI == uri && r.Range.Start == use }) {
				t.Fatalf("missing reference at %v: %v", use, refs)
			}
		})
	}
}
