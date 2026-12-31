package lexical

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

const zigBranchTypes = `pub const Value = struct {
    pub fn read(self: Value) u8 { _ = self; return 1; }
};
pub const Other = struct {
    pub fn read(self: Other) u8 { _ = self; return 2; }
};
pub const Alias = Value;
pub const Event = union(enum) {
    fresh: Value,
    saved: Alias,
    wrapped: struct { value: Value },
    different: Other,
};
pub fn load() !Value { return .{}; }`

func zigSite(source, marker string) protocol.Position {
	at := zigAt(source, marker)
	at.Character += uint32(strings.LastIndexByte(marker, '.') + 1)
	return at
}

// Check the complete caller set too. A same-named method on a second type or
// an imported lookalike must never show up in references or rename edits.
func checkZigCalls(t *testing.T, idx *Index, app, source, lib, types string, good, bad []string) {
	t.Helper()
	target := zigAt(types, "read(self: Value)")
	var want []protocol.Position
	for _, use := range good {
		at := zigSite(source, use)
		got := idx.Definition(app, at)
		if len(got) != 1 || got[0].URI != lib || got[0].Range.Start != target {
			t.Errorf("%s resolved to %v, want Value.read", use, got)
		}
		want = append(want, at)
	}
	for _, use := range bad {
		if got := idx.Definition(app, zigSite(source, use)); len(got) != 0 {
			t.Errorf("%s unexpectedly resolved to %v", use, got)
		}
	}
	got := idx.References(t.Context(), lib, target, false)
	slices.SortFunc(want, protocol.Compare)
	if len(got) != len(want) {
		t.Fatalf("got %d references, want %d: %v", len(got), len(want), got)
	}
	for i, loc := range got {
		if loc.URI != app || loc.Range.Start != want[i] {
			t.Errorf("reference %d: got %v, want %v", i, loc, want[i])
		}
	}
	_, _, edits, err := idx.RenameSites(t.Context(), lib, target, "inspect", func(uri string) (string, error) {
		if uri == app {
			return source, nil
		}
		if uri == lib {
			return types, nil
		}
		return "", fmt.Errorf("unexpected rename target %s", uri)
	})
	if err != nil || len(edits) != len(want)+1 {
		t.Errorf("unexpected rename edits %v: %v", edits, err)
	}
}

func TestZigBranchReceivers(t *testing.T) {
	const app = "file:///src/app.zig"
	const lib = "file:///src/types.zig"
	const source = `const api = @import("types.zig");
const fake = @import("decoy.zig");
fn use(event: api.Event, flag: bool, base: api.Value, other: api.Other, unknown: anytype, twin: fake.Value) void {
    const extracted = switch (event) {
        .wrapped => |item| item.value,
        .different => { _ = other; return; },
        else => return,
    };
    _ = extracted.read();
    switch (event) {
        .fresh, // equivalent types
        .saved, => |item| { _ = item.read(); },
        else => {},
    }
    const selected, const bit = switch (event) {
        .wrapped => |msg| switch (flag) {
            true => result: {
                const v = msg.value;
                break :result .{ v, true };
            },
            false => .{ base, false },
        },
        else => .{ base, false },
    };
    _ = selected.read();
    _ = bit.read();
    const loaded = api.load() catch |err| { _ = err; return; };
    _ = loaded.read();
    const action = struct {
        fn run(local: api.Value) void { _ = local.read(); }
    }.run;
    _ = action;
    _ = local.read();
    _ = item.read();
    switch (event) {
        inline .fresh, .different => |payload| { _ = payload.read(); },
        else => {},
    }
    const mixed = switch (flag) { true => base, false => twin };
    _ = mixed.read();
    const uncertain = switch (flag) { true => base, false => unknown };
    _ = uncertain.read();
    const first, const second = switch (flag) {
        true => .{ base, base },
        false => .{ other, base },
    };
    _ = first.read();
    _ = second.read();
    const conflict = choice: {
        if (flag) break :choice other;
        break :choice base;
    };
    _ = conflict.read();
    const unsafe = api.load() catch other;
    _ = unsafe.read();
    _ = other.read();
}`
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, map[string]string{app: source, lib: zigBranchTypes, "file:///src/decoy.zig": zigBranchTypes}, cached)
		good := []string{"extracted.read", "item.read(); },", "selected.read", "loaded.read", "local.read(); }", "second.read"}
		bad := []string{"bit.read", "local.read();\n    _ = item", "item.read();\n    switch", "payload.read", "mixed.read", "uncertain.read", "first.read", "conflict.read", "unsafe.read"}
		checkZigCalls(t, idx, app, source, lib, zigBranchTypes, good, bad)
		// The unchanged caller must also see a changed alias, removed
		// declaration and restored supplier after a cache round trip.
		edit := strings.Replace(zigBranchTypes, "Alias = Value", "Alias = Other", 1)
		if err := idx.Update(lib, []byte(edit)); err != nil {
			t.Fatal(err)
		}
		if got := idx.Definition(app, zigSite(source, good[1])); len(got) != 0 {
			t.Errorf("stale grouped capture %v", got)
		}
		idx.Remove(lib)
		for _, marker := range good {
			if got := idx.Definition(app, zigSite(source, marker)); len(got) != 0 {
				t.Errorf("missing supplier at %s: %v", marker, got)
			}
		}
		if err := idx.Update(lib, []byte(zigBranchTypes)); err != nil {
			t.Fatal(err)
		}
		checkZigCalls(t, idx, app, source, lib, zigBranchTypes, good, bad)
	}
}

func TestZigCollectionProjections(t *testing.T) {
	const app = "file:///src/app.zig"
	const lib = "file:///src/types.zig"
	const source = `const api = @import("types.zig");
const std = @import("std");
const Items = std.ArrayList(api.Value);
const Store = struct {
    items: Items,
    values: std.array_hash_map.Auto(api.Value, api.Other),
};
fn index(store: *Store, alloc: std.mem.Allocator) !void {
    const list = store.items;
    const head = list.items[0];
    _ = head.read();
    for (list.items) |next| { _ = next.read(); }
    const slot = try store.values.getOrPut(alloc, head);
    _ = slot.key_ptr.*.read();
    _ = slot.value_ptr.*.read();
    _ = list.items.read();
    _ = Items.items[0].read();
    _ = slot.unknown.read();
}
fn invalid(stdlib: anytype) void {
    const unresolved: stdlib.ArrayList(api.Value) = undefined;
    _ = unresolved.items[0].read();
}`
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, map[string]string{app: source, lib: zigBranchTypes, "file:///src/decoy.zig": zigBranchTypes}, cached)
		checkZigCalls(t, idx, app, source, lib, zigBranchTypes,
			[]string{"head.read", "next.read", "slot.key_ptr.*.read"},
			[]string{"list.items.read", "Items.items[0].read", "slot.unknown.read", "unresolved.items[0].read", "list.items", "slot.key_ptr", "slot.value_ptr"})
		got := idx.Definition(app, zigSite(source, "slot.value_ptr.*.read"))
		if len(got) != 1 || got[0].URI != lib || got[0].Range.Start != zigAt(zigBranchTypes, "read(self: Other)") {
			t.Errorf("wrong map value projection: %v", got)
		}
	}
}

func TestZigBranchLimitDoesNotSelectPrefix(t *testing.T) {
	const app = "file:///src/app.zig"
	var src strings.Builder
	src.WriteString(`const api = @import("types.zig");
fn testValue(i: usize, v: api.Value, d: api.Other) void {
    const chosen = switch (i) {
`)
	for i := range maxCallArgs {
		fmt.Fprintf(&src, "        %d => v,\n", i)
	}
	src.WriteString(`        else => d,
    };
    _ = chosen.read();
}`)
	idx := namespaceProject(t, map[string]string{app: src.String(), "file:///src/types.zig": zigBranchTypes}, true)
	if got := idx.Definition(app, zigSite(src.String(), "chosen.read")); len(got) != 0 {
		t.Errorf("ignored a conflicting branch after the path limit: %v", got)
	}
}
