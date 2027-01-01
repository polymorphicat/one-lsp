package lexical

import (
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestZigNavigationFollowsTypesAndCallableBodies(t *testing.T) {
	const lib = "file:///src/api.zig"
	const main = "file:///src/main.zig"
	const api = `pub const Pen = struct {
    code: i32,
    pub fn draw(self: Pen) i32 { return self.code; }
    fn hidden(_: Pen) void {}
};
pub extern fn send(x: i32) void;
pub fn make() Pen { return .{.code = 3}; }`
	const src = `const a = @import("api.zig");
const Brush = a.Pen;
const copy = a.make;
pub fn run(item: *const Brush) void {
    const fresh = copy();
    a.send(item.draw());
    _ = fresh.code;
    item.hidden();
}`
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, map[string]string{lib: api, main: src, "file:///other/api.zig": api}, cached)
		for _, tc := range []struct {
			token  string
			impl   bool
			target string
		}{
			{"item.draw", false, "Pen ="},
			{"item: *", false, "Pen ="},
			{"fresh.code", false, "Pen ="},
			{"Brush)", false, "Pen ="},
			{"draw()", true, "draw(self"},
			{"copy()", true, "make()"},
			{"item.draw", true, ""},
			{"hidden()", true, ""},
			{"send(item", true, ""},
			{"code;", false, ""},
			{"draw()", false, ""},
		} {
			got := idx.ZigNavigation(main, zigAt(src, tc.token), tc.impl, nil)
			if tc.target == "" {
				if len(got) > 0 {
					t.Errorf("cached=%t token=%s impl=%t got %+v", cached, tc.token, tc.impl, got)
				}
				continue
			}
			want := zigAt(api, tc.target)
			if len(got) != 1 || got[0].URI != lib || got[0].Range.Start != want {
				t.Errorf("cached=%t token=%s impl=%t want %v, got %+v", cached, tc.token, tc.impl, want, got)
			}
		}
		idx.Remove(lib)
		if got := idx.ZigNavigation(main, zigAt(src, "draw()"), true, nil); len(got) != 0 {
			t.Fatal("stale implementation", got)
		}
		idx.SetManifest(func(path string) bool { return path == protocol.FilePath(lib) || path == protocol.FilePath(main) })
		var loaded []string
		const edit = "\n" + api
		got := idx.ZigNavigation(main, zigAt(src, "item.draw"), false, func(p string) {
			loaded = append(loaded, p)
			if p == protocol.FilePath(lib) {
				if err := idx.Update(lib, []byte(edit)); err != nil {
					t.Fatal(err)
				}
			}
		})
		if len(got) != 1 || got[0].Range.Start != zigAt(edit, "Pen =") || len(loaded) != 1 {
			t.Fatalf("changed import got %+v reads %v", got, loaded)
		}
	}
}
