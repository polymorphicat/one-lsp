"""Regenerate a portable, checked report using only normalized replies and metrics."""
import argparse
import json
from pathlib import Path

from analysis import CACHES, GROUP_NAMES, METHODS, NAMES, PROJECTS, SIDES, analyze
from charts import LABELS, explorer, label, overview
from suite import PINS
from navigation.record import NAMES as LANGUAGES, intro as navigation_intro, publish as publish_jumps, score
from navigation.repositories import MODES, REPOS, SITES

OPS = {"edit": "Edit → outline", "workspaceSymbol": "Workspace symbols",
       "documentSymbol": "Outline", "definition": "Definition", "references": "References"}


def show(number):
    return "—" if number is None else f"{number:,.2f}"


def percent(number):
    return "—" if number is None else f"{number:.2%}"


def row(*items):
    return "| " + " | ".join(map(str, items)) + " |"


def heading(*items):
    return [row(*items), row(*["---"] * len(items))]


def location_counts(metric):
    return (f"{metric['matched']:,} / {metric['returned']:,} / {metric['expected']:,}",
            percent(metric["precision"]), percent(metric["recall"]))


def project(key):
    entry = PROJECTS[key]
    rev = entry["revision"]
    return f"[{entry['name']} `{rev[:8]}`](https://github.com/{entry['repo']}/tree/{rev})"


def jump_sets(data):
    return ["## Exact navigation targets", "",
            "[All requests and linked source code](NAVIGATION.md) · "
            "[Normalized responses](jumps.json.gz)", "", *navigation_intro(data["jumpSets"])]


def upstream(project, site, caption):
    path, line, col = site
    if "subtree" in project:
        path = project["subtree"] + "/" + path
    url = f"https://github.com/{project['repo']}/blob/{project['revision']}/{path}#L{line+1}"
    return f"[{caption} `{line+1}:{col+1}`]({url})"


def alternatives(data):
    total = sum(group["onDemand"]["requests"] for group in data["alternatives"].values())
    lines = ["## Multiple locations in real source", "",
             f"These {total} F12 queries came from calls where the first native replay offered several positions. "
             "The [pinned expectations](../../navigation/alternatives.json) check every target including its "
             "spelling. The two One LSP columns and the fresh native replay are scored against the same "
             "[source rules](../../navigation/README.md#multiple-locations-in-real-source). "
             "The selection deliberately favors multiple native results. Most Kong calls require one binding, "
             "so these numbers cannot rank servers or estimate accuracy on random calls.", "",
             *heading("Project", "One position", "Several positions", "On demand", "Preload", "Native")]
    for key, profiles in data["alternatives"].items():
        counts = profiles["onDemand"]
        name = PROJECTS[key]["name"]
        scores = [f"[{v.get('exact', 0)}/{v['requests']}](alternatives/{mode}/{key}.json)"
                  for mode, v in profiles.items()]
        lines.append(row(name, counts.get("one", 0), counts.get("many", 0), *scores))
    lines += ["", "A TypeScript class and its constructor can both be useful. A Rust macro can have a "
              "declaration and an expansion site. A local Lua variable may still have a single binding "
              "even when several functions can run. In Django, only the assignment in the current "
              "branch reaches the call. These checks include same-file answers.", "",
              "Kong contributes 467 calls with explicit expectations under the documented runtime assumptions. "
              "The [other 48 positions](../../navigation/lua-exclusions.json) were replayed separately in the "
              "same session. Seven are declarations and 41 lack a stable source binding. They earn no credit. "
              "The per-profile files preserve these responses in the `ungraded` array."]
    return lines


def workspace_search(results):
    if not results:
        return []
    labels = {"trace": "Timed sequence", "plans": "Sample 1", "second": "Sample 2"}
    lines = ["## Workspace search at the declaration", "",
             "We replayed the search sequence separately without first jumping to the declarations. "
             "Each response must include the expected name, file and exact UTF-16 identifier range "
             "once. Exact names come before case variants and substrings. The linked records include "
             "the rank of each target among all results. Other declarations and overloads are allowed. "
             "The timing table uses a name-and-file check for both servers.", "",
             *heading("Project", "Search sequence", "Distinct targets", "On demand", "Preload")]
    for key, group in results.items():
        for sample, stats in group.items():
            lines.append(row(f"[{NAMES[key]}](symbol-targets/{key}.json)", labels[sample],
                             stats["targets"], f"{stats['onDemand']}/100", f"{stats['preload']}/100"))
    lines += ["", "The two additional TypeScript samples overlap. The "
              "[search replay](../../performance/verify_symbols.py) also checks an absent name. "
              "These are target-inclusion checks. They do not measure the relevance of every other search result.", "",
              "The timed name-and-file check has two [known limitations](../../performance/README.md). "
              "In Django a search for the import alias `_` can return `gettext_noop` at its declaration "
              "and still miss the requested name. In Dart, matching the class `PackageId` in the right file "
              "does not by itself verify the constructor `PackageId.new`. The "
              "[protocol tests](../../../integration/test/workspace-members.test.js) check the locations separately."]
    return lines


def receiver_checks(group):
    counts = group["onDemand"]
    lines = ["## Checking uses found through TypeScript references", "",
             f"We opened {counts['requests']} distinct positions in VS Code from two earlier reference "
             "comparisons. These are deliberately difficult examples. They include same-file uses "
             "and documentation links. The [locked cases](../../navigation/receivers.json) were "
             "selected before the current fixes. They are a regression set and cannot estimate "
             "accuracy on a random edit.", "",
             *heading("Client profile", "Exact workspace sets", "Missing sites", "Additional sites")]
    for mode, result in group.items():
        link = f"[{mode}](alternatives/receivers/{mode}/ts.json)"
        lines.append(row(link, f"{result.get('exact', 0)}/{result['requests']}",
                         result["missingSites"], result["extraSites"]))
    lines += ["", f"Expected sets contain {counts['zero']} empty, {counts['one']} single and "
              f"{counts['many']} multiple matches. The [TypeScript 5.9.3 check](../../navigation/check-receivers.cjs) "
              "looks at each non-null union member. Six calls have two local declarations even though "
              "the native service selects one signature. The two other pairs are documentation links. "
              "The 59 empty sets refer to bundled declarations outside the submitted tree. A native "
              "client can open those files. This table counts them as additional destinations under "
              "One LSP's workspace rule. They are valid library answers. This is a definition check "
              "and says nothing about the completeness of the reference lists."]
    return lines


def workspaces(data):
    scores = data["workspaces"]
    lines = ["## Real projects in every language", "",
             "The [pinned sites](../../navigation/sites.json) exercise one cross-file use per language, "
             "plus a second Scala use. Only the caller is open. Each command takes a turn going first "
             "in an independent process. Every trial checks all commands before an unsaved name change, "
             "after the change to an unknown name and after undo. A wrong location or a stale answer fails.", "",
             "The counts include repeated queries at the same positions. These checks cannot establish "
             "project-wide accuracy. Positions below are one-based.", "",
             *heading("Language · project", "Caller", "Expected definitions", "On demand", "Preload")]
    for key, project in REPOS.items():
        uses, targets = [], []
        for site in SITES[key]:
            uses.append(upstream(project, site["site"], site["symbol"]))
            targets.append(" + ".join(upstream(project, target, Path(target[0]).name)
                                        for target in site["definition"]))
        cells = [score(scores[m]["projects"][key]["summary"]) for m in MODES]
        lines.append(row(f"{LANGUAGES[project['language']]} · {project['name']}",
                         "<br>".join(uses), "<br>".join(targets), *cells))
    lines.append(row("**Checks**", "", "", *(score(scores[m]["summary"]) for m in MODES)))
    lines += ["", "In curl and Abseil, definition and implementation target the body. "
              "Declaration goes to the header in " +
              " and ".join(upstream(REPOS[k], SITES[k][0]["declaration"][0], REPOS[k]["name"]) for k in ("c", "cpp"))
              + ". The Scala import binds a class and its companion object. "
              "The constructor expression selects only the class.", "",
              "Raw responses are grouped by [on demand](workspaces/onDemand) and "
              "[preload](workspaces/preload). The following larger samples use a different selection rule.", ""]
    return lines


def navigation(data):
    scores = data["accuracy"]
    lines = ["## Cross-file navigation", "",
             "The sample contains 100 distinct cross-file targets per project, selected with the native server. "
             "Selection excludes ambiguous, external and unresolved locations. A subsequent native replay supplies "
             "the comparison sets. A match requires the repository path, line and UTF-16 start to agree. "
             "Precision and recall below measure agreement with that replay. An empty native set still counts.", "",
             *heading("Source", "Native comparator", "Exact definitions", "Definition P / R",
                      "References, same / One / native", "Ref P", "Ref R", "Mean ref recall")]
    for key, sample in scores.items():
        defs, refs = sample["definition"], sample["references"]
        name, ver = PINS["native"][key]
        version = ver[:10] if key == "gvy" else ver
        lines.append(row(project(key), f"{name} {version}",
                         f"{defs['exactNonempty']} / {defs['scored']}",
                         percent(defs["precision"]) + " / " + percent(defs["recall"]),
                         *location_counts(refs), percent(refs["macroRecall"])))
    for kind, name in [("definition", "Definition"), ("references", "Reference")]:
        matched, returned, expected = (sum(s[kind][k] for s in scores.values())
                                       for k in ("matched", "returned", "expected"))
        lines += ["", f"**{name} agreement** across scored requests was {matched:,} common locations, "
                      f"{returned:,} from One LSP and {expected:,} from the native servers. "
                      f"Micro precision was {percent(matched / returned if returned else None)} "
                      f"and recall was {percent(matched / expected if expected else None)}."]
    lines += ["", "Highly referenced symbols can dominate a micro average. Mean recall weights each nonempty "
              "native reference set equally. Native errors and malformed answers remove that comparison from scoring. "
              "One LSP failures receive no matches. The JSON reports all exclusions and changes since sampling.",
              "", "### Differences that matter", "",
              *heading("Language", "Other-file refs, same / One / native", "P", "R", "Exact ref sets",
                       "Native drift", "Ref errors, One / native", "Extra refs confirmed / checked",
                       "Other target", "Unconfirmed")]
    for key, sample in scores.items():
        refs, extra = sample["references"], sample["reverse"]
        lines.append(row(NAMES[key], *location_counts(sample["otherFileReferences"]),
                         f"{refs['exact']} / {refs['scored']}", len(sample["nativeDefinitionDrift"]),
                         f"{refs['oneErrors']} / {refs['nativeErrors']}",
                         f"{extra['confirmed']:,} / {extra['total']:,}", extra["different"],
                         extra["total"] - extra["confirmed"] - extra["different"]))
    lines += ["", "Other-file references exclude uses in the original caller file. For every additional One LSP "
              "reference, a separate native definition request checks whether that position leads to the locked "
              "declaration. An empty, ambiguous, external or failed response remains unconfirmed. "
              "The reverse check leaves the original precision and recall unchanged.", "",
              "Kong imports `cjson` at [handler.lua line 59]"
              "(https://github.com/Kong/kong/blob/" + PROJECTS["lua"]["revision"] +
              "/kong/plugins/udp-log/handler.lua#L59). The default LuaLS profile points to a same-suffix wrapper "
              "registered as `kong.tools.cjson`. Neither `cjson.lua` nor `cjson/init.lua` exists at the project root. "
              "The strict LuaLS replay and One LSP both return an empty result for this import. "
              "The table above retains the disagreement with default LuaLS. "
              "[Inspect the two Lua profiles and evidence](accuracy/lua-path/raw/lua-native.json.gz)."]
    total = sum(row["reverseOne"]["total"] for row in scores.values())
    confirmed = sum(row["reverse"]["confirmed"] for row in scores.values())
    lines += ["", f"Fresh One LSP sessions mapped all {total:,} additional reference locations back to "
              f"their original declarations. The native services independently confirmed {confirmed:,} of "
              "them. Internal consistency cannot settle the unconfirmed locations."]
    sample = scores["gvy"]
    failures = sample["references"]["nativeErrors"]
    verified = sample["roundtrip"]["one"]
    native = sample["roundtrip"]["native"]
    lines += ["", "### Groovy controls", "",
              "The CodeNarc sample uses 54 named imports and 46 static calls in 529 source files. "
              "Groovy Language Server at [347d098](https://github.com/GroovyLanguageServer/"
              "groovy-language-server/commit/347d098a928707223ce44b52cc45174a6327a5f3) exceeded 120 seconds "
              "on the first references request. The tables and chart use "
              "[PR 120](https://github.com/GroovyLanguageServer/groovy-language-server/pull/120), "
              "a separate candidate build. Its definitions identify whole declarations. For one internal range, "
              "the harness locates the declared name in its header. Raw native starts are also saved. "
              "One LSP and all reference positions are scored as returned.", "",
              f"The native server failed {failures} of 100 references requests. Only "
              f"{sample['references']['scored']} enter the reference score. "
              f"Separately, [One LSP](accuracy/roundtrip-one/gvy.json.gz) mapped "
              f"{verified['confirmed']:,} of {verified['total']:,} reported references back to the expected "
              "declarations in a fresh session, including sites excluded from the paired reference score. "
              "This measures internal consistency. "
              f"[Groovy LS](accuracy/roundtrip-native/gvy.json.gz) agreed on {native['confirmed']:,}, "
              f"returned a different start on {native['different']:,} and returned no single comparable target "
              f"on {native['total'] - native['confirmed'] - native['different']:,}."]

    return lines


def go_bindings(checks):
    if not checks:
        return []
    generic = checks.get("generic-concrete-interface", 0) + checks.get("generic-interface-concrete", 0)
    return ["## Which Go declaration does a reference use?", "",
            f"Across both Kubernetes samples ({checks['queries']} queries), a separate `go/types` run "
            f"bound all {checks['direct']:,} One LSP direct references to their expected declarations. "
            "Counts are query–position pairs. The two samples can overlap. This check covers the union "
            "of returned sites and cannot find uses omitted by both servers.", "",
            *heading("Position set", "Pairs", "What was checked"),
            row("Both reference replies", f"{checks.get('common', 0):,}", "Same declaration"),
            row("One LSP references only", f"{checks.get('onlyOne', 0):,}", "Same declaration"),
            row("gopls references only", f"{checks.get('nativeOnly', 0):,}",
                f"{checks.get('same', 0):,} bound to the queried declaration"),
            row("Also in One LSP associated calls", f"{checks.get('nativeInImpact', 0):,}",
                "Subset of the gopls-only row with statically compatible receivers"),
            row("Different generic arguments", f"{generic:,}",
                "A different instantiation satisfies the interface"),
            row("Associated calls outside both reference replies", f"{checks.get('onlyImpact', 0):,}",
                "Compatible receivers, distinct declarations"), "",
            f"We requested `oneLsp/impact` on the {checks['impactQueries']} queries with additional gopls "
            f"locations. {checks['incomplete']} responses marked the result incomplete. Type compatibility "
            "does not prove a call will execute at runtime. No related calls are added to direct references "
            "or to the native agreement score.", "",
            "[Reproduce the check](../../README.md#independent-go-bindings) · "
            "[Type checks and impact replies](go-bindings.json.gz)", ""]


def reference_context(data):
    dart = data["accuracy"]["dart"], data["second"]["dart"]["accuracy"]
    cases = sum(batch["shiftedStarts"] for batch in dart)
    lines = ["### Dart reference starts", "",
             f"In Pub the first and second samples contain {dart[0]['shiftedStarts']} and "
             f"{dart[1]['shiftedStarts']} unmatched pairs separated by one UTF-16 column on the "
             f"same line of the same query ({cases} pairs in total). "
             "For example, at [Pubspec.parse](https://github.com/dart-lang/pub/blob/"
             + PROJECTS["dart"]["revision"] + "/lib/src/command/add.dart#L282), "
             "the Dart server starts the reference at the dot and One LSP at the name. "
             "The [reverse definition lookup](accuracy/reverse/dart.json.gz) checks the name. "
             "Proximity alone does not establish that two ranges have the same binding. "
             "Every offset difference stays in the original score."]
    source = data.get("zigSource")
    if not source:
        return lines
    lines += ["", "### Zig reference scope", "",
              "In the complete ZLS checkout the benchmark disables the compiler and project builds. "
              "ZLS 0.17.1 skips the search for dependants of an unresolved build and found only "
              "same-file references in this setup. "
              "A [separate replay](../../accuracy/README.md) opens all 41 Zig documents from the "
              "same source subtree without the ancestor build file. Each server starts a fresh session. "
              "The table shows reference locations across all 100 queries in each sample. "
              "It does not change the main scores or measure a configured Zig build.", "",
              *heading("Source-only sample", "All, same / One / ZLS", "Other files, same / One / ZLS",
                       "Identical complete sets")]
    def counts(field):
        return " / ".join(f"{field[stat]:,}" for stat in ("matched", "one", "native"))

    for key, name in (("plans", "First"), ("second", "Second")):
        batch = source[key]
        lines.append(row(name, counts(batch["references"]), counts(batch["otherFileReferences"]),
                         f"{batch['references']['exact']} / {batch['queries']}"))
    return lines


def second_sample(data):
    samples = data["second"]
    callers = sum(v["counts"]["callers"] for v in samples.values())
    targets = sum(v["counts"]["targets"] for v in samples.values())
    lines = ["## Second navigation sample", "",
             "A second seed (20270101) selected another 100 cross-file queries in each pinned source tree. "
             "These inputs helped identify defects and are now regression cases. The two samples overlap. "
             f"Together they span {callers:,} unique caller positions and {targets:,} distinct target positions. "
             "All counts below use the second sample only. Both close and retained sessions contribute to the "
             "edit columns. The default and strict Lua module paths are reported separately in the "
             "[raw data](second/accuracy).", "",
             *heading("Language", "Unique callers across both", "Definition agreement",
                      "References, same / One / native", "Reference errors, One / native",
                      "Extra ref reverse checks, native", "Expected hits", "Expected empty", "Outlines")]
    for key, sample in samples.items():
        scores = sample["accuracy"]
        defs, refs, rev = (scores[k] for k in ("definition", "references", "reverse"))
        tests = sample["strict"]
        modes = [tests[k]["routing"] for k in ("close", "retain")]
        lines.append(row(NAMES[key], sample["counts"]["callers"],
                         f"{defs['exactNonempty']}/{defs['scored']}",
                         f"{refs['matched']:,} / {refs['returned']:,} / {refs['expected']:,}",
                         f"{refs['oneErrors']} / {refs['nativeErrors']}",
                         f"{rev['confirmed']:,}/{rev['total']:,}" if rev["total"] else "—",
                         sum(v["positive"] for v in modes), sum(v["negative"] for v in modes),
                         f"{tests['outlines']['passed']}/{tests['outlines']['total']}"))
    changed = [mode for sample in samples.values() for name in ("close", "retain")
               if "editedTargets" in (mode := sample["strict"][name])]
    if changed:
        count = sum(x["editedTargets"] for x in changed)
        prior = sum(x["assumingAllEditsEmpty"]["falseJump"] for x in changed)
        lines += ["", f"The expected hits include {count} replies to edited declarations. "
                  "For VS Code query 57 (zero-based), TypeScript 5.9.3 selects the explicitly declared "
                  "interface when a narrowing class is blank. Query 93 resolves `provideInlayHints` "
                  "to its local method after a name change or when its interface is blank. "
                  f"Treating every edit as a missing symbol would flag {prior} jumps. "
                  "The [reviewed targets](../../accuracy/edit-targets.json) require the exact surviving "
                  "declaration. The [close](second/strict/close/summary/ts.json) and "
                  "[retain](second/strict/retain/summary/ts.json) summaries retain both counts."]
    return lines


def edits(data):
    lines = ["## Definition safety under edits", "",
             "Each pair is checked with a fresh caller and with an unrelated file kept open. The unmodified caller, "
             "restored caller and reopened target must give exactly the declared location. A changed name or "
             "blank target must give no location unless a reviewed declaration survives. The single external Lua "
             "module must stay empty at every step. "
             "Errors, duplicates, extras and missing in-project definitions fail this gate. "
             "At first-sample VS Code query 98, blanking an imported class breaks inference. "
             "One LSP abstains. TypeScript recovers the generic constraint's method. This gate "
             "requires abstention for that broken import. See the [independent TypeScript replay]"
             "(../../accuracy/check-typescript-edits.cjs). "
             "Searches compare on-demand indexing and full preload. The outline column checks the exact UTF-16 token and a containing declaration range, removal on a blank edit and recovery after undo.", "",
             *heading("Project", "Positive hits", "Correct empty results", "Wrong jumps", "Errors", "Equal searches", "Outlines")]
    for key, modes in data["strict"].items():
        a, b = modes["close"], modes["retain"]
        count = lambda name: a["routing"][name] + b["routing"][name]
        lines.append(row(NAMES[key], count("positive"), count("negative"),
                         sum(v["wrong"] + v["falseJump"] for v in (a, b)),
                         a["errors"] + b["errors"], modes["equalSearches"],
                         f'{modes["outlines"]["passed"]}/{modes["outlines"]["total"]}'))
    lines += ["", "### All built-in languages", "",
              "A separate small fixture checks a correct call, an unimported decoy, unsaved edits, a negative "
              "diagnostic and recovery, references, hover, search, rename, completion, formatting and idempotence. "
              "Lua and shell use a syntax error. The others use an argument type mismatch. "
              "Each language gets a fresh process and 120 edits. File counts and the estimated index bytes must "
              "stay stable when the same text recurs. These bounded checks cannot exclude a long-running leak. "
              "They do not establish compiler-level equivalence.", "",
              *heading("Language", "Checks", "Edits", "Diagnostic code", "Peak RSS (MiB)", "Processes")]
    for lang, case in sorted(data["checks"].items()):
        lines.append(row(lang, f"{sum(case['checks'].values())} / {len(case['checks'])}",
                         case["editCycles"], ", ".join(sorted(set(map(str, case["diagnostics"])))),
                         show(case["peakRssMiB"]), case["peakProcesses"]))
    return lines


def abseil(cpp):
    n = cpp["sites"]
    bodies = len(cpp["bodies"])
    rows = []
    for profile, caption in [("bare", "Include root + C++17"), ("measured", "Plus measured inputs")]:
        p = cpp["profiles"][profile]
        body = p["body"]
        responses = sum(body[name] for name in ("opened", "removed", "restored", "declaration"))
        rows.append(row(caption, f"{p['activeExact']} / {cpp['active']}", p["activeMissing"],
                        f"{p['inactiveExact']} / {len(cpp['inactive'])}",
                        f"{p['editedEmpty']} / {2*n - len(cpp['fallbacks'])}",
                        f"{p['fallbackExact']} / {len(cpp['fallbacks'])}",
                        f"{responses} / {6*bodies}"))
    return [
        "**C++ in [Abseil](https://github.com/abseil/abseil-cpp/tree/"
        "d9e4955c65cd4367dd6bf46f4ccb8cd3d100540b).** "
        f"Fresh clangd 19.1.7 sessions reproduced {n - len(cpp['drift'])} of {n} original targets. "
        f"Clang marked {len(cpp['inactive'])} calls inactive. For {bodies} calls with separate bodies, "
        "opening the source file changed the native definition from a prototype to a body. "
        f"This changes {len(cpp['bodyOverrides'])} expectations from the original sample. "
        "The historical query list and edit sequence remain available for inspection.", "",
        *heading("Inputs", "Active sites", "Missed", "Inactive empty", "Empty edits", "Header fallback",
                 "Body and declaration checks"),
        *rows, "",
        "Each row is the result in each indexing mode. Active calls must resolve to the exact position "
        "before edits, after restoring the spelling and after reverting the target buffer. Inactive calls "
        "must stay empty throughout. Blanking a body can leave a valid declaration. The last column "
        "separately checks definition and declaration when opening, clearing and restoring each body.", "",
        f"The second row requires {cpp['flagCount']} independently verified inputs, including initial "
        "macro states. One LSP does not execute a compiler or automatically discover these settings. "
        f"Under the unmodified historical rules the first row passes all five steps on "
        f"{cpp['counts']['exactAll']} / {n} sites. [Responses](extra/abseil) · "
        "[Method and commands](../../accuracy/README.md#additional-projects)",
    ]


def additional(summary):
    if not summary:
        return []
    groovy, cpp = summary["codenarc"], summary["abseil"]
    return ["## Additional navigation probes", "",
            "These probes extend the mutation tests and stay outside the eight-project agreement score.", "",
            f"**Groovy.** {groovy['sites']} calls and imports in CodeNarc ran with on-demand indexing and "
            "preloading in both workspace and read-only snapshot sessions. The server followed a moved "
            "declaration, rejected nonexistent names and lost bindings, and recovered after changes. "
            f"All {groovy['checks']:,} location checks passed. [Responses](extra/codenarc)", "",
            *abseil(cpp)]


def service_lifetime(run):
    if not run:
        return []
    rounds = run["rounds"]
    first = rounds[0]
    lines = ["## Keeping a second client connected", "",
             f"Client A opens [Apache Kafka](https://github.com/apache/kafka/tree/{run['revision']}) "
             "and a Java project Y. Client B keeps Y and Z open. In each round A follows a Scala import "
             f"into Java and queries {first['references']:,} references. The test checks for the known "
             "Scala use. This count describes the workload, not the accuracy of every reference.", "",
             "The same daemon handles every round. The client never requests a collection. We record RSS "
             "after the reply, at the first check with released files and a completed GC at least two "
             "seconds after disconnect, and two seconds later. Returning pages to the OS can outlast GC. "
             "Only the last reading tests retention. Values are MiB for the daemon alone. Live heap "
             "refers to Go's last completed collection.", "",
             *heading("Round", "A disconnects", "Resident files", "RSS active → early → final",
                      "Live heap after", "Sample times (s)")]
    for r in rounds:
        a, b = r["active"], r["released"]
        reason = {"socket": "Socket lost", "shutdown": "Shutdown", "owner": "Owner exited"}[r["how"]]
        lines.append(row(r["round"], reason, f"{a['files']:,} → {b['files']}",
                         " → ".join(show(s["rssBytes"]/2**20) for s in (a, b["early"], b)),
                         show(b["goLastGCLiveBytes"]/2**20),
                         " / ".join(show(s["sampleMs"]/1000) for s in (b["early"], b))))
    lines += ["", "After each disconnect both of B’s jumps still worked. Closing B released the remaining "
              f"two scans. The service exited after {show(run['idleMs']/1000)} seconds. "
              "These samples cannot exclude slower growth. [Raw counters](service/kafka.json) · "
              "[Test and assertions](../../../integration/test/kafka-service.js)", ""]
    return lines


def churn(data):
    lines = ["## Repeated edits with distinct text", "",
             "Each language gets a separate two-file example and an unrelated declaration. "
             "12,000 new revisions per language vary a numeric argument and a fixed-length revision comment. "
             "After every change, the definition must still be exact. Each server exposes its loaded file count, "
             "estimated index size and memory every fourth edit. Repeated argument values must have identical "
             "index estimates and file counts. No garbage collection is forced.", "",
             "Values are MiB. Triples show medians for edits 2,401–3,600, 6,601–7,800 and 10,801–12,000. "
             "Go live bytes describe the last GC, and the Rust column tracks allocations in the linked engine. "
             "Peak RSS takes the maximum of status and external process samples. "
             "Allocator retention and mappings also contribute to RSS. This test cannot rule out all leaks.", "",
             *heading("Language", "RSS", "Go live", "Rust live", "Peak RSS", "Go GC cycles")]
    for lang, stats in sorted(data["soak"].items()):
        def series(name):
            return " / ".join(show(stats[window][name]) for window in ("early", "middle", "late"))
        lines.append(row(lang, series("rss"), series("live"), series("rustHeap") if lang == "rust" else "—",
                         show(stats["peakRssMiB"]), stats["cycles"]))
    lines += ["", "A longer run used 120,000 new revisions each for TypeScript and Rust. "
              "The two values in each cell compare medians from edits 96,001–108,000 and 108,001–120,000. "
              "The figures are for small files in fresh processes. They do not estimate the cost of a large workspace.", "",
              *heading("Language", "RSS", "Go live", "Rust live", "Peak RSS", "Go GC cycles")]
    for lang, stats in data["longSoak"].items():
        def pair(name):
            return show(stats["previous"][name]) + " / " + show(stats["late"][name])
        lines.append(row(lang, pair("rss"), pair("live"), pair("rustHeap") if lang == "rust" else "—",
                         show(stats["peakRssMiB"]), stats["cycles"]))
    return lines


def footprint(data):
    lines = ["## Memory during the navigation comparison", "",
             "This is the 100-definition and 100-reference replay per project, one server at a time. "
             "Target sampling interval is 75 ms. The table below separates this run from the concurrent editing "
             "workload. Tokio uses all Cargo targets and features with build scripts and procedural macros disabled. "
             "The listed process count is the maximum observed across the full server tree.", "",
             *heading("Language", "Peak MiB, One / native", "Steady MiB, One / native", "Processes, One / native")]
    for key, sample in data["accuracy"].items():
        pair = sample["memory"]
        def values(name, fmt=show):
            return " / ".join(fmt(pair[side][name]) for side in SIDES)
        lines.append(row(NAMES[key], values("peakRssMiB"), values("steadyRssMiB"), values("peakProcesses", str)))
    return lines


def latency(stats):
    return " / ".join(show(stats["p" + p + "Ms"]) for p in ("50", "95", "99"))


def performance(data):
    groups = data["measurements"]
    n = data["environment"]["repetitions"]
    lines = ["## Concurrent workload", "",
             f"There were {n} paired cold/warm trials per side. Both processes restart for each trial. "
             "A cold run uses empty server cache directories. The warm run reuses those directories. "
             "Both retain compiler dependencies and the operating system page cache. Each trial opens 20 files, "
             "applies 50 live edits, then issues 100 requests per operation with up to eight requests in flight. "
             "Mixed runs put separate projects in one multi-root session or in concurrent native servers, "
             "sharing the same total request budget.", "",
             "TTFR measures time from sending `initialize` through the first verified definition. "
             "A mixed run waits for all roots. A dash marks a missing measurement or an incomplete set of hits. "
             "RSS sums every live server process and its descendants at each sample. Shared pages can appear "
             "more than once and short spikes can fall between samples. The target interval is 50 ms. "
             "Steady RSS is the median between two and four seconds after the workload. "
             "The main figures are medians across runs. Max RSS and process counts are maxima.", ""]
    for cache in CACHES:
        lines += ["### " + cache.title() + " start", "",
                  *heading("Workload", "Server", "TTFR ms", "TTFR per run (ms)", "Peak MiB",
                           "Steady MiB", "Max MiB", "Processes")]
        for group in GROUP_NAMES:
            for side in SIDES:
                metrics = groups[group][side][cache]
                lines.append(row(label(group), LABELS[side], show(metrics["ttfrMs"]),
                                 " / ".join(map(show, metrics["ttfrTrials"])), show(metrics["peakRssMiB"]),
                                 show(metrics["steadyRssMiB"]), show(metrics["maxRssMiB"]), metrics["peakProcesses"]))
        lines.append("")
    lines += ["### Request latency and result quality", "",
              "All times are milliseconds. Percentiles use nearest ranks pooled over runs. Response times "
              "include empty and mismatched replies. Errors and timeouts have separate counts. The verified "
              "column uses successful results only. Subsets can differ. Definitions require the unique frozen "
              "target, references must include the known caller when queried from its declaration, outlines "
              "must contain a document symbol, and workspace results must include the expected name and file. "
              "Edit latency ends when the outline shows the marker for the new version. "
              "It says nothing about when background type checking finishes.", ""]
    for group in GROUP_NAMES:
        lines += ["#### " + label(group), "",
                  *heading("Cache", "Operation", "Server", "Verified / sent", "Empty / mismatch",
                           "Errors / timeouts", "Response P50 / P95 / P99", "Verified P50 / P95 / P99")]
        for cache in CACHES:
            for method in METHODS:
                for side in SIDES:
                    stats = groups[group][side][cache]["operations"][method]
                    lines.append(row(cache, OPS[method], LABELS[side], f"{stats['valid']} / {stats['n']}",
                                     f"{stats['empty']} / {stats['miss']}", f"{stats['errors']} / {stats['timeouts']}",
                                     latency(stats), latency(stats["validLatency"])))
        lines.append("")
    return lines


def render(data):
    env = data["environment"]
    one, host, tools = env["one"], env["host"], env["tools"]
    limit = host["memoryQuota"]
    quota = f"{limit / 2**30:g} GiB" if limit else "unlimited"
    intro = ["# One LSP benchmark", "",
             f"`{one['version']}` · source `{one['revision']}`", "",
             "[Raw metrics](results.json) · [Interactive report in English and Chinese](explorer.html) · "
             "[Exact targets](NAVIGATION.md) · [Cross-file accuracy](#cross-file-navigation) · [Latency](#request-latency-and-result-quality)", "",
             "![Cold time to first verified definition, peak and steady memory](overview.svg)", "",
             "The same client replays LSP messages over stdio. No editor runs. Native language servers "
             "differ in diagnostics, inference, dependency analysis and indexing scope. Compare the timings "
             "alongside the successful responses and navigation coverage. The Groovy comparator is "
             "[a PR build](#groovy-controls).", "",
             *heading("Question", "Covered here", "Outside this comparison"),
             row("Navigation", "Exact definition targets, reference sets and edit invalidation",
                 "Exhaustive correctness across arbitrary projects or build configurations"),
             row("Semantics", "A positive and negative editing sequence for each language",
                 "Full compiler diagnostics, macro execution or complete overload inference"),
             row("Memory", "Process trees, repeated live edits and index accounting",
                 "Unique physical pages and indefinite leak freedom"),
             row("Clients", "One stdio server or concurrent native servers", "Editor UI and agent model latency")]
    end = ["## Environment and raw data", "",
           f"- {host['distribution']} · {host['arch']} · kernel `{host['kernel']}`",
           f"- {host['cpu']} · CPU affinity {host['affinity']} · CPU quota {host['cpuQuota']} "
           f"· `GOMAXPROCS={host['goMaxProcs']}` · memory quota {quota}",
           "- " + " · ".join(f"{name} {value}" for name, value in tools.items() if name != "native"),
           f"- One LSP SHA-256 `{one['sha256']}`", "",
           "Use [environment.json](environment.json) for exact tool output. The `accuracy` folder "
           "contains paired sets and reverse lookups, `jumps.json.gz` contains the handwritten request sets, "
           "`snapshots.json.gz` and `pinned.json.gz` repeat them on review sessions, `workspaces` covers the cross-file edits, "
           "`second` repeats the navigation checks, `strict` contains mutations, `search` contains "
           "symbol fingerprints, `contracts` and `soak` contain index samples and `performance` contains each trial. "
           "Run `python3 -B bench/report.py --results OUTPUT_DIRECTORY` from the matching source tree "
           "to recheck the raw observations and regenerate this report.", ""]
    blocks = [intro, jump_sets(data), workspaces(data), alternatives(data),
              receiver_checks(data["receivers"]), workspace_search(data.get("symbolTargets")), navigation(data),
              edits(data), second_sample(data), reference_context(data), go_bindings(data.get("goBindings")),
              additional(data["extra"]),
              churn(data), service_lifetime(data.get("service")), footprint(data), performance(data), end]
    return "\n\n".join("\n".join(block).rstrip() for block in blocks if block) + "\n"


def build(base):
    result = analyze(base)
    publish_jumps(base, result["environment"]["one"])
    overview(result, base / "overview.svg")
    explorer(result, base, base / "explorer.html")
    (base / "results.json").write_text(json.dumps(result, indent=2, allow_nan=False) + "\n")
    (base / "REPORT.md").write_text(render(result), encoding="utf-8")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--results", type=Path, required=True)
    build(parser.parse_args().results.resolve())
