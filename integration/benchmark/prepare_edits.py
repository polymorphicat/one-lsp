"""Download the pinned upstream source archives without evaluating build scripts."""
import argparse
import json
from pathlib import Path
import shutil
import tarfile
import tempfile
import urllib.request

HERE = Path(__file__).resolve().parent
PROJECTS = json.loads((HERE / "edit_projects.json").read_text())


def extract(source, project, dest):
    with tempfile.TemporaryDirectory(dir=dest.parent) as tmp, tarfile.open(source) as archive:
        if archive.pax_headers.get("comment") != project["revision"]:
            raise ValueError(f"unexpected revision for {project['repo']}")
        archive.extractall(tmp, filter="data")
        root, = Path(tmp).iterdir()
        if not root.is_dir() or root.is_symlink():
            raise ValueError("expected an archive with a root directory")
        root.rename(dest)


def prepare(lang, root, archives=None):
    dest = root / lang
    if dest.exists():
        raise FileExistsError(dest)
    project = PROJECTS[lang]
    if archives:
        extract(archives / (lang + ".tgz"), project, dest)
    else:
        url = f"https://codeload.github.com/{project['repo']}/tar.gz/{project['revision']}"
        with tempfile.TemporaryDirectory() as tmp:
            src = Path(tmp) / "archive.tgz"
            with urllib.request.urlopen(url, timeout=180) as stream, src.open("xb") as out:
                shutil.copyfileobj(stream, out)
            extract(src, project, dest)
    if lang == "rust" and not (dest / "Cargo.lock").exists():
        lock = HERE / "results/0.22.0-large-linux-x64/tokio-Cargo.lock"
        shutil.copyfile(lock, dest / "Cargo.lock")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("root", type=Path)
    parser.add_argument("--archives", type=Path)
    parser.add_argument("--languages", nargs="+", choices=list(PROJECTS), default=list(PROJECTS))
    args = parser.parse_args()
    args.root.mkdir(exist_ok=True, parents=True)
    for lang in args.languages:
        print(lang, PROJECTS[lang]["repo"], flush=True)
        prepare(lang, args.root, args.archives)


if __name__ == "__main__":
    main()
