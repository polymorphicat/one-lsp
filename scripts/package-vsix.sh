#!/bin/bash
# The portable client never builds, extracts or installs a language server.
set -euo pipefail
base="$(cd "$(dirname "$0")/.." && pwd)"
host="$base/vscode"
kind=client
if [ "${1:-}" = --server ]; then kind=server; shift; fi
native=$(node -p 'process.platform + "-" + process.arch')
target="${1:-$native}"
case "$target" in
  darwin-arm64|darwin-x64|linux-x64|linux-arm64) ;;
  *) echo "Unsupported target: $target" >&2; exit 1 ;;
esac
if [ -e "$base/.git" ]; then
  revision=$(git -C "$base" rev-parse HEAD)
else
  revision=$(cat "$base/.one-lsp.commit")
fi
work="$(mktemp -d "${TMPDIR:-/tmp}/one-lsp.XXXXXXXX")"
trap 'rm -rf -- "$work"' EXIT
stage="$work/extension"
mkdir -p "$stage/bin"
printf '%s\n' "$revision" > "$stage/bin/one-lsp.commit"
if [ "$kind" = server ]; then
  output="${2:-$base/one-lsp-server-$target.vsix}"
  src="$base/vscode-server"
  arch="${target#*-}"
  if [ "$arch" = x64 ]; then arch=amd64; fi
  if [ -n "${3:-}" ]; then
    # A release builder can supply its already verified cross-build directory.
    cp "$3/"{one-lsp,THIRD_PARTY_NOTICES.txt} "$stage/bin/"
  else
    GOOS="${target%-*}" GOARCH="$arch" "$base/scripts/build-server.sh" "$stage/bin"
  fi
  mv "$stage/bin/THIRD_PARTY_NOTICES.txt" "$stage/"
  chmod 755 "$stage/bin/one-lsp"
  if [ "$target" = "$native" ]; then
    test "$("$stage/bin/one-lsp" --version)" = "$(cd "$src" && node -p "require('./package.json').version")"
    "$stage/bin/one-lsp" --self-test
  fi
  cp "$base/scripts/install-server.sh" "$stage/bin/"
  cp "$src/"{package.json,extension.js,README.md} "$stage/"
  tools="$work/tools"
  mkdir "$tools"
  args=(--no-dependencies --target "$target")
else
  output="${2:-$base/one-lsp-client.vsix}"
  src="$host"
  cp "$src/"{package.json,extension.js,activation.js,shared.js,status.js,.vscodeignore,README.md} "$stage/"
  cp -R "$src/schemas" "$stage/"
  tools="$stage"
  args=(--dependencies)
fi
cp "$host/"{LICENSE,i18n.js} "$stage/"
cp "$src/package.nls.json" "$src"/package.nls.{zh-cn,es,pt-br,ja,de}.json "$stage/"
cp "$src/package.nls.zh-cn.json" "$stage/package.nls.zh.json"
cp "$src/package.nls.pt-br.json" "$stage/package.nls.pt.json"
cp "$host/"{package.json,package-lock.json} "$tools/"
(cd "$tools" && npm ci --include=dev --ignore-scripts --no-audit --no-fund)
if [ "$kind" = client ]; then
  (cd "$stage" && node "$base/scripts/npm-notices.mjs" > THIRD_PARTY_NOTICES.txt)
  if [ -n "${3:-}" ]; then
    node "$base/scripts/include-languages.mjs" "$stage" "$3"
  fi
fi
(cd "$stage" && "$tools/node_modules/.bin/vsce" package "${args[@]}" -o "$work/one-lsp.vsix")
node "$base/scripts/check-vsix.mjs" "$work/one-lsp.vsix" "$revision" "$kind" "$target"
mv "$work/one-lsp.vsix" "$output"
echo "$output"
