package lexical

import "testing"

func TestCPPNamespaceVariableDefinition(t *testing.T) {
	const inc = "#include \"api.hpp\"\n"
	for _, tc := range []struct{ name, header, body string }{
		{"plain", "extern int @count;", "int ^count=4;"},
		{"assigned", "namespace lib {extern int @count;}", "namespace lib {int ^count{4};}"},
		{"enum initializer", "enum Flag{Start};extern int @count;", "int ^count(Start);"},
		{"scoped enum", "enum class Flag{Start};extern int count;", "int ^count(Start);"},
		{"function prototype", "struct Start{};extern int count;", "int ^count(Start);"},
		{"type mismatch", "extern double count;", "int ^count=4;"},
		{"qualifier mismatch", "extern const int count;", "int ^count=4;"},
		{"private variable", "extern int count;", "static int ^count=4;"},
		{"wrong namespace", "namespace lib{extern int count;}", "int ^count=4;"},
		{"duplicate", "extern int count;extern int count;", "int ^count=4;"},
		{"optional", "#ifdef FLAG\nextern int count;\n#endif\n", "int ^count=4;"},
		{"unavailable", "", "int ^count=4;"},
	} {
		t.Run(tc.name, func(t *testing.T) { cppTarget(t, tc.header, inc+tc.body) })
	}
}
