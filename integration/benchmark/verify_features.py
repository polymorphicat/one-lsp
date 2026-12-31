"""Fail the local comparison run on missing probes, partial edits or lost semantic bindings."""
import argparse
import json
from pathlib import Path

from fixtures import CASES
from semantic_memory import stable_index


def rows(folder, name):
    with (folder / (name + ".jsonl")).open() as stream:
        for line in stream:
            row = json.loads(line)
            if row.get("failure") or row.get("definitionMiss") or row.get("unstable"):
                raise ValueError(f"{name}: {row}")
            yield row


def results(folder, name, trials=1, sides=("one", "native")):
    expected = {(lang, side, trial) for lang in CASES for side in sides
                for trial in range(1, trials + 1)}
    for row in rows(folder, name):
        key = row["language"], row.get("side", "one"), row.get("trial", 1)
        if key not in expected:
            raise ValueError(f"{name}: unexpected or repeated result {key}")
        expected.remove(key)
        if key[1] == "one":
            yield key[0], row
    if expected:
        raise ValueError(f"{name}: missing {sorted(expected)}")


ERROR_CODES = {
    "go": "go.type", "rust": "E0308", "typescript": "TS2345", "javascript": "TS2345",
    "python": "reportArgumentType", "c": "native.argument", "cpp": "native.argument",
    "csharp": "CS1503", "java": "jvm.argument", "kotlin": "jvm.argument", "scala": "jvm.argument",
    "php": "php.argument", "shellscript": "syntax",
}


def verify(folder):
    for lang, record in results(folder, "features", 3):
        for feature in ("prepare", "renameUse", "renameDeclaration", "completion", "format", "search"):
            if record.get(feature) != "hit":
                raise ValueError(f"{lang}: {feature} failed: {record}")
    for lang, record in results(folder, "diagnostics"):
        if (record.get("errorCode") != ERROR_CODES[lang] or "errorMs" not in record
                or "clearMs" not in record or record["maxProcesses"] != 1):
            raise ValueError(f"{lang}: expected error and recovery in a single process")
    for lang, record in results(folder, "semantic-memory", sides=("one",)):
        samples = record["samples"]
        if (record["maxProcesses"] != 1 or [s["iteration"] for s in samples] != [1, 4, 8, 12, 16, 20, 24]
                or not stable_index(samples)):
            raise ValueError(f"{lang}: inconsistent process or index lifetime")
    # Check concrete semantic outcomes separately from response formatting.
    for lang, record in results(folder, "languages"):
        if not correct(lang, record["results"]):
            raise ValueError(f"{lang}: unexpected response: {record}")


def correct(lang, r):
    if lang == "go":
        return (r["ticket"] and not r["counter"] and r["itemIsTicket"]
                and "[]Ticket" in str(r["call"]) and r["local"] == r["standard"] == "added")
    if lang == "typescript":
        return all(r[k]["targets"] == [k] and r[k]["methods"] == [method]
                   and typ in str(r[k]["hover"]) and set(r[k]["rename"]) == {"ok", "error"}
                   for k, method, typ in (("error", "toUpperCase", "string"), ("ok", "toFixed", "number")))
    if lang == "javascript":
        return (r["aliasToExport"] and r["hoverTypedParams"] and r["activeParameter"] == 1
                and r["preparedAlias"] and r["onlyAliasAndCallRenamed"] and r["renameEdits"] == 2)
    if lang == "python":
        before, bad, fixed = (version["errors"] for version in r["diagnostics"])
        return (r["fieldDefinition"] and r["classDefinition"] and "None" in str(r["before"])
                and "Stock" in str(r["after"]) and "None" not in str(r["after"])
                and "count: int" in str(r["constructor"]) and not before and not fixed
                and {d[1] for d in bad} == {'"3"', "cost", "count"})
    if lang == "scala":
        return (r["renameProductOnly"] and r["renameEdits"] == 2 and
                all(r[k]["binding"] == r[k]["extension"] == [k] and k in str(r[k]["hover"])
                    and set(r[k]["completion"]) == methods for k, methods in (
                        ("Product", {"labelText", "labelUpper"}), ("Batch", {"labelCount", "labelTotal"}))))
    if lang == "c":
        return (all(r["functionReferences"][key] for key in ("call", "definition", "prototype"))
                and r["fieldDefinition"] == {"target": True, "other": False}
                and all(r[k] == {"caller.c": "hit", "helper.h": "hit"} for k in (
                    "functionRename", "prototypeRename", "macroRename", "fieldRename")))
    if lang == "cpp":
        return (r["unitsDefinition"] == ["int"] and r["inchesDefinition"] == ["double"]
                and r["virtualDefinition"] == ["Shape"] and r["virtualImplementation"] == ["Icon"]
                and r["intReferences"] == ["expanded", "units"] and r["doubleReferences"] == ["inches"]
                and r["rename"] == "doubleOnly" and r["macroHover"] == ["pixels(2)"]
                and all("unpack<" + kind + ">" in str(r[kind + "Hover"]) for kind in ("int", "double")))
    if lang == "csharp":
        return (r["implementation"] == ["impl"] and r["references"] == ["viaImpl", "viaInterface"]
                and r["renameDecl"] == r["renameCalls"] == "interface+impl" and r["extraFiles"] == 0
                and r["onRate"] == ["rateExt"] and r["onLegacy"] == ["legacyExt"])
    if lang == "rust":
        return all(r[k] for k in ("traitRename", "itemTypeHint", "implementation", "typeDefinition",
                                  "oneLsp/expandMacro", "rust-analyzer/expandMacro"))
    if lang == "java":
        return (r["intDefinition"] == r["implementation"] == ["int"] and r["stringDefinition"] == ["string"]
                and r["stringReferences"] == ["stringCall"] and r["renameString"] == "stringOnly")
    if lang == "kotlin":
        return (r["renameHelper"] == r["renameCaller"] == "User" and r["renameEditCount"] == 2
                and r["referencesUser"] == ["User"] and r["referencesTeam"] == ["Team"]
                and "UNSAFE_CALL" in r["unsafeCall"])
    if lang == "php":
        return (all(r[k] == {"count": 1, "correct": True} for k in ("typed", "doc", "series"))
                and r["refs"] == {"count": 2, "typed": True, "doc": True, "series": False}
                and r["docType"] and r["completion"] == ["title", "titlePage"])
    if lang == "shellscript":
        return (r["inside"]["rename"] and r["outside"]["rename"] and r["inside"]["definitions"] == ["local"]
                and r["outside"]["definitions"] == ["global"] and r["unquoted"] == [["SC2086", 9]] and not r["quoted"])
    raise ValueError("No semantic assertions for " + lang)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("folder", type=Path)
    verify(parser.parse_args().folder)
    print("PASS: basic edits, diagnostics, semantic probes and repeated queries for all 13 languages")
