# One LSP

[中文指南](README.zh-CN.md) · [Install in VS Code](https://github.com/polymorphicat/one-code/tree/dev) · [Language coverage](docs/language-features.md) · [Report a bug](https://github.com/polymorphicat/one-lsp/issues/new/choose)

One LSP is a local language server for mixed-language projects. Open a Go caller, follow a configured HTTP route to a Kotlin handler, then jump to the Go implementation of its gRPC dependency. The [example](examples/rpc) works without starting any of those services.

**Developer preview · 0.27.2 · macOS and Linux**
One process can serve several trusted VS Code windows and isolated, read-only review sessions. Saved files can share index data. Unsaved edits belong to the client that sent them. The server runs its language engines in process.

## Try the cross-language example

Install from the **dev** branch of [One Code](https://github.com/polymorphicat/one-code/tree/dev). It pins the matching Core and server. Use Git, Go 1.26+, a C compiler, Node.js 22+, npm, unzip and VS Code 1.82+ with the `code` command. The first build downloads dependencies. On macOS, Xcode Command Line Tools provide the compiler.

```sh
git clone --branch dev https://github.com/polymorphicat/one-code.git
cd one-code
./install.sh
code vendor/one-lsp/examples/rpc
```

1. Reload existing VS Code windows. Review the example before trusting its folder. The default installation enables Go, Java and Kotlin including KTS.
2. Open [checkout/client.go](examples/rpc/checkout/client.go). Press **F12 on the RPC comment** above `http.Get`. The target is `Catalog.item` in [Catalog.kt](examples/rpc/catalog/Catalog.kt). F12 on the HTTP call itself still follows the local Go symbol.
3. Follow the RPC comment above `pricing.quote` to [Quote](examples/rpc/pricing/server.go). Click **One LSP** in the status bar for the file version, index activity and memory. [How RPC bindings work](docs/rpc.md).

For other projects, choose packages with `./install.sh typescript python rust` or install all thirteen with `./install.sh --all`. Installing a subset leaves other installed extensions in place. Other active language services can also contribute results.

## What to expect

| Area | Current support |
| --- | --- |
| Languages | Go, Java, Kotlin / KTS, Scala / sbt, TypeScript / TSX, JavaScript / JSX, Python, C, C++, C#, PHP and Shell |
| Editing | Go to definition, references, hover, context-aware completion, formatting, declaration highlighting and rename preview. Check the proposed edits, particularly around generated code and dynamic dispatch. |
| Builds | Static navigation for common Go modules, Maven, Gradle, sbt, CMake and Cargo inputs. Explicit Maven or Gradle import runs project code. |
| Diagnostics | Scope varies by language and available dependencies. Some checks cover only selected patterns. Use your build and test suite before merging. |
| Resources | On-demand source loading, optional local SQLite caching, shared saved-file scans and per-session edits. Snapshot clients operate on their own supplied revision. |
| Interface | English, 简体中文, Español, Português (Brasil), 日本語 and Deutsch. The VS Code extension follows the display language of each window. |

See the [0.27 type checks and real-project tests](docs/diagnostics.md#027-新增检查), [0.26 editing and memory measurements](docs/editing-026.md) and the [0.25 comparison on 13 real projects](docs/editing-performance.md). The [per-language comparisons](docs/language-features.md) show exact examples, misses and limits. The [performance report](docs/language-performance.md) describes separate runs against other servers. Neither a successful example nor a silent diagnostic response guarantees compiler equivalence.

## Run the server directly

From this checkout on `dev`, install just the server with Go and a C compiler. The default installation directory is `~/.local/share/one-lsp`.

```sh
./install.sh
lsp="$HOME/.local/share/one-lsp/one-lsp"
"$lsp" --version
"$lsp" --self-test
"$lsp" service ensure
"$lsp" service status
```

An LSP client can start `"$lsp" --stdio` for a dedicated process. Pass an array of language IDs in `initializationOptions.languages`. Omission selects Go, Java and Kotlin. An empty array selects none. Use `--stdio --snapshot` for [read-only revisions](docs/snapshots.md).

A local build with Cargo and rustc 1.98+ can embed rust-analyzer libraries. Install `rust-src` for standard library analysis. Set `ONE_LSP_RUST=1` to require this build or `ONE_LSP_RUST=0` for lightweight Rust support. The optional compiler driver has [separate requirements](docs/diagnostics.md).

## Updates and data

- Run `git pull --ff-only` and `./install.sh --server-only` in One Code to update just the shared service. Run the full install and reload windows for extension changes. Compare `--version` with `service status` to check the installed binary and live daemon. [Version and session behavior](docs/sessions.md).
- `service stop` stops the shared process. Active clients can reconnect and restart it. Closing a client releases its references. The shared daemon exits 30 seconds after the last workspace or snapshot disconnects. Clients can start it again with `service ensure`.
- Review [trust, downloads and local data](SECURITY.md) before opening a project. Automatic JVM source lookup can send allowlisted dependency coordinates to Maven Central or Google Maven. Disable it with `one-lsp.autoDownloadSources`.

## Development

Read [CONTRIBUTING.md](CONTRIBUTING.md) for local tests, [the source map](docs/cleanup-report.md) for code layout and [the preview checklist](docs/public-preview.md) for release work. Detailed guides are currently in Chinese.

[MIT](LICENSE) covers One LSP's own code. See [credits and third-party notices](THIRD_PARTY.md) for dependencies, interface references, benchmarks and test projects.
