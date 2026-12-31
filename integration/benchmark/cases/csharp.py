"""Interface dispatch and extension overloads in a single SDK project."""
from dataclasses import replace

from bench import matches, point
from features import edited, workspace_edits


def project(base):
    return replace(base, declaration="""namespace Demo {
    public interface IRate { int Quote(int count); }
    public class Retail : IRate { public int Quote(int count) => 2 * count; }
    public class Legacy {
        public int Quote(int count) => 3 * count;
        public int Fee() => 5;
    }
    public static class Offers {
        public static int Discount(this IRate rate) => 1;
        public static int Discount(this Legacy legacy) => 2;
    }
    public class Helper { public static int Scale(int n) { return n * 2; } }
}""", code="""namespace Demo {
    public class Caller {
        public int Total(IRate rate, Retail retail, Legacy legacy) =>
            rate.Quote(2) + retail.Quote(3) + legacy.Quote(4) + legacy.Fee()
            - rate.Discount() - legacy.Discount() + Helper.Scale(7);
    }
}""")


def inspect(c, case, use, decl, caps):
    target, caller = decl["textDocument"]["uri"], use["textDocument"]["uri"]
    places = {
        "static": decl,
        "fee": point(target, case.declaration, "Fee()"),
        "interface": point(target, case.declaration, "Quote(int count);"),
        "impl": point(target, case.declaration, "Quote(int count) => 2"),
        "legacy": point(target, case.declaration, "Quote(int count) => 3"),
        "rateExt": point(target, case.declaration, "Discount(this IRate"),
        "legacyExt": point(target, case.declaration, "Discount(this Legacy"),
        "viaStatic": use,
        "viaFee": point(caller, case.code, "Fee()"),
        "viaInterface": point(caller, case.code, "Quote(2)"),
        "viaImpl": point(caller, case.code, "Quote(3)"),
        "viaLegacy": point(caller, case.code, "Quote(4)"),
        "onRate": point(caller, case.code, "Discount() -"),
        "onLegacy": point(caller, case.code, "Discount() +"),
    }

    def locate(method, name, **opts):
        result = c.ask("textDocument/" + method, {**places[name], **opts})
        if c.last_error:
            return c.last_error["code"]
        hits = result if isinstance(result, list) else [result] if result else []
        return sorted(next((key for key, pos in places.items() if matches(loc, pos)), "other")
                      for loc in hits)

    calls = ("viaStatic", "viaFee", "viaInterface", "viaImpl", "viaLegacy", "onRate", "onLegacy")
    out = {key: locate("definition", key) for key in calls}
    out["implementation"] = locate("implementation", "interface")
    out["references"] = locate("references", "interface", context={"includeDeclaration": False})
    rename = c.ask("textDocument/rename", {**places["interface"], "newName": "Price"})
    if c.last_error or not rename:
        return dict(out, rename=c.last_error["code"] if c.last_error else None)
    changes = workspace_edits(rename)
    sources = {target: case.declaration + "\n", caller: case.code + "\n"}
    for uri, source in sources.items():
        after = edited(source, changes.get(uri, []))
        # The declarations and calls both appear in interface, implementation, legacy order.
        labels = ("unchanged", "interface", "interface+impl", "interface+impl+legacy")
        out["renameDecl" if uri == target else "renameCalls"] = next(
            (tag for n, tag in enumerate(labels) if after == source.replace("Quote", "Price", n)), "other")
    out["extraFiles"] = len(changes.keys() - sources.keys())
    return out
