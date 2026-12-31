"""Local, two-source projects. Each has one declaration and one direct use."""

import json
import os
import subprocess
from dataclasses import dataclass, field
from pathlib import Path


@dataclass
class Case:
    symbol: str
    target: str
    declaration: str
    caller: str
    code: str
    bad: str = '"wrong"'
    extra: dict[str, str] = field(default_factory=dict)

    def setup(self, directory: Path, lang: str):
        for file, text in {self.target: self.declaration, self.caller: self.code, **self.extra}.items():
            path = directory / file
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(text + "\n", encoding="utf8")
        if lang == "scala" and os.environ.get("ONE_LSP_BENCH_DOTTY"):
            dotty_project(directory, directory / "src/main/scala")
        if lang == "csharp":
            restore_sdk(directory)

    def broken(self):
        return self.code.replace("7", self.bad) + "\n"


CASES = {
    "go": Case(
        "Scale",
        "helper.go",
        "package demo\nfunc Scale(n int) int { return n * 2 }",
        "caller.go",
        "package demo\nfunc Result() int { return Scale(7) }",
        extra={"go.mod": "module example.org/bench\n\ngo 1.24.0"},
    ),
    "rust": Case(
        "scale",
        "src/helper.rs",
        "pub fn scale(n: i32) -> i32 { n * 2 }",
        "src/lib.rs",
        "mod helper;\npub fn result() -> i32 { helper::scale(7) }",
        extra={"Cargo.toml": '[package]\nname="demo"\nversion="0.1.0"\nedition="2021"'},
    ),
    "typescript": Case(
        "scale",
        "helper.ts",
        "export function scale(n: number): number { return n * 2; }",
        "caller.ts",
        'import { scale } from "./helper";\nexport const result = scale(7);',
        extra={"tsconfig.json": '{"compilerOptions":{"strict":true}}'},
    ),
    "javascript": Case(
        "scale",
        "helper.js",
        "/** @param {number} n */\nexport function scale(n) { return n * 2; }",
        "caller.js",
        '// @ts-check\nimport { scale } from "./helper";\nexport const result = scale(7);',
        extra={"jsconfig.json": '{"compilerOptions":{"checkJs":true}}'},
    ),
    "python": Case(
        "scale",
        "helper.py",
        "def scale(n: int) -> int:\n    return n * 2",
        "caller.py",
        "from helper import scale\nresult = scale(7)",
    ),
    "c": Case(
        "scale",
        "helper.h",
        "static inline int scale(int n) { return n * 2; }",
        "caller.c",
        '#include "helper.h"\nint result(void) { return scale(7); }',
        extra={"compile_flags.txt": "-std=c17\n-Werror=int-conversion"},
    ),
    "cpp": Case(
        "scale",
        "helper.hpp",
        "inline int scale(int n) { return n * 2; }",
        "caller.cpp",
        '#include "helper.hpp"\nint result() { return scale(7); }',
        extra={"compile_flags.txt": "-std=c++17"},
    ),
    "csharp": Case(
        "Scale",
        "Helper.cs",
        "namespace Demo { public class Helper { public static int Scale(int n) { return n * 2; } } }",
        "Caller.cs",
        "namespace Demo { public class Caller { public int Result() { return Helper.Scale(7); } } }",
        extra={
            "demo.csproj": '<Project Sdk="Microsoft.NET.Sdk"><PropertyGroup><TargetFramework>net10.0</TargetFramework></PropertyGroup></Project>'
        },
    ),
    "java": Case(
        "scale",
        "src/demo/Helper.java",
        "package demo;\npublic class Helper { public static int scale(int n) { return n * 2; } }",
        "src/demo/Caller.java",
        "package demo;\npublic class Caller { public int result() { return Helper.scale(7); } }",
        extra={
            ".project": "<projectDescription><name>demo</name><buildSpec><buildCommand><name>org.eclipse.jdt.core.javabuilder</name></buildCommand></buildSpec><natures><nature>org.eclipse.jdt.core.javanature</nature></natures></projectDescription>",
            ".classpath": '<classpath><classpathentry kind="src" path="src"/><classpathentry kind="con" path="org.eclipse.jdt.launching.JRE_CONTAINER"/><classpathentry kind="output" path="bin"/></classpath>',
        },
    ),
    "kotlin": Case(
        "scale",
        "src/main/kotlin/demo/Helper.kt",
        "package demo\nfun scale(n: Int): Int = n * 2",
        "src/main/kotlin/demo/Caller.kt",
        "package demo\nfun result(): Int = scale(7)",
    ),
    "scala": Case(
        "scale",
        "src/main/scala/demo/Helper.scala",
        "package demo\nobject Helper { def scale(n: Int): Int = n * 2 }",
        "src/main/scala/demo/Caller.scala",
        "package demo\nobject Caller { def result(): Int = Helper.scale(7) }",
        extra={"build.sbt": 'scalaVersion := "3.3.8"'},
    ),
    "php": Case(
        "scale",
        "Helper.php",
        "<?php\ndeclare(strict_types=1);\nnamespace Demo;\nclass Helper { public static function scale(int $n): int { return $n * 2; } }",
        "caller.php",
        '<?php\ndeclare(strict_types=1);\nnamespace Demo;\nrequire_once "Helper.php";\n$result = Helper::scale(7);',
    ),
    # Shell has no equivalent static type contract. Check a syntax error separately.
    "shellscript": Case(
        "scale",
        "helper.sh",
        'scale() { echo "$(($1 * 2))"; }',
        "caller.sh",
        "#!/bin/bash\nsource ./helper.sh\nscale 7",
        "7 )",
    ),
}


def dotty_project(directory, src):
    cp = os.environ["ONE_LSP_BENCH_DOTTY"]
    libs = [
        jar
        for jar in cp.split(os.pathsep)
        if Path(jar).name.startswith(("scala3-library_3-", "scala-library-"))
    ]
    out = directory / "target" / "classes"
    out.mkdir(parents=True, exist_ok=True)
    config = dict(
        id="demo",
        compilerVersion="3.3.8",
        compilerArguments=[],
        sourceDirectories=[str(src)],
        dependencyClasspath=libs,
        classDirectory=str(out),
        projectDependencies=[],
    )
    (directory / ".dotty-ide.json").write_text(json.dumps([config]))


def restore_sdk(directory):
    # Framework references come from the SDK. No external packages.
    subprocess.run(
        ["dotnet", "restore", "--source", str(directory)],
        cwd=directory,
        check=True,
        timeout=45,
        capture_output=True,
    )
