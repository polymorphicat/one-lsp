package jvm

import (
	"strconv"
	"strings"
)

func javaNumber(name string) bool {
	return name == "Char" || literalFamily(name) == "number"
}

// JLS 5.6. Arithmetic promotes byte, short and char to int even when
// both operands have the same type.
func javaPromotion(a, b string) string {
	if !javaNumber(a) || !javaNumber(b) {
		return ""
	}
	for _, name := range [...]string{"Double", "Float", "Long"} {
		if a == name || b == name {
			return name
		}
	}
	return "Int"
}

// JLS 5.2 and 5.3. A nil initializer denotes method invocation. Only
// assignment contexts (including returns) permit narrowing a constant.
func (p *typePass) javaMismatch(want, got string, initializer *node) bool {
	expected := simpleType(want)
	if !javaNumber(expected) || !javaNumber(got) {
		return incompatible(want, got, false, false)
	}
	if got == expected {
		return false
	}
	// A primitive may be widened after unboxing, but it cannot first
	// widen and then box into another wrapper, e.g. Long value = 1.
	if want == jvmPrimitive(expected) && (expected == javaPromotion(expected, got) ||
		expected == "Short" && got == "Byte") {
		return false
	}
	if initializer == nil || (got != "Int" && got != "Char" && got != "Short" && got != "Byte") {
		return true
	}
	switch expected {
	case "Byte":
		return p.javaOutOfRange(initializer, -128, 127)
	case "Short":
		return p.javaOutOfRange(initializer, -32768, 32767)
	case "Char":
		return p.javaOutOfRange(initializer, 0, 65535)
	}
	return true
}

// Evaluate only signed int literals. An identifier or expression may be a
// compile-time constant defined elsewhere. A method call never is one.
func (p *typePass) javaOutOfRange(n *node, low, high int32) bool {
	sign := int32(1)
	for depth := 0; depth < maxDepth && n != nil; depth++ {
		switch n.Kind() {
		case "parenthesized_expression":
			n = n.NamedChild(0)
		case "unary_expression":
			switch p.text(n.ChildByFieldName("operator")) {
			case "-":
				sign = -sign
			case "+":
			default:
				return false
			}
			n = n.ChildByFieldName("operand")
		case "method_invocation":
			return true
		case "identifier", "field_access":
			// A mutable source variable cannot be a constant expression.
			if r := p.expression(n); r != nil {
				hits := p.idx.resolve(p.file, r, 0)
				return len(hits) == 1 && !hits[0].file.kotlin && !hits[0].file.scala && hits[0].mutable
			}
			return false
		case "binary_integer_literal", "decimal_integer_literal", "hex_integer_literal", "octal_integer_literal":
			number, err := strconv.ParseUint(strings.ReplaceAll(p.text(n), "_", ""), 0, 32)
			// Hex, octal and binary int literals encode a signed bit pattern.
			value := sign * int32(number)
			return err == nil && (value < low || value > high)
		default:
			return false
		}
	}
	return false
}
