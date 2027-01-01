"""Optional independent Go reference check. Keep it outside native agreement scores."""
import argparse
from collections import Counter
from dataclasses import dataclass
import gzip
from hashlib import sha256
import json
import os
from pathlib import Path
import subprocess

HERE = Path(__file__).resolve().parent
FIELDS = ("path", "line", "character")
RESULT = "go-bindings.json.gz"
RELATED = {"concrete-interface", "interface-concrete", "interface-interface"}
GENERIC = {"generic-concrete-interface", "generic-interface-concrete"}


def encode(data):
    return json.dumps(data, sort_keys=True, separators=(",", ":"), allow_nan=False).encode()


def read(path):
    return json.loads(gzip.decompress(path.read_bytes()))


def position(p):
    path, line, col = (p[k] for k in FIELDS)
    if (not isinstance(path, str) or not path or Path(path).is_absolute() or ".." in Path(path).parts
            or path == "." or Path(path).as_posix() != path or "\\" in path
            or not all(type(n) is int and 0 <= n < 2**31 for n in (line, col))):
        raise ValueError(f"invalid source position {p}")
    return path, line, col


def locations(reply, *, external=False):
    if ("error" in reply or not isinstance(reply["locations"], list)
            or any(type(reply[k]) is not int or reply[k] != 0 for k in ("malformed", "duplicates"))
            or type(reply["external"]) is not int or reply["external"] < 0
            or (not external and reply["external"])):
        raise ValueError("expected valid Go locations")
    sites = {position(dict(zip(FIELDS, loc, strict=True))) for loc in reply["locations"]}
    if len(sites) != len(reply["locations"]):
        raise ValueError("duplicate Go location")
    return sites


@dataclass(frozen=True)
class Pair:
    key: str
    query: dict
    direct: set
    native: set


def pairs(base, meta, root=None):
    for group, folder in (("plans", base), ("second", base / "second")):
        raw = (HERE / group / "go.json").read_bytes()
        plan = json.loads(raw)
        group_dir = folder / "accuracy/raw"
        native = read(group_dir / "go-native.json.gz")
        one = read(group_dir / "go-one.json.gz")
        if (native["planSha256"] != sha256(raw).hexdigest() or native["planSha256"] != one["planSha256"]
                or native["sourceSha256"] != one["sourceSha256"]
                or native["server"]["version"] != meta["tools"]["native"]["go"]
                or one["server"]["sha256"] != meta["one"]["sha256"]):
            raise ValueError(f"{group}: different source, plan or server")
        if root is not None:
            from run import validate
            if validate(root, "go", plan) != one["sourceSha256"]:
                raise ValueError("Go sources changed")
        for i, (q, a, b) in enumerate(zip(plan["queries"], one["replies"], native["replies"], strict=True)):
            yield Pair(f"{group}-{i}", q, locations(a["references"]), locations(b["references"]))


def inspect_impact(samples, impact):
    """Repeat the potentially different queries and keep possible dispatch separate."""
    if set(impact) != {p.key for p in samples if p.native - p.direct}:
        raise ValueError("incomplete Go impact sample")
    related = {}
    for p in samples:
        if p.key not in impact:
            continue
        r = impact[p.key]
        if r["scope"] != "workspace" or type(r["incomplete"]) is not bool:
            raise ValueError(f"{p.key}: invalid impact scope")
        locations(r["associatedDeclarations"], external=True)
        if locations(r["direct"]) != p.direct:
            raise ValueError(f"{p.key}: impact direct sites differ from references")
        calls = locations(r["associatedCalls"])
        if p.direct & calls:
            raise ValueError(f"{p.key}: direct and potential dispatch overlap")
        related[p.key] = calls
    return related


def probes(samples, calls):
    for p in samples:
        caller = {k: p.query[k] for k in FIELDS}
        for site in sorted(p.direct | p.native | calls.get(p.key, set())):
            yield dict(caller=caller, expected=p.query["definition"], site=dict(zip(FIELDS, site, strict=True)),
                       symbol=p.query["symbol"])


def score(samples, impact, checks):
    calls = inspect_impact(samples, impact)
    results = iter(checks)
    totals = Counter(queries=len(samples), impactQueries=len(impact),
                     incomplete=sum(r["incomplete"] for r in impact.values()))
    for p in samples:
        extra = calls.get(p.key, set())
        native_only = p.native - p.direct
        totals.update(direct=len(p.direct), native=len(p.native), possible=len(extra))
        for site in sorted(p.direct | p.native | extra):
            row = next(results, None)
            if row is None:
                raise ValueError("missing type check")
            if position(row["site"]) != site:
                raise ValueError(f"{p.key}: binding for a different use")
            relation = row["relation"]
            same = position(row["declaration"]) == position(p.query["definition"])
            if (relation not in RELATED | GENERIC | {"same", "other"} or same != (relation == "same")):
                raise ValueError(f"{p.key}: inconsistent declaration")
            if site in p.direct:
                if not same:
                    raise ValueError(f"{p.key}: unrelated direct reference at {site}")
                totals["common" if site in p.native else "onlyOne"] += 1
            if site in extra:
                if relation not in RELATED:
                    raise ValueError(f"{p.key}: unverified dispatch relation at {site}")
                totals["nativeInImpact" if site in p.native else "onlyImpact"] += 1
            if site in native_only:
                totals["nativeOnly"] += 1
                totals[relation] += 1
    sentinel = object()
    if next(results, sentinel) is not sentinel:
        raise ValueError("unexpected type check")
    return dict(totals)


def verified(base, meta):
    path = base / RESULT
    if not path.exists():
        return None
    audit = read(path)
    samples = list(pairs(base, meta))
    calls = inspect_impact(samples, audit["impact"])
    actual = sha256(encode(list(probes(samples, calls)))).hexdigest()
    types = audit["types"]
    if (audit["server"] != meta["one"] or actual != audit["probesSha256"]
            or types["go"] != meta["tools"]["go"] or types["arch"] != "amd64"
            or types["os"] != "linux" or types["cgo"] is not True
            or type(types["packages"]) is not int or types["packages"] <= 0):
        raise ValueError("unexpected Go reference audit environment or inputs")
    counts = score(samples, audit["impact"], types["rows"])
    if counts != audit["totals"]:
        raise ValueError("inconsistent Go scores")
    return counts


def collect(samples, binary, root, out):
    from probes import normalized, point, session
    impact = {}
    with session(root, "go", out / "accuracy/logs/impact", binary) as client:
        for p in samples:
            if p.native <= p.direct:
                continue
            response = client.ask("oneLsp/impact", point(root, p.query), 360)
            if client.last_error or not isinstance(response, dict):
                raise ValueError(f"{p.key}: impact query failed")
            impact[p.key] = {k: response[k] for k in ("incomplete", "scope")}
            for name in ("direct", "associatedCalls", "associatedDeclarations"):
                impact[p.key][name] = normalized(root, response[name])
            print(p.key, p.query["symbol"], flush=True)
    return impact


def main():
    from run import describe
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("--sources", type=Path, required=True)
    cli.add_argument("--one-lsp", type=Path, required=True)
    cli.add_argument("--out", type=Path, required=True, help="root of the completed paired results")
    args = cli.parse_args()
    root = (args.sources / "go").resolve()
    meta = json.loads((args.out / "environment.json").read_bytes())
    if describe("go", args.one_lsp)["sha256"] != meta["one"]["sha256"]:
        raise ValueError("use the original binary")
    samples = list(pairs(args.out, meta, root))
    impact = collect(samples, args.one_lsp, root, args.out)
    encoded = encode(list(probes(samples, inspect_impact(samples, impact))))
    env = dict(os.environ, GOPROXY="off", GOWORK="off", GOTOOLCHAIN="local", CGO_ENABLED="1")
    output = subprocess.check_output(["go", "run", "-trimpath", "-buildvcs=false", "./bench/accuracy/gobind", str(root)],
                                     input=encoded, cwd=HERE.parents[1], timeout=1800, env=env)
    types = json.loads(output)
    totals = score(samples, impact, types["rows"])
    audit = dict(types=types, impact=impact, server=meta["one"], probesSha256=sha256(encoded).hexdigest(), totals=totals)
    dest = args.out / RESULT
    tmp = dest.with_suffix(".tmp")
    tmp.write_bytes(gzip.compress(encode(audit), compresslevel=6, mtime=0))
    tmp.replace(dest)
    print(verified(args.out, meta))


if __name__ == "__main__":
    main()
