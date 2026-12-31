#!/bin/bash
# Produce the standalone server and its notices in a caller-owned directory.
# GOOS/GOARCH and the C compiler may be set by a cross-build caller.
set -euo pipefail
out="${1:?expected output directory}"
mkdir -p "$out"
out="$(cd "$out" && pwd)"
cd "$(dirname "$0")/.."
export GOWORK=off CGO_ENABLED=1
source scripts/rust-env.sh
binary=one-lsp
if [ "$(go env GOOS)" = windows ]; then binary=one-lsp.exe; fi
go build "${rust_flags[@]}" -trimpath -buildvcs=false -o "$out/$binary" ./cmd/one-lsp
{
  echo 'One LSP'
  cat LICENSE
  echo
  echo 'SQLite amalgamation in go-sqlite3 is in the public domain. https://www.sqlite.org/copyright.html'
  echo 'Go standard library'
  # Homebrew may put the license in the keg above libexec. Some Go
  # distributions omit it entirely. Keep the full upstream notice offline.
  goroot="$(go env GOROOT)"
  go_license="$goroot/LICENSE"
  if [ ! -s "$go_license" ] && [ "${goroot##*/}" = libexec ]; then
    go_license="$goroot/../LICENSE"
  fi
  if [ ! -f "$go_license" ] || [ ! -r "$go_license" ] || [ ! -s "$go_license" ]; then
    go_license=scripts/licenses/Go-LICENSE
  fi
  cat "$go_license"
  go list -mod=readonly -buildvcs=false -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' ./cmd/one-lsp |
    LC_ALL=C sort -u | while read -r module version dir; do
      if [ -z "$module" ] || [ "$module" = github.com/microsoft/typescript-go/one-lsp-bridge ]; then continue; fi
      printf '\n%s %s\nhttps://pkg.go.dev/%s@%s\n' "$module" "$version" "$module" "$version"
      license="$dir/LICENSE"
      if [ ! -f "$license" ]; then license="$dir/LICENSE.md"; fi
      if [ ! -f "$license" ]; then license="$dir/LICENSE-MIT"; fi
      cat "$license"
      if [ -f "$dir/NOTICE" ]; then cat "$dir/NOTICE"; fi
      if [ -f "$dir/NOTICE.txt" ]; then cat "$dir/NOTICE.txt"; fi
    done
  if [[ $ONE_LSP_RUST_EMBEDDED == 1 ]]; then
    cargo metadata --offline --locked --manifest-path "$rust_manifest" --format-version 1 \
      --filter-platform "$(rustc -vV | sed -n 's/^host: //p')" | go run -mod=readonly ./scripts/rust-notices
  fi
} > "$out/THIRD_PARTY_NOTICES.txt"
