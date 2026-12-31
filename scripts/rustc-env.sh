# shellcheck shell=bash
# Optional version-pinned rustc_private integration, sourced by rust-env.sh.
# ABI-sensitive. Do not silently substitute another compiler or spawn rustc
# while serving requests. A matching toolchain must remain installed locally.
export ONE_LSP_SYSROOT="$(rustc --print sysroot)"
driver_lib="$ONE_LSP_SYSROOT/lib"
driver_host=$(rustc -vV | sed -n 's/^host: //p')
driver_dev="${ONE_LSP_RUSTC_DEV:-$driver_lib/rustlib/$driver_host/lib}"
driver_output="$CARGO_TARGET_DIR/release"
case "$(uname -s)" in
  Darwin) driver_suffix=dylib ;;
  Linux) driver_suffix=so ;;
  *) echo 'Embedded rustc currently requires macOS or Linux.' >&2; exit 1 ;;
esac
driver_files=("$driver_lib"/librustc_driver-*."$driver_suffix")
if [[ $(rustc --version | cut -d' ' -f2) != 1.100.1 || ! -f "${driver_files[0]}" ]] || ! compgen -G "$driver_dev/librustc_middle-*.rmeta" >/dev/null; then
  echo 'ONE_LSP_RUSTC=1 requires Rust 1.100.1 with rustc-dev, rust-src and a matching native host.' >&2
  exit 1
fi
driver_name=$(basename "${driver_files[0]}" ".$driver_suffix")
RUSTC_BOOTSTRAP=one_lsp_borrow rustc --edition 2024 --crate-name one_lsp_borrow \
  --crate-type cdylib --emit=obj -O -L "$driver_dev" internal/rust/driver/lib.rs -o "$driver_output/borrow.o"
ar rcs "$driver_output/libone_lsp_borrow.a" "$driver_output/borrow.o"
driver_id=$(cksum < "$driver_output/borrow.o" | awk '{print $1}')
rust_flags=(-mod=readonly -tags=rust_analyzer,rustc_driver
  "-ldflags=-s -w -X 'github.com/polymorphicat/one-lsp/internal/rust.compilerSysroot=$ONE_LSP_SYSROOT' -X github.com/polymorphicat/one-lsp/internal/rust.archiveID=$archive_id-$driver_id -extldflags '-L$driver_lib -l${driver_name#lib} -Wl,-rpath,$driver_lib'")
export ONE_LSP_TEST_BORROW=1
