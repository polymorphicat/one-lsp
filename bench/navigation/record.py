"""Create and independently recheck the navigation section of a benchmark."""
import argparse
import gzip
import json
from pathlib import Path

from .contracts import (ADDITIONAL, BOUNDARIES, CASES, LANGUAGE_CASES, METHODS, MODES, ORIGINAL, PROJECTS,
                        SESSIONS, edited_text, mutation, records, session_records, verify_sessions)

NAMES = {
    "c": "C", "cpp": "C++", "csharp": "C#", "dart": "Dart", "go": "Go", "groovy": "Groovy",
    "java": "Java", "javascript": "JavaScript", "kotlin": "Kotlin", "kts": "Gradle KTS", "lua": "Lua",
    "php": "PHP", "python": "Python", "rust": "Rust", "scala": "Scala", "shellscript": "Shell",
    "typescript": "TypeScript", "zig": "Zig",
    "ruby": "Ruby", "swift": "Swift", "r": "R", "sql": "SQL", "clojure": "Clojure",
    "powershell": "PowerShell", "haskell": "Haskell", "elixir": "Elixir", "perl": "Perl", "julia": "Julia",
    "cmake-include": "CMake include", "maven-property": "Maven property",
    "gradle-task": "Gradle Groovy task", "gradle-kts-task": "Gradle Kotlin task",
}
NAV = "../../navigation"


def score(cell):
    return f"{cell.get('exact', 0)} / {cell['requests']}"


def matrix(counts):
    lines = ["| Command | Empty | Unique | Multiple | On demand | Preload |",
             "| --- | ---: | ---: | ---: | ---: | ---: |"]
    for method in METHODS:
        labels = [f"{method}/{size}" for size in ("zero", "one", "many")]
        sizes = [counts["onDemand"]["byOperation"][key]["requests"] for key in labels]
        passes = [sum(counts[m]["byOperation"][k].get("exact", 0) for k in labels) for m in MODES]
        lines.append(f"| `{method}` | {sizes[0]} | {sizes[1]} | {sizes[2]} | "
                     f"{passes[0]} / {sum(sizes)} | {passes[1]} / {sum(sizes)} |")
    totals = counts["onDemand"]["summary"]
    lines.append(f"| **Distinct requests** | **{totals['zero']}** | **{totals['one']}** | **{totals['many']}** | "
                 f"**{score(totals)}** | **{score(counts['preload']['summary'])}** |")
    return lines


def intro(counts):
    first = [score(counts[m]["first"]["summary"]) for m in MODES]
    return [
        "The same cursor can have different answers. F12 on an interface call selects its declared "
        "member. The implementation command can return several concrete bodies. An unrelated type "
        "with a matching name must stay out of both sets.", "",
        *matrix(counts), "",
        "The last two columns show the same scores in each of three independently verified sessions. "
        "The [workspace](jumps.json.gz) and [overlay snapshot](snapshots.json.gz) receive unsaved edits. "
        "A [pinned snapshot](pinned.json.gz) gets a fresh process and a Git blob manifest for each "
        "revision, with no document overlays. Missing, duplicate, malformed or "
        "unexpected sites, errors and unsupported methods all fail.", "",
        f"**First request in a fresh process** · On demand {first[0]} · Preload {first[1]}. "
        f"Every pre-edit query across the {len(CASES)} fixtures runs once more with no prior lookup. "
        "Disk index caching is disabled. These repeats do not increase the distinct request count.", "",
        f"See the [rules and replay instructions]({NAV}/README.md). These results cover fixed examples. "
        "Real project measurements and their selection limits are reported separately.", "",
    ]


def source_table(counts):
    lines = ["## Source projects", "",
             "Each project has a separate workspace and a same-name decoy. The last column counts "
             "first requests per mode. Shell’s type query expects an empty result for a scalar. "
             "Shell and Zig implementation checks use directly bound functions. The four build script "
             "projects check only definition and declaration, including edit and undo.", "",
             "| Source and expected sites | Empty | Unique | Multiple | On demand | Preload | Fresh (each mode) |",
             "| --- | ---: | ---: | ---: | ---: | ---: | ---: |"]
    for key in PROJECTS:
        slug = key.removeprefix("source-")
        a, b = [counts[m]["projects"][key] for m in MODES]
        s = a["summary"]
        if a != b:
            raise ValueError(f"{key}: index modes disagree")
        lines.append(f"| [{NAMES[slug]}]({NAV}/testdata/{slug}/case.json) | {s['zero']} | {s['one']} | "
                     f"{s.get('many', 0)} | {score(s)} | {score(b['summary'])} | {score(a['first'])} |")
    return lines + [""]


def location(key, site):
    name, line, col = site
    text = f"`{name}:{line+1}:{col+1}`"
    if key in PROJECTS:
        return f"[{text}]({NAV}/testdata/{key[7:]}/{name}#L{line+1})"
    return text


def detail(key, rows):
    if key in PROJECTS:
        source = "testdata/" + key[7:] + "/case.json"
    elif key in LANGUAGE_CASES:
        source = key + ".py"
    else:
        source = next(name for group, name in [(ORIGINAL, "cases.py"), (ADDITIONAL, "supplement.py"),
                                                (BOUNDARIES, "boundaries.py")] if key in group)
    lines = [f"### [{key}]({NAV}/{source})", "",
             "| Request | Cursor | Revision | Exact returned sites in both modes |",
             "| --- | --- | --- | --- |"]
    for row in rows:
        sites = "<br>".join(location(key, site) for site in row["expected"]) or "∅"
        lines.append(f"| `{row['method']}` | {location(key, row['site'])} | {row['stage']} | {sites} |")
    return lines + [""]


def render(server, counts, runs):
    lines = ["# One LSP navigation checks", "",
             "[Full benchmark](REPORT.md) · [Normalized responses](jumps.json.gz) · "
             "[Environment](environment.json)", "",
             f"Server **{server['version']}** · revision `{server['revision']}`", "",
             f"Executable SHA-256 `{server['sha256']}`", "", *intro(counts), *source_table(counts),
             "## Every checked destination", "",
             "Each row passed in both modes. Paths are relative to the named fixture. Lines and UTF-16 "
             "columns are one-based here and zero-based in the JSON. The symbol ∅ requires a successful "
             "empty reply. A row marked `absent` follows a temporary rename to an unrelated spelling. "
             "A `restored` row follows an undo. Links show the source before the temporary edit.", ""]
    for key in CASES:
        lines.extend(detail(key, runs[f"onDemand/{key}.json"]["rows"]))
    return "\n".join(lines)


def examples(base):
    """Embed the exact source line from the active revision, including unsaved edits."""
    runs = records(base / "jumps")
    titles = {**{k: NAMES[k[7:]] for k in PROJECTS}, **{k: k for k in CASES if k not in PROJECTS}}
    data = []
    for key, case in CASES.items():
        groups = [runs[f"{m}/{key}.json"]["rows"] for m in MODES]
        for a, b in zip(*groups, strict=True):
            files = case.files
            if a["stage"] == "absent":
                edit = mutation(case)
                files = {**files, a["site"][0]: edited_text(case, edit)}

            def line(at):
                return [*at, files[at[0]].splitlines()[at[1]]]

            data.append({"fixture": key, "method": a["method"], "stage": a["stage"],
                         "source": line(a["site"]), "targets": [line(site) for site in a["expected"]],
                         "onDemand": a["status"] == "exact", "preload": b["status"] == "exact"})
    return {"fixtures": titles, "examples": data}


def publish(base, server):
    sessions = session_records(base)
    counts = verify_sessions(sessions, server)
    for kind, folder in SESSIONS.items():
        encoded = json.dumps(sessions[kind], sort_keys=True, separators=(",", ":"), allow_nan=False).encode()
        (base / f"{folder}.json.gz").write_bytes(gzip.compress(encoded, mtime=0))
    (base / "NAVIGATION.md").write_text(render(server, counts, sessions["workspace"]), encoding="utf-8")
    return counts


def recheck(base):
    server = json.loads((base / "environment.json").read_bytes())["one"]
    sessions = {}
    for kind, folder in SESSIONS.items():
        with gzip.open(base / f"{folder}.json.gz", "rt", encoding="utf-8") as stream:
            sessions[kind] = json.load(stream)
    counts = verify_sessions(sessions, server)
    if (base / "NAVIGATION.md").read_text(encoding="utf-8") != render(server, counts, sessions["workspace"]):
        raise ValueError("navigation report differs from the verified results")
    for mode in MODES:
        value = counts[mode]
        print(mode, score(value["summary"]), "exact,", score(value["first"]["summary"]), "first in each session")


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("results", type=Path)
    recheck(cli.parse_args().results)
