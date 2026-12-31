# Standalone preview releases

Ordinary branch pushes and pull requests do not build binaries. Push an annotated `vMAJOR.MINOR.PATCH` tag that matches `internal/server/status.go` to run the [release workflow](../.github/workflows/release.yml). A manual dispatch also requires a tag ref. Dispatch is available once the workflow is on the default branch.

Each job produces a ZIP with one executable and `THIRD_PARTY_NOTICES.txt`. The six targets are `darwin`, `linux` and `win32` paired with `x64` and `arm64`. Native jobs run the CLI version check, snapshot self-test and concurrent client tests without an editor. Windows arm64 is cross-compiled and receives an architecture check. Only the final publish job has permission to create a GitHub prerelease. It waits for all builds and includes a `SHA256SUMS` file. Never change published artifacts in place. Clients pin their bytes.

## Manual build

Use the same toolchains and target names as the workflow. For example, on Linux x64 with a supported Rust toolchain, from a clean checkout of the release commit, run the following commands.

```sh
ONE_LSP_RUST=1 ./scripts/build-server.sh build
build/one-lsp --version
build/one-lsp --self-test
npm --prefix integration ci --ignore-scripts
LSP_BINARY="$PWD/build/one-lsp" node --test integration/test/service.test.js
python3 scripts/package-release.py linux-x64 build packages
```

Verify the target, version, licenses and relevant native or cross-build limitations for every platform. Collect the ZIPs in `packages` and run the final workflow checksum command there. For a manual release without Actions, check for automatic tag workflows first. If one is active, disable it before pushing a tag or creating a release that creates the tag. Restore it after verifying the release. The first manual preview, `v0.27.3`, predates the workflow.

In [One Code](https://github.com/polymorphicat/one-code/tree/dev), align the submodule, run `node scripts/pin-server.mjs /path/to/SHA256SUMS` with the reviewed checksums, then run `npm run vsix`. The resulting `one-lsp.vsix` is platform independent. It carries only the per-platform hashes and version, never a server executable. Run `node scripts/test-vsix.cjs one-lsp.vsix /path/to/one-lsp-linux-x64.zip` on the matching platform before publishing. The test checks the same archive digest as the shipped extension.

After publishing, unpack the VSIX into a scratch directory and run `node scripts/test-server-download.cjs /path/to/unpacked-vsix` to test downloading, installing and reusing the released server. An optional second argument selects a local copy of the release ZIP. Do not publish the extension before the pinned server downloads are available.
