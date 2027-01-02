# Reproduce the navigation-depth report

The analysis consumes the original requests and replies. It does not invoke a server, infer support from the language name, or merge different executable hashes. Run the commands in a local, trusted copy of the matching One LSP repository. Set `SOURCE` to its root. The verifier imports the benchmark code from that checkout. Use Python 3.11+ with psutil already installed. The original verification environment used Python 3.12.14 and psutil 7.2.2.

## Verify a standalone snapshot

The scripts are in `bench/navigation`. The report and its `evidence/` directory are in `bench/results/0.29.0/coverage`. The first command verifies the archives and regenerates all tables in memory, comparing the three published files byte for byte. The other commands exercise counting rules, expected failures, result collection, binary identity and presentation integrity.

```sh
report=bench/results/0.29.0/coverage
python3 -B bench/navigation/depth.py --source . --results "$report/evidence" --out "$report" --check
python3 -B bench/navigation/test_depth.py --source . --results "$report/evidence"
python3 -B bench/navigation/test_contrast.py
```

Omit `--check` to write the three outputs into the specified directory. The earlier [language preview](../../language-wave/README.md) used a development build after 0.28.0 that still reported version 0.28.0. Use a separate output directory when inspecting it. Each snapshot has its own exact server SHA-256, version, reported source revision and archive digests. These bind observations to their reporting context. They cannot attest the build environment or authenticate who ran a test.

## Check the source controls independently

The separate source audit requires `rg` (ripgrep) and the pinned source trees. It never launches One LSP. Omit this step when checking the recorded evidence without the upstream trees.

```sh
python3 -B bench/navigation/audit_contrast.py --sources "$ALL_PROJECTS"
```

Repeat `--sources` for disjoint directories. The audit verifies the tree hashes, the spelling at each UTF-16 origin and each expected destination, and all declared control shapes. For each declaration-only probe it requires exactly one case-insensitive, whole-word spelling in the project text. Single-threaded ripgrep includes hidden and ignored text, skips `.git` and uses its default treatment of binary and linked files. This spelling check complements manual inspection. It cannot identify aliases, computed names, reflection or external callers. Examples include test discovery, signal receivers and helpers selected by generated strings. References exclude the declaration. Only an exact same-position definition **and** an empty reference result in every corresponding mode verify this control.

## Create a separate archive for a new executable

Run the source checkout's navigation and editor drivers first. Keep one output root per binary. The following layout uses the original command-line options, preserving the `--fresh` runs in addition to ordered lookups. Use trusted copies of all pinned project sources. Root arguments for the public project replay refer to directories populated according to the checkout's project locks. Where projects live in separate input roots, run disjoint `--projects` groups with the corresponding source directories. Each project must be present once per mode.

```bash
(
  set -eu
  cd "$SOURCE"
  out="$QA/results/$TAG"
  for pair in workspace:jumps snapshot:snapshots pinned:pinned; do
    for mode in onDemand preload; do
      python3 -B bench/navigation/replay.py --one-lsp "$BINARY" --session "${pair%:*}" \
        --fresh --mode "$mode" --require-all --out "$out/${pair#*:}/$mode"
    done
  done
  python3 -B bench/navigation/workspaces.py --one-lsp "$BINARY" --sources "$PROJECTS" \
    --extra-sources "$EXTRA_PROJECTS" --out "$out/projects"
  python3 -B bench/navigation/verify_lifecycle.py --one-lsp "$BINARY" --out "$QA/$TAG-life.json"
  python3 -B bench/navigation/verify_base_lifecycle.py --one-lsp "$BINARY" --out "$QA/$TAG-base-life.json"
  for pair in contracts:existing preview_contracts:edits; do
    runner="bench/${pair%:*}.py"
    dir="$QA/$TAG-${pair#*:}"
    python3 -B "$runner" --one-lsp "$BINARY" --rounds 120 --out "$dir"
    python3 -B "$runner" --one-lsp "$BINARY" --rounds 120 --out "$dir" --distinct-edits
  done
  python3 -B bench/navigation/contrast.py --one-lsp "$BINARY" --sources "$ALL_PROJECTS" --out "$QA/contrast"
  python3 -B bench/navigation/conditions.py --one-lsp "$BINARY" --sources "$ALL_PROJECTS" --out "$QA/conditions.json"
)
```

Use absolute values for the environment variables in that block so changing directory preserves their meaning. Use the executable's SHA-256 and full source revision, never a version string alone. `archive_depth.py` refuses to overwrite a prior archive and validates a staging copy before publishing it locally. Use a new destination for a fresh archive. `ALL_PROJECTS` is a directory containing all reviewed project trees under their lockfile keys. Both index modes must cover every row of [the supplemental plan](../../../navigation/contrast.json). The same plan can be recorded into separate directories by request kind. Pass multiple `--contrast` arguments in that case. Add optional `--extra file.jsonl` arguments only to the archive step if the extra observations should be part of the permanent archive.

```sh
report="$QA/$TAG-coverage"
python3 -B bench/navigation/archive_depth.py --source "$SOURCE" --qa "$QA" --tag "$TAG" \
  --version "$VERSION" --revision "$REVISION" --sha256 "$BINARY_SHA256" --require-base-life --contrast "$QA/contrast" \
  --conditions "$QA/conditions.json" --out "$report/evidence"
python3 -B bench/navigation/depth.py --source "$SOURCE" --results "$report/evidence" --out "$report"
```

The workflow preserves three session maps, two public-project modes, both editor schedules for 27 languages, separate lifecycle observations for all 27 languages and a supplemental record array. No comparison to other servers is carried over. Public project filenames are stored as indexes into the sorted set of origin and expected destination names in each `bench/navigation/sites.json` group. The source checkout's verifier reverses the mapping. These gzip files contain JSON objects or arrays, with no nested filesystem archive.

Original navigation records must satisfy the repository verifier, including exact ordered and isolated replay results. A failed or incomplete original suite stops this publication path. The editor verifier checks the exact expected flag names, all pass flags, the two 120-edit schedules, process counters, diagnostic category and the sampled index behavior. These are recorded check outcomes. They do not contain the full editor protocol transcript. Lifecycle evidence covers only its listed languages.

## Supplemental navigation records

Use UTF-8 JSON Lines, one actual observation per line. These records allow additional exploratory results, including mismatches, without silently changing the original contracts. Each object has the following fields. The marked fields are optional unless required by a specific control.

| Field | Required meaning |
| --- | --- |
| `scope` | `real` or `fixture`. |
| `language` | Language ID from the 27-language roster, chosen by the file containing the query. |
| `project` | A public owner/repository slug or one fixture label. Reuse an existing identity for repeated measurements. |
| `revision` | Full 40- or 64-hex public commit, or SHA-256 of the canonical fixture file map. Use one revision per input in a snapshot. |
| `site` | Three-element array with the workspace-relative POSIX path, zero-based line and zero-based UTF-16 column. |
| `method` | `definition`, `declaration`, `typeDefinition`, `implementation` or `references`. |
| `stage` | `source` for the original. `first` for an isolated first-request repeat. `absent` for the deliberately broken spelling. `restored` for undo. |
| `mode` | `onDemand` or `preload`. |
| `session` | `workspace`, `snapshot` or `pinned`. |
| `expected` | Array of unique expected locations in the same coordinate system. Define independently of the observed answer. An empty array requires an exact empty result. |
| `reply` | Normalized reply with a `locations` array and optional nonnegative `duplicates`, `malformed`, `external` counts. An error carries an `error` field. Unsupported operations carry `unsupported: true`. These outcomes fail the pair. |
| `serverSha256` | SHA-256 of the actual executable, matching the other measurements in this snapshot. |
| `kind` | Optional origin classification. Use `comment` for comment text, `use` for code uses, `inactive` for code excluded by the recorded build options or `unused` for a declaration tested for no references. Unlabelled positions remain unclassified. |
| `includeDeclaration` | Optional explicit confirmation of the references contract. It must be false. The contract also requires this when the field is omitted. |
| `fallbackFlags` | Only for the primary curl field control. Both operations must record `["-UCURL_DISABLE_HTTP"]`. The other primary rows omit this field. |
| `evidence` | Public, stable case identifier made of letters, digits, dots, dashes or underscores. No private names, paths or raw error messages. |

For a fixture, canonicalize the relative path to text map as UTF-8 JSON with sorted keys, no ASCII escaping and compact separators. The source file bytes, including line endings, determine its digest. Multiple project labels cannot claim the same fixture digest.

A pre-edit pair is identified by corpus, project, origin file and coordinates, plus method. Repeated measurements do not create new pairs. All original measurements of the same pair must agree with one expected set and return that full set for the pair to score as exact. First and restored observations need a matching original pair in the same mode and session. An edited-only operation needs an original position in the same configuration and never creates an original pair. Missing configurations stay unmeasured. Nonmatching supplementary replies count as failures, with status breakdowns in `depth.json`. Counts reflect only the supplied supplementary records. There is no independent attestation that a supplemental runner submitted its complete plan.

The report compares five categories observed in all 27 languages in the first recorded wave. Counts within each category are distinct query positions. Additional operation and target-count combinations describe evidence only. An empty expectation, a deliberately broken identifier and an unobserved operation have different meanings.

A comment probe is lexical rejection evidence. It is not a negative call. A verified empty reference set at a declaration requires a unique exact definition returning the queried location itself in every corresponding configuration, plus an exact empty references reply with declarations excluded. The narrower status identifies successful probes. It cannot establish that no runtime callers exist.

The primary contrast run uses a separate session with `-UCURL_DISABLE_HTTP` only for the declaration of `trailers_bytes_sent`. This makes the guarded field active. Other primary curl queries retain their original settings. The verifier rejects an unlabelled field control.

The C settings capture lives in its own `conditions.json.gz`. There are three configurations and two index modes. Within each session the caller receives definition, declaration and implementation requests, followed by definition and references at the field. These are five independent requests. The verifier reconstructs all 30, checks both positions, flags and expected sets, then rescores every reply.

| Caller flags | HTTP flag | Caller targets per operation | Field targets for definition and references |
| --- | --- | --- | --- |
| `-UHAVE_GSSAPI -UCURL_DISABLE_FTP` | `-UCURL_DISABLE_HTTP` | 0 | 1 and 0 |
| `-DHAVE_GSSAPI=1 -UCURL_DISABLE_FTP` | omitted, unknown | 1 | 0 and 0 |
| `-DHAVE_GSSAPI=1 -DCURL_DISABLE_FTP=0` | `-DCURL_DISABLE_HTTP=0` | 0 | 0 and 0 |

A definition with value zero still defines the macro. The unknown HTTP branch has no proven active field declaration. Its empty reference result cannot verify the declaration-only control. A failed reply remains visible. These additional requests cannot raise the primary counts. Omit `--conditions` only when intentionally creating a separate archive without this evidence. If a reviewed expectation changes, retain the previous plan, its rationale and the rerun separately from the corrected primary archive.
