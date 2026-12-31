#!/usr/bin/env bash
# Compile real class files. No prebuilt binary fixtures in the repository.
set -euo pipefail
cd "$(dirname "$0")/../.."
temp=$(mktemp -d)
trap 'rm -rf "$temp"' EXIT
dir=integration/test/interop
javac -parameters -d "$temp/classes" "$dir"/*.java
if [[ -n "${KOTLIN_COMPILER_LIB:-}" ]]; then
    # The Kotlin compiler is also bundled in the Gradle distribution.
    stdlib=("$KOTLIN_COMPILER_LIB"/kotlin-stdlib-[0-9]*.jar)
    java -cp "$KOTLIN_COMPILER_LIB/*" org.jetbrains.kotlin.cli.jvm.K2JVMCompiler \
        -no-stdlib -no-reflect -classpath "${stdlib[0]}" -d "$temp/classes" "$dir"/*.kt
else
    kotlinc "$dir"/*.kt -d "$temp/classes"
fi
jar cf "$temp/library.jar" -C "$temp/classes" .
ONE_LSP_FIXTURE="$temp/library.jar" go test -count=1 ./internal/jar ./internal/jvm "$@"
