package jvm

const (
	gradleAbstractTest = "org.gradle.api.tasks.testing.AbstractTestTask"
	gradleTasks        = "org.gradle.api.tasks.TaskContainer"
	gradleTest         = "org.gradle.api.tasks.testing.Test"
	gradlePlatform     = "org.gradle.api.tasks.testing.junitplatform.JUnitPlatformOptions"
)

// A task configuration lambda introduces an implicit receiver. Keep only its
// type in the file scan. The Gradle installation belongs to the workspace.
func (b *builder) gradleReceiver(lambda *node) string {
	parent := lambda.Parent()
	if parent == nil || child(lambda, "lambda_parameters") != nil {
		return ""
	}
	// The Kotlin grammar parses withType<Test> { ... } without parentheses
	// as two comparisons. Require the precise call shape before interpreting it.
	if parent.Kind() == "binary_expression" && childToken(parent, ">") {
		left := parent.ChildByFieldName("left")
		if left != nil && left.Kind() == "binary_expression" && childToken(left, "<") &&
			b.taskSelector(left.ChildByFieldName("left")) == "withType" &&
			b.testType(left.ChildByFieldName("right")) {
			return gradleTest
		}
		return ""
	}
	if parent.Kind() != "annotated_lambda" {
		return ""
	}
	call := parent.Parent()
	if call == nil || call.Kind() != "call_expression" {
		return ""
	}
	expr := call.NamedChild(0)
	if expr != nil && expr.Kind() == "call_expression" {
		call, expr = expr, expr.NamedChild(0)
	}
	if expr == nil {
		return ""
	}
	switch b.text(expr) {
	case "tasks":
		if !b.scriptShadow("tasks", b.span(expr).Start) {
			return gradleTasks
		}
	}
	if ref := b.expression(expr); ref != nil && ref.name == "useJUnitPlatform" && b.testCall(ref) {
		return gradlePlatform
	}
	if expr.Kind() == "navigation_expression" && expr.NamedChildCount() == 2 {
		switch b.text(expr.NamedChild(1)) {
		case "configureEach", "all", "configure":
			expr = expr.NamedChild(0)
			if expr.Kind() == "call_expression" {
				call, expr = expr, expr.NamedChild(0)
			}
		}
	}
	switch b.taskSelector(expr) {
	case "test":
		return gradleTest
	case "withType", "register", "named", "create":
		if typ := child(call, "type_arguments"); typ != nil {
			if typ.NamedChildCount() == 1 && b.testType(typ.NamedChild(0)) {
				return gradleTest
			}
			return ""
		}
		// tasks.withType(Test::class) or tasks.register("name", Test::class.java)
		if args := child(call, "value_arguments"); args != nil && args.NamedChildCount() > 0 {
			last := args.NamedChild(args.NamedChildCount() - 1).NamedChild(0)
			if last != nil && last.Kind() == "navigation_expression" && b.text(last.NamedChild(1)) == "java" {
				last = last.NamedChild(0)
			}
			if last != nil && last.Kind() == "navigation_expression" && childToken(last, "::") &&
				b.text(last.NamedChild(1)) == "class" && b.testType(last.NamedChild(0)) {
				return gradleTest
			}
		}
	}
	return ""
}

func (b *builder) taskSelector(expr *node) string {
	if expr == nil {
		return ""
	}
	p := b.span(expr).Start
	if expr.Kind() == "navigation_expression" && expr.NamedChildCount() == 2 &&
		b.text(expr.NamedChild(0)) == "tasks" && !b.scriptShadow("tasks", p) {
		return b.text(expr.NamedChild(1))
	}
	if expr.Kind() == "identifier" && b.implicit == gradleTasks && !b.scriptShadow(b.text(expr), p) {
		return b.text(expr)
	}
	return ""
}

func (b *builder) testType(n *node) bool {
	if n == nil {
		return false
	}
	name := b.text(n)
	if path := b.imports[name]; path != "" {
		return path == gradleTest
	}
	return name == gradleTest || name == "Test" && !b.scriptShadow(name, b.span(n).Start)
}

func (f *file) scriptShadow(name string, p Position) bool {
	if f.imports[name] != "" || f.local(name, p) != nil {
		return true
	}
	for _, s := range f.symbols {
		if !s.local && s.owner == f.pkg && s.name == name {
			return true
		}
	}
	return false
}

// tasks.test is a TaskProvider<Test>. Only get() yields a Test instance.
func (f *file) testProviderGet(r *reference) bool {
	if r == nil || r.name != "get" || r.arity() != 0 || r.receiver == nil {
		return false
	}
	test := r.receiver
	tasks := test.receiver
	return test.name == "test" && test.arity() == -1 && tasks != nil && tasks.name == "tasks" &&
		!tasks.qualified && tasks.arity() == -1 && !f.scriptShadow("tasks", tasks.span.Start)
}

func (f *file) testCall(r *reference) bool {
	if !r.qualified {
		return r.implicit == gradleTest && !f.scriptShadow(r.name, r.span.Start)
	}
	return r.implicit == gradleTest && r.receiver != nil && r.receiver.name == "this" || f.testProviderGet(r.receiver)
}

func gradleTaskType(name string) bool {
	return name == gradleTest || name == gradlePlatform || name == gradleAbstractTest
}
