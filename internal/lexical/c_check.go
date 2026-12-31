package lexical

import (
	"strconv"
	"strings"

	ts "github.com/tree-sitter/go-tree-sitter"
)

// Restrict the C check to one level of pointer indirection and known
// built-ins. A typedef may itself denote a pointer or an incomplete type.
func cParameterPointer(typ string, d *ts.Node) string {
	switch d.Kind() {
	case "pointer_declarator", "abstract_pointer_declarator":
		if inner := d.ChildByFieldName("declarator"); inner == nil || inner.Kind() == "identifier" {
			return cPointerType(typ)
		}
	}
	return ""
}

func cPointerType(base string) string {
	if base == "void" || cArithmeticFamily(base) != "" {
		return base + " *"
	}
	return ""
}

// Group alternative spellings and signedness conservatively. In particular
// "signed" and "int" are the same type, as are "short" and "short int".
func cArithmeticFamily(name string) string {
	switch name {
	case "char", "unsigned char", "signed char":
		return "char"
	case "short", "short int", "signed short", "signed short int", "unsigned short", "unsigned short int":
		return "short"
	case "int", "signed", "signed int", "unsigned", "unsigned int":
		return "int"
	case "long", "long int", "signed long", "signed long int", "unsigned long", "unsigned long int":
		return "long"
	case "long long", "long long int", "signed long long", "signed long long int", "unsigned long long", "unsigned long long int":
		return "long long"
	case "float", "double", "long double":
		return name
	}
	return ""
}

func cNonzeroInteger(text string) bool {
	n, err := strconv.ParseUint(strings.TrimRight(text, "uUlL"), 0, 64)
	return err == nil && n != 0
}

func (arg nativeArg) mismatches(want string) bool {
	got, ptr := strings.CutSuffix(arg.kind, " *")
	if numericType(want) {
		return ptr || arg.kind == "pointer" || arg.kind == "string literal" || arg.kind == "nullptr"
	}
	base, ok := strings.CutSuffix(want, " *")
	if !ok {
		return false
	}
	if numericType(arg.kind) || arg.kind == "integer literal" {
		return true
	}
	if arg.plainString {
		got = "char"
	}
	// void * converts to and from any object pointer in C.
	x, y := cArithmeticFamily(base), cArithmeticFamily(got)
	return x != "" && y != "" && x != y
}
