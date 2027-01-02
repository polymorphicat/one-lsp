package lexical

import "testing"

func TestCPPPrototypeDeclarators(t *testing.T) {
	const include = "#include \"api.hpp\"\n"
	for _, tc := range []struct{ name, header, body string }{
		{"qualified outer result", "namespace wire{struct Code{}; struct Reader{Code @get();};}", "wire::Code wire::Reader::^get(){return {};}"},
		{"other qualified result", "namespace wire{struct Code{}; struct Reader{Code get();};} namespace other{struct Code{};}", "other::Code wire::Reader::^get(){return {};}"},
		{"nested return", "struct Clock { struct Tick {}; Tick @read(int n); };", "Clock::Tick Clock::^read(int n){return Tick{};}"},
		{"unrelated return", "struct Time {}; struct Clock {struct Time {}; Time read();};", "Time Clock::^read(){return Time{};}"},
		{"wrong nested return", "struct Clock { struct Tick {}; struct Other {}; Tick read(); };", "Clock::Other Clock::^read(){return Other{};}"},
		{"out-of-line alias", "struct Clock { struct Tick {}; Tick @read(); };", "using Tick = Clock::Tick; Tick Clock::^read(){return Tick{};}"},
		{"alias mismatch", "struct Clock { struct Tick {}; Tick read(); };", "using Tick = Wrong::Tick; Tick Clock::^read(){return Tick{};}"},
		{"nested alias", "struct Clock { using Tick = int; Tick @read(); };", "Clock::Tick Clock::^read(){return 0;}"},
		{"pointer return", "struct Clock { int* @read(int n); };", "int *Clock::^read(int x){return nullptr;}"},
		{"pointer depth", "struct Clock { int* read(int n); };", "int **Clock::^read(int x){return nullptr;}"},
		{"const mismatch", "struct Clock { const int* read(int n); };", "int *Clock::^read(int x){return nullptr;}"},
		{"fixed array", "int @run(const char data[10]);", "int ^run(const char buf[10]){return buf[0];}"},
		{"fixed array mismatch", "int run(const char data[10]);", "int ^run(const char buf[11]){return buf[0];}"},
		{"unnamed pointer", "int @run(const char*);", "int ^run(const char *buf){return buf[0];}"},
		{"wrong pointer qualification", "int run(const char*);", "int ^run(char *buf){return buf[0];}"},
		{"constructor", "struct Clock { Clock(); @Clock(int); };", "Clock::^Clock(int start){}"},
		{"constructor overload", "struct Clock { Clock(); Clock(double); };", "Clock::^Clock(int start){}"},
	} {
		t.Run(tc.name, func(t *testing.T) { cppTarget(t, tc.header, include+tc.body) })
	}
}

func TestCPPStandaloneFunctionDefinition(t *testing.T) {
	const inc = "#include \"api.hpp\"\n"
	const body = "void ^save(const std::string* text, int n) {}\n"
	const self = "void ^@save(const std::string* text, int n) {}\n"
	for _, tc := range []struct{ name, header, source string }{
		{"standalone", "int other();", inc + self},
		{"namespace", "", "namespace media {\n" + self + "}\n"},
		{"prototype", "void @save(const std::string*, int);", inc + body},
		{"other signature", "void save(int);", inc + body},
		{"ambiguous", "void save(const std::string*, int); void save(const std::string*, int);", inc + body},
		{"unknown prototype", "#if MAYBE\nvoid save(const std::string*, int);\n#endif\n", inc + body},
		{"unknown definition", "", "#if MAYBE\n" + body + "#endif\n"},
		{"excluded definition", "", "#if 0\n" + body + "#endif\n"},
		{"overload", "", "void save(int n) {}\n" + body},
		{"missing qualified owner", "", "void Writer::^save(int n) {}"},
		{"late include", "void save(const std::string*, int);", body + inc},
	} {
		t.Run(tc.name, func(t *testing.T) { cppTarget(t, tc.header, tc.source) })
	}
	cppCheckTarget(t, "", "int previous = ;\n"+self, true)
	cppCheckTarget(t, "", "void ^save(int n) { int broken = ; }\n", true)
}

func TestCPPInternalFunctionDefinition(t *testing.T) {
	const include = "#include \"api.hpp\"\n"
	for _, tc := range []struct{ name, header, source string }{
		{"static", "void other();", "static void ^@tick() {}"},
		{"anonymous", "", "namespace { void ^@tick(lib::View v) {} }"},
		{"nested", "", "namespace clock { namespace { void ^@tick(int) {} }}"},
		{"namespace static", "", "namespace clock { static void ^@tick(int) {} }"},
		{"header name", "void tick();", "static void ^tick() {}"},
		{"anonymous header name", "namespace { void tick(int); }", "namespace { void ^tick(int) {} }"},
		{"header macro", "#define tick replacement\n", "static void ^tick() {}"},
		{"local macro", "", "#define tick replacement\nnamespace { void ^tick() {} }\n#undef tick\n"},
		{"conflicting prototype", "", "static void tick(); static void ^tick() {}"},
		{"overload", "", "namespace { void tick(int) {} void ^tick() {} }"},
		{"unknown branch", "", "#if FEATURE\nstatic void ^tick() {}\n#endif\n"},
		{"excluded branch", "", "#if 0\nnamespace { void ^tick() {} }\n#endif\n"},
		{"missing owner", "", "namespace { void Clock::^tick() {} }"},
	} {
		t.Run(tc.name, func(t *testing.T) { cppTarget(t, tc.header, include+tc.source) })
	}
	cppTarget(t, "", "namespace { void ^tick() {} }", "-Dtick=replacement")
	cppCheckTarget(t, "", "int broken = ;\nstatic void ^@tick() {}\n", true)
	cppCheckTarget(t, "", "static void ^tick() { int broken = ; }\n", true)
}
