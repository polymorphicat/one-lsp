package server

import "testing"

func TestBareRenameNames(t *testing.T) {
	blocked := map[string]string{
		"javascript": "yield", "typescript": "interface", "java": "synchronized",
		"kotlin": "when", "scala": "given", "python": "None", "c": "_Static_assert",
		"cpp": "template", "csharp": "delegate", "rust": "Self", "php": "fUnCtIoN", "shellscript": "fi",
	}
	for lang, reserved := range blocked {
		if !validRenameName(lang, "total_2") {
			t.Errorf("valid identifier rejected for %s", lang)
		}
		for _, s := range []string{reserved, "", "2x", "a b", "a-b", "a.b", "a\nreturn", "😀", "\xff"} {
			if validRenameName(lang, s) {
				t.Errorf("%s accepted %q", lang, s)
			}
		}
	}
	for _, lang := range []string{"java", "typescript", "javascript"} {
		if !validRenameName(lang, "$计数2") {
			t.Errorf("%s rejected a valid unicode identifier", lang)
		}
	}
	if validRenameName("shellscript", "变量") || validRenameName("php", "$item") || validRenameName("cmake", "foo") {
		t.Fatal("unexpected identifier")
	}
}
