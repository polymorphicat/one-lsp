package lexical

import (
	"testing"
)

func TestSQLSeparateMigrationInvalidatesColumn(t *testing.T) {
	const catalog = "file:///src/catalog.sql"
	const change = "file:///src/migration.sql"
	const query = "file:///src/query.sql"
	const ddl = "CREATE TABLE shop.items (id INT);"
	const sql = "SELECT x.id FROM shop.items AS x;"
	column := renamePosition("SELECT x.")
	decl := renamePosition("CREATE TABLE shop.items (")
	for _, migration := range []string{
		"ALTER TABLE shop.items DROP COLUMN id;",
		"DROP TABLE shop.items;",
	} {
		for _, cached := range []bool{false, true} {
			idx := namespaceProject(t, map[string]string{
				catalog:                       ddl,
				query:                         sql,
				change:                        migration,
				"file:///other/migration.sql": migration,
				"file:///src/archive.sql":     "DROP TABLE archive.items;",
			}, cached)
			original := idx.DiskFile(query)
			check := func(blocked bool) {
				t.Helper()
				defs := idx.Definition(query, column)
				refs := idx.References(t.Context(), catalog, decl, false)
				if blocked {
					if len(defs) != 0 || len(refs) != 0 {
						t.Errorf("cached=%v %q retained old column: defs %v refs %v", cached, migration, defs, refs)
					}
				} else if len(defs) != 1 || defs[0].URI != catalog || defs[0].Range.Start != decl ||
					len(refs) != 1 || refs[0].URI != query || refs[0].Range.Start != column {
					t.Errorf("cached=%v removing %q did not restore column: defs %v refs %v", cached, migration, defs, refs)
				}
				if idx.DiskFile(query) != original {
					t.Error("changing a migration replaced the query scan")
				}
			}
			check(true)
			idx.Remove(change)
			check(false)
			if err := idx.Update(change, []byte(migration)); err != nil || idx.Partial(change) {
				t.Fatalf("adding migration: %v %v", err, idx.Problems(change))
			}
			check(true)
		}
	}
}

func TestSQLDropBeforeCreate(t *testing.T) {
	const catalog = "file:///src/reset.sql"
	const query = "file:///src/query.sql"
	const prefix = "DROP TABLE IF EXISTS shop.items;\nCREATE TABLE shop.items ("
	idx := namespaceProject(t, map[string]string{
		catalog: prefix + "id INT);",
		query:   "SELECT id FROM shop.items;",
	}, true)
	got := idx.Definition(query, renamePosition("SELECT "))
	if len(got) != 1 || got[0].URI != catalog || got[0].Range.Start != renamePosition(prefix) {
		t.Fatalf("earlier DROP masked a later CREATE in the same script: %v", got)
	}
}
