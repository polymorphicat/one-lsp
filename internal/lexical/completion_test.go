package lexical

import (
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestCompleteVisibleNames(t *testing.T) {
	tests := []struct {
		name, src, dep, other, want string
	}{
		{"app.ts", "import { scale as scaleLocal } from './lib'; export const v='😀'; sca§(1)", "lib.ts", "export function scale(n: number){return n}", "scaleLocal"},
		{"app.js", "import * as api from './lib'; api.§(1)", "lib.js", "export const scale = x => x; function scratch() {}", "scale"},
		{"app.js", "import * as api from './lib'; function run(api){ return api.sc§(1) }", "lib.js", "export const scale = x => x", ""},
		{"app.py", "from lib import scale as scaled\ndef f(scoped):\n    return sc§(1)", "lib.py", "def scale(n): return n", "scaled scoped"},
		{"app.py", "from lib import scale\ndef f(scoped): return scoped\nsc§(1)", "lib.py", "def scale(n): return n", "scale"},
		{"lib.rs", "mod helper; fn run() { helper::sc§(7); }", "helper.rs", "pub fn scale(n:i32) -> i32 {n * 2}", "scale"},
		{"app.cs", "namespace Demo { class App { int Get() { return Helper.S§(7); } } }", "Lib.cs", "namespace Demo { public class Helper { public static int Scale(int i) {return i;} private static void Secret(){} public void Search(){} } }", "Scale"},
		{"app.php", "<?php namespace Demo; $n=Helper::sc§(1);", "lib.php", "<?php namespace Demo; class Helper { public static function scale($n){return $n;} }", "scale"},
		{"app.c", "#include \"lib.h\"\nint f(void) {return sc§(4);}", "lib.h", "#include \"lib.h\"\nint scale(int n);", "scale"},
		{"app.cpp", "#include \"lib.hpp\"\nint f(){return api::sc§(4);}", "lib.hpp", "namespace api { int scale(int n); }", "scale"},
		{"app.sh", "source ./lib.sh\nsc§ 7", "lib.sh", "scale() { echo ok; }\nscript=hi", "scale"},
		{"app.ts", "import {scale} from './lib'; // sc§", "lib.ts", "export const scale = 1", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			idx := New("/src", "/elsewhere")
			src, _, _ := strings.Cut(tc.src, "§")
			text := strings.ReplaceAll(tc.src, "§", "")
			uri := "file:///src/" + tc.name
			for file, body := range map[string]string{uri: text, "file:///src/" + tc.dep: tc.other, "file:///elsewhere/" + tc.dep: strings.ReplaceAll(tc.other, "cale", "catter")} {
				if err := idx.Update(file, []byte(body)); err != nil {
					t.Fatal(err)
				}
			}
			before := idx.DiskFile(uri)
			var got []string
			for _, item := range idx.Complete(uri, text, renamePosition(src)) {
				got = append(got, item.Label)
			}
			if !slices.Equal(got, strings.Fields(tc.want)) || before != idx.DiskFile(uri) {
				t.Errorf("completion got %q, want %q; cached file must be unchanged", got, tc.want)
			}
			if len(idx.Complete(uri, text, protocol.Position{Line: 99})) != 0 {
				t.Error("invalid cursor")
			}
		})
	}
}
