package lexical

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func renamePosition(text string) protocol.Position {
	line := text[strings.LastIndexByte(text, '\n')+1:]
	return protocol.Position{Line: uint32(strings.Count(text, "\n")), Character: uint32(len(utf16.Encode([]rune(line))))}
}

func TestRenameSites(t *testing.T) {
	// Every § marks an exact edit. Start both prepare and rename at every
	// marked occurrence, including each import and the declaration itself.
	for _, tc := range []struct {
		name, old string
		files     map[string]string
	}{
		{"typescript", "scale", map[string]string{
			"helper.ts":    "export function §scale(n: number): number { return n * 2; }",
			"caller.ts":    "import { §scale } from './helper';\nexport const result = §scale(7);",
			"other.ts":     "export function scale() {}",
			"shadow.ts":    "import { §scale } from './helper'; function f(scale: number, renamedSymbol: number) { return scale + renamedSymbol }",
			"alias.ts":     "import { §scale as local } from './helper'; local(3); // scale",
			"namespace.ts": "import * as api from './helper'; api.§scale(1)",
			"view.tsx":     "import { §scale } from './helper'; const el = <p title='scale'>{§scale(2)}</p>",
		}},
		{"javascript", "scale", map[string]string{
			"helper.js": "export function §scale(n) { return n * 2; }",
			"index.js":  "export { §scale as another } from './helper'",
			"caller.js": "import { §scale } from './helper'; const a = '😀'; §scale(1); §scale(2);",
			"alias.js":  "import { another as other } from './index'; other(3); // scale",
		}},
		{"python", "scale", map[string]string{
			"helper.py": "def §scale(n: int) -> int:\n    return n * 2",
			"caller.py": "from helper import §scale\nresult = §scale(7)\n# scale\nprint('scale')",
			"shadow.py": "from helper import §scale\ndef f(scale): return scale",
			"alias.py":  "from helper import §scale as local\nlocal(7)",
		}},
		{"c", "scale", map[string]string{
			"helper.h": "static inline int §scale(int n) { return n * 2; }",
			"caller.c": "#include \"helper.h\"\nint result(void) { return §scale(7); }\n// scale()",
			"shadow.c": "#include \"helper.h\"\nint f(int scale){return scale;}",
		}},
		{"cpp", "scale", map[string]string{
			"helper.hpp": "namespace api { template<class T> T §scale(T n) { return n * 2; } }",
			"caller.cpp": "#include \"helper.hpp\"\nint result() { return api::§scale<int>(7); }",
		}},
		{"csharp", "Scale", map[string]string{
			"Helper.cs": "namespace Demo { public class Helper { public static int §Scale(int n) { return n * 2; } } }",
			"Caller.cs": "namespace Demo { public class Caller { public int Result() { return Helper.§Scale(7); } } }",
			"Other.cs":  "namespace Demo { public class Other { public int Scale(int n) { return n; } } }",
		}},
		{"php", "scale", map[string]string{
			"Helper.php": "<?php namespace Demo; class Helper { public static function §scale(int $n): int { return $n * 2; } }",
			"caller.php": "<?php namespace Demo; require_once 'Helper.php'; $result = Helper::§scale(7);",
		}},
		{"php variable", "scale", map[string]string{
			"caller.php": "<?php function f($§scale) { return $§scale + $§scale; } function g($scale) {return $scale;}",
		}},
		{"php import and documentation", "Api", map[string]string{
			"Api.php":    "<?php namespace Demo; class §Api {}",
			"client.php": "<?php namespace Client; use Demo\\§Api;\n/** @param Api $api */\nfunction call(§Api $api) {}",
		}},
		{"shellscript", "scale", map[string]string{
			"helper.sh": "§scale() { echo \"$(($1 * 2))\"; }",
			"caller.sh": "#!/bin/bash\nsource ./helper.sh\n§scale 7\necho 'scale'\n# scale",
		}},
		{"shell variable", "scale", map[string]string{
			"helper.sh": "§scale=1\nscale() { echo 'scale'; }\necho \"$§scale\"\nscale",
		}},
		{"rust", "scale", map[string]string{
			"src/helper.rs": "pub fn §scale(n: i32) -> i32 { n * 2 }",
			"src/lib.rs":    "mod helper;\npub fn result() -> i32 { helper::§scale(7) }",
			"src/main.rs":   "mod helper; use helper::§scale as local; fn main() {local(7);}",
		}},
		{"unicode and block scope", "变量", map[string]string{
			"main.ts": "const smile='😀'; const §变量 = 1; { const 变量 = 2; console.log(变量); } const sum = §变量 + §变量",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			idx := New("/repo")
			text := map[string]string{}
			var want []protocol.Location
			for path, marked := range tc.files {
				uri := "file:///repo/" + path
				parts := strings.Split(marked, "§")
				src := parts[0]
				for _, rest := range parts[1:] {
					if !strings.HasPrefix(rest, tc.old) {
						t.Fatal("bad test marker", rest)
					}
					want = append(want, protocol.Location{URI: uri, Range: protocol.Range{Start: renamePosition(src), End: renamePosition(src + tc.old)}})
					src += rest
				}
				text[uri] = src
				if err := idx.Update(uri, []byte(src)); err != nil {
					t.Fatal(err)
				}
			}
			read := func(uri string) (string, error) { return text[uri], nil }
			for _, at := range want {
				old, span, sites, err := idx.RenameSites(t.Context(), at.URI, at.Range.Start, "", read)
				if err != nil || old != tc.old || span != at.Range || len(sites) != 0 {
					t.Fatalf("prepare %+v: %q %+v %+v %v", at, old, span, sites, err)
				}
				old, span, sites, err = idx.RenameSites(t.Context(), at.URI, at.Range.Start, "renamedSymbol", read)
				if err != nil || old != tc.old || span != at.Range || len(sites) != len(want) {
					t.Fatalf("rename %+v: %q %+v got %+v want %+v: %v", at, old, span, sites, want, err)
				}
				for _, loc := range want {
					if !slices.Contains(sites, loc) {
						t.Fatalf("missing %+v in %+v", loc, sites)
					}
				}
			}
		})
	}
}

func TestRenameSitesRejectUnsafeEdits(t *testing.T) {
	for _, tc := range []struct{ file, marked string }{
		{"main.ts", "const §x = 1; const taken = 2;"},
		{"main.ts", "const §x = 1; function f(taken:number) { return x + taken; }"},
		{"main.ts", "const x = 1; function f() { const §local = 2; return local + taken; }"},
		{"main.ts", "// §x\nconst x = 1;"},
		{"main.js", "const x = 1; alert('§x')"},
		{"main.ts", "import {x as alias} from './lib'; §alias(7)"},
		{"main.ts", "import {x} from './§lib'; x(7)"},
		{"main.ts", "import {x} from './lib'; const taken = 1; §x(7)"},
		{"main.py", "def §x(): pass\ndef taken(): pass"},
		{"main.py", "def f(x, taken): return §x"},
		{"main.c", "int §x(int n){return n;} int taken(int n){return n;}"},
		{"main.cpp", "int §x(int n){return n;} int x(double n){return 1;}"},
		{"main.php", "<?php function run($x, $taken) {return $§x;}"},
		{"main.cs", "class App { static int §Run(int x)=>x; static int Run(int x,int y)=>x+y; }"},
		{"main.sh", "§x() { echo OK; }\ntaken() { true; }"},
		{"main.rs", "fn §x() {} fn taken(){}"},
		{"main.rs", "fn main() { let §x = 1; let x = x + 1; }"},
		{"main.ts", "function §x("},
	} {
		t.Run(tc.file+"/"+tc.marked, func(t *testing.T) {
			idx := New("/repo")
			uri := "file:///repo/" + tc.file
			before, after, _ := strings.Cut(tc.marked, "§")
			src := map[string]string{uri: before + after, "file:///repo/lib.ts": "export function x(n:number) {return n}"}
			for u, text := range src {
				if err := idx.Update(u, []byte(text)); err != nil {
					t.Fatal(err)
				}
			}
			read := func(u string) (string, error) { return src[u], nil }
			_, _, sites, err := idx.RenameSites(t.Context(), uri, renamePosition(before), "taken", read)
			if err == nil || len(sites) != 0 {
				t.Fatalf("unexpected edits %+v", sites)
			}
		})
	}
}

func TestRenameSitesReadFailureAndCancellation(t *testing.T) {
	idx := New("/repo")
	const uri = "file:///repo/lib.ts"
	if err := idx.Update(uri, []byte("const x = 1")); err != nil {
		t.Fatal(err)
	}
	readErr := errors.New("source unavailable")
	read := func(string) (string, error) { return "", readErr }
	at := protocol.Position{Character: 6}
	_, _, _, err := idx.RenameSites(t.Context(), uri, at, "taken", read)
	if !errors.Is(err, readErr) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, _, _, err = idx.RenameSites(ctx, uri, at, "taken", read)
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestSeparatePrototypeAndDefinition(t *testing.T) {
	files := map[string]string{
		"file:///demo/helper.h":  "int convert(int n);",
		"file:///demo/caller.c":  "#include \"helper.h\"\nint convert(int n){return n;}\nint run(){return convert(2);}",
		"file:///demo/another.c": "#include \"helper.h\"\nint more(){return convert(3);}",
	}
	idx := New("/demo")
	read := func(uri string) (string, error) { return files[uri], nil }
	var want []protocol.Location
	for uri, body := range files {
		if err := idx.Update(uri, []byte(body)); err != nil {
			t.Fatal(err)
		}
		for off := 0; ; {
			i := strings.Index(body[off:], "convert")
			if i < 0 {
				break
			}
			i += off
			off = i + len("convert")
			want = append(want, protocol.Location{URI: uri, Range: protocol.Range{Start: renamePosition(body[:i]), End: renamePosition(body[:off])}})
		}
	}
	for _, site := range want {
		_, _, got, err := idx.RenameSites(t.Context(), site.URI, site.Range.Start, "transform", read)
		if err != nil || len(got) != len(want) || !slices.Contains(got, site) {
			t.Fatalf("rename from %v = %v, %v", site, got, err)
		}
	}
	const header = "file:///demo/helper.h"
	for _, bad := range []string{"int convert(double n);", "static int convert(int n);", "int convert(int n);\nint transform(int n);"} {
		files[header] = bad
		if err := idx.Update(header, []byte(bad)); err != nil {
			t.Fatal(err)
		}
		_, _, edits, err := idx.RenameSites(t.Context(), header, renamePosition(bad[:strings.Index(bad, "convert")]), "transform", read)
		if err == nil || len(edits) != 0 {
			t.Fatalf("unsafe rename %q: %v", bad, edits)
		}
	}
}

func TestRejectUntrackedMemberCalls(t *testing.T) {
	for uri, body := range map[string]string{
		"file:///demo/Contract.cs":   "interface Contract { int Quote(int count); }",
		"file:///demo/Retail.cs":     "class Retail { public int Quote(int count) => count; }",
		"file:///demo/Extensions.cs": "static class Offers { public static int Quote(this string input) => input.Length; }",
		"file:///demo/Price.php":     "<?php class Price { public function Quote($count) { return $count; } }",
	} {
		idx := New("/demo")
		if err := idx.Update(uri, []byte(body)); err != nil {
			t.Fatal(err)
		}
		read := func(string) (string, error) { return body, nil }
		for _, newName := range []string{"", "Price"} {
			_, _, edits, err := idx.RenameSites(t.Context(), uri, renamePosition(body[:strings.Index(body, "Quote")]), newName, read)
			if err == nil || len(edits) > 0 {
				t.Fatalf("unsafe rename %s: %v", uri, edits)
			}
		}
	}
}
