package lexical

import (
	"fmt"
	"testing"
)

func TestCPPReceiverAlias(t *testing.T) {
	const include = "#include \"api.hpp\"\n"
	const caller = "int f(lib::Item self){return self.^read();}"
	for _, tc := range []struct{ name, header string }{
		{"record", "namespace lib{ struct View{int @read();}; using Item=View;}"},
		{"qualified template", "namespace lib{namespace detail{template<class T>struct View{int @read();};} using Item=detail::View<int>;}"},
		{"unrelated class", "struct View{int read();};namespace lib{struct View{};using Item=View;}"},
		{"wrong namespace", "namespace other{struct View{int read();};} namespace lib{using Item=View;}"},
		{"wrong template", "namespace lib{struct View{int read();};using Item=View<int>;}"},
		{"missing template", "namespace lib{template<class T>struct View{int read();};using Item=View;}"},
		{"class specialization", "namespace lib{template<class T>struct View{int read();};template<>struct View<int>{};using Item=View<int>;}"},
		{"late declaration", "namespace lib{using Item=View;struct View{int read();};}"},
		{"pointer", "namespace lib{struct View{int read();};using Item=View*;}"},
		{"qualified const", "namespace lib{struct View{int read();};using Item=const View;}"},
		{"invalid alias", "namespace lib{using Item=Item;}"},
		{"unselected target", "namespace lib{\n#if OPTION\nstruct View{int read();};\n#endif\nusing Item=View;}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cppTarget(t, tc.header, include+caller)
			cppCheckTarget(t, tc.header, include+caller+"\nvoid unfinished(", true)
		})
	}
}

func TestCPPOptionalMethodSpecifier(t *testing.T) {
	const header = "#if OPTION\n#define PURE constexpr\n#else\n#define PURE%s\n#endif\nstruct View {\n PURE int %sread() const{return 1;}\n};\n"
	const text = "#include \"api.hpp\"\nint f(View x){return x.^read();}"
	cppCheckFiles(t, fmt.Sprintf(header, "", "@"), text, true, false)
	cppCheckFiles(t, fmt.Sprintf(header, "", "@")+"#undef PURE\n", text, true, false)
	cppCheckFiles(t, fmt.Sprintf(header, " private:", ""), text, true, false)
}
