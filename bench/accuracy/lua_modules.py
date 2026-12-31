"""Record checkable evidence when strict package paths rule out a LuaLS suffix match."""
from pathlib import PurePosixPath
import re


def module_evidence(root, query):
    # Accept only a literal local import on a direct module.member expression.
    # Dynamic package searchers and computed names require human review.
    text = (root / query["path"]).read_text(encoding="utf-8")
    before = text.splitlines()[query["line"]].encode("utf-16-le")[:2 * query["character"]].decode("utf-16-le")
    receiver = re.search(r'\b([A-Za-z_]\w*)\.$', before)
    if not receiver:
        raise ValueError("not a direct Lua module reference")
    name = receiver[1]
    imports = re.findall(r"^\s*local\s+" + name + r"""\s*=\s*require\s*\(?\s*["']([\w.]+)["']\s*\)?\s*$""",
                         text, re.MULTILINE)
    if len(imports) != 1 or any(not part for part in imports[0].split(".")):
        raise ValueError("ambiguous Lua import")
    module, = imports
    path = module.replace(".", "/")
    candidates = [path + ".lua", path + "/init.lua"]
    if any((root / item).exists() for item in candidates):
        raise ValueError("Lua module exists in the strict search path")
    target = query["definition"]["path"]
    identity = ".".join(PurePosixPath(target).with_suffix("").parts)
    mapping = '["' + identity + '"] = "' + target + '"'
    evidence = []
    for spec in sorted(root.glob("*.rockspec")):
        for i, line in enumerate(spec.read_text(encoding="utf-8").splitlines(), 1):
            if mapping in line:
                evidence.append({"file": spec.name, "line": i})
    if len(evidence) != 1 or identity == module or not identity.endswith("." + module):
        raise ValueError("no distinct wrapper in the pinned LuaRocks manifest")
    return {"literal": module, "checkedPaths": candidates, "mappedName": identity,
            "target": target, "manifest": evidence[0]}
