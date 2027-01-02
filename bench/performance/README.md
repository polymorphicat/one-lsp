# Editor-free performance replay

This test sends LSP JSON-RPC over stdio. It compares an ordinary One LSP process
in on-demand mode with the [configured reference servers](../projects.py).
Server workloads differ in diagnostics, type inference and indexing scope.
Read [navigation agreement](../accuracy/README.md) alongside the latencies.

## Running a comparison

Use Linux, Python 3.12+, psutil, and the tools and snapshots from the
[benchmark setup](../README.md). Set `SOURCES` to the directory containing the
eight named snapshots, `ONE_LSP` to the executable and `OUT` to a fresh output
directory outside all trees. The runner checks the locked query targets.
Verify complete source trees first when invoking it directly.

```sh
python3 -B -m unittest discover -s bench/performance
python3 -B bench/prepare.py --sources "$SOURCES" --verify-only
python3 -B bench/performance/run.py --sources "$SOURCES" --one-lsp "$ONE_LSP" \
  --out "$OUT" --mode single --projects go ts rs py zig lua dart gvy
python3 -B bench/performance/run.py --sources "$SOURCES" --one-lsp "$ONE_LSP" \
  --out "$OUT" --mode mixed --projects go ts rs py
python3 -B bench/performance/run.py --sources "$SOURCES" --one-lsp "$ONE_LSP" \
  --out "$OUT" --mode mixed --projects zig lua dart gvy
```

Use `--mode both` to run singles and the corresponding mixed group. A mixed
group consists of the selected source trees as separate workspace folders
in one server, versus one simultaneously resident native process tree per
folder. This models a multi-root workspace. It does not measure a single
shared build graph. All the same open documents and requests are split across
the native processes. Each side has the same total concurrency budget.
Run experiments on an otherwise idle machine. The driver processes one side
at a time, starting with One LSP. Reverse order in a separate output directory
using `--side native` and then `--side one` to investigate ordering effects.

To smoke test with very little work use `--projects py --files 4 --edits 2
--requests 4 --cold-only`. Use an external timeout sized for the toolchain.
Install dependencies before timing. No editor is required.

## What is measured

- **Cold** uses new application directories for HOME, XDG, temporary files,
  One LSP's index and the relevant language caches. **Warm** restarts fresh
  processes against that run's state. Both keep installed tools, dependencies,
  compiler build caches and the OS page cache. Validating input files also
  reads them into the OS cache. A warm process may still miss its cache.
  One LSP cache counters are recorded after sampling.
- **TTFR** starts when the client sends `initialize`. It opens one real caller
  per project and polls the same definition every 250 ms after an unsuccessful
  reply. Only an exact match on the locked target path and zero-based UTF-16
  start counts. For Groovy LS only, the client projects the declaration header
  onto its name as described in the [accuracy protocol](../accuracy/README.md).
  Each project gets 180 seconds including initialization.
  The mixed number spans the first initialization through the last project's
  first verified hit. A missed deadline leaves TTFR null. The trace retains
  attempts and continues the other operations when initialization succeeded.
- **20 files** include the startup callers. Caller and target paths from the
  fixed navigation plans are selected in order, skipping duplicate paths and
  alternating projects. Source files are never edited on disk.
- **50 edits** run one at a time, rotating through projects. Each change adds
  or replaces a uniquely named, legal function in the startup caller.
  The client sends the server's advertised change format, either an
  incremental range or the full new text. It requests `documentSymbol` until
  the new function appears. Each measurement runs from `didChange` to that
  reply, including the first observation request and any 50 ms polling gaps.
  A stale symbol cannot pass. The default limit is five seconds per edit.
  This measures outline visibility. Type checking and full index readiness
  can finish at different times.
- **400 queries** use batches of eight in flight. The first phase interleaves
  100 definitions and 100 references. The second interleaves 100 document
  symbol requests and 100 workspace symbol searches. Queries cycle through
  selected pairs in fixed order, so later requests can reuse in-memory
  results. Counts describe requests, not independent symbols. The timeout
  is 90 seconds per query. Each time ends when the client reads the full
  matching frame. Result matching happens after the batch has arrived.
  Ordinary nonempty definition and reference replies now include
  `rangesSha256` in the raw trace. This hashes the sorted list of local
  relative paths and UTF-16 start and end positions, retaining duplicates.
  Compare it alongside status and counts for external or malformed entries.
  Equal digests establish repeatability on those inputs, not completeness.
- **RSS** sums resident bytes for the live process trees at each sample,
  counting each PID once. Peak is the maximum of simultaneous sums. Target
  cadence is 50 ms. Sampling can miss shorter spikes and RSS can double-count
  shared pages. Steady RSS is the median across the two-second window after
  a two-second idle period following the workload. Only samples with every
  root process still alive count for that window. Shutdown is excluded.

## Checking declaration locations

The strict suite also runs a separate workspace search check. It opens the
same 20 files, issues the same 100 searches in order and requires the
expected name, file and exact UTF-16 token range **once** in each response.
Overloads and same-name declarations at other locations are valid.
The replay checks that exact names come before case variants and substring
matches. Each record includes the target's one-based rank and the number
of declarations in the exact-name group.
The two TypeScript accuracy samples add 100 requests each. All three
sequences run in both on-demand and preload mode with disk caching disabled.
The test also requires an empty result for an absent name.

```sh
python3 -B bench/performance/verify_symbols.py --sources "$SOURCES" \
  --one-lsp "$ONE_LSP" --out "$OUT/symbol-targets" --projects ts rs lua
```

This check records correctness separately from the timed workload. It runs
without the preceding definition and reference bursts so that a lookup cannot
depend on those requests to populate the index. Counts in the timing table
continue to use the same name-and-file test for every server.

Two examples show why workspace search and definition lookup have separate
scores. In [Django](https://github.com/django/django/blob/8a0005cea04c3df104ca4d3e04c9e7664f2bffc7/django/contrib/auth/hashers.py#L631),
the caller spells `gettext_noop` as `_`. Searching for `_` can return the
function under its declared name. This fails the name-and-file check even
when navigation from the caller succeeds. In
[Pub](https://github.com/dart-lang/pub/blob/6e13d03a741ea3242dda7e7a3d25ad5acbbeae9e/lib/src/package_name.dart#L86),
a class and its constructor appear in the same file. The name-and-file
check can succeed on `PackageId` alone. The
[protocol tests](../../integration/test/workspace-members.test.js) check
`PackageId.new` at the constructor token and the class at its own token.
They also exercise unsaved changes, file watcher events and SQLite reloads.

## Reading results

`summary/<group>-<side>-<cache>.json` gives the headline metrics. Mixed group
names follow the argument order, for example `mixed-go-ts-rs-py`. Confirm that
`failure` is null, the plan hashes match and each side has the expected
counts. A process failure sets a nonzero exit status. Empty results, misses,
timeouts and unsupported operations remain visible in a completed run.

| Operation | Requirement for the valid subset |
| --- | --- |
| Definition | The sole result matches the planned file and exact UTF-16 start. Extra, duplicate, malformed and external locations fail. |
| References | A request from the declaration with `includeDeclaration=false` includes the independently known call site. This avoids counting a cursor echo. |
| Document symbols | At least one symbol has a range for that document. |
| Workspace symbols | The requested name appears in the expected declaration file. |
| Edit | The marker for that exact version becomes visible. |

Each `operations` row includes the request count `n`, `responses`, `valid`,
`empty`, `miss`, `errors` and `timeouts`. The main P50/P95/P99 use nearest
ranks over all successful responses including empty replies and misses.
`validLatency` reports the same percentiles for verified successes alone.
Timeout and error latencies stay in the raw data. No samples yields null.
The valid subsets can differ between servers. A higher hit rate can change
which requests contribute to a percentile.

`raw/<group>-<side>-<cache>.json.gz` contains the summary, source and query
plan fingerprints, repository-relative files and positions, initialization
times, edit observation attempts, individual timings, and the RSS curve.
The event index selects a project's query, or a file in the global file list
for `documentSymbol`. Edit indices start at one per project and identify the
deterministic replacement in [workload.py](workload.py). The protocol
configuration and process lifetime are in [transport.py](transport.py).
Retain the runner revision with the archive to reproduce the JSON-RPC
sequence. Source text, prompts, stderr, PIDs and local paths are excluded.

## TypeScript navigation regression

[0.29.0 report](../results/0.29.0/ts-navigation/REPORT.md) · [Offline verification and idle-memory checks](../results/0.29.0/ts-navigation/README.md)

Run the same trace against two builds and the pinned TypeScript server.
Use a fresh `OUT`, set `BEFORE` and `AFTER` to comparable Linux binaries, use
the same Go parallelism, and run each process tree alone. Keep the updated
Python harness in both cases so every trace includes local range digests.
The six-trial follow-up uses the original three comparisons and three
independent runs with rotating order. For a fresh replication, rotate both
groups and record each cold/warm pair before starting the next process tree.
The command below checks the known serial recall improvement. For a
performance-only change, remove `--verify-gains` to require exact parity.

```bash
set -eu
export GOMAXPROCS=4
python3 -B bench/prepare.py --sources "$SOURCES" --projects ts --verify-only
select_server() {
  case "$build" in
    before) side=one; bin=$BEFORE ;;
    after)  side=one; bin=$AFTER  ;;
    native) side=native; bin=$BEFORE ;;
  esac
}
servers=(before after native)
for trial in 1 2 3 4 5 6; do
  for slot in 0 1 2; do
    build=${servers[(trial - 1 + slot) % 3]}
    select_server
    timeout -k 15 2600 python3 -B bench/performance/run.py --projects ts \
      --sources "$SOURCES" --one-lsp "$bin" --side "$side" --out "$OUT/$trial/$build"
  done
done
serial=()
for trial in 1 2 3; do
  serial+=(--serial "$OUT/serial/$trial")
  for sample in plans second; do
    for slot in 0 1 2; do
      build=${servers[(trial - 1 + slot) % 3]}
      select_server
      timeout -k 15 3500 python3 -B bench/accuracy/run.py --projects ts \
        --plans "bench/accuracy/$sample" --sources "$SOURCES" --one-lsp "$bin" \
        --side "$side" --out "$OUT/serial/$trial/$sample/$build" --rss --timings
    done
  done
done
python3 -B bench/performance/compare_navigation.py "$OUT" --trials 6 \
  "${serial[@]}" --verify-gains
```

The checker validates every run against the same workload, checks every
definition against its planned declaration and requires all known callers
to be present in the reference answers. It rejects changes in results
between the two builds, including changed range ends, extra duplicates
and changes in external counts. It reports agreement with the native server
separately. `byOccurrence` separates the first request for a position in
the burst phase of each process from later requests for that position.
The startup probe may have touched a position earlier.

Omit the serial loop, `"${serial[@]}"` and `--verify-gains` to run only the burst test.
These 100 + 100 positions test a different workload. Each plan starts
a fresh process, opens caller files as needed, then asks for the definition
and references in sequence. There is no edit phase. Serial timings include
client-side decoding, validation and sorting, and exclude digest creation.
Keep them separate from batch percentiles. Serial empty replies are timed
and counted. Each `--serial` folder is an independent trial. Each sample
has 100 positions per trial. Reports pool their individual timings, keep
the per-trial P95 values, and compare replies within each trial. All
latency percentiles use nearest rank.

For multiple serial trials, `unstableQueries` lists zero-based plan
positions whose replies differ across fresh processes. This comparison
includes the full local range digest. Variation in either control is
reported. Variation in the candidate fails the check, even if a difference
would qualify as a verified improvement relative to the paired release run.

By default every local answer must be identical. For a candidate with a
reference recall fix, pass `--verify-gains` along with `--serial`. All definitions must stay identical. A changed burst reference must
match the entire native answer at the declaration. Its old and new range
digests must also match the corresponding serial results at the caller.
Apply the following rule to every changed serial reference, including that
supporting evidence. The new answer must retain every old range and add
only ranges present in the native reply. For the three compared replies, the path, start and identifier width
must reproduce the SHA-256 of the complete observed range list. Any missing
range, unverified endpoint, duplicate or external location in a changed
answer fails the comparison. See `verifiedReferenceGains` for every accepted
addition. Exact-match counts still count identical responses only.

### References without definition warm-up

Use the same builds, source and harness throughout. Run the two loops above
with **three** trials for each workload. Inside the serial loop, immediately
after the paired command, run the following in a new process.

```bash
timeout -k 15 3500 python3 -B bench/accuracy/run.py --projects ts \
  --plans "bench/accuracy/$sample" --sources "$SOURCES" --one-lsp "$bin" \
  --side "$side" --out "$OUT/solo/$trial/$sample/$build" --rss --references-only
```

The first and every subsequent query ask only for references on the caller.
This disables the initial definition probe. If the server has yet to return
the first known caller, the harness retries after up to 300 ms. The first
sample includes all attempts and delays. A separate clock starts before
launch. An error, missing caller or unequal final reply fails comparison.
The paired and independent replies must match at **every** position for each
server, including the digest of complete ranges.

```bash
python3 -B bench/performance/compare_navigation.py "$OUT" --trials 3 \
  --serial "$OUT/serial/1" --serial "$OUT/serial/2" --serial "$OUT/serial/3" \
  --references-only "$OUT/solo/1" --references-only "$OUT/solo/2" \
  --references-only "$OUT/solo/3" --verify-gains
```

### Document symbols and idle memory

Run these checks separately from the latency tests. The document-symbol
probe checks eight selected bindings across three pinned TypeScript files,
including loop declarations, a destructured binding and a parameter
property. It compares UTF-16 selections, kinds and the full parent chain.
Each declaration range must contain its selection. Use `--side one` to
check only One LSP if the native tools are unavailable.

```bash
timeout -k 10 360 python3 -B bench/performance/verify_document_bindings.py \
  --sources "$SOURCES" --one-lsp "$AFTER" --side both --out "$OUT/bindings"
timeout -k 10 660 python3 -B bench/performance/verify_project_idle.py \
  --sources "$SOURCES" --one-lsp "$AFTER" --rounds 3 --out "$OUT/idle"
```

The idle probe repeats a high-fanout lookup in one server process, closes
the unchanged document, then polls `oneLsp/status` without forcing a GC.
The compiler project must expire near its advertised deadline. RSS must
drop below half the active sample after a GC, within ten seconds of that
deadline. Each acquisition must yield the same ranges and later post-GC
live heaps may exceed the first by at most 32 MiB. This checks a bounded
lifecycle on a real source tree. Longer sessions can need additional tests.

### Unsaved changes to a caller

Run this outside the timed replays. Four pinned calls in the VS Code tree
exercise direct imports and members, including a method with many unrelated
namesakes. Each mode opens both files. After a same-width edit to the caller,
its definition must be empty and exactly one range must disappear from the
declaration's references. Restoring the text must restore the entire answer.
The checker asks twice per version, detects stale hits and never writes to
the source tree.

```bash
for build in before after; do
  bin=$BEFORE; extra=()
  if [ "$build" = after ]; then bin=$AFTER; extra=(--check-order); fi
  timeout -k 10 1500 python3 -B bench/performance/verify_references.py \
    --sources "$SOURCES" --one-lsp "$bin" --out "$OUT/edits/$build" "${extra[@]}"
done
```

In `references.json`, compare the `replies` objects to check the hashes of the
returned ranges. The process identity in `server` should differ. The candidate
also checks the same `dispose` query in two new processes with identical open
files. One performs an unrelated reference search first, to populate the
word hints. The returned ranges must match exactly.

Add `--memory-rounds 18` to repeat a common `toString` caller edit in a
fresh on-demand process. Each cycle opens the caller and declaration,
checks their definition and references, changes the call in a distinct
unsaved version, restores it and closes both documents. Each of the three
versions is queried twice for references. After both closes, the test
requires stable loaded file counts, estimated TypeScript index size and
symbol hint bytes. The raw live heap and RSS are reported separately.
Last-GC live bytes can include an in-progress graph, and process RSS can
include unused heap pages. This finite check only covers the observed
workload.
