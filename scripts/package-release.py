"""Package a standalone server, matching the platform IDs used by VS Code."""

import argparse
from pathlib import Path
import shutil
import subprocess
from zipfile import ZipFile, ZipInfo, ZIP_DEFLATED


def package(target, source, output):
    platform, arch = target.split("-")
    name = "one-lsp.exe" if platform == "win32" else "one-lsp"
    goos = "windows" if platform == "win32" else platform
    goarch = "amd64" if arch == "x64" else arch
    binary = source / name
    build = subprocess.check_output(["go", "version", "-m", binary], text=True, timeout=30)
    for field in [f"GOOS={goos}", f"GOARCH={goarch}", "CGO_ENABLED=1",
                  "github.com/polymorphicat/one-lsp/cmd/one-lsp"]:
        if field not in build.split():
            raise ValueError(f"{target} build missing {field}")
    notices = source / "THIRD_PARTY_NOTICES.txt"
    if "Go standard library" not in notices.read_text(encoding="utf-8"):
        raise ValueError("missing third-party notices")
    output.mkdir(parents=True, exist_ok=True)
    path = output / f"one-lsp-{target}.zip"
    with ZipFile(path, "w") as archive:
        for src, mode in [(binary, 0o755), (notices, 0o644)]:
            entry = ZipInfo(src.name)
            entry.create_system = 3
            entry.external_attr = (0o100000 | mode) << 16
            entry.compress_type = ZIP_DEFLATED
            with src.open("rb") as reader, archive.open(entry, "w") as writer:
                shutil.copyfileobj(reader, writer)
    print(path)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("target", choices=[f"{system}-{arch}" for system in
                        ("darwin", "linux", "win32") for arch in ("arm64", "x64")])
    parser.add_argument("source", type=Path)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    package(args.target, args.source, args.output)
