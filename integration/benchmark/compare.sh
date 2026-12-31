#!/usr/bin/env bash
# Compare sequentially in fresh processes. Keep stderr logs separate for
# each test family so a later run cannot overwrite evidence from a failure.
set -euo pipefail
one="${1:?pass an absolute path to the One LSP executable}"
out="${2:?pass a new output directory}"
here="$(cd "$(dirname "$0")" && pwd)"
mkdir -p "$(dirname "$out")"
mkdir "$out"
python3 -B "$here/features.py" --one "$one" --out "$out/edits" --rounds 3
python3 -B "$here/bench.py" --one "$one" --out "$out/checks" --rounds 1 --timeout 60
python3 -B "$here/language_probe.py" all --one "$one" --out "$out/probes"
python3 -B "$here/semantic_memory.py" --one "$one" --out "$out/memory"
cp "$out/edits/features.jsonl" "$out/"
cp "$out/checks/results.jsonl" "$out/diagnostics.jsonl"
cp "$out/probes/languages.jsonl" "$out/"
cp "$out/memory/semantic-memory.jsonl" "$out/"
python3 -B "$here/verify_features.py" "$out"
