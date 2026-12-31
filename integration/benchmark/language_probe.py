"""Compare focused language cases against reference servers over stdio."""
import argparse
import importlib
import json
from pathlib import Path

from bench import CASES, open_case, run


def inspect(lang, side, command, output):
    check = importlib.import_module("cases." + lang)
    case = check.project(CASES[lang])

    def probe(client, language, files, row, deadline):
        use, decl, caps = open_case(client, language, files, row, deadline, editing=True)
        row["results"] = check.inspect(client, files, use, decl, caps)

    row = run(lang, side, command, 1, output, 45, probe, case=case)
    keys = ("language", "side", "definitionMiss", "results", "failure")
    return {k: row[k] for k in keys if k in row}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("language", choices=[*CASES, "all"])
    parser.add_argument("--one", type=Path, required=True)
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--native", type=Path, default=Path(__file__).with_name("native.json"))
    parser.add_argument("--sides", choices=["one", "native"], nargs="+", default=["one", "native"])
    args = parser.parse_args()
    native = json.loads(args.native.read_text())
    languages = CASES if args.language == "all" else [args.language]
    filename = "languages.jsonl" if args.language == "all" else "probe.jsonl"
    args.out.mkdir(parents=True, exist_ok=True)
    failed = []
    with (args.out / filename).open("x") as out:
        for lang in languages:
            for side in args.sides:
                cmd = [str(args.one.resolve())] if side == "one" else native[lang]
                row = inspect(lang, side, cmd, args.out)
                line = json.dumps(row, ensure_ascii=False)
                print(line, file=out, flush=True)
                print(line, flush=True)
                if "failure" in row or row.get("definitionMiss"):
                    failed.append((lang, side))
    if failed:
        raise SystemExit(f"failed probes: {failed}")


if __name__ == "__main__":
    main()
