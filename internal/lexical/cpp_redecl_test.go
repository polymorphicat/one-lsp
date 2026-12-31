package lexical

import "testing"

func TestCPPRepeatedDeclarations(t *testing.T) {
	const inc = "#include \"api.hpp\"\n"
	for _, tc := range []struct{ name, header, body string }{
		{"declared inline", "int open(int n); inline int @open(int x){return x;}", "int use(){return ^open(1);}"},
		{"incompatible repeated call", "int open(int n);inline int open(int x){return x;}", `int use(){return ^open("x");}`},
		{"wrong arity", "int open(int n);inline int open(int x){return x;}", "int use(){return ^open(1,2);}"},
		{"duplicate definitions", "inline int open(int n){return n;} inline int open(int x){return x;}", "int use(){return ^open(1);}"},
		{"ambiguous prototype", "int open(double); inline int open(int x){return x;}", "int use(){return ^open(missing);}"},
		{"uncertain body", "int open(int);\n#if OPTION\ninline int open(int n){return n;}\n#endif\n", "int use(){return ^open(1);}"},
		{"class forward", "struct View;struct @View{View(int n);};", "void f(){auto v=^View(1);}"},
		{"incompatible constructor", "struct View;struct View{View(int n);};", `void f(){auto v=^View("x");}`},
		{"wrong class arity", "struct View;struct View{View(int n);};", "void f(){auto v=^View(1,2);}"},
		{"private constructor", "class View;class View{View(int n);};", "void f(){auto v=^View(1);}"},
		{"deleted constructor", "struct View;struct View{View(int n)=delete;};", "void f(){auto v=^View(1);}"},
		{"unrelated branch", "struct View;class @View{public: View(int n);private:\n#ifdef PLATFORM\nView *link;\n#endif\n};", "int f(){auto v=^View(1);}"},
		{"conditional constructor", "struct View;class View{public: View(int n);private:\n#ifdef PLATFORM\nView(double);\n#endif\n};", "int f(){auto v=^View(1);}"},
		{"class and function", "struct View;struct View{View(int n);};int @View(int);", "void f(){auto v=^View(1);}"},
		{"class template", "template<class T>struct View;template<class T>struct @View{View();};", "void f(){auto v=^View<int>();}"},
		{"non-template class", "struct View;struct View{View();};", "void f(){auto v=^View<int>();}"},
		{"template header", "template<class T>int push(const T& v);template<class T>int @push(const T& value){return value;}", "int use(int value){return ^push<int>(value);}"},
		{"template overload", "template<class T>int push(double,T);template<class T>int @push(T v,double n){return v;}", "int use(int value,double n){return ^push<int>(value,n);}"},
		{"template wrapper", "template<class T>int @push(T x,double n){return x;}template<class T>int push(double n,T v){return v;}", "int push(int v,double d){return ^push<int>(v,d);} int push(double d,int v){return push<int>(d,v);}"},
		{"template conflict", "template<class T>int push(double n,T v){return v;}template<class T>int push(T v,double n){return v;}", "int use(double v,double n){return ^push<double>(v,n);}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cppTarget(t, tc.header, inc+tc.body)
			cppCheckTarget(t, tc.header, inc+tc.body+"\nvoid unfinished(", true)
		})
	}
}

func TestCPPFriendRedeclarations(t *testing.T) {
	const header = "namespace lib {\nclass\n#if FEATURE\nalignas(unsigned long)\n#endif\nValue { public: friend constexpr int use(Value v); };\n"
	const source = "#include \"api.hpp\"\nint f(lib::Value val){return lib::^use(val);}"
	for _, tc := range []struct{ name, decl string }{
		{"matching", "constexpr int @use(Value arg){return 0;}}"},
		{"conflicting result", "constexpr bool use(Value arg){return false;}}"},
		{"conflicting parameter", "constexpr int use(int arg){return 1;}}"},
	} {
		t.Run(tc.name, func(t *testing.T) { cppCheckFiles(t, header+tc.decl, source, true, false) })
	}
}
