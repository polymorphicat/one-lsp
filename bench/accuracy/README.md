# Cross-file navigation agreement

These probes compare **what two servers return** for the same LSP queries. A native
response provides a comparison point. A correct alternative, overload, re-export,
or broader source range can disagree. This suite measures navigation only.
See the [benchmark overview](../README.md) for performance and installation details.

## Run

Use Linux, Python 3.10 or newer, `psutil`, and the pinned tools on `PATH`.
The input directory contains full, clean source trees named by their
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
  --sources "$SOURCES" --one-lsp "$ONE_LSP" --out "$OUT" --projects go ts rs py zig lua dart

# Recalculate directly from the saved replies, with no running language servers.
python3 -B bench/accuracy/run.py --out "$OUT" --side score --projects go ts rs py zig lua dart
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

`plans/KEY.json` is the frozen, replayable input. To inspect how the native server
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
`20261231/project-key/relative-path/line/UTF-16-column`. It checks up to 5,000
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
