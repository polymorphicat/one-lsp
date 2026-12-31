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


## Missing and stale locations

The [mutation pass](strict.py) requires empty answers for nonexistent names
and unsaved empty target files. It checks the same site after restoring the caller
and after closing the target. `suite.py` runs it twice with and without an unrelated
open buffer. The [report validator](../analysis.py) additionally requires
in-project targets to resolve in every state where they exist. Kong's external
`cjson` import is checked against a second LuaLS profile with strict paths and
the source manifest. Its default-server disagreement remains in the raw score.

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
The recorded build of clangd is Debian 19.1.7 (3+b1). Both scripts check the
file digests before sending requests. Use the repository root as the working directory.

```sh
npm ci --prefix integration --ignore-scripts --no-audit --no-fund
LSP_BINARY="$ONE_LSP" node bench/accuracy/codenarc.cjs "$SOURCES/gvy" "$OUT/extra/codenarc"
python3 -B bench/accuracy/abseil.py --native --one-lsp "$ONE_LSP" \
  --root "$ABSEIL" --out "$OUT/extra/abseil"
python3 -B bench/report.py --results "$OUT"
```

The [CodeNarc plan](extras/codenarc.json) has 56 named imports, 48 static calls,
one type reference and one constructor. Each case checks its baseline, an invalid
spelling, a broken qualifier or binding, caller restoration, a one-line target
move, a renamed target, a blank target and target restoration. This runs with
both loading modes in separate workspace and snapshot sessions.

The [Abseil plan](extras/abseil.json) freezes 119 different cross-file locations.
It samples call expressions in non-test `.cc` files with up to 26 per syntactic
group, including candidates for macros and templates. Names and uppercase
spellings alone do not establish semantic categories. The original selection
kept single, internal targets with the same spelling, using `-I.` and
`-std=c++17` in one clangd session. The native replay starts a new process per
translation unit to detect dependence on previously visited files. On the
recorded host, `countr_zero` became unresolved and `RoundUp`, `Now` and `UTC`
changed destinations. The report preserves all four cases separately from the
stable denominator. Active preprocessor branches depend on configuration.
Both One LSP modes must agree. Incorrect or stale jumps fail immediately
at scoring. Add `--require-all` to fail on any missing positive as well.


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
