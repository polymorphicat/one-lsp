package lexical

import "testing"

func TestCPPMethodEvidence(t *testing.T) {
	const inc = "#include \"api.hpp\"\n"
	for _, tc := range []struct{ name, header, body string }{
		{"overload", "struct Item{int @run(int);int run(double);};", "int f(Item it){int key=1;return it.^run(key);}"},
		{"other overload", "struct Item{int run(int);int @run(double);};", "int f(Item it){return it.^run(3.0);}"},
		{"undeclared argument", "struct Item{int run(int);int run(double);};", "int f(Item it){return it.^run(missing);}"},
		{"ambiguous conversion", "struct Item{int run(short);int run(long);};", "int f(Item it){return it.^run(3);}"},
		{"different arity", "struct Item{int run(int);int @run(int,int);};", "int f(Item it){return it.^run(1,2);}"},
		{"default argument conflict", "struct Item{int run(int);int run(int,int=0);};", "int f(Item it){return it.^run(1);}"},
		{"out of line overload", "struct Item{int run(int) const;int run(double) const;}; inline int Item::run(double) const{return 0;} inline int Item::@run(int) const{return 1;}", "int f(Item it){return it.^run(1);}"},
		{"private overload", "class Item{int run(int);public:int run(double);};", "int f(Item it){return it.^run(1);}"},
		{"own private method", "class Item{int @run(int);public:int use();};", "int Item::use(){return ^run(1);}"},
		{"unrelated private method", "class Item{int run(int);};struct Other{int use();};", "int Other::use(){return ^run(1);}"},
		{"mismatched enclosing method", "class Item{int run(int);public:int use();};", "int Item::use(int){return ^run(1);}"},
		{"implicit static", "class Item{static int run(int);public:int use();};inline int Item::@run(int value){return value;}", "int Item::use(){return ^run(1);}"},
		{"implicit receiver on static", "class Item{int run(int);public:static int use();};", "int Item::use(){return ^run(1);}"},
		{"explicit private same class", "class Item{int @run(int);public:int use(Item other);};", "int Item::use(Item other){return other.^run(1);}"},
		{"explicit private origin", "class Item{int run(int);};struct Other{int use(Item x);};", "int Other::use(Item x){return x.^run(1);}"},
		{"friend", "class Item{int @run(int);friend class Holder;};struct Holder{int use(Item other);};", "int Holder::use(Item x){return x.^run(1);}"},
		{"wrong friend", "class Item{int run(int);friend class Different;};struct Holder{int use(Item other);};", "int Holder::use(Item x){return x.^run(1);}"},
		{"const enclosing", "class Item{int run(int);public:int use() const;};", "int Item::use()const{return ^run(1);}"},
		{"nested instance", "struct Outer{struct Inner{int @get();}; Inner field;};", "int f(Outer* o){return o->field.^get();}"},
		{"wrong nested", "struct Other{int get();};struct Outer{struct Inner{};Inner field;};", "int f(Outer* o){return o->field.^get();}"},
		{"wrong operator", "struct Inner{int get();};struct Outer{Inner field;};", "int f(Outer* o){return o->field->^get();}"},
		{"private chain", "struct Inner{int get();};class Outer{Inner field;};", "int f(Outer* o){return o->field.^get();}"},
		{"private chain inside", "struct Inner{int @get();};class Outer{Inner field;public:int use();};", "int Outer::use(){return this->field.^get();}"},
		{"result chain", "struct Inner{int @get();};struct Outer{Inner* field();};", "int f(Outer& o){return o.field()->^get();}"},
		{"ambiguous chain", "struct Inner{int get();};struct Outer{Inner* field();Inner* field(int=0);};", "int f(Outer& o){return o.field()->^get();}"},
		{"const method", "struct Item{int run();int @run()const;};", "int f(const Item& it){return it.^run();}"},
		{"mutable method", "struct Item{int @run();int run()const;};", "int f(Item& it){return it.^run();}"},
		{"local pointer return", "struct S{};struct Item{static int run(int);static int @run(S*);};", "namespace{S* make(int n){return nullptr;}} int f(){return Item::^run(make(1));}"},
		{"default parameter", "struct S{};struct Item{static int run(int n=0);static int @run(S*);};", "namespace{S* make(int n){return nullptr;}} int f(){return Item::^run(make(1));}"},
		{"unresolved return", "struct S{};struct Item{static int run(int);static int run(S*);};", "namespace{S* make(int n){return nullptr;}} int f(){return Item::^run(make(missing));}"},
		{"unrelated conditional member", "struct Item{int @read();};struct Wrapper{\n#ifdef FLAG\nint read();\n#endif\n};", "int f(Item it){return it.^read();}"},
		{"alternative member", "struct Item{int read();\n#ifdef FLAG\nint read() const;\n#endif\n};", "int f(Item it){return it.^read();}"},
		{"local field", "struct Thing{int @get()const;};", "struct Box{ Thing sub; int use()const{return sub.^get();}};"},
		{"range receiver", "struct Thing{int @get()const;};", "int use(Thing (&items)[2]){for(Thing const &t:items){return t.^get();} return 0;}"},
		{"wrong range pointer", "struct Thing{int get()const;};", "int use(Thing (&items)[2]){for(Thing const &t:items){return t->^get();}return 0;}"},
		{"range shadowed", "struct Thing{int get()const;};struct Other{};", "int use(Thing (&items)[2]){for(Thing &t:items){{Other t;return t.^get();}}return 0;}"},
		{"class specialization", "template<class T>struct Item{int run();};template<>struct Item<int>{};", "int use(Item<int> x){return x.^run();}"},
		{"type argument required", "struct Item{template<typename T>int run();};", "int use(Item x){return x.^run<42>();}"},
		{"value argument required", "struct Item{template<int N>int run();};", "int use(Item x){return x.^run<int>();}"},
		{"duplicate receiver class", "struct Item{int run();};struct Item{};", "int use(Item x){return x.^run();}"},
		{"wrong member type", "struct Item{int run(int n);};", "int use(Item x){return x.^run(\"abc\");}"},
		{"class template", "template<int N> class Item{template<int K>int @run();public:int use();};", "template<int N> int Item<N>::use(){Item<N> x;return x.^run<2>();}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cppTarget(t, tc.header, inc+tc.body)
			cppCheckTarget(t, tc.header, inc+tc.body+"\nvoid unfinished(", true)
		})
	}
}
