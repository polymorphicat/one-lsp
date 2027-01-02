package lexical

import (
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestPerlLexicalBindings(t *testing.T) {
	const uri = "file:///src/code.pl"
	clean := strings.NewReplacer("¤", "", "§", "")
	for _, tc := range []struct{ name, code string }{
		{"signature", `sub render (¤$brush) { return §$brush; }`},
		{"default argument", `sub render (¤$brush, $base = §$brush) { return $base }`},
		{"slurpy", `sub render ($first, ¤@more) { return §@more }`},
		{"traditional arguments", `sub render { my ($first, undef, ¤$last) = @_; return §$last; }`},
		{"shift argument", `sub render { my ¤$brush = shift; return §$brush; }`},
		{"sibling functions", `sub one ($brush) { $brush } sub two { §$brush }`},
		{"read before my", `print §$brush; my $brush = 1;`},
		{"lexical initializer", `my ¤$n = 1; { my $n = §$n + 2; }`},
		{"later same scope declaration", `my ¤$n = 1; print §$n; my $n = 2;`},
		{"block shadow", `my $n = 1; { my ¤$n = 2; §$n++ }`},
		{"block exit", `my ¤$n = 1; { my $n = 2; } print §$n;`},
		{"closure", `my ¤$outer = 1; my $f = sub { return §$outer };`},
		{"anonymous argument", `my $n = 2; my $f = sub (¤$n) { return §$n };`},
		{"state", `sub tick { state ¤$count = 0; ++§$count }`},
		{"our alias", `our ¤$level; sub read_level { return §$level }`},
		{"array", `my $v; my ¤@v; my %v; print §$v[0];`},
		{"array length", `my $v; my ¤@v; print §$#v;`},
		{"hash", `my $v; my @v; my ¤%v; print §$v{red};`},
		{"hash slice", `my @v; my ¤%v; print §@v{qw(red blue)};`},
		{"hash reference", `my ¤$v; my %v; print §$v->{red};`},
		{"missing array", `my $v; print §$v[0];`},
		{"interpolation", `my ¤$v = 1; print "🎨 §$v";`},
		{"braced interpolation", `my ¤$v = 1; print "color: §${v}";`},
		{"no interpolation", `my $v = 1; print '§$v';`},
		{"comment", `my $v = 1; # §$v`},
		{"loop item", `my $v; for my ¤$v (1..3) { print §$v }`},
		{"loop source", `my ¤$v; for my $v (§$v) { print $v }`},
		{"loop exit", `my ¤$v; for my $v (1..3) { print $v } print §$v;`},
		{"loop condition", `while (my ¤$line = <>) { print §$line }`},
		{"condition exit", `if (my $line = shift) { print $line } print §$line;`},
		{"forward call", `§shade(1); sub ¤shade { return shift }`},
		{"recursive call", `sub ¤shade ($n) { return §shade($n-1) if $n; }`},
		{"code reference", `sub ¤shade {} my $ref = \&§shade;`},
		{"private sub", `my sub ¤shade { 1 } §shade();`},
		{"private scope", `{ my sub shade { 1 } } §shade();`},
		{"package owner", `package A; sub ¤draw {} package B; sub draw {} A::§draw();`},
		{"package change", `package A; sub draw {} package B; §draw();`},
		{"braced package", `package A; sub ¤draw {} package B { sub draw {} } §draw();`},
		{"static method", `package A; sub ¤draw {} A->§draw();`},
		{"dynamic receiver", `sub draw {} my $obj; $obj->§draw();`},
		{"hash key", `sub draw {} my %ink = (§draw => 2);`},
		{"conflict", `sub draw { 1 } sub draw { 2 } §draw();`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			idx := namespaceProject(t, map[string]string{uri: clean.Replace(tc.code)}, false)
			position := func(marker string) protocol.Position {
				before, _, _ := strings.Cut(tc.code, marker)
				return renamePosition(clean.Replace(before))
			}
			at := position("§")
			got := idx.Definition(uri, at)
			if !strings.Contains(tc.code, "¤") {
				if len(got) != 0 {
					t.Fatalf("unexpected binding %+v", got)
				}
				return
			}
			want := position("¤")
			if len(got) != 1 || got[0].URI != uri || got[0].Range.Start != want {
				t.Fatalf("at %+v got %+v, want %+v", at, got, want)
			}
			refs := idx.References(t.Context(), uri, want, false)
			if !slices.ContainsFunc(refs, func(loc protocol.Location) bool { return loc.URI == uri && loc.Range.Start == at }) {
				t.Fatalf("missing reference at %+v in %+v", at, refs)
			}
		})
	}
}

const perlPen = `package Ink::Pen;
use Exporter 'import';
our @EXPORT_OK = qw(label);
sub draw ($brush) { return $brush }
sub label { return draw(@_) }
my sub hidden { 0 }
1;
`

func TestPerlModuleBindings(t *testing.T) {
	const caller = "file:///src/bin/run.pl"
	const lib = "file:///src/lib/Ink/Pen.pm"
	const app = `use Ink::Pen qw(label);
my $x = Ink::Pen::draw('blue');
my $y = label($x);
my $z = Ink::Pen->draw('gold');
`
	files := map[string]string{
		caller: app, lib: perlPen,
		"file:///other/lib/Ink/Pen.pm":  perlPen,
		"file:///src/vendor/Ink/Pen.pm": perlPen,
		"file:///src/lib/Ink/Noise.pm":  "package Ink::Noise; sub draw { 2 }",
	}
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, files, cached)
		path := protocol.FilePath(caller)
		if deps := idx.Dependencies(path, idx.knownModule); !slices.Equal(deps, []string{protocol.FilePath(lib)}) {
			t.Fatalf("unexpected dependencies %v", deps)
		}
		for _, pos := range []struct{ line, column, target, offset uint32 }{
			{0, 4, 0, 8}, {0, 16, 4, 4}, {1, 8, 0, 8}, {1, 18, 3, 4}, {2, 8, 4, 4}, {3, 18, 3, 4},
		} {
			at := protocol.Position{Line: pos.line, Character: pos.column}
			want := protocol.Position{Line: pos.target, Character: pos.offset}
			got := idx.Definition(caller, at)
			if len(got) != 1 || got[0].URI != lib || got[0].Range.Start != want || idx.ScopeAt(path, at) != Imports {
				t.Fatalf("cached=%v at %+v got %+v, want %s %+v", cached, at, got, lib, want)
			}
			if body := idx.PerlImplementation(caller, at); (len(body) == 1) != (pos.target != 0) {
				t.Fatalf("unexpected implementation at %+v: %v", at, body)
			}
		}
		for _, name := range []struct {
			line uint32
			key  string
		}{{3, "draw"}, {4, "label"}} {
			at := protocol.Position{Line: name.line, Character: 4}
			if got := idx.LookupName(protocol.FilePath(lib), at); got != name.key {
				t.Fatalf("candidate spelling %q, want %q", got, name.key)
			}
			if refs := idx.References(t.Context(), lib, at, false); len(refs) != 3 || refs[0].URI != caller || refs[1].URI != caller || refs[2].URI != lib {
				t.Fatalf("%s references %+v", name.key, refs)
			}
		}
		if syms := idx.Symbols(lib, "draw"); len(syms) != 1 || syms[0].Kind != 12 || syms[0].Container != "Ink::Pen" {
			t.Fatalf("unexpected package symbols %v", syms)
		}
		before := idx.DiskFile(caller)
		at := protocol.Position{Line: 1, Character: 18}
		idx.Remove(lib)
		if found := idx.Definition(caller, at); len(found) != 0 {
			t.Fatalf("removed module still resolved %v", found)
		}
		if err := idx.Update(lib, []byte("\n"+perlPen)); err != nil {
			t.Fatal(err)
		}
		if defs := idx.Definition(caller, at); len(defs) != 1 || defs[0].Range.Start.Line != 4 || idx.DiskFile(caller) != before {
			t.Fatalf("stale module binding %v", defs)
		}
	}
}

func TestPerlImportEvidence(t *testing.T) {
	const uri = "file:///src/run.pl"
	const lib = "file:///src/lib/Ink/Pen.pm"
	idx := namespaceProject(t, map[string]string{
		lib:                             perlPen,
		"file:///src/Ink/Blue.pm":       "package Ink::Blue; sub draw {}",
		"file:///src/lib/Ink/Other.pm":  strings.Replace(perlPen, "Ink::Pen", "Ink::Other", 1),
		"file:///src/lib/Ink/Bad.pm":    "package Ink::Wrong; sub draw {}",
		"file:///src/lib/Ink/Double.pm": "package Ink::Double; sub draw {}",
		"file:///src/Ink/Double.pm":     "package Ink::Double; sub draw {}",
		"file:///other/lib/Ink/Red.pm":  "package Ink::Red; sub draw {}",
	}, false)
	for _, test := range []struct{ code, want string }{
		{`require Ink::Pen; Ink::Pen::§draw();`, lib},
		{`use Ink::Pen (); Ink::Pen::§draw();`, lib},
		{`use Ink::Pen 'label'; §label();`, lib},
		{`use Ink::Blue; Ink::Blue::§draw();`, "file:///src/Ink/Blue.pm"},
		{`Ink::Pen::§draw();`, ""},
		{`Ink::Pen::§draw(); require Ink::Pen;`, ""},
		{`use Ink::Other; Ink::Pen::§draw();`, ""},
		{`use Ink::Pen; §draw();`, ""},
		{`use Ink::Pen; Ink::Pen::§hidden();`, ""},
		{`use Ink::Pen; Ink::Pen::§missing();`, ""},
		{`use Ink::Pen qw(draw); §draw();`, ""},
		{`use Ink::Pen qw(label); use Ink::Other qw(label); §label();`, ""},
		{`use Ink::Pen qw(label); sub label { 2 } §label();`, ""},
		{`use Ink::Pen qw(label); package Other; §label();`, ""},
		{`use Ink::Pen; my $obj; $obj->§draw();`, ""},
		{`use Ink::Bad; Ink::Bad::§draw();`, ""},
		{`use Ink::Double; Ink::Double::§draw();`, ""},
		{`use Ink::Red; Ink::Red::§draw();`, ""},
		{`no Ink::Pen; Ink::Pen::§draw();`, ""},
		{`require $file; Ink::Pen::§draw();`, ""},
		{`require "Ink/Pen.pm"; Ink::Pen::§draw();`, ""},
		{`require Ink::Pen if $ready; Ink::Pen::§draw();`, ""},
		{`if ($ready) { require Ink::Pen } Ink::Pen::§draw();`, ""},
	} {
		start, end, _ := strings.Cut(test.code, "§")
		if err := idx.Update(uri, []byte(start+end)); err != nil || idx.Partial(uri) {
			t.Fatalf("parse %q: %v %v", test.code, err, idx.Problems(uri))
		}
		got := idx.Definition(uri, renamePosition(start))
		if test.want == "" && len(got) != 0 || test.want != "" && (len(got) != 1 || got[0].URI != test.want) {
			t.Errorf("%q got %v, want %q", test.code, got, test.want)
		}
	}
	const code = "use Ink::Pen qw(label); label();"
	if err := idx.Update(uri, []byte(code)); err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{
		"package Ink::Pen; our @EXPORT_OK = qw(label); sub label {}",
		"package Ink::Pen; use Exporter qw(import); sub label {}",
		"package Ink::Pen; use Exporter 'import'; our @EXPORT_OK = @dynamic; sub label {}",
		perlPen + "sub import {}",
	} {
		if err := idx.Update(lib, []byte(body)); err != nil || idx.Partial(lib) {
			t.Fatalf("parse %s: %v", body, err)
		}
		if got := idx.Definition(uri, renamePosition("use Ink::Pen qw(label); ")); len(got) != 0 {
			t.Errorf("unproved Exporter binding from %q: %v", body, got)
		}
	}
}

func TestPerlCompletionAndRecovery(t *testing.T) {
	const uri = "file:///src/run.pl"
	idx := namespaceProject(t, map[string]string{
		uri:                          "use Ink::Pen;",
		"file:///src/lib/Ink/Pen.pm": perlPen,
	}, false)
	before := idx.DiskFile(uri)
	for _, test := range []struct{ code, want string }{
		{"use Ink::Pen; Ink::Pen::dr§();", "draw"},
		{"use Ink::Pen; Ink::Pen->dr§();", "draw"},
		{"use Ink::Pen; Ink::Pen::hi§();", ""},
		{"Ink::Pen::dr§();", ""},
		{"sub render ($brush) { $br§; }", "brush"},
		{"my @brushes; my $brush; print @br§;", "brushes"},
		{"sub draw {} my $pen; $pen->dr§();", ""},
		{"use Ink::Pen; # Ink::Pen::dr§", ""},
	} {
		start, end, _ := strings.Cut(test.code, "§")
		var labels []string
		for _, item := range idx.Complete(uri, start+end, renamePosition(start)) {
			labels = append(labels, item.Label)
		}
		if !slices.Equal(labels, strings.Fields(test.want)) || idx.DiskFile(uri) != before {
			t.Errorf("%q got %v, want %q without changing the live scan", test.code, labels, test.want)
		}
	}
	if err := idx.Update(uri, []byte("sub broken { my $v = ")); err != nil || !idx.Partial(uri) || len(idx.Problems(uri)) == 0 {
		t.Fatalf("expected recovery diagnostics: %v %v", err, idx.Problems(uri))
	}
}

func TestPerlLiteralExporterLists(t *testing.T) {
	const lib = "file:///src/lib/Ink/Tools.pm"
	const caller = "file:///src/t/color/brush.t"
	for _, path := range []string{"t/brush.t", "project/xt/integration/brush.t"} {
		if Language(path) != "perl" {
			t.Error("unrecognized test", path)
		}
	}
	for _, path := range []string{"brush.t", "tests/brush.t", "/src/not/brush.t"} {
		if Language(path) == "perl" {
			t.Error("unrelated test", path)
		}
	}
	const body = `package Ink::Tools;
use Exporter qw(import);
our @EXPORT_OK = (
  qw(paint tint),
  qw(erase clear)
);
sub paint { 1 }
sub clear { 1 }
1;
`
	const importStmt = `use Ink::Tools qw(tint paint), qw(clear erase);
`
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, map[string]string{lib: body, caller: importStmt + "clear(); paint();"}, cached)
		for _, tc := range []struct {
			prefix string
			line   uint32
		}{{"use Ink::Tools qw(tint ", 6}, {"use Ink::Tools qw(tint paint), qw(", 7}, {importStmt, 7}, {importStmt + "clear(); ", 6}} {
			got := idx.Definition(caller, renamePosition(tc.prefix))
			if len(got) != 1 || got[0].URI != lib || got[0].Range.Start != (protocol.Position{Line: tc.line, Character: 4}) {
				t.Fatalf("cached=%v prefix=%q got %+v", cached, tc.prefix, got)
			}
		}
		for _, pair := range [][2]string{
			{body, strings.Replace(importStmt, "qw(tint paint)", "@computed", 1)},
			{strings.Replace(body, "qw(paint tint)", "@computed", 1), importStmt},
			{body + "@EXPORT_OK = qw(paint);", importStmt},
			{body + "pop @EXPORT_OK;", importStmt},
			{body + "$EXPORT_OK[3] = 'other';", importStmt},
			{body + "push @EXPORT_OK, 'extra';", importStmt},
			{body + "undef @Ink::Tools::EXPORT_OK;", importStmt},
		} {
			if err := idx.Update(lib, []byte(pair[0])); err != nil {
				t.Fatal(err)
			}
			if err := idx.Update(caller, []byte(pair[1]+"clear();")); err != nil {
				t.Fatal(err)
			}
			if got := idx.Definition(caller, renamePosition(pair[1])); len(got) != 0 {
				t.Errorf("unproven list %+v", got)
			}
		}
	}
}
