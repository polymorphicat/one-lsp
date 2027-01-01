#!/usr/bin/env python3
"""Fetch exact upstream source trees or verify a previous benchmark checkout."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tarfile
import tempfile

HERE = Path(__file__).resolve().parent
STANDARD = json.loads((HERE / "projects.lock.json").read_bytes())
EXTRA = json.loads((HERE / "navigation" / "repositories.lock.json").read_bytes())
PROJECTS = {**STANDARD, **EXTRA}


def fingerprint(root):
    """Include the names, bytes and link targets, ignoring ownership and umask."""
    result = hashlib.sha256()
    for f in sorted(root.rglob("*")):
        rel = str(f.relative_to(root))
        if f.is_symlink():
            if not f.resolve().is_relative_to(root.resolve()):
                raise ValueError(f"link outside snapshot: {rel}")
            value = b"L" + os.fsencode(os.readlink(f))
        elif f.is_file():
            value = b"F" + f.read_bytes()
        elif f.is_dir():
            continue
        else:
            raise ValueError(f"special file: {rel}")
        result.update(os.fsencode(rel) + b"\0" + hashlib.sha256(value).digest())
    return result.hexdigest()


def verify(key, folder):
    expected = PROJECTS[key]["treeSha256"]
    if not folder.is_dir() or folder.is_symlink() or fingerprint(folder) != expected:
        raise ValueError(f"{key} differs from the locked input. Use a fresh directory.")


def fetch(key, folder):
    project = PROJECTS[key]
    repo, rev = project["repo"], project["revision"]
    if not re.fullmatch(r"[\w.-]+/[\w.-]+", repo) or not re.fullmatch("[a-f0-9]{40}", rev):
        raise ValueError("invalid locked source")
    if not hasattr(tarfile, "data_filter"):
        raise RuntimeError("Use Python 3.12+ with secure tar extraction")
    with tempfile.TemporaryDirectory(dir=folder.parent) as temp:
        tmp = Path(temp)
        url = f"https://codeload.github.com/{repo}/tar.gz/{rev}"
        subprocess.run(["curl", "--proto", "=https", "--fail", "--silent", "--show-error",
                        "--retry", "2", "--max-time", "180", "-o", str(tmp / "source.tgz"), url],
                       check=True, timeout=570)
        with tarfile.open(tmp / "source.tgz", "r:gz") as archive:
            archive.extractall(tmp / "src", filter="data")
        tree, = (tmp / "src").iterdir()
        if key == "rs":
            shutil.copyfile(HERE / "fixtures" / "tokio.Cargo.lock", tree / "Cargo.lock")
        if key == "dart":
            # Resolve the project's own package:pub imports in the SDK and
            # One LSP without downloading or executing third-party packages.
            folder_config = tree / ".dart_tool"
            folder_config.mkdir()
            shutil.copyfile(HERE / "fixtures" / "pub.package_config.json", folder_config / "package_config.json")
        if "subtree" in project:
            subset = (tree / project["subtree"]).resolve()
            if not subset.is_relative_to(tree.resolve()):
                raise ValueError("path outside source archive")
            tree = subset
        verify(key, tree)
        tree.rename(folder)


def main():
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("--sources", type=Path, required=True)
    selection = cli.add_mutually_exclusive_group()
    selection.add_argument("--projects", nargs="+", choices=PROJECTS, default=list(STANDARD))
    selection.add_argument("--extended", action="store_true", help="include the nine additional navigation projects")
    cli.add_argument("--verify-only", action="store_true")
    args = cli.parse_args()
    args.sources.mkdir(exist_ok=True, parents=True)
    for key in (PROJECTS if args.extended else args.projects):
        dest = args.sources / key
        if args.verify_only or dest.exists() or dest.is_symlink():
            verify(key, dest)
        else:
            fetch(key, dest)
        print(key, PROJECTS[key]["revision"], "verified", flush=True)


if __name__ == "__main__":
    main()
