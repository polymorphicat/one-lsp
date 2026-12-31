#!/bin/bash
# The standalone service and the two VS Code extensions install independently.
set -euo pipefail
base="$(cd "$(dirname "$0")" && pwd)"
tmp="$(mktemp -d "${TMPDIR:-/tmp}/one-lsp-install.XXXXXXXX")"
trap 'rm -rf -- "$tmp"' EXIT
case "${1:-}" in
  --vscode|--server-vsix|--with-server)
    target="$(node -p 'process.platform + "-" + process.arch')"
    packages=()
    if [ "$1" != --vscode ]; then
      server="$tmp/one-lsp-server-$target.vsix"
      "$base/scripts/package-vsix.sh" --server "$target" "$server"
      packages+=("$server")
    fi
    if [ "$1" != --server-vsix ]; then
      client="$tmp/one-lsp-client.vsix"
      "$base/scripts/package-vsix.sh" "$target" "$client"
      packages+=("$client")
    fi
    "$base/scripts/install-vsix.sh" "${packages[@]}" ;;
  ""|--server-only)
    "$base/scripts/build-server.sh" "$tmp"
    "$base/scripts/install-server.sh" "$tmp" ;;
  *) echo 'Usage: ./install.sh [--server-only | --vscode | --server-vsix | --with-server]' >&2; exit 1 ;;
esac
