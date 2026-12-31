"""Prepare fixtures in disposable local copies. Does not execute project build files."""

import argparse
import json
from pathlib import Path
import shutil
import tarfile
import tempfile
import urllib.request
from xml.sax.saxutils import quoteattr

from fixtures import CASES as SMALL, dotty_project, restore_sdk
from large import CASES, inputs


EXTENSIONS = {
    "go": ".go", "ts": ".ts .tsx .cts .mts", "js": ".js .jsx .mjs .cjs", "kt": ".kt .kts",
    "java": ".java", "cpp": ".cpp .h .hh .hpp .cc .cxx .H .C", "c": ".c .h", "rs": ".rs",
}


def unpack(archive, case, dst):
    with tarfile.open(archive) as tar, tempfile.TemporaryDirectory(dir=dst.parent) as tmp:
        if tar.pax_headers.get("comment") != case["revision"]:
            raise ValueError(f"Wrong archive revision for {case['repo']}")
        tar.extractall(tmp, filter="data")
        # GitHub uses a top-level directory. A local git archive may not.
        files = list(Path(tmp).iterdir())
        root = files[0] if len(files) == 1 and files[0].is_dir() else Path(tmp)
        inputs(root.resolve(), case)
        if root == Path(tmp):
            dst.mkdir()
            for path in files:
                path.rename(dst / path.name)
        else:
            root.rename(dst)


def prepare(sources, archives):
    sources.mkdir(parents=True, exist_ok=False)
    for key, case in CASES.items():
        if archives:
            unpack(archives / (key + ".tgz"), case, sources / key)
        else:
            url = f"https://codeload.github.com/{case['repo']}/tar.gz/refs/tags/{case['tag']}"
            with tempfile.TemporaryDirectory() as tmp:
                path = Path(tmp) / "source.tgz"
                with urllib.request.urlopen(url, timeout=180) as response, path.open("xb") as dst:
                    shutil.copyfileobj(response, dst)
                unpack(path, case, sources / key)


def counts(sources):
    for key, case in CASES.items():
        root = sources / key
        inputs(root.resolve(), case)
        suffixes = EXTENSIONS[key].split()
        files = [p for p in root.rglob("*") if p.suffix in suffixes and p.is_file() and not p.is_symlink()]
        yield key, {"files": len(files), "newlines": sum(p.read_bytes().count(b"\n") for p in files)}


def eclipse(root):
    # Represent all source sets in a single Eclipse project without evaluating
    # a Gradle build or downloading arbitrary dependencies into the workspace.
    dirs = sorted(d.relative_to(root).as_posix() for d in root.rglob("src/*/java") if d.is_dir())
    if "clients/src/main/java" not in dirs:
        raise ValueError("Expected the pinned Kafka checkout")
    entries = "".join(f'<classpathentry kind="src" path={quoteattr(d)}/>' for d in dirs)
    layout = SMALL["java"].extra
    with (root / ".project").open("x") as f:
        f.write(layout[".project"])
    with (root / ".classpath").open("x") as f:
        f.write(layout[".classpath"].replace('<classpathentry kind="src" path="src"/>', entries))
    print("Kafka source directories:", len(dirs))


def sync_enabled(original, dst):
    shutil.copytree(original, dst, symlinks=True)
    manifest = dst / "tokio/Cargo.toml"
    text = manifest.read_text()
    if text.count("default = []") != 1:
        raise ValueError("Unexpected default features")
    manifest.write_text(text.replace("default = []", 'default = ["sync"]'))


def additional_projects(sources, native, archives):
    """Unpack local git archives. Never evaluate upstream MSBuild or sbt files."""
    cases = json.loads(Path(__file__).with_name("additional_cases.json").read_text())
    for name, case in cases.items():
        root = sources / name
        if archives:
            unpack(archives / (name + ".tgz"), case, root)
        inputs(root.resolve(), case)
        target = native / name
        if name == "Dapper":
            for src in root.rglob("*.cs"):
                if src.is_symlink():
                    raise ValueError("unexpected C# symlink")
                dst = target / src.relative_to(root)
                dst.parent.mkdir(parents=True, exist_ok=True)
                shutil.copyfile(src, dst)
            (target / "demo.csproj").write_text(SMALL["csharp"].extra["demo.csproj"])
            restore_sdk(target)
        else:
            shutil.copytree(root, target, symlinks=True)
            if name == "scala":
                dotty_project(target, target / "src/library")
            if name == "parsers":
                dotty_project(target, target / "shared/src/main/scala")


if __name__ == "__main__":
    p = argparse.ArgumentParser()
    p.add_argument("--sources", type=Path, required=True)
    source = p.add_mutually_exclusive_group()
    source.add_argument("--fetch", action="store_true", help="download the pinned GitHub source archives")
    source.add_argument("--archives", type=Path, help="use local archives (ts.tgz, java.tgz, etc.)")
    p.add_argument("--lock", type=Path, help="install the benchmark's Cargo.lock in the disposable tree")
    p.add_argument("--stats", type=Path, help="save file and newline counts")
    p.add_argument("--native", type=Path)
    p.add_argument("--sync", action="store_true")
    p.add_argument("--additional-archives", type=Path, help="also prepare the additional navigation archives")
    args = p.parse_args()
    if args.additional_archives and not args.native:
        p.error("--additional-archives requires --native")
    if args.fetch or args.archives:
        prepare(args.sources, args.archives)
    if args.lock:
        with (args.sources / "rs/Cargo.lock").open("xb") as dst:
            dst.write(args.lock.read_bytes())
    if args.stats:
        with args.stats.open("x") as f:
            print(json.dumps(dict(counts(args.sources)), indent=2), file=f)
    if args.sync:
        sync_enabled(args.sources / "rs", args.sources / "sync")
    if args.native:
        shutil.copytree(args.sources, args.native, symlinks=True)
        eclipse(args.native / "java")
        # Keep the native adapters on the explicitly provided source paths.
        for project in ("java", "kt"):
            wrapper = args.native / project / "gradlew"
            wrapper.rename(wrapper.with_name("gradlew.disabled"))
        if args.additional_archives:
            additional_projects(args.sources, args.native, args.additional_archives)
