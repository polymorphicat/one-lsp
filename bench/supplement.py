"""Offline checks for optional real-project scenarios outside the paired score."""
from hashlib import sha256
import json
from pathlib import Path

from accuracy.verification import NEGATIVE, assess, exact, safe

PLANS = Path(__file__).parent / "accuracy" / "extras"
MODES = ("onDemand", "preload")


def inputs(folder, name, binary):
    raw = (PLANS / f"{name}.json").read_bytes()
    plan = json.loads(raw)
    expected = {"revision": plan["revision"], "planSha256": sha256(raw).hexdigest()}

    def replay(key):
        data = json.loads((folder / f"{key}.json").read_bytes())
        for field, value in expected.items():
            if data[field] != value:
                raise ValueError(f"{name} {key}: incorrect {field}")
        if key != "native" and data["binary"] != binary:
            raise ValueError(f"{name} {key}: unexpected server binary")
        return data
    return plan, replay


def codenarc(folder, binary):
    plan, replay = inputs(folder, "codenarc", binary)
    queries = plan["queries"]
    restored = ("baseline", "callerRestored", "restored")
    empty = ("missingSymbol", "unbound", "renamedTarget", "deletedTarget")
    steps = {*restored, *empty, "moved"}
    runs = 0
    for mode in MODES:
        for kind in ("snapshot", "workspace"):
            data = replay(f"{mode}-{kind}")
            if data["indexMode"] != mode or data["kind"] != kind or data["failures"]:
                raise ValueError("unexpected CodeNarc condition or failure")
            if data["counts"] != dict.fromkeys(steps, len(queries)):
                raise ValueError("incomplete CodeNarc results")
            for q, row in zip(queries, data["replies"], strict=True):
                path, line, col = q["expected"]
                expected = {k: [q["expected"]] for k in restored}
                expected.update({k: [] for k in empty})
                expected["moved"] = [[path, line + 1, col]]
                if row != expected:
                    raise ValueError(f"CodeNarc {mode} {kind}: unexpected location for {q['symbol']}")
            runs += 1
    return {"sites": len(queries), "runs": runs, "checks": len(queries) * len(steps) * runs}


def abseil(folder, binary):
    plan, replay = inputs(folder, "abseil", binary)
    queries = plan["queries"]
    summary = {"sites": len(queries), "runs": len(MODES), "negative": len(queries) * len(MODES) * len(NEGATIVE)}
    native = replay("native")
    drift = []
    for i, (q, row) in enumerate(zip(queries, native["replies"], strict=True)):
        if "error" in row or row.get("malformed"):
            raise ValueError("invalid clangd result")
        if not exact(row, q["definition"]):
            drift.append(i)
    if drift != native["drift"] or native["version"] != plan["version"]:
        raise ValueError("clangd summary does not match the replay")
    summary["drift"] = drift
    for mode in MODES:
        data = replay(mode)
        stats = assess(queries, data["replies"])
        if data["mode"] != mode or not safe(stats) or data["summary"] != stats:
            raise ValueError(f"Abseil {mode}: wrong or inconsistent location")
        if stats != summary.setdefault("counts", stats):
            raise ValueError("Abseil modes disagree")
        if any(not exact(data["replies"][i]["initial"]) for i in drift):
            raise ValueError("a previously disputed clangd result needs review")
    return summary


def supplemental(folder, binary):
    if not folder.exists():
        return {}
    return {"codenarc": codenarc(folder / "codenarc", binary), "abseil": abseil(folder / "abseil", binary)}
