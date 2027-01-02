"""Build the release overview from the checked references-only samples."""
from pathlib import Path
import argparse
from statistics import median
from xml.sax.saxutils import escape

import make_report


SERVERS = (("before", "One LSP 0.28.0", "#657283"), ("after", "One LSP 0.29.0", "#007765"),
           ("native", "TS language server", "#4056bd"))
COLUMNS = (("P95", "seconds"), ("P99", "seconds"), ("First reply", "median seconds"), ("Peak RSS", "GiB"))


def values(data, group, engine):
    row = data["stats"][group][engine]
    times = row["operations"]["references"]
    assert times["n"] == 300
    starts = [r["launchMs"] for r in data["groups"][group][engine]]
    return (times["p95Ms"] / 1000, times["p99Ms"] / 1000, median(starts) / 1000, row["peakMiB"] / 1024)


def chart(data):
    make_report.verify(data)
    groups = ("soloA", "soloB")
    rows = {(g, k): values(data, g, k) for g in groups for k, _, _ in SERVERS}
    maxes = list(map(max, zip(*rows.values())))
    body = ['<svg xmlns="http://www.w3.org/2000/svg" width="1120" height="512" viewBox="0 0 1120 512" '
            'role="img" aria-labelledby="title desc">',
            '<title id="title">TypeScript reference searches in the VS Code repository</title>',
            '<desc id="desc">Two samples of 100 distinct callers. No preceding definition request. '
            'Each column uses its own scale starting at zero. Lower values are better.</desc>',
            '<rect width="1120" height="512" rx="16" fill="#f6f9fb"/>',
            '<g font-family="system-ui, sans-serif" fill="#132f43" style="font-variant-numeric:tabular-nums">']

    def text(x, y, label, size=16, weight=500, color="#132f43", anchor="start"):
        body.append(f'<text x="{x}" y="{y}" font-size="{size}" font-weight="{weight}" fill="{color}" '
                    f'text-anchor="{anchor}">{escape(label)}</text>')

    text(26, 39, "Find references in the VS Code repository", 26, 700)
    text(1090, 37, "TypeScript   /   Linux x64", 16, 600, "#415667", "end")
    text(26, 69, "200 different call sites   ·   3 fresh processes per sample   ·   No definition warm-up", 17, 500)
    for i, (label, unit) in enumerate(COLUMNS):
        x = 284 + 204*i
        text(x, 108, label, 19, 700)
        text(x, 129, unit, 14, 500, "#425568")
    for gi, group in enumerate(groups):
        y = 145 + gi*150
        body.append(f'<rect x="16" y="{y}" width="1088" height="141" rx="9" fill="#fff"/>')
        text(34, y+78, group[-1], 21, 700)
        for si, (k, label, color) in enumerate(SERVERS):
            base = y + 35 + si*41
            text(78, base, label, 17, 700 if k=="after" else 500, color)
            for i, v in enumerate(rows[(group, k)]):
                x = 284 + 204*i
                body.append(f'<rect x="{x}" y="{base-13}" width="119" height="12" rx="3" fill="#e9eef3"/>')
                body.append(f'<rect x="{x}" y="{base-13}" width="{119*v/maxes[i]:.2f}" '
                            f'height="12" rx="3" fill="{color}"/>')
                text(x+182, base, f"{v:.2f}", 17, 700, color, "end")
    text(26, 465, "A and B each pool 300 lookups. First reply includes launch. Peak RSS covers the server process tree.", 15)
    text(26, 490, "typescript-language-server 6.1.0 with TypeScript 5.9.3. Controls recorded earlier on the same host.", 15)
    return "\n".join(body + ["</g></svg>", ""])


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--check", action="store_true")
    args = parser.parse_args()
    folder = Path(__file__).resolve().parent
    path = folder / "references.svg"
    svg = chart(make_report.read(folder / "result.json"))
    if args.check:
        make_report.check(svg == path.read_text(), "chart differs from saved measurements")
    else:
        path.write_text(svg)
