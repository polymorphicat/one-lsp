package lexical

import (
	"strings"
	"testing"
)

func TestCPPCallbackTemplateMembers(t *testing.T) {
	const include = "#include \"api.hpp\"\n"
	const hook = "template<class T>struct Hook;template<class R,class...P>struct Hook<R(*)(P...)>{void invoke();};"
	const good = "template<class T>struct Hook;template<class R,class...P>struct Hook<R(*)(P...)>{void @invoke();};"
	const caller = "void use(Hook<Action> h){h.^invoke();}"
	const alias = "using Action = void(*)(int);"
	const same = "template<class T>using Same=T;"
	for _, tc := range []struct{ name, header, body string }{
		{"callback", good + alias, caller},
		{"explicit", good, "void use(Hook<int(*)(int)> h){h.^invoke();}"},
		{"identity", good + same + "using Action=Same<int(*)(int)>;", caller},
		{"pointer wrapper", hook + "template<class T>using Ptr=T*;using Action=Ptr<int(*)(int)>;", caller},
		{"wrong alias", hook + "using Action=int;", caller},
		{"missing alias", hook, caller},
		{"ordinary pointer", hook + "using Action=int*;", caller},
		{"function reference", hook + "using Action=int(&)(int);", caller},
		{"specific", hook + "template<>struct Hook<void(*)(int)>{};" + alias, caller},
		{"optional alias", hook + "\n#ifdef PLATFORM\n" + alias + "\n#endif\n", caller},
		{"missing method", hook + alias, "void use(Hook<Action> h){h.^missing();}"},
	} {
		t.Run(tc.name, func(t *testing.T) { cppTarget(t, tc.header, include+tc.body) })
	}
}

func TestCPPWrappedNestedPointer(t *testing.T) {
	const include = "#include \"api.hpp\"\n"
	const typeDecl = "struct Value{int get();};"
	const selected = "struct Value{int @get();};"
	const decl = "struct Owner{struct State; Wrapper<std::unique_ptr<State>> state;int read();};"
	const use = "struct Owner::State{Value item;}; int Owner::read(){return state->item.^get();}"
	const wrapper = "template<class T> using Wrapper=T;"
	for _, tc := range []struct{ name, header, body string }{
		{"wrapped", selected + wrapper + decl, use},
		{"plain", selected + "struct Owner{struct State; std::unique_ptr<State> state;int read();};", use},
		{"local smart pointer", typeDecl + "namespace std{template<typename T>struct unique_ptr{};}" + wrapper + decl, use},
		{"opaque wrapper", typeDecl + "template<class T>struct Wrapper{};" + decl, use},
		{"wrong receiver", typeDecl + wrapper + decl, "struct Owner::State{Value item;}; int Owner::read(){return state.item.^get();}"},
		{"pointer wrapper", typeDecl + "template<class T> using Wrapper=T*;" + decl, use},
		{"custom deleter", typeDecl + "struct Owner{struct State; std::unique_ptr<State,Deleter> state;int read();};", use},
		{"wrong method", typeDecl + wrapper + decl, "struct Owner::State{Value item;}; int Owner::read(int){return state->item.^get();}"},
		{"missing nested type", typeDecl + wrapper + decl, "struct State{Value item;}; int Owner::read(){return state->item.^get();}"},
	} {
		t.Run(tc.name, func(t *testing.T) { cppTarget(t, "#include <memory>\n"+tc.header, include+tc.body) })
	}
}

func TestCPPCallbackNullability(t *testing.T) {
	const start = "template<class T>using Note\n#if CHECK(vendor::flag)\n [[clang::annotate(\"Pointer\")]]\n#endif\n#if CHECK_PTR\n= T _Nullable;\n#else\n"
	const end = "#endif\ntemplate<class T>struct Hook;template<class R,class...P>struct Hook<R(*)(P...)>{void invoke();};using Callback=Note<void(*)(int)>;"
	const caller = "#include \"api.hpp\"\nvoid f(Hook<Callback> hook){hook.^invoke();}"
	cppCheckFiles(t, start+"= T;\n"+strings.Replace(end, "invoke", "@invoke", 1), caller, true, false)
	cppCheckFiles(t, start+"= T*;\n"+end, caller, true, false)
}
