package lexical

import "testing"

func TestCPPStaticCalls(t *testing.T) {
	const include = "#include \"api.hpp\"\n"
	for _, tc := range []struct{ name, header, body string }{
		{"simple", "struct Rate { static int @scale(int n); };", "int f(){return Rate::^scale(1);}"},
		{"final class", "struct Rate final { static int @scale(int n); };", "int f(){return Rate::^scale(1);}"},
		{"template", "struct Rate { template<class T> static int @scale(T n); };", "int f(){return Rate::^scale(1);}"},
		{"namespace", "namespace units {struct Rate { static int @scale(int); };}", "namespace units {int f(){return Rate::^scale(1);}}"},
		{"anonymous", "namespace units {struct Rate { static int @scale(int); };}", "namespace units {namespace {int f(){return Rate::^scale(1);}}}"},
		{"anonymous shadow", "namespace units {struct Rate { static int scale(int); };}", "namespace units {namespace {struct Rate{}; int f(){return Rate::^scale(1);}}}"},
		{"explicit namespace", "namespace units {struct Rate { static int @scale(int); };}", "int f(){return units::Rate::^scale(1);}"},
		{"global", "struct Rate { static int @scale(int n); };", "namespace bad {struct Rate {}; int f(){return ::Rate::^scale(1);}}"},
		{"missing qualifier", "struct Rate { static int scale(int n); };", "int f(){return Missing::^scale(1);}"},
		{"missing class member", "struct Rate {}; struct Other{static int scale(int);};", "int f(){return Rate::^scale(1);}"},
		{"out-of-line instance", "struct Rate { int scale(int n); }; inline int Rate::scale(int n){return n;}", "int f(){return Rate::^scale(1);}"},
		{"out-of-line static", "struct Rate { static int scale(int n); }; inline int Rate::@scale(int n){return n;}", "int f(){return Rate::^scale(1);}"},
		{"missing receiver", "struct Rate { int scale(int n); };", "int f(){return Rate::^scale(1);}"},
		{"wrong arity", "struct Rate { static int scale(int n); };", "int f(){return Rate::^scale();}"},
		{"wrong literal", "struct Rate { static int scale(int n); };", "int f(){return Rate::^scale(\"bad\");}"},
		{"private", "class Rate { static int scale(int n); };", "int f(){return Rate::^scale(1);}"},
		{"deleted", "struct Rate { static int scale(int n)=delete; };", "int f(){return Rate::^scale(1);}"},
		{"conditional", "struct Rate {\n#if MISSING\n static int scale(int n);\n#endif\n };", "int f(){return Rate::^scale(1);}"},
		{"conditional receiver", "#ifdef ENABLED\nstruct Rate { static int scale(int); };\n#endif\n", "int f(){return Rate::^scale(1);}"},
		{"ambiguous", "struct Rate { static int scale(int); static int scale(double); };", "int f(){return Rate::^scale(missing);}"},
		{"wrong template", "struct Rate { static int scale(int n); };", "int f(){return Rate::^scale<int>(1);}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cppTarget(t, tc.header, include+tc.body)
			cppCheckTarget(t, tc.header, include+tc.body+"\nvoid incomplete(", true)
		})
	}
}

func TestCPPRecoveringMember(t *testing.T) {
	const inc = "#include \"api.hpp\"\n"
	for _, tc := range []struct{ name, header, body string }{
		{"pointer result", "struct Item {int* @get() const;};", "int *run(const Item &it) {return it.^get();}"},
		{"pointer const mismatch", "struct Item {int* get();};", "int *run(const Item &it) {return it.^get();}"},
		{"instance argument", "struct Item {int @get(int);};", "int run(Item &it) {return it.^get(2);}"},
		{"instance arity mismatch", "struct Item {int get(int);};", "int run(Item &it) {return it.^get(2,3);}"},
		{"parent type", "namespace lib {struct Item{int @get() const;};}", "namespace lib::inner {int run(Item it){return it.^get();}}"},
		{"hidden parent type", "namespace lib {struct Item{int get() const;}; namespace inner {struct Item{};}}", "namespace lib::inner {int run(Item it){return it.^get();}}"},
		{"inherited", "struct Base{int @get() const;}; struct Item:public Base{};", "int run(Item it){return it.^get();}"},
		{"private base", "struct Base{int get() const;}; class Item:Base{};", "int run(Item it){return it.^get();}"},
		{"hidden base", "struct Base{int get() const;}; class Item:public Base{int get(int);};", "int run(Item it){return it.^get();}"},
		{"ambiguous base", "struct Base{int get() const;}; struct Other{int get() const;}; struct Item:Base, Other{};", "int run(Item it){return it.^get();}"},
		{"wrong receiver", "struct Item{int get(int);}; struct Other{};", "int run(Other it){return it.^get(1);}"},
		{"template method", "struct Item {template<typename T> bool @is() const;};", "bool run(Item &it){return it.^is<int>();}"},
		{"not template method", "struct Item {bool is() const;};", "bool run(Item &it){return it.^is<int>();}"},
		{"wrong template arity", "struct Item {template<typename T> bool is() const;};", "bool run(Item &it){return it.^is<int,int>();}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cppTarget(t, tc.header, inc+tc.body)
			cppCheckTarget(t, tc.header, inc+tc.body+"\nvoid incomplete(", true)
		})
	}
}
