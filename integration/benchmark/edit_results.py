"""Validate complete paired runs before computing performance statistics."""
from collections import defaultdict
import json
import math
from pathlib import Path
from statistics import median

from prepare_edits import PROJECTS

HERE = Path(__file__).resolve().parent
SUPPLEMENTS = {"python": "ruff", "scala": "metals"}


def typing_complete(row, spec):
    expected = [(case["name"], case["want"]) for case in spec["completion"] if case.get("typing")]
    series = row.get("typing", [])
    return ([(s["name"], s["target"]) for s in series] == expected
            and all([step["length"] for step in s["steps"]] == list(range(1, len(s["target"]) + 1))
                    for s in series))


def strict_one(row, spec):
    if row.get("failure") or row.get("maxProcesses") != 1 or row.get("index", {}).get("failed") != 0:
        return False
    if not typing_complete(row, spec):
        return False
    if any(not step["hit"] for series in row.get("typing", []) for step in series["steps"]):
        return False
    if not all(c["firstHit"] and c["hit"] and c["stable"] for c in row["completion"]):
        return False
    if not all(f["stable"] and f["idempotent"] and f["converged"] and f["sameTokens"]
               and all(e["hit"] for e in f["edits"]) for f in row["format"]):
        return False
    return ([c["name"] for c in row["completion"]] == [c["name"] for c in spec["completion"]]
            and sorted(e["name"] for f in row["format"] for e in f["edits"])
            == sorted(e["name"] for e in spec["format"]))


def samples(values):
    ordered = sorted(values)
    if not ordered:
        return {"count": 0, "p50": None, "p95": None}
    return {"count": len(ordered), "p50": round(median(ordered), 2),
            "p95": ordered[math.ceil(0.95 * len(ordered)) - 1]}


def read_runs(path, rounds, languages=PROJECTS, supplements=True):
    expected = {(lang, side, i) for lang in languages for side in ("one", "native")
                for i in range(1, rounds + 1)}
    expected.update((lang, "baseline", 1) for lang in languages)
    if supplements:
        expected.update((lang, SUPPLEMENTS[lang], i) for lang in languages if lang in SUPPLEMENTS
                        for i in range(1, rounds + 1))
    groups = defaultdict(lambda: defaultdict(list))
    sources = {}
    for line in path.read_text().splitlines():
        row = json.loads(line)
        lang, side = row["language"], row["side"]
        key = lang, side, row["trial"]
        if key not in expected or row.get("failure"):
            raise ValueError(f"failed, duplicate or unexpected sample {key}")
        expected.remove(key)
        if row["revision"] != PROJECTS[lang]["revision"]:
            raise ValueError(f"unexpected project {key}")
        for filename, digest in row["sources"].items():
            if sources.setdefault((lang, filename), digest) != digest:
                raise ValueError(f"source differs between samples {key}: {filename}")
        groups[lang][side].append(row)
    if expected:
        raise ValueError(f"missing observations: {sorted(expected)}")
    return groups


def cases(rows, spec):
    """Index each probe by name. Missing capabilities do not create timings."""
    completions, formats, files = defaultdict(list), defaultdict(list), defaultdict(list)
    for row in rows:
        if row["side"] not in SUPPLEMENTS.values():
            if not typing_complete(row, spec):
                raise ValueError("incomplete typing sequence")
            if [c["name"] for c in row["completion"]] != [t["name"] for t in spec["completion"]]:
                raise ValueError("wrong completion cases")
        if row["formatOffered"]:
            if sorted(e["name"] for f in row["format"] for e in f["edits"]) != sorted(
                    t["name"] for t in spec["format"]):
                raise ValueError("wrong formatting cases")
        for c in row["completion"]:
            completions[c["name"]].append(c)
        for f in row["format"]:
            files[f["file"]].append(f)
            for e in f["edits"]:
                formats[e["name"]].append(e)
    return completions, formats, files


def reliable(series):
    return {name for name, entries in series.items() if entries and
            all(e["hit"] and e.get("stable", True) for e in entries)}


def comparable_files(files):
    return {name for name, observations in files.items()
            if all(f["stable"] and f["idempotent"] and f["converged"] and f["sameTokens"]
                   and all(e["hit"] for e in f["edits"]) for f in observations)}


def timing(items, matched, key):
    return samples(ms for name in matched for item in items[name] for ms in item[key])


def summary(lang, group, spec):
    reference = SUPPLEMENTS.get(lang) if not group["native"][0]["formatOffered"] else "native"
    entries = {side: cases(rows, spec) for side, rows in group.items()}
    matched = reliable(entries["one"][0]) & reliable(entries["native"][0])
    files = comparable_files(entries["one"][2]) & comparable_files(entries.get(reference, ({}, {}, {}))[2])
    result = {"pairedCompletions": len(matched), "pairedFiles": len(files), "formatSide": reference}
    for side, rows in group.items():
        comp, fmt, byfile = entries[side]
        good = reliable(comp)
        first = spec["completion"][0]["name"]
        result[side] = {
            "completion": len(good), "format": len(reliable(fmt)),
            "top": sum(all(c["rank"] == 1 for c in comp[name]) for name in good),
            "validFiles": len(comparable_files(byfile)), "files": len(byfile),
            "first": samples(r["firstHitMs"] for r in rows if first in good),
            "change": samples(c["readyMs"] for key in matched - {first} for c in comp.get(key, [])
                              if key in good),
            "warm": timing(comp, matched & good, "warmMs"),
            "formatMs": timing(byfile, files & comparable_files(byfile), "warmMs"),
            "ownFormatMs": timing(byfile, comparable_files(byfile), "warmMs"),
            "allFormatMs": timing(byfile, set(byfile), "warmMs"),
            "peak": max(r["peakMiB"] for r in rows), "processes": max(r["maxProcesses"] for r in rows),
            "init": samples(r["initMs"] for r in rows),
        }
    return result
