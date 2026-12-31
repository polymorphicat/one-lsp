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
