# One LSP

[中文指南](README.zh-CN.md) · [Benchmarks](#benchmarks) · [Language coverage](bench/navigation/README.md) · [Report a bug](https://github.com/polymorphicat/one-lsp/issues/new/choose)

The **VS Code extension** (`polymorphicat.one-code`) lives in [polymorphicat/one-code](https://github.com/polymorphicat/one-code). [Installation guide](https://github.com/polymorphicat/one-code#install-one-extension) · [Extension source](https://github.com/polymorphicat/one-code/tree/main/vscode-client)

One LSP is a local language server for mixed-language projects. Open a Go caller, follow a configured HTTP route to a Kotlin handler, then jump to the Go implementation of its gRPC dependency. The [example](examples/rpc) works without starting any of those services.

**Developer preview · Server 0.28.0 from source · Windows, macOS and Linux**

The source build supports **17 languages**. One Code 0.27.6 downloads server 0.27.3 for 13 languages. To use Zig, Lua, Dart or Groovy, build the 0.28.0 server and use a client that enables those languages.

One process can serve several trusted VS Code windows and isolated, read-only review sessions. Saved files can share index data. Unsaved edits belong to the client that sent them. The server runs its language engines in process.

## Benchmarks

One LSP **0.26.0** had lower median completion latency after an edit on 12 of 13 projects in this run. Intelephense was faster on Monolog. Each pair below shows **One LSP / reference**. Lower values are better.

| Language · project | Reference | Edit to completion, P50 (ms) | Peak RSS (MiB) |
| --- | --- | ---: | ---: |
| Go · [chi](https://github.com/go-chi/chi/tree/71307f9b7e4e9527638bc951c42b782cd1560331) | gopls | 6.24 / 26.65 | 73.4 / 428.4 |
| Rust · [tokio](https://github.com/tokio-rs/tokio/tree/556820ff84030b37e74e11b86b7733f5795770ea) | rust-analyzer | 65.99 / 77.28 | 537.3 / 1433.4 |
| TypeScript · [VS Code](https://github.com/microsoft/vscode/tree/f1a4fb101478ce6ec82fe9627c43efbf9e98c813) | typescript-language-server | 20.59 / 61.72 | 84.5 / 2199.0 |
| JavaScript · [webpack](https://github.com/webpack/webpack/tree/3612d36e44bda5644dc3b353e2cade7fe442ba59) | typescript-language-server | 26.14 / 41.03 | 91.0 / 559.3 |
| Python · [flask](https://github.com/pallets/flask/tree/49943b5a94413a530761350f04e896f76e8d620e) | Pyright + Ruff | 22.16 / 89.85 | 39.5 / 285.2 |
| C · [cJSON](https://github.com/DaveGamble/cJSON/tree/6d9f2443ab071f86e5d9b43025a40929ec41c46c) | clangd | 81.50 / 138.36 | 44.1 / 173.5 |
| C++ · [fmt](https://github.com/fmtlib/fmt/tree/9c5558403cd34cd812b3add6416bd9faec6f6fb6) | clangd | 67.28 / 1162.54 | 59.3 / 505.3 |
| C# · [Dapper](https://github.com/DapperLib/Dapper/tree/a0407f36ec3feaeee5619b8aab4db7407646618e) | OmniSharp | 108.62 / 205.86 | 65.8 / 467.8 |
| Java · [gson](https://github.com/google/gson/tree/e44a74aa314719656369f5f6773fe0d358f8a8cd) | Eclipse JDT LS | 17.21 / 54.06 | 67.8 / 1087.2 |
| Kotlin · [Spring Petclinic](https://github.com/spring-petclinic/spring-petclinic-kotlin/tree/c8a715b8d1f4cf03b4fee687ea61eed0f3dd26ae) | fwcd Kotlin LS | 4.19 / 596.92 | 31.2 / 1144.0 |
| Scala · [parser-combinators](https://github.com/scala/scala-parser-combinators/tree/1a1b2c0e79cb20039c03d08da07c851bc65f81de) | Dotty + Metals | 15.28 / 935.24 | 38.1 / 392.9 |
| PHP · [monolog](https://github.com/Seldaek/monolog/tree/b68d165f6e9fe355967ea5d59da48cb0985b25bd) | Intelephense | 7.90 / 3.53 | 29.7 / 298.1 |
| Shell · [bats-core](https://github.com/bats-core/bats-core/tree/76427d91811320feb57b36edb6107ef6791af692) | bash-language-server + shfmt | 16.54 / 25.86 | 29.8 / 578.5 |

We ran each server separately on Linux x86-64 (4 cores, 32 GiB), sending LSP requests directly. Latency covers unsaved edits where both servers returned the expected completion, excluding the first case and unchanged repeats. RSS covers the sampled process tree. The separate Ruff and Metals formatting runs are excluded. Each project had one paired run, and servers differ in indexing and type coverage.

Medians can hide slow requests. In a separate 100-edit TypeScript typing test, One LSP took 35.87 ms at P95 and 358.50 ms at worst. The reference took 71.07 ms and 90.33 ms respectively.

[Full results and limitations](docs/editing-026.md) · [Reproduce the benchmark](integration/benchmark/editing.md) · [Navigation benchmarks](docs/language-performance.md) · [Try the example](#try-the-cross-language-example)

## Try the cross-language example

Install the [One Code extension](https://github.com/polymorphicat/one-code/tree/main/vscode-client) on Windows, macOS or Linux. One universal VSIX works on all three platforms. Open a supported file in a trusted workspace. The extension reuses an existing server or asks to download the matching [release ZIP](https://github.com/polymorphicat/one-lsp/releases). It verifies the SHA-256 pinned for the host OS and CPU, checks the version and runs a self-test before installation. Set `one-lsp.serverPath` to select a different absolute path.

Windows, Linux and macOS support x64 and arm64. The shared executable lives at `%LOCALAPPDATA%\one-lsp\one-lsp.exe` on Windows or `~/.local/share/one-lsp/one-lsp` on Unix. It starts on demand. Even with optional per-user registration, signing in does not launch the server. Use **One Code: Uninstall Server** before removing the extension if you want to remove the default executable and registration. Removing the extension alone preserves your server and cache.

To build the extension on macOS or Linux, use Git, Node.js 22+, npm, unzip and VS Code 1.82+ with the `code` command. If a release is unavailable, `./install.sh --server-only` builds and installs the pinned server locally with Go 1.26+ and a C compiler.

```sh
git clone --branch dev https://github.com/polymorphicat/one-code.git
cd one-code
./install.sh
code vendor/one-lsp/examples/rpc
```

1. Reload existing VS Code windows. Review the example before trusting its folder. Enable both Go and Kotlin for this example.
2. Open [checkout/client.go](examples/rpc/checkout/client.go). Press **F12 on the RPC comment** above `http.Get`. The target is `Catalog.item` in [Catalog.kt](examples/rpc/catalog/Catalog.kt). F12 on the HTTP call itself still follows the local Go symbol.
3. Follow the RPC comment above `pricing.quote` to [Quote](examples/rpc/pricing/server.go). Click **One Code** in the status bar for the file version, index activity and memory. [How RPC bindings work](docs/rpc.md).

To narrow the selection, change `one-lsp.bundledLanguages` in user settings and reload. If you previously installed extensions from a different publisher, disable or uninstall those copies before enabling `polymorphicat.one-code`. Existing standalone servers can stay installed. Other active language services can also contribute results.

## What to expect

| Area | Current support |
| --- | --- |
| Languages | Go, Java, Kotlin / KTS, Scala / sbt, Groovy, TypeScript / TSX, JavaScript / JSX, Python, C, C++, C#, Rust, PHP, Shell, Dart, Lua and Zig |
| Editing | [Definition, declaration, type definition, implementation and references](bench/navigation/README.md), hover, completion, formatting, declaration highlighting and rename preview. Check the proposed edits, particularly around generated code and dynamic dispatch. |
| Builds | Static navigation for common Go modules, Maven, Gradle, sbt, CMake, C/C++ compilation databases and Cargo inputs. Explicit Maven or Gradle import runs project code. |
| Diagnostics | Scope varies by language and available dependencies. Some checks cover only selected patterns. Use your build and test suite before merging. |
| Resources | On-demand source loading, optional local SQLite caching, shared saved-file scans and per-session edits. Snapshot clients operate on their own supplied revision. |
| Interface | English, 简体中文, Español, Português (Brasil), 日本語 and Deutsch. The VS Code extension follows the display language of each window. |

See the [0.27 type checks and real-project tests](docs/diagnostics.md#027-新增检查), [0.26 editing and memory measurements](docs/editing-026.md) and the [0.25 comparison on 13 real projects](docs/editing-performance.md). The [0.24 feature comparisons](docs/language-features.md) show examples, misses and limits for the original 13 languages. The [performance report](docs/language-performance.md) describes separate runs against other servers. Neither a successful example nor a silent diagnostic response guarantees compiler equivalence.

## Run the server directly

On macOS or Linux, from this checkout on `dev`, install just the server with Go and a C compiler. The default installation directory is `~/.local/share/one-lsp`.

```sh
./install.sh
lsp="$HOME/.local/share/one-lsp/one-lsp"
"$lsp" --version
"$lsp" --self-test
"$lsp" service ensure
"$lsp" service status
```

An LSP client can start `"$lsp" --stdio` for a dedicated process. Pass an array of [language IDs](docs/navigation.md#支持范围) in `initializationOptions.languages`. Omission selects Go, Java and Kotlin. An empty array selects none. Use `--stdio --snapshot` for [read-only revisions](docs/snapshots.md).

A local build with Cargo and rustc 1.98+ can embed rust-analyzer libraries. Install `rust-src` for standard library analysis. Set `ONE_LSP_RUST=1` to require this build or `ONE_LSP_RUST=0` for lightweight Rust support. The optional compiler driver has [separate requirements](docs/diagnostics.md).

## Updates and data

- Run `git pull --ff-only` and `./install.sh --server-only` in One Code to update just the shared service. To use the version in the updated extension, run **One Code: Update Server** and confirm before replacing an existing executable. Reload windows after client updates. Compare `--version` with `service status` to check the installed binary and live daemon. [Version and session behavior](docs/sessions.md).
- `service stop` stops the shared process. Active clients can reconnect and restart it. Closing a client releases its references. The shared daemon exits 30 seconds after the last workspace or snapshot disconnects. Clients can start it again with `service ensure`.
- Review [trust, downloads and local data](SECURITY.md) before opening a project. Automatic JVM source lookup can send allowlisted dependency coordinates to Maven Central or Google Maven. Disable it with `one-lsp.autoDownloadSources`.

## Development

Read [CONTRIBUTING.md](CONTRIBUTING.md) for local tests, [the source map](docs/cleanup-report.md) for code layout and [the preview checklist](docs/public-preview.md) for release work. Detailed guides are currently in Chinese.

[MIT](LICENSE) covers One LSP's own code. See [credits and third-party notices](THIRD_PARTY.md) for dependencies, interface references, benchmarks and test projects.
