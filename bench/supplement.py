"""Offline checks for optional real-project scenarios outside the paired score."""
from hashlib import sha256
import json
from pathlib import Path

from accuracy.verification import NEGATIVE, POSITIVE, assess, exact

PLANS = Path(__file__).parent / "accuracy" / "extras"
MODES = ("onDemand", "preload")
BODY_STEPS = ("opened", "removed", "restored")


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


def abseil_profile():
    raw = (PLANS / "abseil-profile.json").read_bytes()
    profile = json.loads(raw)
    if profile["planSha256"] != sha256((PLANS / "abseil.json").read_bytes()).hexdigest():
        raise ValueError("Abseil profile belongs to a different plan")
    flags = profile["extraFlags"]
    names = {flag[2:].partition("=")[0] for flag in flags}
    if len(flags) != 49 or len(names) != len(flags) or any(x.startswith("-DABSL_") for x in flags):
        raise ValueError("expected 49 distinct inputs without project definitions")
    return dict(profile, profileSha256=sha256(raw).hexdigest())


def abseil_stages(profile):
    return {stage: [i for i, flag in enumerate(profile["extraFlags"])
                    if flag[2:].startswith("__cpp_lib_") == library]
            for stage, library in (("initial", False), ("standardLibrary", True))}


def check_environment(plan, profile, evidence):
    expected = {stage: sorted(f"observed_{i}" for i in indices)
                for stage, indices in abseil_stages(profile).items()}
    if (evidence["compiler"] != profile["compiler"] or evidence["flags"] != plan["flags"]
            or evidence["extraFlags"] != profile["extraFlags"] or evidence["symbols"] != expected):
        raise ValueError("Abseil compiler or observed macro conditions differ from the pinned profile")


def complete_reply(reply):
    """Require all counters from the wire normalizer, including zeroes."""
    return (set(reply) == {"locations", "external", "duplicates", "malformed"}
            and isinstance(reply["locations"], list)
            and all(isinstance(loc, (tuple, list)) and len(loc) == 3 and isinstance(loc[0], str)
                    and all(type(n) is int and n >= 0 for n in loc[1:]) for loc in reply["locations"])
            and all(type(reply[k]) is int and reply[k] >= 0 for k in ("external", "duplicates", "malformed"))
            and not reply["malformed"])


def check_native(plan, profile, native):
    queries = plan["queries"]
    regions = native["inactiveRegions"]
    if native["version"] != plan["version"] or set(regions) != {q["path"] for q in queries}:
        raise ValueError("unexpected clangd version or missing inactive-region report")

    def at(loc):
        return loc["line"], loc["character"]

    inactive, drift = [], []
    for i, (q, row) in enumerate(zip(queries, native["replies"], strict=True)):
        if not complete_reply(row):
            raise ValueError("invalid clangd result")
        if any(at(r["start"]) <= at(q) < at(r["end"]) for r in regions[q["path"]]):
            inactive.append(i)
        if not exact(row, q["definition"]):
            drift.append(i)
        # A caller opened in isolation sees the header until clangd indexes the separate body.
        pair = profile["bodies"].get(str(i))
        target = pair["declaration"] if pair else q["definition"]
        if i not in profile["inactive"] and not exact(row, target):
            raise ValueError(f"unexpected fresh clangd target at {i}")
    expected = set(profile["bodies"]) | set(profile["classControl"])
    if inactive != profile["inactive"] or set(native["overlay"]) != expected:
        raise ValueError("Abseil activity or implementation set changed")
    for index, steps in native["overlay"].items():
        if set(steps) != {"initial", *BODY_STEPS}:
            raise ValueError("incomplete clangd body replay")
        pair = profile["bodies"].get(index)
        for step, row in steps.items():
            target = queries[int(index)]["definition"]
            if pair:
                target = pair["definition" if step in ("opened", "restored") else "declaration"]
            if not complete_reply(row["declaration"]) or pair and not exact(row["declaration"], pair["declaration"]):
                raise ValueError(f"unexpected clangd declaration at {index}, {step}")
            if not complete_reply(row["definition"]) or not exact(row["definition"], target):
                raise ValueError(f"unexpected clangd definition at {index}, {step}")
    return drift


def body_score(profile, overlay):
    if set(overlay) != set(profile["bodies"]):
        raise ValueError("incomplete Abseil body replay")
    stats = dict.fromkeys((*BODY_STEPS, "declaration", "missing", "wrong", "errors", "unstable"), 0)
    for index, steps in overlay.items():
        if set(steps) != set(BODY_STEPS):
            raise ValueError(f"incomplete body replay at {index}")
        for step, row in steps.items():
            for method in ("definition", "declaration"):
                reply = row[method]
                target = profile["bodies"][index]["declaration" if step == "removed" else method]
                if not complete_reply(reply):
                    stats["errors"] += 1
                elif exact(reply, target):
                    stats[step if method == "definition" else method] += 1
                elif exact(reply):
                    stats["missing"] += 1
                else:
                    stats["wrong"] += 1
        stats["unstable"] += (steps["opened"] != steps["restored"] or
                              steps["opened"]["declaration"] != steps["removed"]["declaration"])
    return stats


def abseil_score(queries, profile, rows, overlay):
    stats = dict.fromkeys(("activeExact", "activeMissing", "inactiveExact", "editedEmpty",
                           "fallbackExact", "wrong", "errors", "unstable"), 0)
    for i, (q, row) in enumerate(zip(queries, rows, strict=True)):
        if set(row) != set(POSITIVE + NEGATIVE):
            raise ValueError(f"incomplete Abseil query {i}")
        inactive = i in profile["inactive"]
        pair = profile["bodies"].get(str(i))
        body = pair["definition"] if pair else q["definition"]
        # The original mutation always blanks the frozen file, even for a header.
        for step, reply in row.items():
            fallback = step == "removed" and pair and q["definition"] == body
            target = pair["declaration"] if fallback else None
            if step in POSITIVE and not inactive:
                target = body
            if not complete_reply(reply):
                stats["errors"] += 1
            elif exact(reply, target):
                if step in NEGATIVE:
                    stats["fallbackExact" if fallback else "editedEmpty"] += 1
            elif not (step in POSITIVE and not inactive and exact(reply)):
                stats["wrong"] += 1
        if inactive:
            stats["inactiveExact"] += all(exact(answer) for answer in row.values())
        elif all(exact(row[k], body) for k in POSITIVE):
            stats["activeExact"] += 1
        elif all(exact(row[k]) for k in POSITIVE):
            stats["activeMissing"] += 1
        stats["unstable"] += any(row[k] != row["initial"] for k in POSITIVE[1:])
    stats["body"] = body_score(profile, overlay)
    return stats


def abseil_ok(stats, require_all):
    for panel in (stats, stats["body"]):
        if panel["wrong"] or panel["errors"] or panel["unstable"]:
            return False
    return not (require_all and (stats["activeMissing"] or stats["body"]["missing"]))


def abseil(folder, binary):
    plan, replay = inputs(folder, "abseil", binary)
    profile = abseil_profile()
    check_environment(plan, profile, json.loads((folder / "environment.json").read_bytes()))
    queries = plan["queries"]
    native = replay("native")
    drift = check_native(plan, profile, native)
    if native["drift"] != drift or native["profileSha256"] != profile["profileSha256"]:
        raise ValueError("clangd summary does not match the replay")
    bodies = list(map(int, profile["bodies"]))
    overrides = [i for i in bodies if queries[i]["definition"] != profile["bodies"][str(i)]["definition"]]
    summary = {"sites": len(queries), "runs": len(MODES), "negative": len(queries) * len(MODES) * len(NEGATIVE),
               "active": len(queries) - len(profile["inactive"]), "inactive": profile["inactive"],
               "flagCount": len(profile["extraFlags"]), "fallbacks": [i for i in bodies if i not in overrides],
               "bodies": bodies, "bodyOverrides": overrides,
               "drift": drift, "profiles": {}}
    for name, flags in (("bare", []), ("measured", profile["extraFlags"])):
        baseline = None
        for mode in MODES:
            key = mode if name == "bare" else f"{name}-{mode}"
            data = replay(key)
            if (data["mode"] != mode or data["profileSha256"] != profile["profileSha256"]
                    or data["flags"] != plan["flags"] + flags):
                raise ValueError(f"Abseil {key}: unexpected configuration")
            rows = data["replies"]
            counts = assess(queries, rows)
            stats = abseil_score(queries, profile, rows, data["overlay"])
            if data["summary"] != counts or data["score"] != stats or not abseil_ok(stats, name == "measured"):
                raise ValueError(f"Abseil {key}: wrong or inconsistent location")
            if baseline is not None and (rows, data["overlay"]) != baseline:
                raise ValueError(f"Abseil {name} modes disagree")
            baseline = rows, data["overlay"]
            summary["profiles"][name] = stats
            if name == "bare":
                summary["counts"] = counts
    return summary


def service_lifetime(path, server):
    """Validate an optional live daemon run independently of the editing soak."""
    if not path.exists():
        return None
    raw = json.loads(path.read_bytes())
    pins = Path(__file__).parents[1] / "integration/test/build-projects.json"
    if (raw["revision"] != json.loads(pins.read_bytes())["apache/kafka"]
            or any(raw[key] != server[key] for key in ("version", "sha256"))):
        raise ValueError("wrong Kafka or server version")

    def sample(state, clients, files, shared=0):
        counters = ("clients", "files", "shared", "gcCycles", "goLastGCLiveBytes", "rssBytes")
        if (any(type(state[k]) is not int or state[k] < 0 for k in counters)
                or (state["clients"], state["files"], state["shared"]) != (clients, files, shared)
                or state["rssBytes"] == 0):
            raise ValueError("unexpected session or memory accounting")

    def released(state, previous, clients, files):
        sample(state, clients, files)
        early = state.get("early")
        if not isinstance(early, dict):
            raise ValueError("missing first post-collection sample")
        sample(early, clients, files)
        if (not previous["gcCycles"] < early["gcCycles"] <= state["gcCycles"]
                or any(type(s["sampleMs"]) is not int for s in (early, state))
                or not 2000 <= early["sampleMs"] <= state["sampleMs"] - 2000
                or state["sampleMs"] >= 15000 or not state["goLastGCLiveBytes"]):
            raise ValueError("invalid post-collection samples")

    sample(raw["before"], 1, 2)
    rows = raw["rounds"]
    scenarios = ("shutdown", "socket", "owner")
    if not rows or len(rows) % len(scenarios) or not 28000 <= raw["idleMs"] <= 65000:
        raise ValueError("incomplete client lifecycle")
    first, prior = rows[0]["released"], raw["before"]
    for i, row in enumerate(rows):
        active, after = row["active"], row["released"]
        if (row["how"] != scenarios[i % len(scenarios)] or row["round"] != i + 1
                or not 1 <= row["directFiles"] <= 6 or row["fullFiles"] <= 5000
                or row["references"] <= 0 or row["references"] != rows[0]["references"]
                or row["fullFiles"] != rows[0]["fullFiles"]):
            raise ValueError("inconsistent Kafka workload")
        sample(active, 2, row["fullFiles"] + 1, 1)
        released(after, active, 1, 2)
        if active["gcCycles"] < prior["gcCycles"]:
            raise ValueError("non-monotonic collection count")
        for key, mib in (("goLastGCLiveBytes", 8), ("rssBytes", 64)):
            if after[key] >= active[key] or after[key] > first[key] + mib * 2**20:
                raise ValueError(f"retained {key} after disconnect")
        prior = after
    released(raw["empty"], prior, 0, 0)
    return raw


def supplemental(folder, binary):
    if not folder.exists():
        return {}
    return {"codenarc": codenarc(folder / "codenarc", binary), "abseil": abseil(folder / "abseil", binary)}
