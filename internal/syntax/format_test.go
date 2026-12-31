package syntax_test

import (
	"testing"

	"github.com/polymorphicat/one-lsp/internal/jvm"
	"github.com/polymorphicat/one-lsp/internal/lexical"
	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
)

func TestFormatSpacing(t *testing.T) {
	tests := []struct{ path, original, expected string }{
		{"test.js", "const s = '😀'; sum( 4 ,sum(  a,b ),  2 ); // sum(   5 )\r\n", "const s = '😀'; sum(4, sum(a, b), 2); // sum(   5 )\r\n"},
		{"test.ts", "function run( x:number,y:number ) { return f( x, y ); }", "function run(x:number, y:number) { return f(x, y); }"},
		{"test.py", "f(  'g( 2 )',x, )\nprint(f'{f( 1 )=}')\n", "f('g( 2 )', x,)\nprint(f'{f( 1 )=}')\n"},
		{"test.cs", "class C { void M() { F( 1,2 ); } }", "class C { void M() { F(1, 2); } }"},
		{"expression.cs", "class C { bool Ready=>(A&B)!=0; string Text()=>\"a=>b\"; }", "class C { bool Ready => (A & B) != 0; string Text() => \"a=>b\"; }"},
		{"test.java", "class C { void m() { f( 1,2 ); } }", "class C { void m() { f(1, 2); } }"},
		{"test.kt", "fun f() = sum( 1,2 )", "fun f() = sum(1, 2)"},
		{"build.gradle.kts", "tasks.named( \"run\" )", "tasks.named(\"run\")"},
		{"test.scala", "object A { def m() = f( 1,2 ) }", "object A { def m() = f(1, 2) }"},
		{"types.rs", "fn run< T :Read+Write,U >(v :&T,u:U)->Result< T,U >{ todo!() }", "fn run<T: Read + Write, U>(v: &T, u: U) -> Result<T, U> { todo!() }"},
		{"data.rs", "struct Data { buf :&'static [u8] } fn f() { let a :u8=1; let _ = Data { buf:b\"a:b\" }; }", "struct Data { buf: &'static [u8] } fn f() { let a: u8 = 1; let _ = Data { buf: b\"a:b\" }; }"},
		{"opaque.rs", "use api::{ A,B }; fn f(a:/*T*/u8){ m!(a :u8,a+b); }", "use api::{A, B}; fn f(a:/*T*/u8) { m!(a :u8,a+b); }"},
		{"test.rs", "fn f(){ dbg!(sum( 4 )); sum( 1,2 ); }", "fn f() { dbg!(sum( 4 )); sum(1, 2); }"},
		{"test.c", "#define F(x) sum( x )\nint v(void){return sum( 1,2 );}", "#define F(x) sum( x )\nint v(void) {return sum(1, 2);}"},
		{"recover.c", "#define TEXT(x) #x\nstruct Hooks { void (API *call)(int); };\nint f(){\n if(x>0){\ny=fn( 1,2 );\n }\nTEXT( a+b ); puts( \"x+y\" );\n}\nint g(){ z=2; bad( ; }", "#define TEXT(x) #x\nstruct Hooks { void (API *call)(int); };\nint f() {\n  if (x > 0) {\n    y = fn(1, 2);\n  }\n  TEXT( a+b ); puts(\"x+y\");\n}\nint g(){ z=2; bad( ; }"},
		{"label.c", "int f(){\ngoto done;\ndone:\n  return x+1;\n}", "int f() {\n  goto done;\ndone:\n  return x + 1;\n}"},
		{"macro.c", "#if DEBUG\n# define SHOW(x) #x\n#endif\nvoid f(){ SHOW( a+b ); bar( a+b ); }", "#if DEBUG\n# define SHOW(x) #x\n#endif\nvoid f() { SHOW( a+b ); bar(a + b); }"},
		{"test.cpp", "int v() {return sum( /*c*/ 1,2 );}", "int v() {return sum( /*c*/ 1, 2);}"},
		{"test.sh", "echo    \"a    b\"   c\ncat <<EOF\nq    w\nEOF\n", "echo \"a    b\" c\ncat <<EOF\nq    w\nEOF\n"},
		{"test.php", "<?php echo f( 1,2 );", "<?php echo f(1, 2);"},
		{"nested.java", "class C{\r\n void run(){\r\nif(x>0){\r\n int y=f( x,2 );\r\n }\r\n }\r\n }", "class C {\r\n  void run() {\r\n    if (x > 0) {\r\n      int y = f(x, 2);\r\n    }\r\n  }\r\n}"},
		{"expr.py", "if ok:\n    x='😀'+' ' # a+b\n    f(k=1)\n", "if ok:\n    x = '😀' + ' ' # a+b\n    f(k=1)\n"},
		{"types.py", "def f( x :int=2,y = 3 ):\n\tvalue : str='a=b'\n\treturn g( x ,y = y ) # y = 2\n", "def f(x: int = 2, y=3):\n\tvalue: str = 'a=b'\n\treturn g(x, y=y) # y = 2\n"},
		{"slice.py", "part = a[1 : 4]\nif enabled:\n  log(f'{obj :>3}')\n", "part = a[1 : 4]\nif enabled:\n  log(f'{obj :>3}')\n"},
		{"ops.cpp", "int f(int *p) { return (*p+1)*-2; }", "int f(int *p) { return (*p + 1) * -2; }"},
		{"no.sh", "var=foo; x=$((1+2))\n", "var=foo; x=$((1+2))\n"},
		{"invalid.js", "f( 2 ); g(", "f( 2 ); g("},
		{"lines.py", "f(\n   a,\n   b,\n)\n", "f(\n   a,\n   b,\n)\n"},
	}
	for _, tc := range tests {
		t.Run(tc.path, func(t *testing.T) {
			grammar := lexical.Grammar(tc.path)
			if grammar == nil {
				grammar = jvm.Grammar(tc.path)
			}
			format := func(text string) []protocol.TextEdit {
				return syntax.Format([]byte(text), grammar, lexical.Language(tc.path), syntax.FormatOptions{TabSize: 2, InsertSpaces: true})
			}
			got := tc.original
			edits := format(got)
			limit := len(got)
			for i := len(edits) - 1; i >= 0; i-- {
				e := edits[i]
				start, ok := protocol.Offset(tc.original, e.Range.Start)
				end, okEnd := protocol.Offset(tc.original, e.Range.End)
				if !ok || !okEnd || start > end || end > limit {
					t.Fatalf("invalid or overlapping edit %+v", e)
				}
				got = got[:start] + e.NewText + got[end:]
				limit = start
			}
			if got != tc.expected || len(format(got)) != 0 {
				t.Fatalf("got %q, want stable result %q", got, tc.expected)
			}
		})
	}
}
