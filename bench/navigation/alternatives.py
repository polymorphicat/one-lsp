"""Review multi-position F12 replies against the source in pinned projects."""
from hashlib import sha256
import json
from pathlib import Path

from navigation.scoring import compare, summary
from navigation.repositories import MODES, REPOS

CASES = json.loads(Path(__file__).with_suffix(".json").read_bytes())
RECEIVERS = json.loads(Path(__file__).with_name("receivers.json").read_bytes())
EXCLUDED = {"lua": json.loads(Path(__file__).with_name("lua-exclusions.json").read_bytes())}
PROFILES = (*MODES, "native")


def inputs(key, profile, server, cases=CASES):
    project = REPOS[key]
    metadata = {
        "key": key, "revision": project["revision"], "treeSha256": project["treeSha256"],
        "casesSha256": sha256(json.dumps(cases[key], sort_keys=True).encode()).hexdigest(),
        "profile": profile, "server": server,
    }
    if key in EXCLUDED:
        metadata["excludedSha256"] = sha256(json.dumps(EXCLUDED[key], sort_keys=True).encode()).hexdigest()
    return metadata


def scored(case, reply):
    targets = [site[:3] for site in case["expected"]]
    row = {"rank": case["rank"], "site": case["token"][:3], "rule": case["rule"],
           "reply": reply, **compare(targets, reply)}
    # Compare the same portable arrays during a replay and an offline audit.
    return json.loads(json.dumps(row))


def verify_record(record, key, profile, server, cases=CASES):
    for name, value in inputs(key, profile, server, cases).items():
        if record[name] != value:
            raise ValueError(f"{key}/{profile}: different {name}")
    for case, row in zip(EXCLUDED.get(key, []), record.get("ungraded", []), strict=True):
        if row != {**case, "reply": row["reply"]} or compare([], row["reply"])["status"] in (
                "error", "invalid", "unsupported"):
            raise ValueError(f"{key}/{case['rank']}: invalid ungraded reply")
    checked = []
    for case, row in zip(cases[key], record["rows"], strict=True):
        actual = scored(case, row["reply"])
        if row != actual:
            raise ValueError(f"{key}/{case['rank']}: altered binding result")
        if actual["status"] != "exact" and (profile != "native" or
                actual["status"] in ("error", "unsupported", "invalid")):
            raise ValueError(f"{key}/{profile}: {actual['status']} at {actual['site']}")
        checked.append(actual)
    counts = summary(checked)
    if counts != record["summary"]:
        raise ValueError(f"{key}/{profile}: inconsistent binding summary")
    return counts


def verified(folder, meta, cases=CASES):
    profiles = {}
    for key in cases:
        results = {}
        for profile in PROFILES:
            server = ({"version": meta["tools"]["native"][key]} if profile == "native"
                      else {k: meta["one"][k] for k in ("sha256", "version")})
            data = json.loads((folder / profile / f"{key}.json").read_bytes())
            results[profile] = verify_record(data, key, profile, server, cases)
        profiles[key] = results
    return profiles
