# shellcheck shell=bash
# Sourced from the repository root by the build and test scripts.
# The release archive is linked into the Go host. Cargo is a build-time
# dependency only, never a subprocess of a running language service.
rust_manifest=internal/rust/engine/Cargo.toml
rust_flags=(-mod=readonly)
export ONE_LSP_RUST_EMBEDDED=0
export ONE_LSP_TEST_BORROW=0
if [[ ${ONE_LSP_RUSTC:-0} == 1 ]]; then
  if [[ ${ONE_LSP_RUST:-auto} == 0 ]]; then echo "ONE_LSP_RUSTC=1 requires embedded Rust" >&2; exit 1; fi
  export ONE_LSP_RUST=1
fi
case "${ONE_LSP_RUST:-auto}" in
  0) return ;;
  1|auto) ;;
  *) echo 'ONE_LSP_RUST must be 0, 1 or auto' >&2; exit 1 ;;
esac

rust_host_ready() {
  [[ $(go env GOOS) == "$(go env GOHOSTOS)" && $(go env GOARCH) == "$(go env GOHOSTARCH)" ]] || return 1
  command -v cargo >/dev/null && command -v rustc >/dev/null || return 1
  rustc --version | awk -F'[ .]' '$1=="rustc" && ($2>1 || ($2==1 && $3>=98)) { ok=1 } END {exit !ok}'
}
if ! rust_host_ready; then
  if [[ ${ONE_LSP_RUST:-auto} == 1 ]]; then
    echo 'Embedded Rust analysis requires native Cargo and rustc 1.98+.' >&2
    exit 1
  fi
  echo 'Building with lightweight Rust navigation and diagnostics only. Set ONE_LSP_RUST=1 to require full embedding.' >&2
  return
fi
export CARGO_TARGET_DIR="${CARGO_TARGET_DIR:-$PWD/internal/rust/engine/target}"
cargo build --release --locked --manifest-path "$rust_manifest"
export LIBRARY_PATH="$CARGO_TARGET_DIR/release${LIBRARY_PATH:+:$LIBRARY_PATH}"
# Go does not track changes to external .a files in its link cache.
archive_id=$(cksum < "$CARGO_TARGET_DIR/release/libone_lsp_rust.a" | awk '{print $1}')
rust_flags+=(-tags=rust_analyzer "-ldflags=-s -w -X github.com/polymorphicat/one-lsp/internal/rust.archiveID=$archive_id")
export ONE_LSP_RUST_EMBEDDED=1

if [[ ${ONE_LSP_RUSTC:-0} == 1 ]]; then source scripts/rustc-env.sh; fi
