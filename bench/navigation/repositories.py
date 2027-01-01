"""Exact cross-file positions in the pinned archives used for the project replay."""
from hashlib import sha256
import json
from pathlib import Path

from .contracts import MODES, totals
from .scoring import compare
from projects import PROJECTS, one_options

HERE = Path(__file__).resolve().parent
EXTRA = json.loads((HERE / "repositories.lock.json").read_bytes())
REPOS = {**PROJECTS, **EXTRA}
SITES = json.loads((HERE / "sites.json").read_bytes())
STAGES = ("original", "absent", "restored")


def methods(site):
    return [name for name in ("definition", "declaration", "implementation") if name in site]


def order(site, first):
    return [first, *(m for m in methods(site) if m != first)]


def options(key, mode):
    return {**one_options([REPOS[key]["language"]]), "indexMode": mode, "disableIndexCache": True}


def identity(key, mode):
    project = REPOS[key]
    return {"key": key, "revision": project["revision"], "treeSha256": project["treeSha256"],
            "sitesSha256": sha256(json.dumps(SITES[key], sort_keys=True).encode()).hexdigest(),
            "options": options(key, mode)}


def requests(key):
    for site in SITES[key]:
        for first in methods(site):
            for stage in STAGES:
                for method in order(site, first):
                    yield site, first, stage, method


def result(site, first, stage, method, reply):
    expected = [] if stage == "absent" else site[method]
    score = compare(expected, reply)
    return {"site": site["site"], "first": first, "stage": stage, "method": method, "reply": reply, **score}


def validate(run, key, mode, server):
    for field, value in {**identity(key, mode), "version": server["version"],
                         "executableSha256": server["sha256"]}.items():
        if run[field] != value:
            raise ValueError(f"{mode}/{key}: changed {field}")
    rows = []
    for request, row in zip(requests(key), run["rows"], strict=True):
        checked = result(*request, row["reply"])
        if checked["status"] != "exact" or json.loads(json.dumps(checked)) != row:
            raise ValueError(f"{mode}/{key}: failed {checked['stage']} {checked['method']} at {checked['site']}")
        rows.append(checked)
    if any(run[k] != value for k, value in totals(rows).items()):
        raise ValueError(f"{mode}/{key}: changed summary")
    return rows


def verified(folder, server):
    scores = {}
    for mode in MODES:
        rows, projects = [], {}
        for key in REPOS:
            data = json.loads((folder / mode / f"{key}.json").read_bytes())
            checked = validate(data, key, mode, server)
            projects[key] = totals(checked)
            rows.extend(checked)
        scores[mode] = {**totals(rows), "projects": projects}
    return scores
