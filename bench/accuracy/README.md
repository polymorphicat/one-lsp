# Cross-file navigation agreement

These probes compare **what two servers return** for the same LSP queries. A native
response provides a comparison point. A correct alternative, overload, re-export,
or broader source range can disagree. This suite measures navigation only.
See the [benchmark overview](../README.md) for performance and installation details.

## Run

Use Linux, Python 3.12 or newer, `psutil`, and the pinned tools on `PATH`.
The input directory contains clean source snapshots named by their
[project keys](../projects.lock.json). Use the same prepared snapshots as the
performance suite. In particular, preserve the Rust lockfile and Cargo cache.
No editor is involved.

```sh
# Offline tests use tiny synthetic responses and temporary source snippets.
python3 -B -m unittest discover -s bench/accuracy -v

# Run from the repository root. Supply paths to the prepared trees and binary.
export GOPROXY=off CARGO_NET_OFFLINE=true
unset GOWORK
timeout -k 15 7200 python3 -B bench/accuracy/run.py \
  --sources "$SOURCES" --one-lsp "$ONE_LSP" --out "$OUT" --projects go ts rs py zig lua dart gvy

# Recalculate directly from the saved replies, with no running language servers.
python3 -B bench/accuracy/run.py --out "$OUT" --side score --projects go ts rs py zig lua dart gvy
```

Use a subset such as `--projects py` for one language. `--side native` and
`--side one` can be run separately before `--side score`. Keep `--timeout`,
the sources and the plans identical across runs. The default is 90 seconds per
request. The suite rejects mismatched plan bytes, digests of the caller and target
files, timeouts or row counts. Source positions and planned targets are zero-based.
The setup step must verify the rest of each source tree against its pinned commit.

Use `--timings` for [serial query measurements](../performance/README.md#typescript-navigation-regression).
It adds per-pair `requestMs` and local UTF-16 range digests to the raw
log for ordinary navigation replies. Agreement scores still use position
starts. Timings include local validation and exclude digest creation.

Each project produces these files under `$OUT`.

- `summary/KEY.json` records versions, sample sizes, filtered candidate counts,
  native drift, errors, empty sets, micro precision and recall, mean per-symbol
  recall and exact set matches. `nativeDefinitionDrift` lists zero-based query
  indices where an independent native replay disagreed with the sampled target.
- `raw/KEY-{one,native}.json.gz` stores the normalized response sets in plan order.
  Inspect a row with `gzip -dc "$OUT/raw/py-one.json.gz" | jq '.replies[0]'`.
- `logs/` is for local diagnostics. It may contain machine-specific paths and
  is deliberately excluded from the published data.

## How the sample is selected

`plans/KEY.json` and `second/KEY.json` contain two frozen sets of requests.
The native server selected each set using a different seed on the same source
revision. Defects found in both samples informed fixes. Both sets now serve
as regression tests. The report gives their overlap by caller and target.
The standard run repeats forward, reverse, negative, recovery, outline and
workspace search checks with both sets. It measures performance on the first.
Use `--plans bench/accuracy/second` with the individual replay scripts to
select the second set and a separate output folder to preserve the first set.

To inspect how the native server
selects a fresh plan, run the generator separately, for example

```sh
timeout -k 15 3600 python3 -B bench/accuracy/plan.py py \
  --sources "$SOURCES" --out "$REBUILT"
diff -u bench/accuracy/plans/py.json "$REBUILT/plans/py.json"
```

To check the order of the selected calls without launching either server, use
`python3 -B bench/accuracy/plan.py py --sources "$SOURCES" --audit bench/accuracy/plans/py.json`.
The audit verifies the selected positions and rejection count against the seeded
prefix. Only native regeneration can verify the reasons for each rejection.
The Go candidate pass uses `go tool dist list` to recognize platform suffixes.

The generator never launches One LSP. Candidate order is the SHA-256 order of
`seed/project-key/relative-path/line/UTF-16-column`. The seeds are `20261231` and `20270101`. For the first seven projects it checks up to 5,000
**call-shaped ASCII identifiers** followed by `(` on the same line. Simple rules
skip common keywords, declaration prefixes, comment lines, symlink files and
TypeScript declaration files. This lexical pass can include text in strings,
comments and declarations. It does not sample every syntax form, Unicode name,
read access or implicit call. Tests inside the listed directories are eligible.

| Key | Source scope | Reference service |
| --- | --- | --- |
| go | Kubernetes `pkg`, `cmd`, `plugin`, `staging/src/k8s.io` | gopls |
| ts | VS Code `src/vs`, `.ts` | typescript-language-server |
| rs | Tokio `src` directories for tokio, tokio-stream, tokio-util, tokio-test and tokio-macros | rust-analyzer |
| py | Django `django` | Pyright |
| zig | ZLS `src` | ZLS |
| lua | Kong `kong` | Lua Language Server |
| dart | Pub `lib` | Dart SDK language server |
| gvy | CodeNarc `src/main/groovy`, 529 sources | Groovy LS [PR 120](https://github.com/GroovyLanguageServer/groovy-language-server/pull/120) |

Groovy uses the [same seeded ordering](groovy_control.py) over named local imports
and explicit static calls to types with a matching source filename. Of 466 sites,
the first 394 yield 100 unique targets and 294 duplicates. This tests import
navigation and static dispatch. It does not measure arbitrary dynamic DSLs.
The native server reports whole declaration spans. For definitions only, the
client selects the name in the header of a single such range and keeps its
original start in `nativeLocations`. The rule never reads the expected answer.
One LSP positions and reference positions on both sides are left unchanged.
The unmodified default branch stalled on the first references query for
over 120 seconds. Raw failures on the pinned candidate are counted separately.

In addition to checking unmatched references for each project, the Groovy run
reopens **every** One LSP reference in two fresh servers, including the rows
where the control could not answer references. The One LSP round trip must
return only the initial declaration. These checks measure internal consistency.
The native results remain separate. They do not replace the original score.

Go skips source files marked as generated, explicitly build-tagged or suffixed
with a target OS or architecture to avoid switching gopls build targets. Rust
enables all Cargo features with build scripts, proc macros and save checks off.
For Zig the launcher hides the compiler executable from ZLS's `PATH`, disables
build-on-save and provides the Zig standard library location when available.
ZLS can resolve repository-relative imports without running a project build.
In the full pinned checkout ZLS 0.17.1 skips its search for dependants when
the associated build is unresolved. The native reference sample contained
only same-file results. Its cross-file reference recall is therefore undefined.
A difference on that sample need not indicate an error in One LSP.
See [ZLS's candidate selection](https://github.com/zigtools/zls/blob/7ca5d2f35aeb996c7ced24213145bdffa48dd2f1/src/features/references.zig#L380-L386).

LuaLS reads the bundled JSON settings with third-party setup disabled. During
sampling, its definition queries use the preloaded index for closed files. Both
servers still receive identical document opens for the scored replay. Dart uses
relative imports in the original snapshot with analytics suppressed. No `pub get`
or project build is required. These settings constrain the symbols each server
can resolve. A repository-local result may include a checked-in vendor file or
a generated definition even when those files are excluded as caller candidates.

A call site is accepted only if the native server returns **one distinct
repository-local definition in a different file**, unseen for this project.
Identity uses the target location. Different overloads or methods can have the
same name. Selection stops at 100 targets per project. Each rejected candidate
counts once under the first applicable reason, including RPC failures and timeouts.
The sample is conditional on the native server resolving these symbols. It cannot
measure cases where the native server missed a valid target.

## Replay and interpretation

Both servers start a fresh stdio session and open the same known startup anchor.
The native server must answer that control correctly before replay. One LSP uses
on-demand indexing with the index cache disabled. Its control result is recorded
even on a miss. Each distinct caller is opened once and remains open. In plan
order we request `textDocument/definition` and `textDocument/references` with
`includeDeclaration=false` at the caller. The native replay supplies both
reference sets independently of the planned target.

Each match uses the **query index, decoded repository-relative path, zero-based
line and UTF-16 start column**. For a LocationLink we use `targetSelectionRange`.
End columns and response order are ignored. Duplicates are removed per query.
Out-of-tree locations, malformed replies and errors are counted separately.
`references` includes in-file uses. `otherFileReferences` removes every use in
the caller's own file. Large APIs can dominate micro averages.

- Micro precision is the summed intersection size divided by the number of One
  LSP locations. Micro recall uses the number of native locations as denominator.
  A zero denominator produces `null`. Every query contributes independently.
- `macroRecall` averages the recall of each query having a nonempty native set.
  `hit` counts queries with at least one common location. `exact` requires equal
  sets, and `exactNonempty` additionally requires at least one location.
- A native RPC failure, timeout or malformed reply removes that request from the
  denominator. Its failure still appears in the report. An empty native result
  is scored as an empty set. One LSP failures return no matches and lose recall
  for all expected locations. An error cannot score an exact match.

## Optional Zig source-only comparison

`zig_source.py` checks both seeds in a temporary workspace containing only
the pinned ZLS `src/` subtree. It rejects visible `build.zig` files and keeps
the Zig compiler hidden from ZLS 0.17.1. Each server opens all 41 Zig files
before answering the same definition and reference requests. One LSP uses
on-demand indexing. This changes the project scope and lets ZLS follow
loaded dependants. The results are separate from the standard scores.

```sh
timeout -k 15 1200 python3 -B bench/accuracy/zig_source.py \
  --sources "$SOURCES" --one-lsp "$ONE_LSP" --out "$OUT/zig-source"
python3 -B bench/accuracy/zig_source.py --out "$OUT/zig-source" --verify-only
```

Each seed writes normalized replies in `plans.json.gz` or `second.json.gz`
and a matching JSON summary. `differences` lists the zero-based query index
and the locations unique to each side. The offline check verifies the plan,
source manifest, open documents and raw reply hashes, checks that both seeds
used the same binaries, then recomputes all sets. Pass `--one-lsp` during
verification to also check the local binary's digest. No server starts in
verification mode.

## Missing and stale locations

The [mutation pass](strict.py) changes the token and, separately, blanks the
target file in memory. The expected answer is empty unless an independently
[reviewed declaration survives](edit-targets.json). The review is tied to the
repository revision, plan digest, index, complete original query and edit stage.
There is exactly one required start per surviving declaration. An abstention,
duplicate or extra location also fails. The script checks the same site after
restoring the caller and after closing the target. `suite.py` runs it twice with and without an unrelated
open buffer. The [report validator](../analysis.py) additionally requires
in-project targets to resolve in every state where they exist. Kong's external
`cjson` import is checked against a second LuaLS profile with strict paths and
the source manifest. Its default-server disagreement remains in the raw score.

In the second VS Code sample, zero-based query 93 points to the declaration of
[`provideInlayHints`](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/workbench/api/test/browser/extHostApiCommands.test.ts#L1365).
TypeScript 5.9.3 selects the contextual interface signature while both names
match. Editing the name or blanking `vscode.d.ts` leaves the local declaration
at UTF-16 position (1364, 3). Both stages must return that location.
At [query 57](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/workbench/services/userDataProfile/browser/userDataProfileImportExportService.ts#L620),
blanking the class used for narrowing leaves a declared element type,
`IProfileResourceTreeItem`. The only allowed result is its `getContent` method.
A renamed call here still requires an empty answer. The raw summary also
shows the outcome of assuming all edits empty. A broken import
by itself does not establish a new declaration. For example, the first sample's
query 98 must not follow a recovered constraint after the concrete class is
removed. TypeScript recovers `IEditorContribution.dispose` in that state.
The stricter abstention rule is a product choice. Recovery in erroneous
programs is outside this check.

To check all three cases independently with TypeScript 5.9.3, run the
[reference script](check-typescript-edits.cjs) against the verified tree.
For a global installation, use the following command from the repository root.

```sh
NODE_PATH="$(npm root -g)" timeout 300 node --max-old-space-size=6144 bench/accuracy/check-typescript-edits.cjs "$work/sources/ts"
```

The [symbol search probe](search.py) compares ordered results under on-demand
loading and preloading. The [reverse replay](reverse.py) never treats a failed,
ambiguous or empty reply as confirmation. With `--one-lsp`, it checks all
extra reference locations in a fresh One LSP session too. Internal consistency
does not raise the native agreement score.

## Additional projects

The following optional runs use the same server and preserve raw answers in
`extra`. They do not change the eight-project navigation sample. To replay
them, set `SOURCES`, `ONE_LSP` and `OUT` as in the main suite, and set `ABSEIL`
to a clean [Abseil checkout](https://github.com/abseil/abseil-cpp/tree/d9e4955c65cd4367dd6bf46f4ccb8cd3d100540b).
The Abseil profile requires Debian clangd 19.1.7 (3+b1) on x86-64 Linux and
matching standard library feature macros. Run from the repository root.
Both scripts check the source digests before sending requests.

```sh
npm ci --prefix integration --ignore-scripts --no-audit --no-fund
LSP_BINARY="$ONE_LSP" node bench/accuracy/codenarc.cjs "$SOURCES/gvy" "$OUT/extra/codenarc"
timeout -k 15 1800 python3 -B bench/accuracy/abseil.py --native --one-lsp "$ONE_LSP" \
  --root "$ABSEIL" --out "$OUT/extra/abseil"
python3 -B bench/report.py --results "$OUT"
```

The [CodeNarc plan](extras/codenarc.json) has 56 named imports, 48 static calls,
one type reference and one constructor. Each case checks its baseline, an invalid
spelling, a broken qualifier or binding, caller restoration, a one-line target
move, a renamed target, a blank target and target restoration. This runs with
both loading modes in separate workspace and snapshot sessions.

### Abseil configuration and edits

The [original plan](extras/abseil.json) freezes 119 different cross-file
destinations. It samples identifiers followed by parentheses in non-test
`.cc` files with up to 26 per syntactic group. A single clangd session using
`-I.` and `-std=c++17` selected one internal target with matching spelling for
each site. Fresh replays start a separate clangd process per translation
unit. The `native.json` file keeps all 119 replies and every changed index
in `drift`. In this environment,
`countr_zero` became unresolved and `RoundUp`, `Now` and `UTC` changed targets.

The [companion profile](extras/abseil-profile.json) pins the original plan
digest, 49 extra inputs and the expected exceptions by zero-based index.
Both profiles run in separate on-demand and preload sessions. The script
expands `-I.` to the workspace root when sending the flags.

* **Bare** uses the two original flags. Stable empty replies on active sites
  count as missing. Add `--require-all` to fail on those misses too.
* **Measured** also passes the 49 inputs to One LSP. Before either run,
  clangd checks each condition in a temporary workspace with just the two
  original flags. The probe includes no project headers. It checks initial
  macro values and compiler feature predicates, then checks the three
  `__cpp_lib_*` inputs with `<version>` and `<string_view>`. The `PROFILE_*`
  values encode the individual results of `__has_builtin`, `__has_attribute`
  and `__has_feature` calls. All 12 Abseil macro flags use `-U`.
  `environment.json` records the compiler, options and `documentSymbol`
  names for both probes. A mismatch stops the run.

The native check can run independently by omitting `--one-lsp`. It records
clangd's `textDocument/inactiveRegions` notifications for all 48 callers.
Indices 45, 46, 47, 48, 90 and 95 fall in excluded branches even though clangd
can suggest destinations there. They must stay empty through all five steps.
For the 113 active sites the measured profile requires the exact target on
initial lookup, after caller restoration and after closing the target.

The original five steps always edit the files named by the frozen plan.
Each mode and profile checks 238 edits. All 119 nonexistent spellings and
118 blank target files must return nothing. For index 108, blanking the `UTC`
body in [time_zone_if.cc](https://github.com/abseil/abseil-cpp/blob/d9e4955c65cd4367dd6bf46f4ccb8cd3d100540b/absl/time/internal/cctz/src/time_zone_if.cc#L26)
leaves its [header declaration](https://github.com/abseil/abseil-cpp/blob/d9e4955c65cd4367dd6bf46f4ccb8cd3d100540b/absl/time/internal/cctz/src/time_zone_if.h#L37)
visible.

#### Checking definitions against declarations

The review used libclang 19.1.7 to inspect each active site in its translation
unit. For 56 sites the referenced definition matched the frozen position.
At 24 others the cursor was on the definition itself, so the header was the
cross-file destination. The remaining sites comprised 20 macros, four inline
overloads, one defaulted constructor and eight possible out-of-line bodies.

The replay checks those eight candidates in separate clangd sessions. First
it opens the caller alone. Then it opens, blanks and restores the candidate
implementation, waiting for `documentSymbol` after each update. At index 69
the constructor expression keeps selecting the `Condition` class, even when
`mutex.cc` is open. The other seven select the header before opening the body,
the body when open, the header when blank and the body again when restored.
Their declarations always select the header. For indices 37, 43, 78, 82, 93
and 118 this changes the expected definition from the original header to the
verified body. Index 108 already selected the body.

Each One LSP session checks these seven bodies separately in `overlay`.
The three states produce 21 definition and 21 declaration replies, scored in
`score.body`. They are separate from the 238 original edits, which still
blank the header for the six updated targets. All edits use unsaved buffers.
The default timeout per navigation and outline request is 90 seconds and can
be set with `--timeout`.

The original mode files and the `measured-` files retain all raw answers and
the historical `summary`, which treats every original target as active and
every edit as negative. It counts the six updated bodies as wrong and the
header fallback as a false jump. The additional `score` applies the checked
expectations. Wrong or extra locations, stale results, errors and differences
between loading modes fail the replay. The offline report recomputes both
scores from the answers.

### Document symbols under edits

`suite.py --phase strict` also requests hierarchical `textDocument/documentSymbol` results.
For each pinned declaration, the benchmark checks that exactly one symbol selects the
target's name at the expected UTF-16 position. The returned name must match the source
token, and its containing range must extend beyond the token. A call through an alias
uses the declaration's spelling. The benchmark replaces the entire open document with
empty text, checks for an empty symbol list, then restores the source and checks the
same target again. This uses unsaved overlays. It leaves the checkout untouched.

The outline test covers the source token at each pinned location, including attribute
and macro inputs. It does not establish that a generated implementation is editable or
that every syntactic range can be used as a refactoring. The `outline/raw` files keep
the observed names, ranges and removal counts for offline rescoring.
