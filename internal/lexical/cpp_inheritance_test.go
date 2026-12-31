package lexical

import "testing"

func TestCPPInheritedLookup(t *testing.T) {
	const include = "#include \"api.hpp\"\n"
	const base = "class Base {protected: static void ready();};"
	const bridge = "template<class T> struct Link : Base {};"
	const self = "struct Child : Link<Child> {void start();};"
	const use = "void Child::start(){ ^ready(); }"
	for _, tc := range []struct{ name, header, body string }{
		{"protected through template", "class Base {protected: static void @ready();};" + bridge + self, use},
		{"private through template", "class Base {static void ready();};" + bridge + self, use},
		{"not in derived", base + bridge + self, "void run(Child& c){ c.^ready(); }"},
		{"bad enclosing signature", base + bridge + self, "void Child::start(int){ ^ready(); }"},
		{"wrong receiver type", base + bridge + "struct Child:Link<Child>{void start(Base& b);};", "void Child::start(Base& b){ b.^ready(); }"},
		{"specialized base", base + bridge + "struct Child; template<> struct Link<Child>{};" + self, use},
		{"dependent base", "struct T{void ready();}; template<class T> struct Link : T {};" + self, use},
		{"invalid template", base + "struct Link : Base{};" + self, use},
		{"shadowed", base + bridge + "struct Child:Link<Child>{void ready(int);void start();};", use},
		{"missing second base", "struct Left{void ready();};struct Child:Left,Right{void start();};", use},
		{"unambiguous secondary base", "struct Left{};struct Right{void @ready();};struct Child:Left,Right{void start();};", use},
		{"ambiguous secondary base", "struct Left{void ready(int);};struct Right{void ready();};struct Child:Left,Right{void start();};", use},
		{"qualified base", "namespace api{ template<class T>struct Right{void @ready();}; } struct Child: ::api::Right<int>{void start();};", use},
		{"diamond", "struct A{void ready();};struct Left:A{};struct Right:A{};struct Child:Left,Right{void start();};", use},
		{"optional base", "#if MAYBE\n" + base + "\n#endif\n" + bridge + self, use},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cppTarget(t, tc.header, include+tc.body)
			cppCheckTarget(t, tc.header, include+tc.body+"\nvoid incomplete(", true)
		})
	}
}
