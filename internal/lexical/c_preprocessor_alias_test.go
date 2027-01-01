package lexical

import (
	"testing"

	"github.com/polymorphicat/one-lsp/internal/indexcache"
)

func TestCPPIntegerMacroAliases(t *testing.T) {
	const call = "#include \"api.hpp\"\nint f(){return ^select(1);}"
	for _, tc := range []struct {
		name, before, test string
		flags              []string
		want               int
	}{
		{"parenthesized alias", "#define VERSION ( __cplusplus )\n", "VERSION >= 201703L", []string{"-std=c++17"}, 1},
		{"parenthesized predicate", "#define CHECK(x) (KNOWN(x))\n", "CHECK(fast)", []string{"-DKNOWN(x)=HAS_##x", "-DHAS_fast=1"}, 1},
		{"standard", "#define VERSION LANGUAGE\n#define LANGUAGE __cplusplus\n", "VERSION >= 201703L", []string{"-std=c++17"}, 1},
		{"earlier", "#define VERSION __cplusplus\n", "VERSION >= 201703L", []string{"-std=c++14"}, 2},
		{"explicit alias", "", "VERSION >= 201703L", []string{"-DVERSION=__cplusplus", "-std=c++20"}, 1},
		{"late binding", "#define VERSION LEVEL\n#undef LEVEL\n#define LEVEL 2\n", "VERSION == 2", []string{"-DLEVEL=1"}, 1},
		{"missing", "#define VERSION LEVEL\n", "VERSION", nil, 0},
		{"cycle", "#define VERSION LEVEL\n#define LEVEL VERSION\n", "VERSION", nil, 0},
		{"conditional alias", "#ifdef MAYBE\n#define VERSION 2\n#endif\n", "VERSION", nil, 0},
		{"undef with comment", "#undef LEVEL // obsolete\n", "VERSION", []string{"-DVERSION=LEVEL", "-DLEVEL=1"}, 2},
		{"explicit predicate", "", "KNOWN(fast)", []string{"-DKNOWN(x)=1"}, 1},
		{"forwarded predicate", "#define CHECK(x) KNOWN(x)\n", "CHECK(fast)", []string{"-DKNOWN(x)=HAS_##x", "-DHAS_fast=1"}, 1},
		{"predicate false", "#define CHECK(x) KNOWN(x)\n", "CHECK(fast)", []string{"-DKNOWN(x)=HAS_##x", "-DHAS_fast=0"}, 2},
		{"predicate decoy", "#define CHECK(x) KNOWN(x)\n", "CHECK(fast)", []string{"-DKNOWN(x)=HAS_##x", "-DHAS_faster=1"}, 0},
		{"predicate cycle", "#define CHECK(x) KNOWN(x)\n", "CHECK(fast)", []string{"-DKNOWN(x)=CHECK(x)"}, 0},
		{"predicate changed", "#undef TEST\n#define TEST(x) 0\n", "TEST(flag)", []string{"-DTEST(x)=1"}, 2},
		{"conditional predicate", "#ifdef OTHER\n#define TEST(x) 0\n#endif\n", "TEST(flag)", []string{"-DTEST(x)=1"}, 0},
		{"bare predicate", "", "TEST", []string{"-DTEST(x)=1"}, 0},
		{"object as predicate", "", "TEST(flag)", []string{"-DTEST=1"}, 0},
		{"missing argument", "", "TEST()", []string{"-DTEST(x)=1"}, 0},
		{"complex input", "", "TEST(a+b)", []string{"-DTEST(x)=1"}, 0},
		{"opaque replacement", "", "TEST(flag)", []string{"-DTEST(x)=f(x)+1"}, 0},
		{"argument macro", "#define CHECK(x) TEST(x)\n#define flag other\n", "CHECK(flag)", []string{"-DTEST(x)=HAS_##x", "-DHAS_flag=1"}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first, second := "select", "select"
			if tc.want == 1 {
				first = "@select"
			}
			if tc.want == 2 {
				second = "@select"
			}
			cppTarget(t, tc.before+"#if "+tc.test+"\nint "+first+"(int);\n#else\nint "+second+"(double);\n#endif\n", call, tc.flags...)
		})
	}
}

func TestNativePredicateFlagInputs(t *testing.T) {
	for _, flag := range []string{"-DF()=1", "-D(F)=1", "-DF(1)=1", "-DF(a,b)=1", "-DF(x=2", "-DF(x)()=1", "-UF(x)"} {
		if err := New().SetFallbackFlags([]string{flag}); err == nil {
			t.Errorf("accepted invalid argument %q", flag)
		}
	}
	keys := map[indexcache.Key]bool{}
	for _, flag := range []string{"-DF=1", "-DF(x)=1", "-DF(y)=1", "-DF(x)=0"} {
		idx := New()
		if err := idx.SetFallbackFlags([]string{flag}); err != nil {
			t.Fatal(err)
		}
		key := idx.NativeCacheKey("api.hpp", indexcache.Key{1})
		if keys[key] {
			t.Errorf("predicate profile collision for %q", flag)
		}
		keys[key] = true
	}
}
