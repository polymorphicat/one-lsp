# One LSP

[中文指南](README.zh-CN.md) · [Install in VS Code](https://github.com/polymorphicat/one-code/tree/dev) · [Language coverage](docs/language-features.md) · [Report a bug](https://github.com/polymorphicat/one-lsp/issues/new/choose)

One LSP is a local language server for mixed-language projects. Open a Go caller, follow a configured HTTP route to a Kotlin handler, then jump to the Go implementation of its gRPC dependency. The [example](examples/rpc) works without starting any of those services.

**Developer preview · Client 0.27.3 · Server 0.27.2 · macOS and Linux**
One process can serve several trusted VS Code windows and isolated, read-only review sessions. Saved files can share index data. Unsaved edits belong to the client that sent them. The server runs its language engines in process.

## Try the cross-language example

[One LSP Client](vscode) connects VS Code to a local server. The 13-language client from [One Code](https://github.com/polymorphicat/one-code/tree/dev) includes no server executable. If you already have One LSP, use `./install.sh --client-only` in One Code. The default path is `~/.local/share/one-lsp/one-lsp`. Set `one-lsp.serverPath` in VS Code user settings to an absolute path for another installation.

For a new installation, the command below installs two independent extensions, Client and [One LSP Server](vscode-server). The latter installs the shared executable on first trusted activation if missing. Building both requires Git, Node.js 22+, npm, unzip, Go 1.26+, a C compiler and VS Code 1.82+ with the `code` command. Client-only builds can skip Go and the C compiler.

```sh
git clone --branch dev https://github.com/polymorphicat/one-code.git
cd one-code
./install.sh --with-server
code vendor/one-lsp/examples/rpc
```

1. Reload existing VS Code windows. Review the example before trusting its folder. The 13-language client enables both Go and Kotlin for this example.
2. Open [checkout/client.go](examples/rpc/checkout/client.go). Press **F12 on the RPC comment** above `http.Get`. The target is `Catalog.item` in [Catalog.kt](examples/rpc/catalog/Catalog.kt). F12 on the HTTP call itself still follows the local Go symbol.
3. Follow the RPC comment above `pricing.quote` to [Quote](examples/rpc/pricing/server.go). Click **One LSP** in the status bar for the file version, index activity and memory. [How RPC bindings work](docs/rpc.md).

To narrow the selection, change `one-lsp.bundledLanguages` in user settings and reload. Disable any older One Code language packs to avoid duplicate snippets. Other active language services can also contribute results.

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

- Run `git pull --ff-only` and `./install.sh --server-only` in One Code to update just the shared service. For a Server extension update, run **One LSP Server: Install or Update** and confirm before replacing an existing executable. Reload windows after client updates. Compare `--version` with `service status` to check the installed binary and live daemon. [Version and session behavior](docs/sessions.md).
- `service stop` stops the shared process. Active clients can reconnect and restart it. Closing a client releases its references. The shared daemon exits 30 seconds after the last workspace or snapshot disconnects. Clients can start it again with `service ensure`.
- Review [trust, downloads and local data](SECURITY.md) before opening a project. Automatic JVM source lookup can send allowlisted dependency coordinates to Maven Central or Google Maven. Disable it with `one-lsp.autoDownloadSources`.

## Development

Read [CONTRIBUTING.md](CONTRIBUTING.md) for local tests, [the source map](docs/cleanup-report.md) for code layout and [the preview checklist](docs/public-preview.md) for release work. Detailed guides are currently in Chinese.

[MIT](LICENSE) covers One LSP's own code. See [credits and third-party notices](THIRD_PARTY.md) for dependencies, interface references, benchmarks and test projects.
