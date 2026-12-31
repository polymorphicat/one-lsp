#!/bin/bash
# Build only the platform-specific shared runtime.
set -euo pipefail
base="$(cd "$(dirname "$0")/.." && pwd)"
host="$base/vscode"
native=$(node -p 'process.platform + "-" + process.arch')
target="${1:-$native}"
if [ "$target" = --development ]; then target="$native"; fi
case "$target" in
  darwin-arm64|darwin-x64|linux-x64|linux-arm64) ;;
  *) echo "Unsupported target: $target" >&2; exit 1 ;;
esac
output="${2:-$base/one-lsp-$target.vsix}"
if [ -e "$base/.git" ]; then
  revision=$(git -C "$base" rev-parse HEAD)
else
  revision=$(cat "$base/.one-lsp.commit")
fi
stage="$(mktemp -d "${TMPDIR:-/tmp}/one-lsp.XXXXXXXX")"
trap 'rm -rf -- "$stage"' EXIT
arch="${target#*-}"
if [ "$arch" = x64 ]; then arch=amd64; fi
GOOS="${target%-*}" GOARCH="$arch" "$base/scripts/build-server.sh" "$stage/bin"
printf '%s\n' "$revision" > "$stage/bin/one-lsp.commit"
mv "$stage/bin/THIRD_PARTY_NOTICES.txt" "$stage/"
if [ "$target" = "$native" ]; then "$stage/bin/one-lsp" --self-test; fi
if [ "${1:-}" = --development ]; then
  cp -R "$stage/bin" "$host/"
  exit 0
fi
cp "$host/"{package.json,package-lock.json,extension.js,activation.js,shared.js,status.js,i18n.js,.vscodeignore,LICENSE,README.md} "$stage/"
cp "$host/package.nls.json" "$host"/package.nls.{zh-cn,es,pt-br,ja,de}.json "$stage/"
# VS Code falls back from regional identifiers to the base language.
cp "$host/package.nls.zh-cn.json" "$stage/package.nls.zh.json"
cp "$host/package.nls.pt-br.json" "$stage/package.nls.pt.json"
cp -R "$host/schemas" "$stage/"
(
  cd "$stage"
  npm ci --include=dev --ignore-scripts --no-audit --no-fund
  node "$base/scripts/npm-notices.mjs" >> THIRD_PARTY_NOTICES.txt
  ./node_modules/.bin/vsce package --target "$target" -o "$stage/one-lsp.vsix"
)
node "$base/scripts/check-vsix.mjs" "$stage/one-lsp.vsix" "$revision"
mv "$stage/one-lsp.vsix" "$output"
echo "$output"
