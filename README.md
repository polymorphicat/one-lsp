# One LSP

[中文指南](README.zh-CN.md) · [Benchmarks](#benchmarks) · [Language coverage](bench/navigation/README.md) · [Report a bug](https://github.com/polymorphicat/one-lsp/issues/new/choose)

The **VS Code extension** (`polymorphicat.one-code`) lives in [polymorphicat/one-code](https://github.com/polymorphicat/one-code). [Installation guide](https://github.com/polymorphicat/one-code#install-one-extension) · [Extension source](https://github.com/polymorphicat/one-code/tree/main/vscode-client)

One LSP is a local language server for mixed-language projects. Open a Go caller, follow a configured HTTP route to a Kotlin handler, then jump to the Go implementation of its gRPC dependency. The [example](examples/rpc) works without starting any of those services.

**Developer preview · Source build after 0.28.0 · Windows, macOS and Linux**

The source tree supports **27 languages**, counting Kotlin and KTS together. **Ten are opt-in navigation previews**. Ruby, Swift, R, SQL, PowerShell, Perl, Elixir, Haskell, Julia and Clojure use built-in syntax and workspace bindings. They support selected definitions and references, with syntax diagnostics and limited completion. Rename is limited to uniquely resolved exports, with further checks for each language. [Supported constructs and limits](docs/language-preview.md) · [Tests on real projects](bench/results/language-wave/README.md)

The released 0.28.0 server supports the earlier 17 languages. To try the ten previews, build this checkout and select it in a client that enables the new language IDs. The existing 0.28.0 download does not include them.

One process can serve several trusted VS Code windows and isolated, read-only review sessions. Saved files can share index data. Unsaved edits belong to the client that sent them. The server runs its language engines in process.

## Benchmarks

[Full report](bench/results/0.28.0/REPORT.md) · [Navigation cases](bench/results/0.28.0/NAVIGATION.md) · [Download the offline explorer](bench/results/0.28.0/explorer.html?raw=1) · [Reproduce](bench/README.md)

**One LSP 0.28.0** reached the first verified definition sooner in **7/8** single-project cold comparisons and used less peak RSS in **7/8**. ZLS was faster and used less memory on the Zig project. The two mixed workloads compare one multi-root process with four concurrent native servers. Each side must find a correct target in every root.

![Cold time to the first correct definition and process-tree memory for eight projects and two mixed workloads](bench/results/0.28.0/overview.svg)

Each point is the median of three runs on Linux x86-64 with 4 CPUs and 32 GiB. The client sends LSP requests directly, starting the clock at `initialize`. Cold runs use fresh application caches. OS pages and compiler dependencies may be warm. RSS includes child processes and may count shared pages twice.

<details>
<summary>Cold and warm starts, editing latency and sample sizes</summary>

Each pair reads One LSP / native in milliseconds. Edit latency ends when the outline shows the new revision. The last two columns use verified edits from the cold trials, with 150 sent per side. A dash indicates an unavailable measurement.

| Project | First hit, cold | First hit, warm | Edit P95 | Verified edits |
| --- | ---: | ---: | ---: | ---: |
| Kubernetes · Go | 711.8 / 25,355.0 | 1,792.9 / 35,442.6 | 12.9 / 18.7 | 150 / 150 |
| VS Code · TypeScript | 145.5 / 32,801.7 | 188.2 / 42,489.8 | 57.7 / 23.3 | 150 / 150 |
| Tokio · Rust | 14,474.5 / 26,391.9 | 11,862.1 / 18,544.5 | 26.5 / 55.5 | 150 / 150 |
| Django · Python | 119.0 / 3,250.0 | 165.8 / 2,934.8 | 89.6 / 66.0 | 150 / 150 |
| ZLS · Zig | 198.9 / 109.5 | 75.0 / 165.5 | 31.2 / 17.0 | 150 / 150 |
| Kong · Lua | 80.0 / 22,961.1 | 47.8 / 18,493.7 | 19.2 / 3,149.7 | 150 / 149 |
| Pub · Dart | 240.8 / 5,204.7 | 54.4 / 968.5 | 57.8 / 1,615.9 | 150 / 150 |
| CodeNarc · Groovy (PR 120) | 44.0 / 13,044.6 | 63.6 / 16,788.1 | 5.4 / 54.8 | 150 / 150 |
| Go + TS + Rust + Python | 12,547.4 / 49,954.2 | 14,034.0 / 98,495.9 | 29.2 / 53.4 | 150 / 150 |
| Zig + Lua + Dart + Groovy | 221.3 / 74,175.0 | 183.8 / 25,847.1 | 56.8 / 1,405.2 | 150 / 148 |

</details>

**Workspace search.** In the [100-search replay](bench/results/0.28.0/REPORT.md#workspace-search-at-the-declaration), the exact declaration appeared once in every response for VS Code, Tokio and Kong. Searches repeat 11, 13 and 13 distinct targets respectively. With two additional TypeScript samples and both indexing modes, that covers 1,000 requests at 206 distinct positions. Other overloads may appear alongside the target.

Each VS Code trial also searched for the same 11 names after 50 edits. The timed search requires the name and target file. Latencies below use verified responses in milliseconds, including queue time.

| Start | Server | Search hits | Search P95 | Search P99 | Definition P95 | References P95 |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| Cold | One LSP | 300/300 | 283.8 | 5,459.6 | 3,560.2 | 13,359.2 |
| Cold | typescript-language-server | 300/300 | 6,332.2 | 7,591.9 | 1,999.2 | 3,034.1 |
| Warm | One LSP | 300/300 | 214.8 | 1,508.9 | 2,668.8 | 10,500.1 |
| Warm | typescript-language-server | 300/300 | 6,257.7 | 8,836.0 | 1,439.4 | 2,369.6 |

Cold search P99 still exceeded five seconds. The native server had lower P95 for definitions and references. Reference timing requires a known caller. The [separate agreement test](bench/results/0.28.0/REPORT.md#cross-file-navigation) compares whole result sets.

**[TypeScript navigation follow-up](bench/results/ts-navigation/README.md) · unreleased.**
All values below are P95 in milliseconds. We reran all three servers on one host.
Cold and warm each pool six runs of 100 requests per method over 11 positions,
including queue time. Serial A and B each cover 100 distinct positions per run
over three runs. The tables above retain the original release measurements.

| Workload | Def · 0.28.0 | Def · local | Def · native | Refs · 0.28.0 | Refs · local | Refs · native |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Cold | 2,233.9 | 329.6 | 1,374.1 | 13,246.0 | 1,680.7 | 1,912.4 |
| Warm | 1,976.8 | 332.4 | 1,822.8 | 8,658.6 | 1,147.4 | 2,671.1 |
| Serial A | 443.1 | 415.0 | 304.1 | 7,194.9 | 5,565.2 | 3,195.3 |
| Serial B | 504.8 | 411.8 | 302.9 | 7,484.6 | 6,293.1 | 2,841.0 |

The local build had lower P95 in bursts. The native server still had lower
serial P95 and lower burst **reference P99** (8.0 vs 13.9 s cold, 8.5 vs
10.3 s warm). The local build preserved every previous range in all 3,600
navigation replies. It recovered nine distinct locations in 19 replies,
all confirmed by the native server. The [report](bench/results/ts-navigation/README.md)
breaks down first lookups, repeats, remaining disagreements and process-tree RSS.

**What counts as correct?** In 0.28.0 all 480 [fixed cases](bench/results/0.28.0/NAVIGATION.md) matched the expected set in both loading modes, including 90 empty answers and 102 multi-target answers. A separate set of [246 checks on 17 upstream projects](bench/results/0.28.0/REPORT.md#real-projects-in-every-language) also passed in each mode.

Both modes matched the expected sets of workspace targets at [745 TypeScript positions](bench/results/0.28.0/REPORT.md#checking-uses-found-through-typescript-references) selected from earlier disagreements in VS Code. Of these, 59 refer to bundled library definitions outside the project. This is a regression set. The [larger paired samples](bench/results/0.28.0/REPORT.md#cross-file-navigation) measure agreement, which varies by language. The servers differ in type coverage, diagnostics and indexing scope. Groovy uses a [PR build](bench/results/0.28.0/REPORT.md#groovy-controls).

[Earlier completion tests on 13 projects](docs/editing-026.md) · [Earlier workload](integration/benchmark/editing.md) · [Navigation benchmarks](docs/language-performance.md) · [Try the example](#try-the-cross-language-example)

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
| 0.28.0 languages | Go, Java, Kotlin / KTS, Scala / sbt, Groovy, TypeScript / TSX, JavaScript / JSX, Python, C, C++, C#, Rust, PHP, Shell, Dart, Lua and Zig |
| [Preview languages](docs/language-preview.md) | Ruby, Swift, R, SQL, PowerShell, Perl, Elixir, Haskell, Julia and Clojure. Opt in with `initializationOptions.languages`. |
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
