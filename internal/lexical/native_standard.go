package lexical

import "strings"

// These values are shared by GCC and Clang in their final dialects. Recent
// drafts can use different dates across compiler releases. In those modes
// the macro is defined, but a numeric comparison must remain undecided.
func standardMacros(std string) (cpp, c macroSetting, ok bool) {
	if version, gnu := strings.CutPrefix(std, "gnu"); gnu {
		std = "c" + version
	}
	switch std {
	case "c++98", "c++03":
		cpp.value = "199711L"
	case "c++11", "c++0x":
		cpp.value = "201103L"
	case "c++14", "c++1y":
		cpp.value = "201402L"
	case "c++17", "c++1z":
		cpp.value = "201703L"
	case "c++20", "c++2a":
		cpp.value = "202002L"
	case "c++23", "c++2b", "c++26", "c++2c":
		cpp.defined = true
	case "c89", "c90", "iso9899:1990":
		// Neither __STDC_VERSION__ nor __cplusplus exists in C90.
	case "iso9899:199409":
		c.value = "199409L"
	case "c99", "c9x", "iso9899:1999":
		c.value = "199901L"
	case "c11", "c1x", "iso9899:2011":
		c.value = "201112L"
	case "c17", "c18", "iso9899:2017", "iso9899:2018":
		c.value = "201710L"
	case "c23", "c2x":
		c.defined = true
	default:
		return cpp, c, false
	}
	cpp.defined = cpp.defined || cpp.value != ""
	c.defined = c.defined || c.value != ""
	return cpp, c, true
}

func (profile *nativeFlags) applyStandard(std string) {
	cpp, c, ok := standardMacros(std)
	if !ok {
		return
	}
	// Explicit -D and -U apply after predefined macros, independent of
	// their position relative to -std on the command line.
	if _, explicit := profile.macros["__cplusplus"]; !explicit {
		profile.macros["__cplusplus"] = cpp
	}
	if _, explicit := profile.macros["__STDC_VERSION__"]; !explicit {
		profile.macros["__STDC_VERSION__"] = c
	}
}
