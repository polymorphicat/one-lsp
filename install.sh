#!/bin/bash
# Install the per-user service, optionally including the VS Code core.
set -euo pipefail
base="$(cd "$(dirname "$0")" && pwd)"
dest="$HOME/.local/share/one-lsp"
mkdir -p "$dest"
tmp="$(mktemp -d "$dest/install.XXXXXXXX")"
trap 'rm -rf -- "$tmp"' EXIT
case "${1:-}" in
  --vscode)
    target="$(node -p 'process.platform + "-" + process.arch')"
    core="$tmp/one-lsp-$target.vsix"
    "$base/scripts/package-vsix.sh" "$target" "$core"
    "$base/scripts/install-vsix.sh" "$core" ;;
  ""|--server-only)
    "$base/scripts/build-server.sh" "$tmp"
    "$base/scripts/install-vsix.sh" --server-only "$tmp" ;;
  *) echo 'Usage: ./install.sh [--server-only | --vscode]' >&2; exit 1 ;;
esac
