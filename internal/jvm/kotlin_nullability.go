package jvm

import (
	"fmt"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// Track explicitly nullable parameters and local vals initialized to null.
// Keep smart casts local to this request, never on a shared source symbol.
func (p *typePass) kotlinNullable(n *node) {
	if !p.kotlin || child(n, "nullable_type") == nil {
		return
	}
	r := p.expression(child(n, "identifier"))
	if r == nil || r.decl == nil || !r.decl.local {
		return
	}
	if p.nullable == nil {
		p.nullable = make(map[*symbol]bool)
	}
	p.nullable[r.decl] = true
}

// valueType keeps nullability at a use site, without changing the simplified
// types used for resolution and inference. A reassignment has only the
// simplified type of its target, so its nullability is unknown.
func (p *typePass) valueType(n *node) string {
	got := p.actual(n, 0)
	if len(p.nullable) == 0 || literalFamily(got) == "" {
		return got
	}
	if parent := n.Parent(); parent != nil && parent.Kind() == "assignment" {
		return got
	}
	for depth := 0; depth < maxDepth && n.Kind() == "parenthesized_expression" && n.NamedChildCount() == 1; depth++ {
		n = n.NamedChild(0)
	}
	if n.Kind() == "identifier" && p.unguardedNullable(n) != nil {
		return got + "?"
	}
	return got
}

func (p *typePass) unguardedNullable(n *node) *symbol {
	name := p.text(n)
	param := p.file.local(strings.Trim(name, "`"), p.position(n.StartPosition()))
	if !p.nullable[param] || p.kotlinGuarded(n, name, param) {
		return nil
	}
	return param
}

func (p *typePass) kotlinNavigation(n *node) {
	if len(p.nullable) == 0 || n.NamedChildCount() < 2 {
		return
	}
	receiver := n.NamedChild(0)
	if receiver.Kind() != "identifier" {
		return
	}
	dot := receiver.NextSibling()
	for dot != nil && dot.IsExtra() {
		dot = dot.NextSibling()
	}
	if dot == nil || dot.Kind() != "." {
		return
	}
	param := p.unguardedNullable(receiver)
	if param == nil {
		return
	}
	r := p.expression(n)
	if r == nil || !r.qualified {
		return
	}
	// The standard library defines these on Any?, including when a class
	// provides its own non-null implementation.
	if r.arity() == 0 && (r.name == "toString" || r.name == "hashCode") {
		return
	}
	if !p.requiresNonNull(param, r) {
		return
	}
	p.items = append(p.items, protocol.Diagnostic{
		Range: p.span(dot), Code: "UNSAFE_CALL", Source: "one-lsp-jvm", Severity: 1,
		Message: fmt.Sprintf("Cannot use '.' on nullable receiver %s of type %s?. Use a safe call (?.) or check for null first.", p.text(receiver), param.typ),
	})
}

func (p *typePass) requiresNonNull(param *symbol, r *reference) bool {
	targets := p.idx.resolve(p.file, r, 0)
	if len(targets) == 0 {
		// String.length is intrinsic even without a standard library JAR.
		return r.name == "length" && r.arity() < 0 && (param.typ == "kotlin.String" ||
			param.typ == "String" && len(p.idx.paths(p.file, param.typ)) == 0)
	}
	if len(targets) != 1 || targets[0].file.partial || targets[0].file.archive != "" {
		return false
	}
	if targets[0].extension != "" {
		return !strings.HasSuffix(targets[0].extension, "?")
	}
	// A member shadows extensions for non-null receivers. On a nullable
	// receiver an in-scope extension may make the same spelling legal.
	for _, path := range p.idx.paths(p.file, r.name) {
		for _, s := range p.idx.lookup(p.file, path, r.arity()) {
			if strings.HasSuffix(s.extension, "?") && visible(p.file, s) {
				return false
			}
		}
	}
	return true
}

// Follow only short, structured guard chains. Unknown control flow or a
// long preceding block can hide a proof of non-nullness, so abstain there.
func (p *typePass) kotlinGuarded(n *node, name string, param *symbol) bool {
	budget := 64
	for parent := n.Parent(); parent != nil; n, parent = parent, parent.Parent() {
		budget--
		if budget <= 0 {
			return true
		}
		switch parent.Kind() {
		case "function_declaration":
			// A local function may capture a value checked in its parent.
			if compare(param.selection.Start, p.position(parent.StartPosition())) >= 0 {
				return false
			}
		case "lambda_literal", "when_expression":
			return true
		case "if_expression", "while_statement":
			cond := p.field(parent, "condition")
			if cond == nil || n.StartByte() < cond.EndByte() {
				continue
			}
			then := cond.NextNamedSibling()
			if then == nil || then.IsExtra() || p.nonNullTest(cond, name, then.StartByte() == n.StartByte(), 0) {
				return true
			}
		case "binary_expression":
			if rhs := p.field(parent, "right"); rhs != nil && rhs.StartByte() == n.StartByte() {
				op := p.text(p.field(parent, "operator"))
				if (op == "&&" || op == "||") && p.nonNullTest(p.field(parent, "left"), name, op == "&&", 0) {
					return true
				}
			}
		case "block":
			for prev := n.PrevNamedSibling(); prev != nil; prev = prev.PrevNamedSibling() {
				budget--
				if budget <= 0 || p.kotlinGuard(prev, name) {
					return true
				}
			}
		}
	}
	return false
}

func (p *typePass) nonNullTest(cond *node, name string, truth bool, depth int) bool {
	if cond == nil || depth >= maxDepth {
		return true
	}
	switch cond.Kind() {
	case "parenthesized_expression":
		return p.nonNullTest(cond.NamedChild(0), name, truth, depth+1)
	case "unary_expression":
		return childToken(cond, "!") && p.nonNullTest(p.field(cond, "argument"), name, !truth, depth+1)
	case "call_expression":
		// The false result of these standard library predicates implies a
		// non-null receiver. The grammar attaches ! to the receiver in !x.f().
		head, args := cond.NamedChild(0), child(cond, "value_arguments")
		if head == nil || head.Kind() != "navigation_expression" || args == nil || args.NamedChildCount() != 0 || !childToken(head, ".") {
			return false
		}
		receiver := head.NamedChild(0)
		if receiver != nil && receiver.Kind() == "unary_expression" && childToken(receiver, "!") {
			truth = !truth
			receiver = p.field(receiver, "argument")
		}
		member := p.text(head.NamedChild(1))
		return !truth && p.text(receiver) == name && (member == "isNullOrBlank" || member == "isNullOrEmpty")
	case "is_expression":
		target := p.field(cond, "right")
		return target != nil && target.Kind() != "nullable_type" &&
			p.text(p.field(cond, "left")) == name && childToken(cond, "is") == truth
	case "binary_expression":
		left, right := p.field(cond, "left"), p.field(cond, "right")
		op := p.text(p.field(cond, "operator"))
		if op == "&&" && truth || op == "||" && !truth {
			return p.nonNullTest(left, name, truth, depth+1) || p.nonNullTest(right, name, truth, depth+1)
		}
		switch op {
		case "!=", "!==":
			truth = !truth
		case "==", "===":
		default:
			return false
		}
		if truth {
			// Equality with a non-null literal also proves that each safe
			// navigation on the other side reached a non-null receiver.
			return p.kotlinNonNullLiteral(left) && p.kotlinSafeChain(right, name) ||
				p.kotlinNonNullLiteral(right) && p.kotlinSafeChain(left, name)
		}
		return p.text(left) == "null" && p.kotlinSafeChain(right, name) ||
			p.text(right) == "null" && p.kotlinSafeChain(left, name)
	}
	return false
}

func (p *typePass) kotlinNonNullLiteral(n *node) bool {
	if n == nil {
		return false
	}
	switch n.Kind() {
	case "number_literal", "string_literal", "character_literal", "boolean_literal":
		return true
	case "identifier":
		return p.text(n) == "true" || p.text(n) == "false"
	}
	return false
}

// A non-null result of x?.f()?.a implies x != null. A fallback or an
// ordinary dot can produce a non-null value even if x itself is null.
func (p *typePass) kotlinSafeChain(n *node, name string) bool {
	for depth := 0; n != nil && depth < maxDepth; depth++ {
		switch n.Kind() {
		case "identifier":
			if p.text(n) == name {
				return true
			}
			// An immutable alias can convey the same smart cast.
			alias := p.file.local(p.text(n), p.position(n.StartPosition()))
			return alias != nil && !alias.mutable && alias.init != nil && !alias.init.qualified &&
				alias.init.arity() < 0 && alias.init.name == name
		case "navigation_expression":
			if !childToken(n, "?.") {
				return false
			}
		case "call_expression":
			if callee := n.NamedChild(0); callee == nil || callee.Kind() != "navigation_expression" {
				return false
			}
		case "parenthesized_expression":
		default:
			return false
		}
		n = n.NamedChild(0)
	}
	return false
}

func (p *typePass) kotlinGuard(n *node, name string) bool {
	switch n.Kind() {
	case "if_expression":
		cond := p.field(n, "condition")
		if cond == nil {
			return false
		}
		then := cond.NextNamedSibling()
		return p.kotlinExit(then) && p.nonNullTest(cond, name, false, 0) ||
			then != nil && p.kotlinExit(then.NextNamedSibling()) && p.nonNullTest(cond, name, true, 0)
	case "property_declaration":
		if n.NamedChildCount() > 0 {
			n = n.NamedChild(n.NamedChildCount() - 1)
		}
	}
	if n.Kind() == "call_expression" {
		// A trailing lazy-message lambda wraps the original check in a call.
		if head := n.NamedChild(0); head != nil && head.Kind() == "call_expression" && child(n, "annotated_lambda") != nil {
			n = head
		}
		arg := child(child(n, "value_arguments"), "value_argument")
		if arg != nil && arg.NamedChildCount() != 0 {
			arg = arg.NamedChild(arg.NamedChildCount() - 1)
			switch strings.TrimPrefix(p.text(n.NamedChild(0)), "kotlin.") {
			case "requireNotNull", "checkNotNull":
				return p.text(arg) == name
			case "require", "check":
				return p.nonNullTest(arg, name, true, 0)
			}
			// Only an unconditional call evaluates its argument on every path.
			if head := n.NamedChild(0); head != nil && head.Kind() == "identifier" && p.kotlinValueGuard(arg, name) {
				return true
			}
		}
		n = n.NamedChild(0)
	}
	return p.kotlinValueGuard(n, name)
}

func (p *typePass) kotlinValueGuard(n *node, name string) bool {
	for depth := 0; n != nil && depth < maxDepth && n.Kind() == "parenthesized_expression"; depth++ {
		n = n.NamedChild(0)
	}
	if n == nil {
		return false
	}
	switch n.Kind() {
	case "binary_expression":
		return childToken(n, "?:") && p.kotlinExit(p.field(n, "right")) && p.kotlinSafeChain(p.field(n, "left"), name)
	case "as_expression":
		target := p.field(n, "right")
		return childToken(n, "as") && target != nil && target.Kind() == "user_type" && p.text(p.field(n, "left")) == name
	case "navigation_expression":
		n = n.NamedChild(0)
	}
	return n != nil && n.Kind() == "unary_expression" && childToken(n, "!!") && p.text(p.field(n, "argument")) == name
}

func (p *typePass) kotlinExit(n *node) bool {
	if n != nil && n.Kind() == "block" && n.NamedChildCount() > 0 {
		n = n.NamedChild(n.NamedChildCount() - 1)
		for n != nil && n.IsExtra() {
			n = n.PrevNamedSibling()
		}
	}
	if n == nil {
		return false
	}
	switch n.Kind() {
	case "call_expression":
		call := strings.TrimPrefix(p.text(n.NamedChild(0)), "kotlin.")
		return call == "error" || call == "TODO"
	case "return_expression", "throw_expression", "break_expression", "continue_expression":
		return true
	}
	return false
}
