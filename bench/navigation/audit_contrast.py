"""Check the public contrast oracles against locked sources. No server is used."""
import argparse
from collections import Counter
import json
from pathlib import Path
import subprocess
import sys

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parent))
from navigation.contrast import CASES, REPOS, operations, read, validate, verify
from navigation.sources import prefix


def unique_declaration(root, site, symbol):
    """Require a single whole-word spelling in project text, including ignored files."""
    command = ["rg", "-j1", "--no-config", "--hidden", "--no-ignore", "-g", "!.git",
               "-o", "-n", "-H", "--no-heading", "--color", "never", "-i", "-F", "-w",
               "--", symbol, "."]
    result = subprocess.run(command, cwd=root, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    path, line, _ = site
    names = [s.removeprefix("./") for s in result.stdout.decode("utf-8").splitlines()]
    if result.returncode or result.stderr or names != [f"{path}:{line + 1}:{symbol}"]:
        raise ValueError(f"{symbol}: expected one unambiguous textual occurrence, saw {len(names)}")


def audit_project(key, root):
    cases = CASES[key]
    validate(key, cases)
    counted = Counter()
    for case in cases:
        site, symbol = case["site"], case["symbol"]
        text = read(root, site, symbol)
        current = text.split("\n")[site[1]]
        offset = len(prefix(current, site[2]))
        for method in operations(case):
            for location in case[method]:
                read(root, location, symbol)
        if case["kind"] == "unused":
            end = offset + len(symbol)
            around = current[max(0, offset - 1):offset] + current[end:end + 1]
            if any(c == "_" or c.isalnum() for c in around):
                raise ValueError(f"{key}: declaration is inside another token")
            unique_declaration(root, site, symbol)
        counted[case["kind"]] += 1
    return dict(counted)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--sources", type=Path, action="append", required=True,
                        help="one parent directory containing pinned project folders, repeat for split roots")
    parser.add_argument("--projects", choices=REPOS, nargs="+", default=list(REPOS))
    args = parser.parse_args()
    if len(set(args.projects)) != len(args.projects):
        parser.error("duplicate project")
    audited = {}
    for key in args.projects:
        folders = [root.resolve() / key for root in args.sources if (root / key).is_dir()]
        if len(folders) != 1:
            parser.error(f"{key}: expected one project in the provided roots")
        verify(key, folders[0])
        audited[key] = audit_project(key, folders[0])
    print(json.dumps(audited, indent=2, sort_keys=True))


if __name__ == "__main__":
    main()
