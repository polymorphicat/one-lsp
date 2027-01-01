"""Draw a repository-safe static comparison and an offline RSS plot."""
from html import escape
import json
from pathlib import Path

from analysis import CACHES, GROUP_NAMES, NAMES, PROJECTS, SIDES, read
from navigation.record import NAMES as LANGUAGES, examples, score
from navigation.repositories import MODES, REPOS, SITES, methods

COLORS = ["#00695f", "#8745bd"]
LABELS = {"one": "One LSP", "native": "Native"}


def label(group):
    if group == "gvy":
        return "CodeNarc · Groovy (PR 120)"
    if group in PROJECTS:
        return PROJECTS[group]["name"] + " · " + NAMES[group]
    return " + ".join("TS" if name == "ts" else NAMES[name] for name in group.split("-")[1:])


def display(value):
    if value is None:
        return "—"
    return f"{value:,.1f}" if value < 100 else f"{value:,.0f}"


def overview(results, destination):
    measurements = results["measurements"]
    n = results["environment"]["repetitions"]
    W, H = 1320, 210 + 60 * len(GROUP_NAMES)
    items = [f'<svg xmlns="http://www.w3.org/2000/svg" width="{W}" height="{H}" viewBox="0 0 {W} {H}" role="img" aria-labelledby="title desc">',
             '<title id="title">Time to the first verified definition and process-tree memory</title>',
             f'<desc id="desc">Cold starts, {n} trial(s) per side. Read the adjacent agreement table for differences in navigation coverage.</desc>',
             f'<rect width="{W}" height="{H}" rx="18" fill="#fafbfe"/>',
             '<g font-family="system-ui,sans-serif" fill="#1b2c40" font-size="16">']

    def text(x, y, content, size=16, color="#1b2c40", weight=450, align="start"):
        items.append(f'<text x="{x}" y="{y}" fill="{color}" font-weight="{weight}" font-size="{size}" text-anchor="{align}">{escape(str(content))}</text>')

    def bar(x, y, width, height, color):
        items.append(f'<rect x="{x}" y="{y}" width="{width:.2f}" height="{height}" rx="3" fill="{color}"/>')

    text(32, 47, "Cold start  /  Navigation and memory", 29, weight=710)
    text(32, 79, f"Median of {n} run(s) per side   ·   Linux x86-64   ·   Lower is better   ·   Linear scale within each column", 16, "#526477")
    for j, name in enumerate(LABELS.values()):
        bar(1010 + j * 155, 34, 20, 11, COLORS[j])
        text(1040 + j * 155, 46, name, 17, weight=640)
    text(32, 127, "Project", 17, weight=660)
    keys = [("ttfrMs", "First definition  /  ms"), ("peakRssMiB", "Peak RSS  /  MiB"), ("steadyRssMiB", "Steady RSS  /  MiB")]
    offsets = [304, 646, 988]
    maxima = {}
    for x, (key, heading) in zip(offsets, keys):
        maxima[key] = max([1] + [r[side]["cold"][key] or 0 for r in measurements.values() for side in SIDES])
        text(x, 127, heading, 17, weight=660)
    for i, group in enumerate(GROUP_NAMES):
        row = measurements[group]
        y = 144 + i * 60
        if i % 2 == 0:
            bar(14, y, 1292, 58, "#edf2f8")
        text(32, y + 35, label(group), 16, weight=590)
        for x, (key, _) in zip(offsets, keys):
            for j, side in enumerate(SIDES):
                value = row[side]["cold"][key]
                top = y + 13 + j * 22
                if value is not None:
                    bar(x, top, 203 * value / maxima[key], 10, COLORS[j])
                text(x + 298, top + 11, display(value), 15, COLORS[j], 630, "end")
    text(32, H - 38, "Timings start at initialize. Mixed runs require a verified target in every root. RSS sums the server and its descendants.", 16)
    text(32, H - 15, "Each workload opens 20 files and makes 50 edits. Scope and result quality vary. See the report for misses, warm runs and raw samples.", 15, "#526477")
    items.append("</g></svg>")
    destination.write_text("\n".join(items) + "\n", encoding="utf-8")


def envelope(points, bins=540):
    """Keep local minima and maxima in order, including the measured peak."""
    width = max(1, (len(points) + bins - 1) // bins)
    rows = []
    for start in range(0, len(points), width):
        group = [(p["atMs"], p["rssMiB"]) for p in points[start:start + width]]
        low, high = min(group, key=lambda p: p[1]), max(group, key=lambda p: p[1])
        rows.extend(sorted({group[0], low, high, group[-1]}))
    return rows


def upstream_payload(scores):
    result = []
    for key, repo in REPOS.items():
        project = f"{LANGUAGES[repo['language']]} · {repo['name']}"
        count = [score(scores[m]["projects"][key]["summary"]) for m in MODES]
        sites = SITES[key]
        result.append({"project": project, "revision": repo["revision"][:8], "scores": count,
                       "symbols": [site["symbol"] for site in sites],
                       "totals": [len(site["definition"]) for site in sites],
                       "commands": list(dict.fromkeys(name for site in sites for name in methods(site)))})
    return result


def accuracy_payload(key, sample, modes):
    checks = [modes[mode] for mode in ("close", "retain")]
    return {
        "name": label(key), "rev": sample["revision"][:8],
        "defs": sample["definition"]["exactNonempty"], "sites": sample["definition"]["scored"],
        "refs": sample["references"], "reverse": sample["reverse"],
        "memory": {LABELS[s]: v["peakRssMiB"] for s, v in sample.get("memory", {}).items()},
        "positive": sum(test["routing"]["positive"] for test in checks),
        "negative": sum(test["routing"]["negative"] for test in checks),
        "retargeted": sum(test.get("editedTargets", 0) for test in checks),
        "wrong": sum(test["wrong"] + test["falseJump"] for test in checks),
    }


def explorer(results, base, destination):
    data = {**examples(base), "jumpSets": results["jumpSets"],
            "workspaces": upstream_payload(results["workspaces"]),
            "alternatives": {label(k): v for k, v in results["alternatives"].items()},
            "goBindings": results.get("goBindings"), "receivers": results.get("receivers"),
            "symbolTargets": results.get("symbolTargets"),
            "groups": {}, "runs": results["environment"]["repetitions"],
            "environment": results["environment"], "checks": results["checks"],
            "scores": [], "second": [], "overview": {}, "extra": results.get("extra", {}),
            "soak": results["soak"], "longSoak": results["longSoak"], "service": results.get("service")}
    for key, sample in results["accuracy"].items():
        data["scores"].append(accuracy_payload(key, sample, results["strict"][key]))
        second = results["second"][key]
        data["second"].append(accuracy_payload(key, second["accuracy"], second["strict"]))
    for group in GROUP_NAMES:
        option = data["groups"][label(group)] = {}
        data["overview"][label(group)] = {LABELS[s]: results["measurements"][group][s] for s in SIDES}
        for cache in CACHES:
            for i in range(1, data["runs"] + 1):
                pair = option[f"{cache} · {i}"] = {}
                for side in SIDES:
                    fn = f"{group}-{side}-{cache}.json.gz"
                    run = read(base / "performance" / str(i) / "raw" / fn)
                    row = run["summary"]
                    pair[LABELS[side]] = {"curve": envelope(run["memory"]), "ops": row["operations"],
                        **{k: row[k] for k in ("ttfrMs", "peakRssMiB", "steadyRssMiB", "peakProcesses", "durationMs")}}
    template = Path(__file__).with_name("explorer.html").read_text()
    payload = json.dumps(data, separators=(",", ":"), ensure_ascii=False).replace("<", "\\u003c")
    if template.count("/*RESULTS*/null") != 1:
        raise ValueError("expected one explorer data placeholder")
    destination.write_text(template.replace("/*RESULTS*/null", payload), encoding="utf-8")
