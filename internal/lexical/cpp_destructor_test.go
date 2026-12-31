package lexical

import "testing"

func TestCPPDestructorBody(t *testing.T) {
	const include = "#include \"api.hpp\"\n"
	for _, tc := range []struct{ name, header, body string }{
		{"free function", "void @stop(); struct Device{~Device();};", "Device::~Device(){^stop();}"},
		{"missing function", "struct Device{~Device();};", "Device::~Device(){^stop();}"},
		{"other class", "struct Other{void stop();}; struct Device{~Device();};", "Device::~Device(){^stop();}"},
		{"nested class", "namespace wire{void @stop(); struct Device{struct Guard{~Guard();};};}", "namespace wire{ Device::Guard::~Guard(){^stop();} }"},
		{"wrong arity", "void stop(int); struct Device{~Device();};", "Device::~Device(){^stop();}"},
		{"inactive", "void stop(); struct Device{~Device();};", "Device::~Device(){\n#if 0\n^stop();\n#endif\n}"},
		{"macro before member", "class Device{void stop();public:~Device();};\n#define @stop() 0\n", "Device::~Device(){^stop();}"},
		{"member shadow", "void stop(); class Device{void @stop();public:~Device();};", "Device::~Device(){^stop();}"},
		{"member not callable", "void stop(); class Device{void stop(int);public:~Device();};", "Device::~Device(){^stop();}"},
		{"member hidden global", "void stop(); class Device{void @stop();public:void run();};", "void Device::run(){^stop();}"},
		{"invalid method evidence", "void stop(); class Device{void stop();public:void run(int);};", "void Device::run(){^stop();}"},
		{"undeclared destructor", "void stop(); class Device{void stop();};", "Device::~Device(){^stop();}"},
		{"missing member arity", "void stop(); class Device{void stop(int);public:void run();};", "void Device::run(){^stop();}"},
		{"explicit global", "void @stop(); class Device{void stop();public:~Device();};", "Device::~Device(){::^stop();}"},
		{"unrelated method", "void @stop();class Device{public:void run();};", "void Device::run(){^stop();}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cppTarget(t, tc.header, include+tc.body)
			cppCheckTarget(t, tc.header, include+tc.body+"\nvoid unfinished(", true)
		})
	}
}
