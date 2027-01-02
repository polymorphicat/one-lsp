"""Render reviewable, self-contained navigation evidence from depth.py."""
import json
from html import escape

LABELS = {
    "real": "Public repositories", "fixture": "Language fixtures", "build": "Build and script fixtures",
}
BUILD_NAMES = {
    "source-cmake-include": "CMake include", "source-maven-property": "Maven property",
    "source-gradle-task": "Gradle Groovy task", "source-gradle-kts-task": "Gradle Kotlin task",
    "source-kts": "Gradle Kotlin script",
}
OPS = ("definition", "declaration", "typeDefinition", "implementation", "references")


def ratio(num, den):
    return f"{num}/{den}" if den else "—"


def score(group):
    if not group["pairs"]:
        return "—"
    passed, total = group["exactPairs"], group["pairs"]
    percentage = f"{100 * passed / total:.2f}".rstrip("0").rstrip(".")
    return f"{passed}/{total} ({percentage}%)"


def mix(row):
    return "/".join(map(str, row)) if sum(row) else "—"


def markdown(header, rows):
    lines = [header, ["---"] + ["---:"] * (len(header) - 1), *rows]
    if any(len(row) != len(header) for row in lines):
        raise ValueError("inconsistent table")
    return "\n".join("| " + " | ".join(map(str, row)) + " |" for row in lines)


def base_columns(group):
    return [group[k] for k in ("projects", "files", "positions", "pairs", "methods", "positive", "zero", "one", "many")]


def row_columns(group):
    return [*base_columns(group), score(group)]


def physical(group):
    return sum(pair[1] for pair in group["stages"].values())


def source_names(data):
    return {k: sorted({r["project"] for r in data["cases"] if r["scope"] == "real" and r["language"] == k})
            for k in data["languages"]}


def breadth(data, scope):
    rows = [entry[scope] for entry in data["profiles"].values()]
    return [sum(r[k] > 0 for r in rows) for k in ("pairs", "zero", "positive", "many", "pairedOutcomes")]


def negative_columns(s):
    cat = s["byPositionKind"]
    return [s["zeroPositions"], cat["comment"]["zeroPositions"], cat["comment"]["zeroPairs"],
            cat["inactive"]["zeroPositions"], cat["use"]["zeroPositions"], cat["unused"]["zeroPositions"],
            s["verifiedUnusedPositions"], cat["unspecified"]["zeroPositions"]]


def point_label(point):
    name, line, column = point
    return f"{name}:{line + 1}:{column + 1}"


def contrast_columns(group):
    cross = group["crossFile"]
    return [score(cross), ratio(cross["exactPositions"], cross["positions"]),
            *(ratio(*group["byKind"].get(k, (0, 0))) for k in
              ("use", "comment", "inactive", "unused-definition", "unused-references"))]


def primary_setting(data, *, zh=False):
    if not any("fallbackFlags" in row for row in data["cases"]):
        return ""
    if zh:
        return ('<p>主表中 curl 的 <code>trailers_bytes_sent</code> 字段在独立会话中使用 '
                '<code>-UCURL_DISABLE_HTTP</code>，显式启用其所在分支。其他主表查询未添加这个参数。</p>')
    return ('The primary curl control for the field `trailers_bytes_sent` explicitly enables its branch '
            'with `-UCURL_DISABLE_HTTP` in a separate session. Other primary queries do not inherit this flag.\n\n')


def condition_section(data, *, zh=False):
    check = data["auxiliary"].get("conditions")
    if not check:
        return ""
    caller = point_label(check["site"])
    field = point_label(check["fieldSite"])
    count = ratio(check["exact"], check["requests"])
    methods = (("caller", "definition"), ("caller", "declaration"), ("caller", "implementation"),
               ("field", "definition"), ("field", "references"))
    rows = []
    for group in check["configurations"]:
        flags = " ".join(group["fallbackFlags"])
        expected = " / ".join(str(len(group["expected"][which][name])) for which, name in methods)
        for mode in ("onDemand", "preload"):
            http = group["http"]
            scores = [group["status"][mode][which][name] for which, name in methods]
            if zh:
                http = {"active": "启用", "unknown": "未知", "inactive": "禁用"}[http]
                scores = [{"exact": "精确", "error": "错误", "wrong": "错误位置", "empty": "空回复",
                           "extra": "多余", "unsupported": "未支持", "partial": "部分命中",
                           "invalid": "无效"}[v] for v in scores]
            rows.append([flags, mode, http, expected, *scores])
    if zh:
        grid = table(["显式参数", "索引", "HTTP", "预期目标数", "调用定义", "调用声明", "调用实现",
                      "字段定义", "字段引用"], rows)
        return (f'<section id="conditions"><h2>C 条件编译对照</h2><p>额外请求中 {count} 条精确命中。'
                f'每行在同一个会话中查询 curl 的两个位置，即 <code>{escape(check["symbol"])}</code> '
                f'调用点 <code>{escape(caller)}</code> 和 <code>{escape(check["fieldSymbol"])}</code> '
                f'字段 <code>{escape(field)}</code>。全部单列，不重复计入主表。</p>'
                '<p>目标数依次对应调用点的定义、声明、实现，以及字段的定义和引用。调用分支要求已定义 '
                'HAVE_GSSAPI 且未定义 CURL_DISABLE_FTP。字段分支要求明确取消 CURL_DISABLE_HTTP 的定义。'
                '未给出该参数时按未知处理，字段两项都应为空。宏赋值为 0 仍是已定义。'
                '这里只验证导航对参数的响应，没有编译或运行 curl。</p>' + grid + '</section>')
    grid = markdown(["Explicit fallback flags", "Mode", "HTTP", "Expected counts", "Call definition",
                     "Call declaration", "Call implementation", "Field definition", "Field references"], rows)
    return ('## C compilation settings\n\n'
            f'The additional requests scored **{count} exact**. Each row covers two curl positions in one '
            f'session. The caller is `{check["symbol"]}` at `{caller}`. The field is `{check["fieldSymbol"]}` '
            f'at `{field}`. All of these checks are separate from the primary totals.\n\n'
            'Expected counts follow the five operation columns. The caller requires `HAVE_GSSAPI` to be defined '
            'and `CURL_DISABLE_FTP` to be undefined. For the field, explicit `-UCURL_DISABLE_HTTP` enables '
            'the branch. With no HTTP setting the condition is unknown, so both field queries must be empty. '
            'A macro set to zero is still defined. These checks exercise navigation with fallback flags. '
            'They do not compile or run curl.\n\n' + grid + '\n\n')


def discrepancy_rows(data, *, zh=False):
    labels = {"unsupported": "未支持", "error": "请求错误", "invalid": "无效回复", "partial": "部分命中",
              "empty": "返回为空", "wrong": "错误位置", "extra": "多余位置"}
    rows = []
    for case in data["cases"]:
        if not case["discrepancies"]:
            continue
        groups = {}
        for failure in case["discrepancies"]:
            key = (failure["stage"], failure["status"], ", ".join(map(point_label, failure["missing"])),
                   ", ".join(map(point_label, failure["extra"])))
            groups.setdefault(key, set()).add(failure["session"] + "/" + failure["mode"])
        for (stage, status, missing, extra), sessions in groups.items():
            rows.append([data["languages"].get(case["language"], case["language"]), case["project"],
                         point_label(case["site"]), case["method"], stage, labels.get(status, status) if zh else status,
                         missing or "—", extra or "—", ", ".join(sorted(sessions))])
    return sorted(rows)


def lifecycle_counts(auxiliary):
    runs = [r for entries in auxiliary["lifecycle"].values() for r in entries.values()]
    return len(runs), sum(r[0] for r in runs), sum(r[1] for r in runs)


def english(data):
    names = data["languages"]
    rows = sorted(data["profiles"].items(), key=lambda pair: names[pair[0]].casefold())
    server = data["server"]
    totals = data["totals"]
    real, fx = totals["real"], totals["fixture"]
    repos = source_names(data)
    n = len(rows)
    cols = ["Inputs", "Files", "Positions", "Pairs", "Ops", "Positive", "Zero", "One", "Many", "Exact"]
    total_grid = markdown(["Corpus", *cols, "All replies"],
                          [[LABELS[k], *row_columns(totals[k]), physical(totals[k])] for k in LABELS])
    evidence = markdown(["Corpus", "Any", "Zero", "Positive", "Many", "Both signs on one op"],
                        [[LABELS[k], *(ratio(x, n) for x in breadth(data, k))] for k in ("real", "fixture")])
    by_repo = markdown(["Language", "Public repository", *cols], [
        [names[k], ", ".join(repos[k]), *row_columns(p["real"])] for k, p in rows])
    contrast_grid = markdown(["Language", "Cross-file pairs", "Cross-file positions", "Extra uses", "Comments", "Inactive",
                              "Declaration self", "Empty refs"],
                             [[names[k], *contrast_columns(p["real"])] for k, p in rows]
                             + [["All languages", *contrast_columns(real)]])
    misses = discrepancy_rows(data)
    mismatch_grid = markdown(["Language", "Input", "Origin", "Operation", "Stage", "Status", "Missing", "Extra", "Configurations"],
                             [[str(v).replace("|", "&#124;").replace("<", "&lt;") for v in r] for r in misses]) if misses else (
                                 "No discrepancies occurred in the primary tables.")
    negative_grid = markdown(["Language", "All zero sites", "Comments", "Comment pairs", "Inactive", "Use sites",
                              "Declaration sites", "Verified empty refs", "Unclassified"],
                             [[names[k], *negative_columns(p["real"])] for k, p in rows]
                             + [["All languages", *negative_columns(real)]])
    by_fixture = markdown(["Language", *cols], [[names[k], *row_columns(p["fixture"])] for k, p in rows])
    by_build = markdown(["Separate fixture", *cols], [
        [BUILD_NAMES[k], *row_columns(data["build"][k])] for k in BUILD_NAMES])
    pos_grid = markdown(["Language", "Real +", "Real 0", "Real ≥2", "Real ±",
                         "Fixture +", "Fixture 0", "Fixture ≥2", "Fixture ±"],
                        [[names[k], *(p[s][attr] for s in ("real", "fixture") for attr in
                          ("positivePositions", "zeroPositions", "manyPositions", "mixedPositions"))] for k, p in rows])
    core_table = markdown(["Language", "Project D₁", "Project C₁", "Fixture D₁", "Fixture C₁",
                           "Fixture R₂₊", "Seen / 5", "All exact / seen", "Minimum"],
                          [[names[k], *p["core"], ratio(p["coreCells"], 5), ratio(p["corePassed"], p["coreCells"]), p["coreFloor"]] for k, p in rows])
    ops_grid = markdown(["Language", "D", "C", "T", "I", "R"],
                        [[names[k], *(" · ".join(mix(p[s]["byMethod"][m]) for s in ("real", "fixture"))
                                      for m in OPS)] for k, p in rows])
    method_scores = markdown(["Language", "D", "C", "T", "I", "R"],
                             [[names[k], *(" · ".join(ratio(sum(p[s]["exactByMethod"][m]),
                                                           sum(p[s]["byMethod"][m])) for s in ("real", "fixture"))
                                           for m in OPS)] for k, p in rows])
    def replay(g):
        return [g["sourceRepeats"], *(ratio(*g["stages"][k]) for k in ("source", "first", "absent", "restored"))]
    replay_grid = markdown(["Language", "Real repeats", "Original", "Isolated", "Edited", "Undo",
                            "Fixture repeats", "Original", "Isolated", "Edited", "Undo"],
                           [[names[k], *replay(p["real"]), *replay(p["fixture"])] for k, p in rows]
                           + [["All languages", *replay(real), *replay(fx)]])
    config_rows = [[LABELS[s] + " · " + k, ratio(r["exactPairs"], r["pairs"]), r["replies"]]
                   for s in LABELS for k, r in totals[s]["configurations"].items()]
    editor = data["auxiliary"]["editors"]
    life = data["auxiliary"]["lifecycle"]
    stores = data["auxiliary"].get("lifecycleSQLite", {})
    runs, requests, empty = lifecycle_counts(data["auxiliary"])
    defaults = ("One LSP 0.29.0 enables all 27 languages by default when the client omits "
                "`initializationOptions.languages`. An explicit list restricts discovery, including an empty list. "
                "The test clients select languages explicitly, so activation is a server setting outside this score."
                if server["version"] == "0.29.0" else "The test clients select languages explicitly.")
    checks = markdown(["Language", "Editor cycle", "Editor distinct", "Lifecycle demand", "Lifecycle preload",
                       "SQLite rows per run"],
                      [[names[k], *(ratio(*editor[k][schedule][:2]) if k in editor else "—"
                                    for schedule in ("cycle", "distinct")),
                        *(str(life[k][mode][0]) if k in life else "—" for mode in ("onDemand", "preload")),
                        stores[k]["onDemand"] if k in stores else "—"] for k, _ in rows])
    extra_count = len(data["additionalSha256"])
    input_label = "input" if extra_count == 1 else "inputs"
    summary = ("No extra observations." if not extra_count else
               f'{extra_count} supplementary {input_label} with '
               f'{sum(data["additionalResponses"].values())} reported replies. See the input hashes in '
               '`depth.json`. The importer rescores supplied replies and checks matching build IDs. '
               'It cannot independently certify how an external runner collected them.')
    if data["contrastRequests"]:
        summary += (f' For {data["contrastRequests"]} reported contrast requests the verifier also reconstructs '
                    'the complete two-mode plan from `bench/navigation/contrast.json`. It checks all expected '
                    'positions, target sets and request identities, including the absence of missing or duplicate rows.')
    is_snapshot = data["evidenceFormat"] == "navigation-depth-v1"
    check_command = 'python3 -B depth.py --source "$SOURCE" --out . --check'
    tests_command = 'python3 -B test_depth.py --source "$SOURCE"'
    source_location = "`bench/results/language-wave`"
    if is_snapshot:
        check_command = ('report=bench/results/' + server["version"] + '/coverage\n'
                         'python3 -B bench/navigation/depth.py --source . --out "$report" '
                         '--results "$report/evidence" --check')
        tests_command = 'python3 -B bench/navigation/test_depth.py --source . --results "$report/evidence"'
        source_location = "the bundled [evidence directory](evidence/)"
    return f"""# Navigation breadth, depth and exact results across {n} languages

**Build** `{server['version']}` · **Source** `{server['revision']}`
**Executable SHA-256** `{server['sha256']}`

{defaults}

{total_grid}

The public sample has **{real['positions']} distinct cursor positions**. The count of positions with at least one original empty expectation is **{real['zeroPositions']}**. The count with at least one multi-target expectation is **{real['manyPositions']}**. The {real['stages']['absent'][1]} replies after breaking the spelling belong to the edit checks. Counting them as new negative examples would overstate coverage.

## What was measured

- A position is a project or fixture, relative query file, line and UTF-16 column on the original input. A pair adds the operation. Query files include declarations as well as callers. Different operations at a position can have different expected sets.
- Inputs are distinct repositories for real projects and distinct controlled workspaces for fixtures. Each public repository is pinned to one revision. Each fixture has a digest of its source files. Distinct examples can still be correlated.
- **Zero, one and many** partition pairs by the expected destination count. Positive means one or many. Multiple reference sites or implementation bodies do not necessarily imply ambiguity. An empty response must be a successful result with no locations.
- **Exact** counts a pair only if every measured original reply matches the entire expected set of relative files and starting positions, in any order. Duplicates, missing or extra targets, malformed results, outside locations, errors and unsupported replies all fail. End ranges, semantic equivalence and the completeness of the handwritten expectations remain unverified.
- Repeated original replies and isolated, edited and restored checks do not create pairs. A dash means there is no observation here. Missing observations and expected empty sets cannot establish that an operation is unsupported or inapplicable.
- Each Java/Kotlin query belongs to the language of its origin file. The shared workspace counts once in each language and once in the overall fixture total. Four build-system cases and the Gradle Kotlin script are listed separately.

## Breadth by language

Each denominator is {n}. A language counts once when at least one original pair has the indicated expectation. The last column requires positive and zero expectations for the same operation somewhere in that corpus.

{evidence}

## Comparable depth

The original wave contained five kinds of original evidence in every language. The table keeps these five categories fixed for comparison. **D₁** and **C₁** count single-target definition and declaration pairs. **R₂₊** counts references with multiple destinations. Each cell is a number of distinct positions for that operation. A category is all exact only if every pair in it passes. The minimum is the smallest cell. The same position can be used for D and C. The minimum describes sampling depth. It does not grade the language implementation.

{core_table}

## Public projects

{by_repo}

## Cross-file results and controls

The cross-file columns require at least one expected destination in another file. A position passes only when all tested cross-file operations there pass. The five control columns count exact pairs over tested pairs within each labelled group. The empty references column covers that operation alone. The declaration check below requires both operations to pass. Extra uses contribute to the cross-file totals. Comments and self-definitions cannot raise the cross-file score. An inactive conditional branch is a separate negative control in the recorded build context.

{contrast_grid}

{primary_setting(data)}{condition_section(data)}## Recorded discrepancies

Locations use one-based lines and UTF-16 columns. The table groups identical discrepancies across modes. The machine-readable evidence retains counts, including failed repeats. An error or unsupported response fails even when both location columns are empty.

{mismatch_grid}

## Where the public empty expectations come from

A site is counted once if any original operation expects an empty set. Inactive positions expect no target in the recorded build configuration. Explicit build configurations are scored separately when provided. The comment-pair column counts operations at comment positions. Such a probe checks lexical filtering. A comment does not establish an unresolved code use. Of {real["byPositionKind"]["unused"]["zeroPositions"]} declaration sites with an empty expectation, {real["verifiedUnusedPositions"]} passed the combined check. **Verified empty refs** requires an exact self-definition at that same position in every measured references configuration, plus exact empty references with the declaration excluded. This measures direct explicit workspace references only. Test discovery, signal registration, computed names, external users and runtime dispatch can still reach these declarations. Unclassified positions have no origin-type label.

{negative_grid}

## Language fixtures

{by_fixture}

## Build and script fixtures

{by_build}

## Position-level expectations

Here **+** means at least one positive operation at a position, **0** at least one empty expectation, and **≥2** at least one multi-target operation. **±** counts positions with both positive and empty expectations across operations. The columns overlap.

{pos_grid}

## Operation mix

Values are **real · fixture**. Each triple gives **zero / one / many** independent pairs for definition (D), declaration (C), type definition (T), implementation (I) and references (R). This is an inventory of observations. The fifteen possible operation and cardinality combinations are not a universal target.

{ops_grid}

## Exact original pairs by operation

Within each cell the first fraction covers public repositories, the second covers fixtures. Every fraction is exact pairs over observed pairs. An unobserved operation has no score.

{method_scores}

## Replay and edit checks

These columns count actual requests across all configurations. Repeats are the subset of original replies beyond the first per pair. Original, isolated first request, edited and undo columns show **exact replies / requests**. The original public replay rotates which method goes first and repeats each requested operation at every stage in both index modes. The supplemental contrast probes query the unmodified position once per operation and mode. The fixture harness uses six combinations of session and index mode. The C implementation check at the edited caller exists only after the mutation. It contributes no original pair.

{replay_grid}

{markdown(["Corpus · configuration", "Exact original pairs", "All replies"], config_rows)}

## Other checks with separate denominators

The editor archive covers {len(editor)}/{n} languages. Each has two 120-edit schedules on one fixture with the same 25 checks. The {len(editor)*50} check outcomes include repeats across schedules. The harness recorded check flags and samples. The original protocol exchange cannot be reconstructed from a flag alone. Diagnostics for the ten added languages exercise syntax errors. Earlier languages can exercise different diagnostic classes.

**Lifecycle evidence covers {len(life)}/{n} languages** and {runs}/{2*n} language and mode combinations. The two lifecycle columns count verified definition and reference requests. The {requests:,} requests include {empty:,} expected empty sets. Each run checked full ranges during collection, 24 measured edit rounds after two warmups, ten cache checkpoints and three clean process exits. The offline verifier checks recorded counts, fixture digests and memory series. The archive omits individual lifecycle replies.

Post-exit SQLite checks cover {len(stores)}/{n} languages. Each recorded check requires a successful quick check and four distinct nonempty records in each mode. A dash marks missing evidence for that column. These editor and lifecycle counts stay separate from navigation totals. Bounded edit loops cannot rule out longer-term memory growth.

{checks}

## Recheck

Use the trusted source tree containing `bench/navigation/sites.json`, `bench/navigation/contracts.py` and the navigation fixtures. Recorded replies come from {source_location}. The tool verifies the archive digests, original contracts, modes and replies. It does not start any server. {summary}

For a standalone snapshot run the following checks from the matching One LSP repository root.

```sh
{check_command}
{tests_command}
```

Supplementary results inside the evidence archive are included automatically. Repeat only separately supplied `--extra` arguments. See [the input contract](INPUT.md) and [normalized observations](depth.json). A [standalone Chinese report](depth.zh-CN.html) includes the individual query positions and expected destinations. The case ledger uses zero-based positions. The results leave unsampled sites, language conformance, user-visible latency and editor feature parity unverified.
"""


def table(head, rows, *, classes="", anchors=False):
    title = "".join(f'<th scope="col">{escape(h)}</th>' for h in head)
    records = []
    for row in rows:
        if len(row) != len(head):
            raise ValueError("inconsistent table")
        name, *fields = row
        val = escape(str(name))
        label = f'<a class="inspect" href="#details">{val}</a>' if anchors else val
        cells = "".join("<td>" + escape(str(v)) + "</td>" for v in fields)
        records.append(f'<tr><th scope="row">{label}</th>{cells}</tr>')
    return (f'<div class="table {classes}" tabindex="0"><table><thead><tr>{title}</tr></thead>'
            f'<tbody>{"".join(records)}</tbody></table></div>')


def chinese(data):
    names = data["languages"]
    profiles = sorted(data["profiles"].items(), key=lambda pair: names[pair[0]].casefold())
    totals = data["totals"]
    real = totals["real"]
    repos = source_names(data)
    length = len(profiles)
    stats = [("真实仓库", real["projects"], f'{real["files"]} 个查询文件'),
             ("真实位置", real["positions"], f'{real["pairs"]} 个位置与操作组合'),
             ("原始负例位置", real["zeroPositions"], f'{real["zero"]} 个预期为空的原始组合'),
             ("真实多目标位置", real["manyPositions"], f'{real["many"]} 个预期返回多个位置的组合')]
    cards = "".join(f'<div><span>{t}</span><b>{v}</b><small>{d}</small></div>' for t, v, d in stats)
    indicators = []
    breadth_values = [breadth(data, s) for s in ("real", "fixture")]
    for j, text in enumerate(("有原始查询", "有空结果预期", "有非空预期", "有多目标预期", "同一操作有正例和负例")):
        lanes = ""
        for z, title in enumerate(("真实", "夹具")):
            count = breadth_values[z][j]
            lanes += (f'<div class="lane"><span>{title}</span><div><i class="c{z}" style="width:{100*count/length:.2f}%">'
                      f'</i></div><b>{count}/{length}</b></div>')
        indicators.append(f'<div class="measure"><strong>{text}</strong>{lanes}</div>')
    labels = ["语言", "输入", "文件", "位置", "组合", "操作", "正", "空", "单", "多", "精确组合"]
    real_table = table([labels[0], "公开仓库", *labels[1:]],
                       [[names[k], ", ".join(repos[k]), *row_columns(p["real"])] for k, p in profiles], anchors=True)
    contrast_grid = table(["语言", "跨文件组合", "跨文件位置", "新增使用", "注释", "未激活", "声明自身", "空引用"],
                          [[names[k], *contrast_columns(p["real"])] for k, p in profiles]
                          + [["合计", *contrast_columns(real)]], anchors=False)
    misses = discrepancy_rows(data, zh=True)
    mismatch_grid = (table(["语言", "项目", "查询位置", "操作", "阶段", "结果", "缺失位置", "额外位置", "配置"], misses, classes="misses")
                     if misses else "<p>本次归档没有记录不匹配的回复。</p>")
    negatives = table(["语言", "空预期位置", "注释位置", "注释组合", "未激活位置", "使用位置", "声明位置", "空引用已核验", "未分类"],
                      [[names[k], *negative_columns(p["real"])] for k, p in profiles]
                      + [["合计", *negative_columns(real)]])
    fixture_table = table(labels, [[names[k], *row_columns(p["fixture"])] for k, p in profiles], anchors=True)
    common_table = table(["语言", "真·定义单", "真·声明单", "夹·定义单", "夹·声明单", "夹·引用多", "已观察", "全通过项", "最少位置"],
                         [[names[k], *p["core"], ratio(p["coreCells"], 5), ratio(p["corePassed"], p["coreCells"]), p["coreFloor"]]
                          for k, p in profiles], anchors=True)
    def replay_row(s):
        return [s["sourceRepeats"], *(ratio(*s["stages"][k]) for k in ("source", "first", "absent", "restored"))]
    repeats = table(["语言", "真实重复", "原始", "独立首查", "改坏", "撤回", "夹具重复", "原始", "独立首查", "改坏", "撤回"],
                    [[names[k], *replay_row(p["real"]), *replay_row(p["fixture"])] for k, p in profiles], anchors=True)
    summaries = table(["样本", *labels[1:], "全部回复"], [
        [label, *row_columns(totals[key]), physical(totals[key])]
        for key, label in (("real", "真实工程"), ("fixture", "语言夹具"), ("build", "构建与脚本"))])
    builds = table(["独立夹具", *labels[1:]], [
        [BUILD_NAMES[k], *row_columns(data["build"][k])] for k in BUILD_NAMES])
    by_pos = table(["语言", "真·正", "真·空", "真·多", "真·正空", "夹·正", "夹·空", "夹·多", "夹·正空"], [
        [names[k], *(p[s][attr] for s in ("real", "fixture") for attr in
                     ("positivePositions", "zeroPositions", "manyPositions", "mixedPositions"))] for k, p in profiles],
        anchors=True)
    aux = data["auxiliary"]
    editor_list = [names[k] for k, _ in profiles if k in aux["editors"]]
    stores = aux.get("lifecycleSQLite", {})
    runs, requests, empty = lifecycle_counts(aux)
    defaults = ("One LSP 0.29.0 在客户端省略语言列表时默认启用 27 门语言。显式列表会限制启用范围，空列表也会生效。"
                if data["server"]["version"] == "0.29.0" else "")
    editors = table(["语言", "循环通过", "不同编辑通过", "按需生命周期请求", "预载生命周期请求", "每轮 SQLite 记录"],
                    [[names[k], *(ratio(*aux["editors"][k][s][:2]) if k in aux["editors"] else "—"
                                  for s in ("cycle", "distinct")),
                      *(aux["lifecycle"][k][m][0] if k in aux["lifecycle"] else "—"
                        for m in ("onDemand", "preload")),
                      stores[k]["onDemand"] if k in stores else "—"] for k, _ in profiles])
    # The local viewer embeds only validated, project-relative positions and results.
    view = {}
    for key, p in profiles:
        cases = [[r["scope"] == "real", r["project"], r["site"], r["method"], r["expected"], r["exact"], r["kind"]]
                 for r in data["cases"] if r["language"] == key and r["expected"] is not None]
        view[names[key]] = {"real": p["real"]["byMethod"], "fixture": p["fixture"]["byMethod"],
                            "realExact": p["real"]["exactByMethod"], "fixtureExact": p["fixture"]["exactByMethod"],
                            "cases": cases}
    payload = json.dumps(view, ensure_ascii=False, separators=(",", ":"), sort_keys=True).replace("<", "\\u003c")
    opts = "".join(f'<option>{escape(names[k])}</option>' for k, _ in profiles)
    extra = ("没有补充数据。" if not data["additionalSha256"] else
             f'另导入 {len(data["additionalSha256"])} 份补充记录。已复算所给回复，采集过程需另行审计。')
    if data["contrastRequests"]:
        extra += (f'其中 {data["contrastRequests"]} 条对照请求另按源码中的独立清单逐项比对，'
                  '核对两种索引模式、目标集合、请求漏项和重复项。')
    path_label = "附件中的 evidence 目录" if data["evidenceFormat"] == "navigation-depth-v1" else "<code>bench/results/language-wave</code>"
    return f"""<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="color-scheme" content="light"><title>One LSP · 27 种语言的导航证据</title><style>{CSS}</style></head>
<body><header><div class="wrap"><div class="top">ONE LSP {escape(data["server"]["version"])} <span>导航评测 · 本地报告</span></div>
<h1>27 种语言的导航覆盖与正确率</h1>
<p>一处光标可以触发多种操作。重复查询、临时改名和撤回用于检查稳定性，分别计数。</p>
<div class="cards">{cards}</div></div></header>
<nav><div class="wrap"><a href="#breadth">广度</a><a href="#core">共同深度</a><a href="#real">真实工程</a>
<a href="#contrast">跨文件</a><a href="#misses">失配</a><a href="#negative">空结果</a><a href="#fixtures">合成夹具</a><a href="#details">逐项查看</a><a href="#repeat">稳定性</a><a href="#editor">编辑检查</a><a href="#rules">核验口径</a></div></nav>
<main class="wrap">
<section id="breadth"><h2>不同预期覆盖了多少种语言</h2>
<p>每条横线的分母均为 {length} 种语言。计入条件为原始样本中至少出现一次所列预期，颜色长度表示有记录的语言数量。</p>
<div class="measures">{"".join(indicators)}</div>
{summaries}
<p class="note">真实工程共有 {real["positions"]} 个原始位置，其中包含空结果预期的位置有 {real["zeroPositions"]} 个。
临时改坏名称后另有 {real["stages"]["absent"][1]} 条请求。把这些重复请求当作新负例会夸大覆盖面。</p>
<p>“输入”分别指独立仓库或夹具工作区。“文件”指发起请求的文件，也包括从声明发起的查询。“位置”由工作区、相对路径、行和 UTF-16 列确定。“组合”是独立位置与操作的配对。“操作”是实际查询过的操作种数。</p>
<p>空、单、多三列按预期目标数划分组合，三列相加等于组合数。正例含单目标和多目标。多个引用点或多个实现体不一定代表符号歧义。</p></section>
<section id="core"><h2>同一组五项证据，分别测了多少个位置</h2>
<p>最初一轮中，所有语言均有下表五种实测记录。固定这五项后，可查看每项的独立位置数和最薄一项的样本量。“真”代表真实工程，“夹”代表合成夹具。“全通过项”的分母为已观察项，只有该项下所有组合精确命中才通过。相同位置可同时测定义和声明。五项均出现也可能只涉及一个真实位置，无法推断功能完整性。</p>
{common_table}</section>
<section id="real"><h2>真实工程</h2><p>每个仓库固定一个源码版本。点击语言名称能查看该语言的操作分布和具体位置。空预期来自未修改的源码位置，包括注释、声明和条件未生效的分支。</p>{real_table}</section>
<section id="contrast"><h2>跨文件跳转与对照检查</h2>
<p>真实工程的跨文件组合精确率为 <strong>{score(real["crossFile"])}</strong>。此处要求预期目标中至少一个在其他文件。一个位置的全部跨文件操作都通过时，该位置才通过。新增使用点属于跨文件样本。注释、未激活分支、声明自身和空引用单列，不抬高跨文件得分。空引用列只统计该操作，联合核验结果见下方空结果表。</p>{primary_setting(data, zh=True)}{contrast_grid}</section>
{condition_section(data, zh=True)}<section id="misses"><h2>逐项查看失配</h2><p>行和 UTF-16 列从 1 起算。相同差异按配置合并显示，完整记录保留重复次数。即使“缺失位置”和“额外位置”均为空，错误或不支持也不能算精确。</p>{mismatch_grid}</section>
<section id="negative"><h2>空结果出现在什么位置</h2>
<p>有空预期的原始位置中，{real["byPositionKind"]["comment"]["zeroPositions"]} 个位于注释，{real["byPositionKind"]["inactive"]["zeroPositions"]} 个处在当前构建选项未激活的分支，另有 {real["byPositionKind"]["unused"]["zeroPositions"]} 个声明位置，其中 {real["verifiedUnusedPositions"]} 个通过定义与空引用联合核验。注释检查识别无关文本的能力，不能证明对代码中未绑定名称的处理。使用位置、声明位置来自追加记录的标记，缺少标记时归入未分类。</p>
<p>“空引用已核验”要求查询引用时排除声明、返回集合严格为空，并且在每个对应配置中从同一位置查询定义都精确指回该声明。只核实工作区内显式引用。测试发现、信号注册、动态拼接名称、外部代码和运行时分派仍可使用这些声明。除“注释组合”按操作统计外，表内均为原始位置数。</p>{negatives}</section>
<section id="fixtures"><h2>受控语言夹具</h2><p>混合 Java 与 Kotlin 夹具按光标所在文件归类。该工作区分别计入两个语言行，整体只算一次。构建脚本另列。</p>
{fixture_table}
<details><summary>展开构建与脚本夹具</summary>{builds}</details>
<details><summary>展开按位置统计的正例、空结果与多目标</summary><p>“正空”表示同一位置在不同操作下既有正例也有预期空结果。“多”属于“正”。这些列相互重叠。</p>{by_pos}</details></section>
<section id="details"><h2>按语言查看原始查询</h2>
<label>选择语言 <select id="language">{opts}</select></label>
<p>依次显示预期返回零个、一个、多个目标的组合数。破折号表示本组没有这项操作的实测记录。缺少记录无法判定支持程度，也不要求所有语言都产生多目标结果。</p>
<div id="mix"></div>
<details><summary>展开具体位置和预期目标</summary><p>下表行、列均从 1 开始计，列按 UTF-16 计算。目标为空仅表示预期集合为空。</p><div id="sites"></div></details>
<noscript>当前浏览器已禁用脚本，逐项筛选不可用。上方汇总和下方稳定性表可直接阅读。</noscript></section>
<section id="repeat"><h2>重复查询与编辑稳定性</h2>
<p>表中分数为精确回复数除以实际请求数，合并已记录的配置。重复列是原始请求中超出首条的数量，已包含在原始列内。独立首查、改坏和撤回分开统计。C 的一条实现查询只在改坏后发出，未增添原始操作。</p>{repeats}
</section><section id="editor"><h2>编辑检查与生命周期</h2><p>{len(editor_list)} 种语言各使用一个编辑夹具。每种调度执行 120 次编辑，检查相同的 25 项行为。两轮共记录 {len(editor_list)*50} 个检查结果，存在重复。新十门的诊断只测语法错误。已复核记录的通过标记和采样数据，标记本身无法还原完整的协议交互。</p>
<p>生命周期覆盖 {len(aux["lifecycle"])}/{length} 门语言，合计 {runs}/{length * 2} 个语言与索引模式组合。采集时逐一核对 {requests:,} 次定义和引用请求的完整范围，其中 {empty:,} 次预期为空。每个组合预热两轮，再观测 24 轮编辑，核对 10 处缓存计数和三个进程的正常退出。离线归档保留统计与采样，不含每次生命周期请求的完整回复。</p>
<p>进程退出后的 SQLite 检查覆盖 {len(stores)}/{length} 门语言，要求快速检查通过，每种索引模式下各有四条键唯一且内容非空的记录。破折号表示缺少该项证据。编辑和生命周期检查单独计数，短期采样无法排除长期内存增长。</p>{editors}</section>
<section id="rules"><h2>正确性标准与证据范围</h2>
<ul><li>原始位置与操作组合的每次实测都须精确命中，才算通过。预期与实际的目标文件及起始位置集合必须相等，不要求目标顺序。错误、缺失、额外、重复、越界到外部及格式不合法均不通过。只核对起点，没有核对终点。</li>
<li>真实工程原始回放在按需、预载两种索引模式下轮换首个操作，执行原始、改坏、撤回三个阶段。补充对照只查询原始位置，每种索引模式下各操作查询一次。夹具覆盖工作区、覆盖层快照、固定快照与两种模式的六个组合，另做独立进程首查。</li>
<li>原始用例来自源码树中的 <code>bench/navigation</code>，结果来自{path_label}。已校验归档摘要及每个既定查询。{extra}</li>
<li>{defaults}导航测试显式指定语言。默认激活、未采样位置的正确率、语言规范覆盖与编辑器启动体验均未在这项导航测试中验证。</li></ul>
<div class="identity">One LSP {escape(data['server']['version'])}<br>测试源码 <code>{data['server']['revision']}</code><br>程序 SHA-256 <code>{data['server']['sha256']}</code></div></section>
</main><script id="rows" type="application/json">{payload}</script><script>{JS}</script></body></html>
"""

CSS = """
:root{font-family:"PingFang SC","Microsoft YaHei","Noto Sans CJK SC",Arial,sans-serif;color:#183047;background:#f1f5f7;font-size:16px}
*{box-sizing:border-box}body{margin:0}body,.cards,td{font-variant-numeric:tabular-nums}.wrap{max-width:1232px;margin:auto;padding-inline:28px}
header{background:#0c2840;color:#fbfdfd;padding:35px 0 33px;border-top:4px solid #41c4b2}.top{letter-spacing:.14em;font-size:.82rem;color:#94ead8;font-weight:700}
.top span{padding-left:18px;letter-spacing:.04em;color:#b6cbd9}
h1{text-wrap:balance;font-size:clamp(1.65rem,3vw,2.4rem);margin:19px 0 8px;line-height:1.4}h2{font-size:1.38rem;letter-spacing:.015em;margin:0 0 11px;color:#15334b}
p,li{line-height:1.8;color:#44596b;margin:9px 0 13px}header p{color:#d1e2ec}
.cards{display:grid;grid-template-columns:repeat(4,1fr);gap:16px;margin-top:27px}.cards div{border-left:1px solid #4b7084;padding:0 15px}
.cards span,.cards small{display:block;color:#bfd5df;font-size:.85rem}.cards b{font-size:2.2rem;font-weight:600;display:block;margin:3px 0 6px}
nav{background:white;border-bottom:1px solid #d9e4ea;position:sticky;top:0;z-index:3}
nav div{display:flex;align-items:center;gap:25px;overflow:auto;white-space:nowrap}a{color:#006c72;text-decoration-thickness:1px;text-underline-offset:3px}nav a{font-size:.92rem;padding:16px 0;text-decoration:none;color:#30516c;font-weight:600}
nav a:hover,a:hover{color:#015ca0;text-decoration:underline}.measure{padding:14px;border-radius:8px;background:#f5f8fa}.measure strong{font-size:.86rem}
.measures{display:grid;grid-template-columns:repeat(auto-fit,minmax(175px,1fr));gap:8px;margin:20px 0}.lane{display:flex;align-items:center;gap:6px;margin-top:10px;font-size:.79rem}
.lane div{height:7px;flex:1;background:#e1e9ee;border-radius:6px}.lane i{display:block;height:100%;border-radius:6px}.lane b{min-width:41px;text-align:right}.c0{background:#087e80}.c1{background:#4266ac}
main{padding-bottom:42px}section{scroll-margin-top:72px;background:white;padding:25px 27px;border:1px solid #e0e7ed;border-radius:12px;margin-top:20px}
.table{overflow:auto;margin-top:16px;border:1px solid #dfe7ed;border-radius:7px;max-height:70vh}
table{width:100%;border-collapse:separate;border-spacing:0;font-size:.89rem;white-space:nowrap}
td,th{padding:10px 12px;border-bottom:1px solid #e6edf0;text-align:right}th:first-child,td:first-child{text-align:left}
th{font-weight:600}thead th{position:sticky;top:0;z-index:2;background:#ecf2f7;color:#354e64;font-size:.8rem}
tbody tr{background:#fff}tbody tr:nth-child(even){background:#f8fafc}tbody tr:hover{background:#edf9f7}tbody th{position:sticky;left:0;background:inherit;z-index:1}
thead th:first-child{left:0;z-index:3}tr:last-child td,tr:last-child th{border-bottom:0}
details{padding-top:17px}summary{cursor:pointer;color:#006c72;font-weight:600}.note{border-left:3px solid #edb54b;padding:11px 15px;background:#fff8eb;color:#734516;margin:18px 0}
select{font:inherit;padding:6px 15px;background:white;color:#143144;border:1px solid #9cb1bf;border-radius:5px}label{font-weight:600}
.misses td{text-align:left;white-space:normal;min-width:75px}.misses td:nth-child(3),.misses td:nth-child(7),.misses td:nth-child(8){min-width:174px;overflow-wrap:anywhere}#sites td{text-align:left;white-space:pre-wrap;overflow-wrap:anywhere;min-width:70px}#sites td:nth-child(3),#sites td:nth-child(5){min-width:210px}
ul{padding-left:1.4rem}code,.identity{font-size:.88rem;overflow-wrap:anywhere}.identity{padding:14px 17px;background:#f5f8fa;border-radius:8px;color:#385369;line-height:1.8}
@media(max-width:700px){.wrap{padding-inline:12px}.cards{grid-template-columns:repeat(2,1fr);gap:15px}.cards div{padding-left:10px}section{padding:17px 13px}td,th{padding:9px}.measures{grid-template-columns:1fr 1fr}.measure{padding:10px}.lane{gap:3px}.lane b{min-width:34px}nav div{gap:16px}p,li{font-size:.94rem}}
@media print{nav,.inspect+span{display:none}section{break-inside:auto;border:0;padding:8px}.table{max-height:none;overflow:visible}th,td{font-size:8pt;padding:4px}thead th,tbody th{position:static}tr{break-inside:avoid}.cards small{color:inherit}header{background:#fff;color:#102738}header p,.cards span,.top{color:#315067}}
"""

JS = r"""
"use strict";
const payload = JSON.parse(document.getElementById("rows").textContent);
const select = document.getElementById("language");
const origins = {comment:"注释",use:"代码使用",inactive:"未激活分支",unused:"声明",unspecified:"真实"};
const labels = {definition:"定义",declaration:"声明",typeDefinition:"类型定义",implementation:"实现",references:"引用"};
function renderTable(id, headers, rows) {
  const outer=document.createElement("div");
  outer.className="table";
  outer.tabIndex=0;
  const tab=document.createElement("table");
  const append=(part, values, heading) => {
    const tr=part.insertRow();
    values.forEach((v,j) => {
      const cell=document.createElement(heading || j===0 ? "th" : "td");
      cell.textContent=String(v);
      if (cell.tagName==="TH") cell.scope=heading?"col":"row";
      tr.appendChild(cell);
    });
  };
  append(tab.createTHead(),headers,true);
  const body=tab.createTBody();
  rows.forEach(row=>append(body,row,false));
  outer.appendChild(tab);
  document.getElementById(id).replaceChildren(outer);
}
function point([path,line,column]) {return path+" · "+(line+1)+", "+(column+1);}
function redraw() {
  const selected=payload[select.value];
  const show=v=>v.some(Boolean)?v:["—","—","—"];
  const total=v=>v.reduce((a,b)=>a+b,0);
  const rate=(scope,op)=>total(selected[scope][op])?total(selected[scope+"Exact"][op])+"/"+total(selected[scope][op]):"—";
  renderTable("mix",["操作","真实空","真实单","真实多","真实精确","夹具空","夹具单","夹具多","夹具精确"],
              Object.entries(labels).map(([op,label])=>[label,...show(selected.real[op]),rate("real",op),
                                                         ...show(selected.fixture[op]),rate("fixture",op)]));
  const arranged=Array.from(selected.cases).sort((a,b)=>Number(b[0])-Number(a[0]));
  renderTable("sites",["来源","工作区","查询位置","操作","预期目标","全部原始回复"],
              arranged.map(([real,project,site,op,expected,exact,kind])=>
                [real?origins[kind]:"夹具",project,point(site),labels[op],expected.map(point).join("\n")||"空集合",exact?"精确":"有失败"]));
}
document.querySelectorAll(".inspect").forEach(el=>el.addEventListener("click",()=>{select.value=el.textContent;redraw();}));
select.addEventListener("change",redraw);
redraw();
"""
