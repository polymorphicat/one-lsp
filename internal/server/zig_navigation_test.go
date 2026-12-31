package server

import (
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestZigSwitchOverlay(t *testing.T) {
	const impl = `pub const Entry = struct {
    pub fn read(_: @This()) void {}
};`
	const api = `const Entry = @import("impl.zig").Entry;
pub const Event = union(enum) {
    direct: Entry,
    saved: Entry,
    link: *Event,
    empty,
};`
	const call = "    entry.read();"
	const caller = `const Event = @import("api.zig").Event;
fn process(event: Event) void {
    const entry, const saved = again: switch (event) {
        .direct => |item| .{ item, false },
        .saved => |item| block: { break :block .{ item, true }; },
        .link => |next| { continue :again next.*; },
        else => return,
    };
    _ = saved;
` + call + `
}`
	s, _ := createSnapshot(t, map[string]string{
		"impl.zig": impl, "api.zig": api, "use.zig": caller, "decoy.zig": impl,
	})
	src, target := s.uri("use.zig"), s.uri("impl.zig")
	query := snapshotQuery(src, strings.Count(strings.SplitN(caller, call, 2)[0], "\n"), strings.Index(call, "read"))
	check := func(resolves bool) {
		t.Helper()
		got := snapshotRequest(t, s, "textDocument/definition", query, 0).([]protocol.Location)
		if !resolves && len(got) == 0 {
			return
		}
		if !resolves || len(got) != 1 || got[0].URI != target || got[0].Range.Start != (protocol.Position{Line: 1, Character: 11}) {
			t.Errorf("expected resolution=%t, got %v", resolves, got)
		}
	}
	overlay := func(uri, text string) {
		snapshotRequest(t, s, "textDocument/didOpen", obj{"textDocument": obj{"uri": uri, "version": 1, "text": text}}, 0)
		check(false)
		snapshotRequest(t, s, "textDocument/didClose", snapshotQuery(uri, 0, 0), 0)
		check(true)
	}
	check(true)
	overlay(src, strings.Replace(caller, "entry.read", "entry.reed", 1))
	overlay(target, "")
	overlay(s.uri("api.zig"), strings.Replace(api, "saved: Entry", `saved: @import("decoy.zig").Entry`, 1))
}
