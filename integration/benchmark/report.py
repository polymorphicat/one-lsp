"""Summarize paired JSONL trials. Missing results must never become zero latency."""

import argparse
import json
from collections import defaultdict
from pathlib import Path
from statistics import median

names = dict(
    go="Go",
    rust="Rust",
    typescript="TypeScript",
    javascript="JavaScript",
    python="Python",
    c="C",
    cpp="C++",
    csharp="C#",
    java="Java",
    kotlin="Kotlin",
    scala="Scala",
    php="PHP",
    shellscript="Shell",
)
probes = ["hover", "signatureHelp", "documentHighlight", "selectionRange", "documentSymbol"]


def summarize(rows):
    groups = defaultdict(dict)
    trials = set()
    for row in rows:
        key = row["language"], row["side"]
        if row["trial"] in groups[key]:
            raise ValueError(f"Duplicate {key} trial {row['trial']}")
        groups[key][row["trial"]] = row
        trials.add(row["trial"])
    if not trials:
        raise ValueError("No trials")
    n = len(trials)

    def pair(lang, key):
        if lang == "shellscript" and key == "signatureHelp":
            return "不适用"

        def value(side):
            records = groups[lang, side].values()
            if key in probes:
                hits = sum(r.get("probes", {}).get(key, False) for r in records)
                return str(hits)
            values = [r[key] for r in records if key in r]
            if not values:
                return "—"
            v = median(values)
            suffix = "" if len(values) == n else f" ({len(values)}/{n})"
            if key == "maxProcesses":
                return str(max(values)) + suffix
            return (f"{v:.1f}" if key.endswith("MiB") else f"{v:.2f}") + suffix

        return " / ".join(value(side) for side in ["one", "native"])

    def table(headers, keys):
        yield "| 语言 | " + " | ".join(headers) + " |"
        yield "| --- |" + " ---: |" * len(keys)
        for lang, name in names.items():
            if (lang, "one") in groups or (lang, "native") in groups:
                yield f"| {name} | " + " | ".join(pair(lang, key) for key in keys) + " |"
        yield ""

    yield f"每格按 One LSP / 原生服务排列。共 {n} 轮。耗时和内存取中位数，进程数取最大值。破折号表示没有命中。只有部分轮次命中时，在数值后列出命中轮数。"
    yield ""
    yield "### 导航与内存"
    yield ""
    yield from table(
        ["首次定义 ms", "重复定义 ms", "引用 ms", "导航峰值 MiB", "全程峰值 MiB", "进程数"],
        [
            "firstDefinitionMs",
            "warmDefinitionMs",
            "referencesMs",
            "navigationMiB",
            "peakMiB",
            "maxProcesses",
        ],
    )
    yield "### 诊断与交互"
    yield ""
    yield "前两列是产生和清除预期错误的时间。Shell 注入语法错误，其余语言更改参数类型。其余列是实际请求返回有效内容的轮数。"
    yield ""
    yield from table(
        ["报错 ms", "清除 ms", "悬停", "参数提示", "高亮", "选区", "文档符号"],
        ["errorMs", "clearMs", *probes],
    )
    for row in rows:
        if row.get("failure"):
            yield f"- {row['language']} {row['side']} 第 {row['trial']} 轮异常 `{row['failure']}`"


def check_one(rows):
    """Gate basic, deterministic behavior. No thresholds for machine-dependent latency."""
    errors = []
    for row in rows:
        if row["side"] != "one":
            continue
        lang = row["language"]
        prefix = f"{lang} trial {row['trial']}"
        if row.get("failure") or row.get("maxProcesses") != 1:
            errors.append(prefix + " failure or unexpected child process")
        metrics = ["firstDefinitionMs", "warmDefinitionMs", "referencesMs"]
        if lang in ("go", "rust", "shellscript", "typescript", "javascript", "java", "kotlin", "c", "cpp"):
            metrics += ["errorMs", "clearMs"]
        if lang == "rust" and row.get("analysis", {}).get("engine") != "rust-analyzer":
            errors.append(prefix + " expected embedded Rust")
        for name in metrics:
            if name not in row:
                errors.append(prefix + " missing " + name)
        for op in probes:
            if lang == "shellscript" and op == "signatureHelp":
                continue
            if not row.get("probes", {}).get(op):
                errors.append(prefix + " failed " + op)
    if not any(r["side"] == "one" for r in rows):
        errors.append("No One LSP trials")
    if errors:
        raise ValueError("\n".join(errors))


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("results", type=Path)
    parser.add_argument("--check-one", action="store_true")
    args = parser.parse_args()
    rows = [json.loads(line) for line in args.results.read_text().splitlines()]
    print("\n".join(summarize(rows)))
    if args.check_one:
        check_one(rows)
