package lexical

import "testing"

func TestCPPReturnExpressionGuard(t *testing.T) {
	const before = "#include \"api.hpp\"\nbool old(){return\n#if DEVICE\n  test() &&\n#endif\n  rest();\n}\n"
	const body = "int run(Item item){return item.^value();}\n"
	cppCheckTarget(t, "struct Item{int @value();};", before+body, true)
	cppCheckTarget(t, "struct Item{int value();};", before+"#if OTHER\n"+body+"#endif\n", true)
	cppCheckTarget(t, "struct Item{int value();};", before+"int run(Other item){return item.^value();}\n", true)
}

func TestCPPCastAndTemplateMethod(t *testing.T) {
	const include = "#include \"api.hpp\"\n"
	const begin = "void use(void* p){auto* q = static_cast<X*>(p);q->template ^get<0>();}"
	for _, tc := range []struct{ name, header, body string }{
		{"lvalue", "struct X{template<int N> void @get() &;template<int N>void get() &&;};", begin},
		{"wrong ref", "struct X{template<int N> void get() &&;};", begin},
		{"wrong argument", "struct X{template<class T> void get() &;};", begin},
		{"wrong cast", "struct X{template<int N>void get() &;}; struct Y{};", "void use(void* p){auto* q = static_cast<Y*>(p);q->template ^get<0>();}"},
		{"const", "struct X{template<int N>void get() &; template<int N>void @get() const &;};", "void use(void* p){auto* q=static_cast<const X*>(p);q->template ^get<0>();}"},
		{"private", "class X{template<int N>void get() &;};", begin},
		{"conditional constructor", "struct X{\n#if A\nX(){}\n#else\nX()=default;\n#endif\ntemplate<int N>void @get() &;};", begin},
		{"conditional access", "struct X{\n#if A\nX(){}\n#else\nprivate:\n#endif\ntemplate<int N>void get() &;};", begin},
		{"specialized base", "template<class...Ts>struct B{template<int N>void @get() &;};template<>struct B<>{};struct X:B<int>{};", begin},
		{"conflicting specialization", "template<class...Ts>struct B{template<int N>void get() &;};template<>struct B<int>{};struct X:B<int>{};", begin},
	} {
		t.Run(tc.name, func(t *testing.T) { cppTarget(t, tc.header, include+tc.body) })
	}
}

func TestCPPInstantiationDoesNotSpecialize(t *testing.T) {
	const header = "template<int N>struct Item{int @get();};extern template struct Item<3>;"
	const body = "#include \"api.hpp\"\nint f(Item<3> item){return item.^get();} template struct Item<3>;"
	cppCheckFiles(t, header, body, true, true)
}
