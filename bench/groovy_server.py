#!/usr/bin/env python3
"""Build the pinned Groovy Language Server control from source, without running Gradle."""
import argparse
import hashlib
from pathlib import Path
import subprocess
import tarfile
import tempfile

# This PR bounds reference traversal. The upstream default branch did not
# finish our first references request within 120 s on either test corpus.
REV = "5e8be95ce7867f0bfd21dac8c966faec8a4ea5be"
ARCHIVE = "18f2b75a4f8a46b98eaa82899c32f30c9aaf2096846fa0b54701bd5d687fe388"
ARTIFACTS = {
    "org.eclipse.lsp4j:org.eclipse.lsp4j:0.12.0": "1ffcdfc91cb66609db52e5a8b02d2cfad19b513cf88a37817f1cea6560f64190",
    "org.eclipse.lsp4j:org.eclipse.lsp4j.jsonrpc:0.12.0": "24286c7cd774aadd25fe12b12c356f83928a1c30fbc11bf4c4722e24084a2a81",
    "org.apache.groovy:groovy:4.0.26": "ae3196ed31fa11e8506f9c40a6b34fdaff06a8eeda78a8a6ebaeb1a2a0ad35dc",
    "com.google.code.gson:gson:2.13.1": "94855942d4992f112946d3de1c334e709237b8126d8130bf07807c018a4a2120",
    "io.github.classgraph:classgraph:4.8.179": "16558357f234052370109127a45d69a9bd6d8646925594792634486dc48b159d",
}
LAUNCH = """#!/bin/sh
set -eu
dir=$(cd "$(dirname "$0")/.." && pwd)
if [ "${1:-}" = --version ]; then
    printf 'Groovy Language Server PR 120 %s ' '@REV@'
    java --version | head -n 1
    exit
fi
exec java -XX:ActiveProcessorCount=4 -Xmx2g -Dgroovy.grape.enable=false \\
    -cp "$dir/classes:$dir/lib/*" net.prominic.groovyls.GroovyLanguageServer
"""


def get(url, digest, dest, cache):
    if cache and (cache / dest.name).is_file():
        dest.write_bytes((cache / dest.name).read_bytes())
    else:
        subprocess.run(["curl", "--proto", "=https", "--fail", "--silent", "--show-error",
                        "--retry", "2", "--max-time", "90", "-o", str(dest), url], check=True, timeout=290)
    if hashlib.sha256(dest.read_bytes()).hexdigest() != digest:
        raise ValueError(f"digest mismatch for {dest.name}")


def build(directory, cache):
    directory = directory.resolve()
    if directory.exists():
        raise FileExistsError(f"use a new output directory: {directory}")
    directory.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=directory.parent) as temp:
        tmp = Path(temp)
        dest = tmp / "install"
        for name in ("bin", "lib", "classes"):
            (dest / name).mkdir(parents=True)
        archive = tmp / "gls-pr120.tgz"
        get(f"https://codeload.github.com/GroovyLanguageServer/groovy-language-server/tar.gz/{REV}",
            ARCHIVE, archive, cache)
        with tarfile.open(archive) as file:
            file.extractall(tmp / "src", filter="data")
        for coordinate, digest in ARTIFACTS.items():
            group, artifact, version = coordinate.split(":")
            jar = f"{artifact}-{version}.jar"
            path = f"{group.replace('.', '/')}/{artifact}/{version}/{jar}"
            get("https://repo.maven.apache.org/maven2/" + path, digest, dest / "lib" / jar, cache)
        files = sorted((tmp / "src").glob("*/src/main/java/**/*.java"))
        subprocess.run(["javac", "--release", "8", "-proc:none", "-cp", str(dest / "lib/*"),
                        "-d", str(dest / "classes"), *files], check=True, timeout=180)
        wrapper = dest / "bin/groovy-ls-bench"
        wrapper.write_text(LAUNCH.replace("@REV@", REV))
        wrapper.chmod(0o755)
        dest.rename(directory)
    print("Add to PATH:", directory / "bin")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("directory", type=Path)
    parser.add_argument("--cache", type=Path, help="optional flat input directory with the locked archives")
    opts = parser.parse_args()
    build(opts.directory, opts.cache)
