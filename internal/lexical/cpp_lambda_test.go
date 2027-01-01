package lexical

import (
	"strings"
	"testing"
)

func TestCPPCallbackBody(t *testing.T) {
	const include = "#include \"api.hpp\"\n"
	const types = "namespace image { struct Node {}; }\nnamespace alt { struct Node {}; }\n"
	const start = "namespace image { template<class Signature> class Handler;\n" +
		"template<class Out, class... P> class Handler<Out(P...)> {\n"
	const call = "Out operator()(P... values) const;"
	const ctor = "template<class T> Handler(const T& fn) {}"
	const finish = "\n};\n}\n"
	const wrap = start + "public:\n" + ctor + "\n" + call + finish
	const api = "#include \"shape.hpp\"\n#include \"wrapper.hpp\"\nnamespace image { void visit(Node* item, Handler<void(Node*, int)> cb); }\n"
	const body = include + "namespace image { void visit(Node* item, Handler<void(Node*, int)> cb) { cb(item, 0); } }\n"
	const use = include + "namespace image { void scan(Node* input) { int total=0; auto step = [&total](Node* item, int n) { total += n; }; visit(input, step); } }\n"
	const enabled = "#include <type_traits>\n" + start + "template<class F, class R = std::invoke_result_t<F, P&&...>>\n" +
		"using Check = typename std::enable_if<std::is_void<Out>::value || std::is_convertible<R, Out>::value>::type;\n" +
		"public:\ntemplate<class T, class = Check<const T&>> Handler(const T& fn) {}\n" + call + finish
	const imported = "#include <type_traits>\nnamespace helper {using std::invoke_result_t;}\n"
	const local = "namespace helper {template<class F, class... A> using invoke_result_t = decltype(std::declval<int>());}\n"
	const forwarded = "namespace helper { struct Apply { template<class T, class... P> static auto run(T&& fn, P&&... p) -> decltype(fn(p...)); };\n" +
		"template<class F, class... A> struct Select { using type=Apply; };\n" +
		"template<class F, class... A> using invoke_result_t = decltype(Select<F,A...>::type::run(std::declval<F>(),std::declval<A>()...)); }\n"
	const conditional = "#if USE_SYSTEM\n" + imported + "#else\n" + forwarded + "#endif\n"
	wrapped := strings.Replace(enabled, "std::invoke_result_t", "helper::invoke_result_t", 1)
	for _, tc := range []struct {
		name, wrapper, caller string
		exact                 bool
	}{
		{"captured lambda", wrap, use, true},
		{"enable if void", enabled, use, true},
		{"imported trait", imported + wrapped, use, true},
		{"forwarding trait", forwarded + wrapped, use, true},
		{"matching branches", conditional + wrapped, use, true},
		{"different branches", "#if USE_SYSTEM\n" + imported + "#else\n" + local + "#endif\n" + wrapped, use, false},
		{"matching branches with inline marker", "#include \"markers.hpp\"\n" + "#include <type_traits>\n#if CHOOSE\nLIB_START\nnamespace helper {using std::invoke_result_t;}\nLIB_END\n#else\nLIB_START\nnamespace helper {using std::invoke_result_t;}\nLIB_END\n#endif\n" + wrapped, use, true},
		{"trailing attribute", "#define BOUND [[clang::lifetimebound]]\n" + strings.Replace(wrap, "fn)", "fn BOUND)", 1), use, true},
		{"trailing token", strings.Replace(wrap, "fn)", "fn UNKNOWN)", 1), use, false},
		{"incompatible trait", local + wrapped, use, false},
		{"unknown branch", "#if UNKNOWN\n" + imported + "#endif\n" + wrapped, use, false},
		{"ambiguous trait", imported + imported + wrapped, use, false},
		{"wrong constraint", strings.Replace(enabled, "||", "&&", 1), use, false},
		{"different default", strings.Replace(enabled, "P&&...", "int", 1), use, false},
		{"const specialization", wrap + "namespace image { template<class R, class... P> class Handler<R(P...) const> {}; }", use, true},
		{"different specialization", wrap + "namespace image { template<class R> class Handler<R(Node*, int)> {}; }", use, false},
		{"missing wrapper", "", use, false},
		{"different namespace", strings.Replace(wrap, "namespace image", "namespace alt", 1), use, false},
		{"impermissible capture", wrap, strings.Replace(use, "&total", "", 1), false},
		{"wrong parameter", wrap, strings.Replace(use, "int n", "double n", 1), false},
		{"wrong namespace", wrap, strings.Replace(use, "Node* item", "alt::Node* item", 1), false},
		{"wrong other argument", wrap, strings.Replace(use, "Node* input", "alt::Node* input", 1), false},
		{"different pointer", wrap, strings.Replace(use, "Node* item", "const Node* item", 1), false},
		{"mutable", wrap, strings.Replace(use, "int n)", "int n) mutable", 1), false},
		{"generic", wrap, strings.Replace(use, "int n", "auto n", 1), false},
		{"return value", wrap, strings.Replace(use, "total += n;", "return n;", 1), false},
		{"other value", wrap, strings.Replace(use, "input, step", "input, total", 1), false},
		{"private", strings.Replace(wrap, "public:", "private:", 1), use, false},
		{"private constructor", start + ctor + " public: " + call + finish, use, false},
		{"explicit", strings.Replace(wrap, " Handler(", " explicit Handler(", 1), use, false},
		{"deleted constructor", strings.Replace(wrap, "fn) {}", "fn) = delete;", 1), use, false},
		{"wrong reference", strings.Replace(wrap, "const T&", "T&&", 1), use, false},
		{"wrong operator", strings.Replace(wrap, "P... values", "int n", 1), use, false},
		{"mutable operator", strings.Replace(wrap, "values) const", "values)", 1), use, false},
		{"pointer constructor", strings.Replace(wrap, "const T&", "T*", 1), use, false},
		{"unresolved conditional", "#if UNKNOWN\n" + wrap + "#endif\n", use, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{"/app/api.hpp": api, "/app/api.cc": body, "/app/use.cc": tc.caller, "/app/wrapper.hpp": tc.wrapper, "/app/shape.hpp": types}
			files["/app/markers.hpp"] = "#define LIB_START inline namespace v1 {\n#define LIB_END }\n"
			checkCPPArgumentBody(t, files, "visit(", "visit(", tc.exact)
		})
	}
}
