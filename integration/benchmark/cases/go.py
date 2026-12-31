"""Generic calls, structural interfaces and missing Go imports."""
from dataclasses import replace

from bench import matches, point
from features import edited


def project(base):
    declarations = base.declaration + """

type Labeler interface { Label() string }
type Ticket int
func (Ticket) Label() string { return "ticket" }
type Counter int
func (Counter) Label() int { return 0 }

func First[T Labeler](items []T) T { return items[0] }"""
    code = """package demo

func Result() string {
\titem := First([]Ticket{Ticket(Scale(7))})
\treturn item.Label()
}"""
    extra = {**base.extra, "stamp/stamp.go": 'package stamp\nfunc Tag(s string) string { return "#" + s }'}
    return replace(base, declaration=declarations, code=code, extra=extra)


def inspect(c, case, use, decl, caps):
    uri = use["textDocument"]["uri"]
    target = decl["textDocument"]["uri"]

    def ask(method, args):
        result = c.ask("textDocument/" + method, args)
        if c.last_error:
            raise ValueError((method, c.last_error["code"]))
        return result

    def hover(token):
        reply = ask("hover", point(uri, case.code, token)) or {}
        text = reply.get("contents", "")
        if isinstance(text, dict):
            text = text["value"]
        return [line for line in text.splitlines() if line.startswith(("func ", "var "))]

    impl = ask("implementation", point(target, case.declaration, "Labeler interface"))
    typedef = ask("typeDefinition", point(uri, case.code, "item.Label"))
    ticket = point(target, case.declaration, "Ticket int")
    results = {"implementations": len(impl or []), "ticket": matches(impl, ticket),
               "counter": matches(impl, point(target, case.declaration, "Counter int")),
               "itemIsTicket": matches(typedef, ticket), "variable": hover("item.Label"), "call": hover("First")}

    for version, (name, function, path) in enumerate([
        ("standard", "fmt.Sprint", "fmt"), ("local", "stamp.Tag", "example.org/bench/stamp")
    ], 2):
        code = case.code.replace("item.Label()", function + "(item.Label())") + "\n"
        c.send(method="textDocument/didChange", params={
            "textDocument": {"uri": uri, "version": version}, "contentChanges": [{"text": code}]})
        pos = point(uri, code, function)["position"]
        actions = ask("codeAction", {"textDocument": use["textDocument"], "range": {"start": pos, "end": pos},
                                     "context": {"diagnostics": [], "only": ["source.organizeImports"]}})
        expected = code.replace("package demo", f'package demo\n\nimport "{path}"')
        results[name] = "none" if not actions else "unexpected"
        for action in actions or []:
            changes = action.get("edit", {}).get("documentChanges", [])
            if len(changes) == 1 and changes[0]["textDocument"] == {"uri": uri, "version": version}:
                if edited(code, changes[0]["edits"]) == expected:
                    results[name] = "added"
    return results
