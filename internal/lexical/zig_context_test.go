package lexical

import (
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

const zigContextTypes = `pub const Key = struct {
    id: u8,
    pub fn init(id: u8) !Key { return .{ .id = id }; }
    pub fn tag(self: Key) u8 { return self.id; }
};
pub const Value = struct {
    n: u8,
    pub fn init(n: u8) !Value { return .{ .n = n }; }
    pub fn tag(self: Value) u8 { return self.n; }
};`

const zigContextCaller = `const std = @import("std");
const api = @import("records.zig");
const Row = struct { key: api.Key, value: api.Value };
const Dest = struct { key: ?api.Key, value: api.Value };
const Choice = union(enum) { key: api.Key, value: api.Value };
const Entries = std.array_hash_map.Auto(api.Key, api.Value);
pub fn fill(gpa: std.mem.Allocator, dest: *Dest, rows: *std.ArrayList(Row), entries: *Entries) !Choice {
    dest.key = try .init(1);
    dest.value = try .init(2);
    try entries.put(gpa, try .init(3), try .init(4));
    try rows.append(gpa, .{ .key = try .init(5), .value = try .init(6) });
    entries.putAssumeCapacity(try .init(7), try .init(8));
    rows.appendAssumeCapacity(.{ .key = try .init(9), .value = try .init(10) });
    return .{ .key = try .init(11) };
}
pub fn allocated(gpa: std.mem.Allocator) !u8 {
    const row = try gpa.create(Row);
    defer gpa.destroy(row);
    row.* = .{ .key = try .init(12), .value = try .init(13) };
    return row.key.tag() + row.value.tag();
}
pub fn insert(gpa: std.mem.Allocator, values: *std.array_list.Managed(api.Value), entries: *Entries) !void {
    try values.append(try .init(14));
    values.appendAssumeCapacity(try .init(15));
    try entries.putNoClobber(gpa, try .init(16), try .init(17));
    entries.putAssumeCapacityNoClobber(try .init(18), try .init(19));
}
pub fn select(source: union(enum) {
    left: struct { item: api.Key },
    right: struct { item: api.Value },
}) u8 {
    return switch (source) {
        .left => |left| left.item.tag(),
        .right => |right| right.item.tag(),
    };
}`

func TestZigResultLocations(t *testing.T) {
	const app, lib = "file:///src/app.zig", "file:///src/records.zig"
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, map[string]string{app: zigContextCaller, lib: zigContextTypes, "file:///decoy/records.zig": zigContextTypes}, cached)
		for _, c := range []struct {
			decl string
			uses []string
		}{
			{"init(id:", []string{".init(1)", ".init(3)", ".init(5)", ".init(7)", ".init(9)", ".init(11)", ".init(12)", ".init(16)", ".init(18)"}},
			{"init(n:", []string{".init(2)", ".init(4)", ".init(6)", ".init(8)", ".init(10)", ".init(13)", ".init(14)", ".init(15)", ".init(17)", ".init(19)"}},
			{"tag(self: Key)", []string{"row.key.tag", "left.item.tag"}},
			{"tag(self: Value)", []string{"row.value.tag", "right.item.tag"}},
		} {
			target := zigAt(zigContextTypes, c.decl)
			var want []protocol.Position
			for _, use := range c.uses {
				at := zigSite(zigContextCaller, use)
				if got := idx.Definition(app, at); len(got) != 1 || got[0].URI != lib || got[0].Range.Start != target {
					t.Errorf("cached=%v %s resolved to %v, want %s", cached, use, got, c.decl)
				}
				want = append(want, at)
			}
			var refs []protocol.Position
			for _, loc := range idx.References(t.Context(), lib, target, false) {
				if loc.URI != app {
					t.Errorf("unexpected caller: %v", loc)
				}
				refs = append(refs, loc.Range.Start)
			}
			if !slices.Equal(refs, want) {
				t.Errorf("cached=%v %s references %v, want %v", cached, c.decl, refs, want)
			}
		}
		// The caller's cached paths must follow a replaced supplier.
		if err := idx.Update(lib, []byte(strings.Replace(zigContextTypes, "fn init(id:", "fn build(id:", 1))); err != nil {
			t.Fatal(err)
		}
		if got := idx.Definition(app, zigSite(zigContextCaller, ".init(5)")); len(got) != 0 {
			t.Errorf("stale key constructor: %v", got)
		}
	}
}

func TestZigManagedArrayHashMapSlots(t *testing.T) {
	// The older managed map stores its allocator. Its first argument is
	// already the key, unlike array_hash_map.Auto or AutoArrayHashMapUnmanaged.
	const app, lib = "file:///src/app.zig", "file:///src/records.zig"
	const source = `const std = @import("std");
const api = @import("records.zig");
fn add(table: *std.AutoArrayHashMap(api.Key, api.Value)) !void {
    try table.put(try .init(1), try .init(2));
    _ = table.pop().?.key.tag();
}`
	idx := namespaceProject(t, map[string]string{app: source, lib: zigContextTypes}, true)
	for _, c := range []struct{ mark, decl string }{
		{".init(1)", "init(id:"},
		{".init(2)", "init(n:"},
		{".key.tag", "tag(self: Key)"},
	} {
		if hits := idx.Definition(app, zigSite(source, c.mark)); len(hits) != 1 || hits[0].URI != lib || hits[0].Range.Start != zigAt(zigContextTypes, c.decl) {
			t.Errorf("wrong binding for %s: %v", c.mark, hits)
		}
	}
}

func TestZigResultLocationsRejectUnprovenTypes(t *testing.T) {
	const app, lib = "file:///src/app.zig", "file:///src/records.zig"
	const source = `const api = @import("records.zig");
const std = @import("std");
const Custom = struct {
    fn append(_: *Custom, value: api.Value) void { _ = value; }
    fn create(_: *Custom, comptime T: type) api.Value { _ = T; return .{ .n = 1 }; }
};
fn check(unknown: anytype, custom: *Custom, key: api.Key, value: api.Value,
         entries: *std.array_hash_map.Auto(api.Key, api.Value), list: *std.ArrayList(api.Key)) !void {
    custom.append(try .init(20));
    _ = custom.create(api.Key).tag();
    _ = unknown.create(api.Key).tag();
    unknown.slot = try .init(21);
    try unknown.append(try .init(22));
    try entries.put(try .init(23), key, value);
    try list.append(try .init(24), key);
    list.unknown(try .init(25));
    _ = key.init(26);
    _ = .init(27);
}
fn other(input: union(enum) { left: struct { item: api.Value }, right: void }) u8 {
    return switch (input) {
        .left => |left| left.item.tag(),
        .right => 0,
    };
}`
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, map[string]string{app: source, lib: zigContextTypes}, cached)
		for _, mark := range []string{"unknown.create(api.Key).tag", ".init(21)", ".init(22)", ".init(23)", ".init(24)", ".init(25)", "key.init(26)", ".init(27)"} {
			if hits := idx.Definition(app, zigSite(source, mark)); len(hits) != 0 {
				t.Errorf("guessed %s: %v", mark, hits)
			}
		}
		for _, c := range []struct{ mark, decl string }{
			{".init(20)", "init(n:"},
			{"custom.create(api.Key).tag", "tag(self: Value)"},
			{"left.item.tag", "tag(self: Value)"},
		} {
			if hits := idx.Definition(app, zigSite(source, c.mark)); len(hits) != 1 || hits[0].URI != lib || hits[0].Range.Start != zigAt(zigContextTypes, c.decl) {
				t.Errorf("wrong receiver for %s: %v", c.mark, hits)
			}
		}
		for _, name := range []string{"init(id:", "tag(self: Key)"} {
			if refs := idx.References(t.Context(), lib, zigAt(zigContextTypes, name), false); len(refs) != 0 {
				t.Errorf("unrelated %s references: %v", name, refs)
			}
		}
	}
}
