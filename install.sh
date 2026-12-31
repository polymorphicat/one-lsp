#!/bin/bash
# Build and install the standalone One LSP service.
set -euo pipefail
base="$(cd "$(dirname "$0")" && pwd)"
if [ "$#" -gt 1 ] || { [ "$#" = 1 ] && [ "$1" != --server-only ]; }; then
  echo 'Usage: ./install.sh [--server-only]' >&2
  echo 'VS Code extensions are available from https://github.com/polymorphicat/one-code/tree/dev' >&2
  exit 1
fi
tmp="$(mktemp -d "${TMPDIR:-/tmp}/one-lsp-install.XXXXXXXX")"
trap 'rm -rf -- "$tmp"' EXIT
"$base/scripts/build-server.sh" "$tmp"
"$base/scripts/install-server.sh" "$tmp"
