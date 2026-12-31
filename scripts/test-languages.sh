#!/bin/bash
# Local only. Never replace the developer's installed binary, profile or cache.
set -euo pipefail
cd "$(dirname "$0")/.."
export GOWORK=off
source scripts/rust-env.sh
export ONE_LSP_TEST_RUST="$ONE_LSP_RUST_EMBEDDED"
work=$(mktemp -d "${TMPDIR:-/tmp}/one-lsp-test.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
export ONE_LSP_INDEX_CACHE="$work/cache"
export LSP_BINARY="$work/one-lsp"
# Install only the locked JSON-RPC test dependency, outside the checkout.
cp integration/package{,-lock}.json "$work/"
npm --prefix "$work" ci --ignore-scripts --no-fund --no-audit
export NODE_PATH="$work/node_modules"
flags=(-count=1)
if [[ ${ONE_LSP_TEST_RACE:-0} == 1 ]]; then flags+=(-race); fi
go test "${rust_flags[@]}" -timeout=180s "${flags[@]}" ./... github.com/microsoft/typescript-go/one-lsp-bridge
go build "${rust_flags[@]}" -trimpath -buildvcs=false -o "$LSP_BINARY" ./cmd/one-lsp
"$LSP_BINARY" --self-test
node --test --test-concurrency=2 --test-timeout=90000 vscode/test/*.test.js integration/test/*.test.js
if [[ -n ${ONE_LSP_TEST_PROJECTS:-} ]]; then
  node integration/test/navigation-projects.js "$ONE_LSP_TEST_PROJECTS"
fi
if [[ -n ${ONE_LSP_TEST_BUILD_PROJECTS:-} ]]; then
  node integration/test/build-projects.js "$ONE_LSP_TEST_BUILD_PROJECTS"
fi
if [[ ${ONE_LSP_TEST_IMPORTS:-0} == 1 ]]; then
  ./scripts/test-build-imports.sh "${ONE_LSP_TEST_BUILD_PROJECTS:?native import requires pinned checkouts}"
fi
if [[ ${ONE_LSP_TEST_COMPILE:-0} == 1 ]]; then
  node integration/test/compiled-projects.js
fi
