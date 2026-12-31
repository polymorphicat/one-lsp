"""Produce an offline report, optionally retaining the older feature matrix."""
import argparse
import base64
from html import escape
import json
from pathlib import Path

from edit_results import PROJECTS, cases, read_runs, samples, strict_one, summary

HERE = Path(__file__).resolve().parent
LABELS = {
    "go": ("Go", "gopls"), "typescript": ("TypeScript", "typescript-language-server"),
    "javascript": ("JavaScript", "typescript-language-server"),
    "rust": ("Rust", "rust-analyzer"), "python": ("Python", "Pyright"),
    "c": ("C", "clangd"), "cpp": ("C++", "clangd"), "csharp": ("C#", "OmniSharp"),
    "java": ("Java", "Eclipse JDT LS"), "kotlin": ("Kotlin", "fwcd Kotlin LS"),
    "scala": ("Scala", "Scala 3 / Dotty"), "php": ("PHP", "Intelephense"),
    "shellscript": ("Shell", "bash-language-server + shfmt"),
}
EXTRA = {"ruff": "Ruff", "metals": "Metals + Scalafmt"}
METRICS = {
    "first": "启动至首个正确补全", "change": "修改后补全", "warm": "重复补全",
    "formatMs": "整文件格式化", "peak": "进程树峰值 RSS", "init": "初始化",
}


def table(headers, rows):
    head = "".join(f"<th scope='col'>{x}</th>" for x in headers)
    body = "".join("<tr>" + "".join(f"<td>{x}</td>" for x in row) + "</tr>" for row in rows)
    return f'<div class="scroll"><table><thead><tr>{head}</tr></thead><tbody>{body}</tbody></table></div>'


def number(value):
    if value is None:
        return "—"
    return f"{value:,.2f}".rstrip("0").rstrip(".")


def metric(item, key, quantile="p50"):
    return number(item[key] if key == "peak" else item[key][quantile])


def paired(s, key):
    ref = s["formatSide"] if key == "formatMs" else "native"
    if not s.get(ref):
        return "—"
    pairs = (metric(s["one"], key), metric(s[ref], key))
    return " / ".join(pairs) if "—" not in pairs else "—"


def link(project, test):
    url = f'https://github.com/{project["repo"]}/blob/{project["revision"]}/{test["file"]}#L{test["line"]}'
    return f'<a href="{escape(url)}">{escape(Path(test["file"]).name)} · {test["line"]}</a>'


def rank(observations):
    out = []
    for x in observations:
        if not x["hit"]:
            missing = " ".join(x["missing"])
            wrong = " ".join(x["wrong"])
            out.append(escape((f"缺 {missing} " if missing else "") + (f"误报 {wrong}" if wrong else "")))
        elif not x["stable"]:
            out.append("不稳定")
        else:
            out.append(f'第 {x["rank"]} 位' + ("" if x["firstHit"] else "（重试）"))
    return out[0] if len(set(out)) == 1 else " · ".join(out)


def prefix_summary(group):
    names = [series["target"] for series in group["one"][0].get("typing", [])]
    if not names:
        return ""
    rows = []
    for target in names:
        cells = []
        for side in ("one", "native"):
            series = [chain for r in group[side] for chain in r["typing"] if chain["target"] == target]
            steps = [step for chain in series for step in chain["steps"]]
            elapsed = samples(step["ms"] for step in steps if step["length"] > 1 and step["hit"])
            cells.extend([f'{sum(step["hit"] for step in steps)} / {len(steps)}',
                          f'{number(elapsed["p50"])} / {number(elapsed["p95"])}'])
        rows.append([escape(target), *cells])
    return """<h3>逐字输入</h3><p>从第一个字母开始逐个发送修改。命中率覆盖全部字母，耗时只统计从第二个字母起的正确结果。</p>""" + table(
        ["目标", "当前命中", "中位 / P95 ms", "参照命中", "中位 / P95 ms"], rows)


def detail(lang, spec, group, s):
    label, native = LABELS[lang]
    ref = s["formatSide"]
    project = PROJECTS[lang]
    data = {side: cases(rows, spec) for side, rows in group.items()}
    times = []
    for key, title in METRICS.items():
        side = ref if key == "formatMs" else "native"
        def cell(item):
            if key == "peak":
                return number(item[key])
            obs = item[key]
            if not obs["count"]:
                return "—"
            return f'{number(obs["p50"])} / {number(obs["p95"])} <small>（{obs["count"]} 次）</small>'
        times.append((title, cell(s["one"]), cell(s[side]) if side in s else "—"))
    comp = []
    for test in spec["completion"]:
        probe = test["name"]
        ranks = [rank(data[side][0][probe]) for side in ("baseline", "one", "native")]
        comp.append((link(project, test), f'<code>{escape(test["to"])}</code>', escape(test["want"]), *ranks))
    fmt = []
    for test in spec["format"]:
        results = []
        for side in ("baseline", "one", ref):
            answers = data[side][1].get(test["name"], []) if side in data else []
            results.append(("通过" if all(r["hit"] for r in answers) else "未通过") if answers else "—")
        fmt.append((link(project, test), escape(test["name"]), *results))
    controls = []
    for side in ("one", ref):
        if side not in group:
            continue
        formatted = [file for row in group[side] for file in row["format"]]
        def count(field):
            return f'{sum(f[field] for f in formatted)}/{len(formatted)}'
        controls.append(("One LSP" if side == "one" else EXTRA.get(side, native),
                         count("converged"), count("idempotent"), count("sameTokens"),
                         count("bomChanged"), count("cleanChanged"), metric(s[side], "allFormatMs")))
    label2 = EXTRA.get(ref, native)
    extra = ""
    if ref in EXTRA and ref in s:
        extra = (f'{native} 未提供整文件格式化。单独启动 {label2}，'
                 f'其进程树峰值为 {number(s[ref]["peak"])} MiB，未计入 {native}。')
    def first_ms(side):
        return " · ".join(number(r["firstResponseMs"]) for r in group[side])

    counts = sorted({(r["index"]["loaded"], r["index"]["discovered"]) for r in group["one"]})
    loaded = "、".join(f"{n} / {total}" for n, total in counts)
    return f"""<details id="edit-{lang}" class="edit-detail"><summary>{label}　{escape(project["repo"])}　·　{native}</summary>
    <p>修订 <code>{project["revision"][:12]}</code>。峰值进程数为 {s["one"]["processes"]} / {s["native"]["processes"]}。
    One LSP 本轮加载文件 / 发现文件为 {loaded}。各轮首响应为 {first_ms("one")} ms / {first_ms("native")} ms，可能还未命中。{extra}</p>
    {table(["阶段", "One LSP　中位 / P95", "参照　中位 / P95"], times)}
    <h3>补全与候选排序</h3><p>§ 表示光标。排名优先使用服务的 sortText，缺少时使用 label，未模拟编辑器的二次排序。</p>
    {table(["上游行号", "未保存的修改", "目标", "旧版", "当前", "参照"], comp)}
    {prefix_summary(group)}
    <h3>格式化与整文件保护</h3>
    {table(["上游行号", "空白修改", "旧版", "当前", label2], fmt)}
    {table(["服务", "整文件收敛", "幂等", "非空白相同", "BOM 改动", "原文件也改动", "全部请求中位 ms"], controls)}
    <p>整文件收敛表示格式化原文和扰动版本得到完全相同的文本。幂等表示再次格式化结果不变。原文件改动也可能来自代码风格差异。</p>
    <details><summary>完整输入与候选断言</summary><pre>{escape(json.dumps(spec, indent=2, ensure_ascii=False))}</pre></details>
    <a href="#edits">回到性能对照</a></details>"""


def history():
    # Reuse only the two previously published real-project tables, preserving
    # the original distinction between matching and mismatched reference sets.
    md = (HERE / "../../docs/language-performance.md").read_text()
    parts = []
    for block in md.split("\n\n"):
        if block.startswith("| 语言和项目 | 启动至首跳"):
            rows = [[escape(x.strip()) for x in line.strip("|").split("|")] for line in block.splitlines()]
            parts.append(table(rows[0], rows[2:]))
    if len(parts) != 2:
        raise ValueError("expected the two historical navigation tables")
    return f"""<details id="navigation-history"><summary>历史导航性能　·　首次跳转、引用和重复反查</summary>
    <p>来自此前的独立导航实验，样本、版本和计时范围均与本轮编辑测试不同。每格为 One LSP / 参照服务。</p>
    <h3>引用位置逐条相同</h3>{parts[0]}<h3>返回范围不同或缺少对照</h3>
    <p>下列测试的返回集合不一致，无法据此判断完成同一工作量的快慢。</p>{parts[1]}</details>"""


def rss_history(points):
    peak = max(sample["rss"] for sample in points)
    last = points[-1]["iteration"]
    coords = " ".join(f'{2 + 124*p["iteration"]/last:.1f},{34 - 31*p["rss"]/max(1,peak):.1f}' for p in points)
    label = "，".join(f'{p["rss"]/2**20:.1f}' for p in points)
    return (f'<svg role="img" aria-label="RSS MiB {label}" width="128" height="36" viewBox="0 0 128 36">'
            f'<title>{label} MiB</title><path d="M2 34H126" stroke="#b0c5ca"/>'
            f'<polyline points="{coords}" fill="none" stroke="#087660" stroke-width="2"/></svg>')


def stress_table(raw, groups, extended=False):
    if not raw:
        return ""
    entries = {}
    length = None
    for line in raw.read_text().splitlines():
        row = json.loads(line)
        lang = row["language"]
        samples = row["samples"]
        spec = json.loads((HERE / "edit_cases" / (lang + ".json")).read_text())
        source = groups[lang]["one"][0]
        if (lang in entries or row["side"] != "one" or not strict_one(row, spec)
                or row["revision"] != source["revision"] or row["sources"] != source["sources"]
                or row.get("serverVersion") != source.get("serverVersion")
                or not samples or samples[-1]["iteration"] < 8 or samples[-1]["iteration"] % 4
                or [x["iteration"] for x in samples] != [1, *range(4, samples[-1]["iteration"] + 1, 4)]
                or len({(x["files"], x["index"]) for x in samples}) != 1):
            raise ValueError("incomplete stress run for " + lang)
        first, last = samples[0], samples[-1]
        if length is not None and last["iteration"] != length:
            raise ValueError("different iteration counts")
        length = last["iteration"]
        def pair(key):
            return f'{first[key] / 2**20:.1f} → {last[key] / 2**20:.1f}'
        entries[lang] = (LABELS[lang][0], first["files"], f'{first["index"]/2**20:.2f}', pair("rss"),
                         rss_history(samples), pair("live"), last["cycles"] - first["cycles"])
    if not entries or (not extended and set(entries) != set(LABELS)):
        raise ValueError("missing stress samples")
    raw64 = base64.b64encode(raw.read_bytes()).decode()
    name = "edit-memory-extended" if extended else "edit-memory"
    title = "加长复测" if extended else "内存复测"
    return f"""<details id="{name}"><summary>{title}　·　{len(entries)} 种语言，各 {length} 轮修改与还原</summary>
    <p>独立启动 One LSP，每次更改未保存内容、检查智能补全，随后扰动格式化位置并还原文件。比较首轮与末轮，单位为 MiB。每四轮另采一次样，所有采样中恢复相同内容后的文件数量和索引估算大小都相同。折线纵轴从零到该行最高采样值，悬停可读数。</p>
    {table(["语言", "加载文件", "索引估算", "首末 RSS", "各轮 RSS", "最近一次 GC 后 Go 活跃堆", "期间 GC 次数"], [entries[k] for k in LABELS if k in entries])}
    <p>索引估算不含所有堆、编译器及原生分配。RSS 包含分配器保留页，Go 活跃堆读数随 GC 时机变化。短期稳定不能排除长期泄漏。<a href="data:application/x-ndjson;base64,{raw64}" download="{name}.jsonl">下载各轮记录</a></p></details>"""


def release_label(groups, side):
    # Archived measurements predate serverVersion. Keep their labels neutral.
    versions = {row.get("serverVersion") for group in groups.values() for row in group[side]}
    if versions == {None}:
        return ""
    if len(versions) != 1 or None in versions:
        raise ValueError(f"inconsistent One LSP versions for {side}")
    return " " + escape(versions.pop())


def render(raw, rounds, previous=None, stress=None, extended=None):
    groups = read_runs(raw, rounds)
    repeats = {len(test["warmMs"]) for group in groups.values() for side, rows in group.items()
               if side != "baseline" for row in rows for test in row["completion"] + row["format"]}
    if len(repeats) != 1 or 0 in repeats:
        raise ValueError("missing or inconsistent repeat counts")
    perf, quality, details, chart = [], [], [], []
    totals = {side: [0, 0] for side in ("baseline", "one", "native", "count")}
    for lang, (label, _) in LABELS.items():
        spec = json.loads((HERE / "edit_cases" / (lang + ".json")).read_text())
        group = groups[lang]
        s = summary(lang, group, spec)
        title = f'<a href="#edit-{lang}">{label}</a>'
        perf.append([title, *[paired(s, key) for key in ("first", "change", "warm", "formatMs", "peak")]])
        chart.append([lang, label, s])
        row = [title]
        for i, kind in enumerate(("completion", "format")):
            count = len(spec[kind])
            totals["count"][i] += count
            scores = []
            for side in ("baseline", "one", "native"):
                ref = s["formatSide"] if i and side == "native" else side
                if ref not in s:
                    scores.append("—")
                    continue
                total = s[ref][kind]
                scores.append(str(total))
                totals[side][i] += total
            row += [" → ".join(scores[:2]) + f" / {count}", scores[2] + f" / {count}"]
        row.append(f'{s["one"]["top"]} / {s["native"]["top"]}')
        quality.append(row)
        details.append(detail(lang, spec, group, s))
    raw64 = base64.b64encode(raw.read_bytes()).decode()
    template = (HERE / "edit_report.html").read_text()
    replacements = {
        "CURRENT_VERSION": release_label(groups, "one"),
        "BASE_VERSION": release_label(groups, "baseline"),
        "ROUNDS": str(rounds), "DATA": json.dumps(chart, ensure_ascii=False).replace("<", "\\u003c"),
        "REPEAT": str(repeats.pop()), "RAW": raw64,
        "MEMORY": stress_table(stress, groups) + stress_table(extended, groups, extended=True),
        "MEMLINK": ('<a href="#edit-memory">内存复测</a>　' if stress else "")
                   + ('<a href="#edit-memory-extended">加长复测</a>　' if extended else ""),
        "HISTORY": history(), "DETAILS": "".join(details),
        "PERF": table(["语言", "启动至命中", "修改后补全", "重复补全", "格式化", "峰值 MiB"], perf),
        "QUALITY": table(["语言", "补全　旧 → 新", "参照", "格式　旧 → 新", "参照", "补全首位　新 / 参照"], quality),
    }
    for side, pair in totals.items():
        replacements[side.upper() + "C"] = str(pair[0])
        replacements[side.upper() + "F"] = str(pair[1])
    for key, value in replacements.items():
        template = template.replace("{{" + key + "}}", value)
    if not previous:
        return '<!doctype html><html lang="zh-CN"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>One LSP · 真实工程性能</title><main>' + template + "</main></html>"
    html = previous.read_text()
    if '<section id="summary">' not in html or 'id="edits"' in html:
        raise ValueError("expected a standalone feature report")
    html = html.replace('<header><nav>', '<header><nav><a href="#edits">编辑性能</a><a href="#navigation-history">导航性能</a>')
    html = html.replace("One LSP 0.24 · 13 种语言功能对比", "One LSP · 功能、性能与内存对比")
    return html.replace("<main>", "<main>" + template, 1)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("results", type=Path)
    parser.add_argument("out", type=Path)
    parser.add_argument("--rounds", default=3, type=int)
    parser.add_argument("--previous", type=Path)
    parser.add_argument("--stress", type=Path)
    parser.add_argument("--extended", type=Path, help="optional longer memory run for selected languages")
    args = parser.parse_args()
    text = render(args.results, args.rounds, args.previous, args.stress, args.extended)
    with args.out.open("x") as file:
        file.write(text)


if __name__ == "__main__":
    main()
