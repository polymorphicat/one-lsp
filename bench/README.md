# Reproduce the One LSP benchmark

[0.29.0 coverage across 27 languages](results/0.29.0/coverage/REPORT.md) · [TypeScript latency and idle memory](results/0.29.0/ts-navigation/README.md) · [0.28.0 baseline results](results/0.28.0/REPORT.md) · [Target sets](navigation/README.md) · [Selection and scoring](accuracy/README.md) · [Workload](performance/README.md)

The client talks LSP over standard input and output. It never opens an editor.
One LSP serves one project at a time, then four workspace folders in a single
process. Each native server runs on its own project. In mixed runs all four
native process trees run concurrently.

The table below describes the 0.28.0 baseline. For the expanded 0.29.0 suite, see the [source checks, edit and session tests](navigation/README.md#verify-the-0290-report-offline).

| Question | Evidence |
| --- | --- |
| Is one result always enough? | [480 handwritten requests](navigation/README.md) require zero, one or multiple targets. The [source projects](navigation/testdata) cover all 17 languages, KTS and four build scripts. Workspaces, snapshot overlays and pinned revisions each repeat all 380 pre-edit queries in fresh processes per mode. |
| Do those bindings work outside the fixtures? | [Cross-file edits](navigation/sites.json) in 17 pinned upstream projects. Each command runs first in its own process, then the client changes the name and undoes the change. |
| Can the server navigate these symbols? | Two seeded samples of 800 queries each in eight pinned projects. Within each sample every site has a distinct cross-file destination in its project. The report measures overlap across samples. The native response can itself be wrong. |
| Can one binding have two source positions? | [492 queries](navigation/README.md#multiple-locations-in-real-source) from VS Code, Tokio, Django and Kong check assignments, constructors, signatures, macros and conditional exports. |
| Can we navigate from disputed reference sites? | [745 extra VS Code positions](navigation/README.md#vs-code-receiver-and-documentation-checks) cover union calls, documented names and library-only targets. An independent TypeScript checker verifies the frozen set. |
| Can stale links survive an edit? | Change the name, restore it, empty the target in memory and close the target. Repeat with a sibling file held open. A stale or extra location fails the run. |
| Does workspace search find the declaration? | [Name and position checks](performance/README.md#checking-declaration-locations) replay the 100 searches in each TypeScript, Rust and Lua workload in both indexing modes. Two additional TypeScript samples test 100 targets each. The check records the exact token range and rank among results. |
| Will a quick answer be useful? | Verify the startup target before crediting the time. Publish counts for valid, empty, mismatched, failed and timed-out replies alongside P50, P95 and P99. |
| What happens under load? | Open 20 real files, send 50 unsaved edits and issue 100 requests for each of four operations, with up to eight requests in flight. Sample RSS of each process and its descendants. Compare cold and warm restarts separately. |
| How broad is the editing check? | All 17 languages run the same 25 checks, including rename, formatting, completion, diagnostics, negative cases and 120 edits per language. A second workload changes the text 12,000 times per language and records index, RSS, Go and Rust heap samples. Bounded runs cannot exclude a long-term leak. |

Project versions are locked for the [eight paired workloads](projects.lock.json)
and [nine additional repositories](navigation/repositories.lock.json). See the
[tool versions](tools.lock.json). The two mixed groups are Kubernetes,
VS Code, Tokio and Django, then ZLS, Kong, Pub and CodeNarc. These multi-root
runs do not model a common build graph. All projects use public source trees.
The report links to the selected revisions and states the tool versions and
the coverage limits. Running these measurements does not require an agent.

## Run from the repository root

With the tools below on `PATH` and a clean checkout, the following command
fetches and verifies source snapshots, fetches pinned Cargo dependencies,
builds the server, runs the comparisons and writes the report. Use a disposable
directory on an otherwise idle Linux x86-64 host. Allow several hours, ample
space for the compiler caches and at least 16 GiB of available memory.

```sh
work="$(mktemp -d)"
export GOMAXPROCS=4
timeout -k 30s 20h python3 -B bench/suite.py --sources "$work/sources" --out "$work/results"
```

Read `$work/results/REPORT.md`. Open `explorer.html` locally for the offline
English and Chinese report. It shows per-trial RSS traces, navigation scores,
editing checks and latency with both full and verified samples. The SVG shows medians across three repetitions. Each side goes first
in alternating repetitions. A cold run gets fresh application state. The
successive warm run starts new processes against that state. Compiler and OS
caches can remain warm throughout. The measured process trees include native
workers. Summed RSS can double-count shared pages.

For a quick integration run, use `--repetitions 1`. To use an existing build,
pass `--one-lsp "$BIN" --revision "$(git rev-parse HEAD)"` from the matching
checkout. Prepare sources once using `--phase prepare`. Reuse them with
`--offline` after installing toolchains and fetching all dependencies. This
option skips fetching inputs. Use a network-isolated machine if required.
Phases can be resumed with the identical binary and tool versions, for example
`--phase performance report`. Local `logs/` directories may contain private
paths. Exclude them, executables, dependency caches and input trees from
published reports.

## Tools

The recorded host used Python 3.12.14, Node.js 24.22.3, Go 1.27.5, Rust 1.100.1,
OpenJDK 21.0.13 and Dart 3.14.5. Start with these runtimes, a C/C++ toolchain,
Git, curl, npm, rustup, tar and GNU coreutils. Install a matching
[Dart SDK](https://dart.dev/get-dart/archive) and keep its `bin` on `PATH`.
The following commands install benchmarking tools into a new directory,
apart from Rust components for the selected toolchain. Each external tool
and its dependencies are subject to their own licenses.

```sh
tools="$(mktemp -d)"
python3 -m venv "$tools/env"
. "$tools/env/bin/activate"
python3 -m pip install psutil==7.2.2 ziglang==0.17.1
zigdir="$(python3 -c 'import pathlib,ziglang;print(pathlib.Path(ziglang.__file__).parent)')"
export GOBIN="$tools/bin" RUSTUP_TOOLCHAIN=1.100.1
mkdir -p "$GOBIN" "$tools/zls" "$tools/lua"
go install golang.org/x/tools/gopls@v0.25.0
rustup component add --toolchain 1.100.1 rust-src rust-analyzer
export RUST_SRC_PATH="$(rustc --print sysroot)/lib/rustlib/src/rust/library"
npm install --prefix "$tools/node" --ignore-scripts --no-audit --no-fund \
  typescript-language-server@6.1.0 typescript@5.9.3 pyright@1.1.414
curl -fLsS --max-time 120 -o "$tools/zls.tar.xz" \
  https://github.com/zigtools/zls/releases/download/0.17.1/zls-x86_64-linux.tar.xz
curl -fLsS --max-time 120 -o "$tools/lua.tar.gz" \
  https://github.com/LuaLS/lua-language-server/releases/download/3.19.4/lua-language-server-3.19.4-linux-x64.tar.gz
echo "ea33f60cf1dc01bffd8c3894ebbef1979268b4e3377851fa1beb5366d369c183  $tools/zls.tar.xz" | sha256sum -c - &&
  tar xf "$tools/zls.tar.xz" -C "$tools/zls"
echo "a43117ea088ff99c5b312e57c2d491d5fe4d31c9014550778d95aee1e356a558  $tools/lua.tar.gz" | sha256sum -c - &&
  tar xf "$tools/lua.tar.gz" -C "$tools/lua"
python3 -B bench/groovy_server.py "$tools/groovy"
export PATH="$tools/bin:$tools/node/node_modules/.bin:$zigdir:$tools/zls:$tools/lua/bin:$tools/groovy/bin:$PATH"
```

The Groovy comparator uses [Groovy Language Server PR 120](https://github.com/GroovyLanguageServer/groovy-language-server/pull/120)
at a pinned commit. The [helper](groovy_server.py) checks the source and five
dependency archives, then invokes `javac` without annotation processing.
The report distinguishes this candidate from the upstream default branch.
No Gradle build or Groovy script is run by the harness.

## Extra checks and longer runs

Use the same executable as the main run. If the suite built it on Linux,
set `ONE_LSP="$work/results/bin/one-lsp"`. If you supplied `--one-lsp`,
use its absolute path.

The [additional replays](accuracy/README.md#additional-projects) exercise
Groovy overlays and C++ call sites. An optional source-only Zig replay
checks how workspace scope affects reference counts. Run it before the report
phase with the same inputs and binary. The original scores remain unchanged.

```sh
timeout 2h python3 -B bench/accuracy/zig_source.py --sources "$work/sources" \
  --one-lsp "$ONE_LSP" --out "$work/results/zig-source"
```

Run `--phase soak` to repeat 12,000 edits for each language and 120,000 each
for TypeScript and Rust. The longer series follows an early increase in RSS in
short tests with these two engines. To inspect a series separately, choose any
multiple of 12 for `--rounds`.

```sh
python3 -B bench/contracts.py --one-lsp "$ONE_LSP" --out "$work/longer" \
  --rounds 120000 --distinct-edits --languages typescript rust
```

### Independent Go bindings

Run this after both samples of reference requests and before generating
the final report. Use the same Linux amd64 Go toolchain with cgo enabled.
This probe is independent of the timed trials.

```sh
timeout 90m python3 -B bench/accuracy/go_bindings.py --sources "$work/sources" \
  --one-lsp "$ONE_LSP" --out "$work/results"
python3 -B bench/report.py --results "$work/results"
```

The [checker](accuracy/gobind) uses `go/types` without importing the One LSP
server. It resolves physical UTF-16 positions in Kubernetes, including test
packages, nested modules, workspace members and vendored source. It checks
bodies only in packages with sampled uses, reads the Go SDK from source,
tolerates unused imports and uses `FakeImportC`. It neither runs project
builds nor models generated cgo bindings.

For every query, it checks the union of returned references. Where gopls
reports additional locations it also checks One LSP's associated calls.
A shared declaration, compatible method sets and a compatible *different*
instantiation of a generic type are separate outcomes. None establishes
runtime dispatch. The compressed audit stores the results in [probe order](accuracy/go_bindings.py)
and records a digest of that input. Offline regeneration verifies the order,
counts and input identities. Rerun the checker to verify the type bindings
from source. Uses missed by both servers remain outside this check.

### Optional shared daemon run on Linux

Fetch [the pinned Kafka checkout](../integration/test/build-projects.json)
with `./scripts/fetch-build-samples.sh "$work/build-samples"` or use an
existing clean checkout. This scenario uses two real socket clients.
Run it separately from timed trials. The client leaves collection and idle exit
to the server. Three disconnect paths run five times each. Include the saved
counters before regenerating the report. The result file must be new.

```sh
npm ci --prefix integration
mkdir -p "$work/results/service"
LSP_BINARY="$ONE_LSP" ONE_LSP_TEST_KAFKA="$work/build-samples/kafka" \
  ONE_LSP_TEST_KAFKA_CYCLES=5 ONE_LSP_TEST_KAFKA_RESULT="$work/results/service/kafka.json" \
  timeout 2h node --test integration/test/kafka-service.js
python3 -B bench/report.py --results "$work/results"
```

## Recheck the published data offline

Install Python and `psutil`. Copy the results to a scratch directory if you
want to preserve the original files. The report generator rechecks plan and
binary identities, response sets, mutation outcomes and memory samples.

```sh
python3 -B -W error -m unittest discover -s bench
python3 -B -W error -m unittest discover -s bench/accuracy
python3 -B -W error -m unittest discover -s bench/navigation
python3 -B -W error -m unittest discover -s bench/performance
copy="$(mktemp -d)"
cp -R bench/results/0.28.0/. "$copy/"
python3 -B bench/report.py --results "$copy"
```
