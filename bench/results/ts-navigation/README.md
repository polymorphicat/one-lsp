# TypeScript navigation latency on VS Code

**Historical development build.** See the [0.29.0 measurements](../0.29.0/ts-navigation/REPORT.md) for the shipped workload, including references before any definition lookup.

This is a local follow-up to the [0.28.0 replay](../0.28.0/REPORT.md#workspace-search-at-the-declaration).
The original benchmark and release binaries are unchanged. The same host ran the
0.28.0 Linux build, the modified build and typescript-language-server one at a time.

The change is most visible when a definition arrives behind an expensive
reference search. In the repeated workload, definition P95 fell by 83–85%
and reference P95 fell by 87% versus 0.28.0. The TypeScript server still
responded faster on the two independent serial samples and at reference P99.
The local build returned every range the release returned. It also found
nine distinct additional locations confirmed by the TypeScript server.
These are measurements on one workspace and one machine.

## Bursts of requests

Latencies include queueing and run from the start of each request to the
complete reply. All times are in milliseconds. For each method, one cell pools
600 requests across six fresh processes.
Percentiles use nearest rank. Lower is faster. Before the bursts, the client
opens 20 files and makes 50 unsaved edits.

| Start | Server | Definition P95 | References P95 | Definition P99 | References P99 |
| --- | --- | ---: | ---: | ---: | ---: |
| Cold | 0.28.0 | 2,233.9 | 13,246.0 | 11,667.2 | 26,386.9 |
| Cold | Local build | 329.6 | 1,680.7 | 950.5 | 13,868.0 |
| Cold | TypeScript server | 1,374.1 | 1,912.4 | 6,244.2 | 7,965.7 |
| Warm | 0.28.0 | 1,976.8 | 8,658.6 | 8,840.3 | 21,448.8 |
| Warm | Local build | 332.4 | 1,147.4 | 838.6 | 10,342.5 |
| Warm | TypeScript server | 1,822.8 | 2,671.1 | 6,622.9 | 8,511.4 |

Negative changes in P95 indicate lower latency for the local build.
The two serial samples use a different workload, described below.

| Group | Def vs release | Refs vs release | Def vs native | Refs vs native |
| --- | ---: | ---: | ---: | ---: |
| Cold | -85.2% | -87.3% | -76.0% | -12.1% |
| Warm | -83.2% | -86.7% | -81.8% | -57.0% |
| Serial A | -6.3% | -22.7% | +36.4% | +74.2% |
| Serial B | -18.4% | -15.9% | +35.9% | +121.5% |

See [individual calls and reference differences](CASES.md) for links to the
slowest source locations in both serial samples.

## Why a high percentile can miss a slow reference

Definitions start at a use and reference queries start at its declaration.
The 100 definitions and 100 reference requests per run cycle over 11 positions
in the locked trace, in batches of eight. The following groups split the first
lookup for each position in this phase (66 per cell) from repeats (534). The
startup probe can already have touched one position. Each value is P95 in ms.

| Start | Server | First definition | Repeat definition | First references | Repeat references |
| --- | --- | ---: | ---: | ---: | ---: |
| Cold | 0.28.0 | 13,786.0 | 633.8 | 41,377.1 | 2,409.6 |
| Cold | Local build | 988.6 | 150.0 | 14,795.3 | 478.1 |
| Cold | TypeScript server | 6,938.1 | 867.5 | 8,830.9 | 1,081.4 |
| Warm | 0.28.0 | 7,597.6 | 937.9 | 20,317.3 | 2,582.6 |
| Warm | Local build | 1,199.7 | 117.0 | 13,907.6 | 523.7 |
| Warm | TypeScript server | 7,496.8 | 1,042.7 | 9,571.3 | 1,472.0 |

The slowest reference searches still include type checks across many
caller files. These can take seconds even when repeated requests are inexpensive.
The service keeps the original 256-file and 16 MiB compiler graph limits.

| Start | Server | Reference query | Trial | Batch (0-based) | Response |
| --- | --- | --- | ---: | ---: | ---: |
| Cold | 0.28.0 | `add` | 5 | 0 | 59,167.6 |
| Cold | Local build | `add` | 5 | 0 | 37,888.7 |
| Cold | TypeScript server | `add` | 1 | 0 | 10,396.0 |
| Warm | 0.28.0 | `add` | 5 | 0 | 25,091.1 |
| Warm | Local build | `add` | 5 | 0 | 14,956.4 |
| Warm | TypeScript server | `add` | 2 | 0 | 11,049.8 |

### The first eight requests

Each initial batch contains four definitions and four references. These are
the longest waits for references in that batch, including time spent behind
other requests. The three additional local columns identify the earlier calls.
The fourth query searches for references to `add`. Times are in milliseconds.

| Start | Trial | Release max | Local max | Native max | Local clamp | Local toString | Local set | Sample gap | Gaps >250 ms |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Cold | 1 | 26,381.4 | 15,822.1 | 10,396.0 | 397.4 | 6,083.3 | 10,167.8 | 134.2 | 0 |
| Cold | 2 | 49,799.6 | 14,769.3 | 9,129.9 | 261.5 | 6,140.4 | 9,570.9 | 229.7 | 0 |
| Cold | 3 | 19,130.8 | 14,665.2 | 8,727.8 | 250.5 | 5,530.7 | 9,070.6 | 151.8 | 0 |
| Cold | 4 | 26,270.1 | 13,868.0 | 7,965.7 | 240.0 | 5,844.4 | 9,086.6 | 63.0 | 0 |
| Cold | 5 | 59,167.6 | 37,888.7 | 8,958.2 | 318.2 | 11,410.1 | 24,926.5 | 732.2 | 26 |
| Cold | 6 | 41,377.1 | 14,795.3 | 8,830.9 | 229.7 | 6,179.0 | 9,637.2 | 143.5 | 0 |
| Warm | 1 | 21,448.8 | 13,850.8 | 8,889.6 | 187.9 | 5,225.1 | 8,375.9 | 169.8 | 0 |
| Warm | 2 | 23,228.7 | 13,653.1 | 11,049.8 | 159.1 | 5,183.6 | 8,761.6 | 170.8 | 0 |
| Warm | 3 | 20,317.3 | 14,342.4 | 10,727.5 | 141.0 | 4,476.5 | 8,325.7 | 79.0 | 0 |
| Warm | 4 | 19,066.5 | 13,907.6 | 9,571.3 | 144.9 | 4,685.6 | 8,280.1 | 98.1 | 0 |
| Warm | 5 | 25,091.1 | 14,956.4 | 10,600.4 | 636.5 | 7,176.3 | 10,342.5 | 77.1 | 0 |
| Warm | 6 | 17,621.5 | 14,789.5 | 8,489.3 | 482.9 | 6,206.7 | 9,914.0 | 67.5 | 0 |

Cold trial 5 contains a conspicuous delay. The client also observed gaps
between RSS samples during this batch. The last two columns show the maximum
gap and the count above 250 ms between samples wholly inside the local
reference window. The sampling gaps do not identify the cause of the delay.
These times remain in all reported percentiles.

## Serial queries on separate samples

[Sample A](../../accuracy/plans/ts.json) and [sample B](../../accuracy/second/ts.json)
use 100 different source positions each. A sample runs three times per server,
each time in a fresh process. The table pools 300 requests per method. The
first trial uses the initial controls. For A the subsequent orders were
local → native → release and native → release → local. For B they were
release → native → local and local → release → native. Each process uses on-demand loading with the One LSP disk index disabled. After
the startup check, the client opens each caller as needed and requests a
definition followed by references, both at the caller. There are no intervening edits. These times
include client-side decoding, normalization and sorting, excluding range
digests. Keep them separate from the batch timings.

| Sample | Server | Definition P95 | References P95 | Definition P99 | References P99 |
| --- | --- | ---: | ---: | ---: | ---: |
| A | 0.28.0 | 443.1 | 7,194.9 | 956.2 | 18,384.5 |
| A | Local build | 415.0 | 5,565.2 | 727.1 | 7,843.3 |
| A | TypeScript server | 304.1 | 3,195.3 | 417.1 | 11,099.9 |
| B | 0.28.0 | 504.8 | 7,484.6 | 834.8 | 9,191.2 |
| B | Local build | 411.8 | 6,293.1 | 816.4 | 7,815.9 |
| B | TypeScript server | 302.9 | 2,841.0 | 684.8 | 11,072.3 |

### Individual serial trials

Each column shows P95 in ms over the same 100 positions, without queuing
unrelated requests behind them. Process-tree memory is sampled every 75 ms.

| Sample | Server | Method | 1 | 2 | 3 | Pooled |
| --- | --- | --- | ---: | ---: | ---: | ---: |
| A | 0.28.0 | Definition | 297.6 | 704.8 | 443.4 | 443.1 |
| A | 0.28.0 | References | 6,634.0 | 6,520.3 | 7,230.1 | 7,194.9 |
| A | Local build | Definition | 584.5 | 317.9 | 415.0 | 415.0 |
| A | Local build | References | 5,677.2 | 5,478.1 | 5,250.5 | 5,565.2 |
| A | TypeScript server | Definition | 340.3 | 338.0 | 180.3 | 304.1 |
| A | TypeScript server | References | 3,370.4 | 3,347.6 | 2,788.9 | 3,195.3 |
| B | 0.28.0 | Definition | 320.4 | 537.7 | 489.4 | 504.8 |
| B | 0.28.0 | References | 7,218.6 | 7,448.8 | 7,484.6 | 7,484.6 |
| B | Local build | Definition | 328.8 | 658.2 | 282.7 | 411.8 |
| B | Local build | References | 6,261.8 | 6,452.7 | 5,791.1 | 6,293.1 |
| B | TypeScript server | Definition | 329.1 | 165.3 | 247.1 | 302.9 |
| B | TypeScript server | References | 3,394.0 | 1,788.4 | 3,361.0 | 2,841.0 |

| Sample | Server | Peak 1 (MiB) | Peak 2 | Peak 3 | Median settled |
| --- | --- | ---: | ---: | ---: | ---: |
| A | 0.28.0 | 626.8 | 623.8 | 612.1 | 535.4 |
| A | Local build | 699.6 | 700.7 | 674.2 | 573.3 |
| A | TypeScript server | 3,897.3 | 3,927.5 | 3,937.9 | 3,910.5 |
| B | 0.28.0 | 602.3 | 632.4 | 596.0 | 364.5 |
| B | Local build | 656.3 | 631.1 | 635.6 | 349.9 |
| B | TypeScript server | 3,950.8 | 3,306.0 | 3,903.2 | 3,835.6 |

## Location checks

| Group | Operation | Calls | Matching release | Matching native |
| --- | --- | ---: | ---: | ---: |
| Cold | Definition | 600 | 600 | 600 |
| Cold | References | 600 | 600 | 492 |
| Warm | Definition | 600 | 600 | 600 |
| Warm | References | 600 | 600 | 492 |
| Serial A | Definition | 300 | 300 | 300 |
| Serial A | References | 300 | 289 | 0 |
| Serial B | Definition | 300 | 300 | 300 |
| Serial B | References | 300 | 292 | 3 |

Each comparison uses the same method, position and batch. Local positions
include the relative path and both UTF-16 endpoints of the selected range.
They are sorted and hashed with duplicates retained. The harness also checks
external counts, duplicates and malformed entries. An external count cannot
verify an external path. Every One LSP burst navigation response and every serial definition
matched the release exactly.

### Stability across processes

The following zero-based plan indices produced a different reply in at least one
of the three runs over the same sources. A changed endpoint counts as a change.
The comparator fails if the local build varies, including when each individual
reply is a superset of its paired release answer. Differences between controls
explain why the number of recovered ranges can vary by trial.

| Sample | Server | Definition | References |
| --- | --- | --- | --- |
| A | 0.28.0 | None | 13 |
| A | Local build | None | None |
| A | TypeScript server | None | None |
| B | 0.28.0 | None | 69, 85, 89, 92 |
| B | Local build | None | None |
| B | TypeScript server | None | None |

### Recovering missing references

The script word hints treated `$dispose` and `$read` as whole names. The file scan
also accepted them for `dispose` and `read`, so a false positive in the hint
could admit an unrelated file and change the partition of caller files
across bounded type-checking batches. Both now use the same script identifier
boundaries. The tests force a hint miss, a collision and an uncached read.

| Sample | Trial | Request (0-based) | Symbol | Recovered ranges |
| --- | --- | --- | --- | ---: |
| A | 1 | 13 | read | 1 |
| A | 1 | 69 | dispose | 6 |
| A | 1 | 91 | dispose | 6 |
| A | 1 | 98 | dispose | 6 |
| A | 2 | 13 | read | 1 |
| A | 2 | 69 | dispose | 6 |
| A | 2 | 91 | dispose | 6 |
| A | 2 | 98 | dispose | 6 |
| A | 3 | 69 | dispose | 6 |
| A | 3 | 91 | dispose | 6 |
| A | 3 | 98 | dispose | 6 |
| B | 1 | 69 | dispose | 6 |
| B | 1 | 85 | dispose | 6 |
| B | 1 | 89 | dispose | 7 |
| B | 1 | 92 | read | 1 |
| B | 2 | 92 | read | 1 |
| B | 3 | 69 | dispose | 6 |
| B | 3 | 85 | dispose | 6 |
| B | 3 | 89 | dispose | 7 |

Across both samples, 3,581 of 3,600 total navigation replies (including
the 2,400 burst replies) matched the release exactly. The other 19 retained
all original locations and added nine distinct ranges. Counting each
occurrence per request and trial gives 96 additions.
For these changes the checker reproduces the before, after and native range
digests from the sorted locations and the identifier's UTF-16 width. It
fails if reconstruction differs, any old endpoint moves, or any addition
is missing from the native result. See `verifiedReferenceGains` in
[result.json](result.json) for every added range. The default strict mode
would stop at the first non-identical reply. This report uses
`--verify-gains` and retains the exact-match counts above.

The burst test requires an exact definition and an expected caller in the
references. The [location table](#location-checks) counts complete replies
with the same local range digest as the TypeScript server. In the burst
workload, the different reference sets concern `getTitle` and `createInstance`. A known caller can be present even if
the servers disagree on other sites. See [navigation agreement](../../accuracy/README.md)
for the separate scoring of reference locations by start position.

On the serial samples, each server was asked for references at the use.
The following micro scores compare repository-relative paths and start
positions as in the original [scoring code](../../accuracy/score.py).
Precision divides shared positions by the local count. Recall divides
shared positions by the TypeScript server's count. The servers can differ on
declarations, overrides and project boundaries. These ratios measure
agreement with this server version on these samples. Only `dispose` and
`toString` together account for 1,930 of 2,141 extra native starts beyond
the planned declarations when counting each query once. The [case list](CASES.md)
shows the breakdown.

| Sample | Method | Shared | Local | Native | Precision | Recall |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| A | Definition | 300 | 300 | 300 | 100.00% | 100.00% |
| A | References | 269,985 | 269,985 | 273,087 | 100.00% | 98.86% |
| A | Other-file references | 260,958 | 260,958 | 264,060 | 100.00% | 98.83% |
| B | Definition | 300 | 300 | 300 | 100.00% | 100.00% |
| B | References | 263,691 | 263,691 | 267,585 | 100.00% | 98.54% |
| B | Other-file references | 258,540 | 258,540 | 262,434 | 100.00% | 98.52% |

Both servers received `includeDeclaration: false`. This breakdown counts sets
of local start positions, separately from the range comparison above. An
extra declaration means the native reply contained exactly one additional
start, at the planned declaration. The scores retain *all* disagreements.

| Sample | Identical starts | Only extra declaration in native | Other differences |
| --- | ---: | ---: | ---: |
| A | 0 | 222 | 78 |
| B | 3 | 225 | 72 |

## Other operations and process-tree memory

The first hit is measured from initialize to a verified startup definition.
Edit means visibility of a changed declaration in the outline. Search hits
require the expected name and file. Timings are in ms. Peak and settled RSS are
the medians of six process-tree measurements in MiB. Max peak
is the largest sampled peak, and processes is the maximum seen at any sample.
Sampling targets 50 ms and can miss short spikes or double-count shared pages.

| Start | Server | Edit P95 | Search P95 | Hits | First hit | Peak | Max peak | Settled | Processes |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Cold | 0.28.0 | 14.4 | 171.0 | 600/600 | 100.2 | 501.0 | 518.2 | 432.5 | 1 |
| Cold | Local build | 6.4 | 165.6 | 600/600 | 67.8 | 508.4 | 517.8 | 440.7 | 1 |
| Cold | TypeScript server | 15.0 | 5,065.3 | 600/600 | 19,466.4 | 3,209.2 | 3,270.5 | 3,165.2 | 4 |
| Warm | 0.28.0 | 5.2 | 209.4 | 600/600 | 78.6 | 493.5 | 517.4 | 364.1 | 1 |
| Warm | Local build | 10.0 | 177.2 | 600/600 | 69.2 | 510.8 | 531.3 | 372.0 | 1 |
| Warm | TypeScript server | 18.3 | 5,375.1 | 600/600 | 42,135.5 | 3,211.7 | 3,299.6 | 3,114.7 | 4 |

Every measured operation in these trials passed the replay checks.

## Trial spread

Individual P95 values in ms are shown to make scheduling variance visible.
A pooled P95 is calculated from raw requests and can differ from every trial's P95.

| Start | Server | Method | 1 | 2 | 3 | 4 | 5 | 6 |
| --- | --- | --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Cold | 0.28.0 | Definition | 1,696.0 | 2,327.0 | 1,602.6 | 2,358.8 | 2,069.7 | 2,233.9 |
| Cold | 0.28.0 | References | 8,775.5 | 15,033.6 | 7,234.6 | 10,544.7 | 13,246.0 | 13,577.6 |
| Cold | Local build | Definition | 988.5 | 438.0 | 251.1 | 329.6 | 302.1 | 300.7 |
| Cold | Local build | References | 1,685.6 | 1,191.9 | 1,132.9 | 1,318.5 | 2,384.5 | 1,231.7 |
| Cold | TypeScript server | Definition | 1,311.1 | 871.9 | 1,099.1 | 1,438.4 | 1,065.5 | 1,897.5 |
| Cold | TypeScript server | References | 1,912.4 | 1,341.6 | 1,727.8 | 1,707.6 | 1,723.5 | 2,124.2 |
| Warm | 0.28.0 | Definition | 1,867.7 | 1,471.3 | 905.8 | 1,067.2 | 2,315.8 | 2,086.2 |
| Warm | 0.28.0 | References | 8,268.1 | 8,326.2 | 7,348.1 | 7,129.1 | 8,658.6 | 6,718.1 |
| Warm | Local build | Definition | 274.9 | 314.1 | 372.9 | 395.4 | 226.9 | 391.0 |
| Warm | Local build | References | 966.7 | 1,105.9 | 807.6 | 1,119.2 | 1,288.8 | 1,055.2 |
| Warm | TypeScript server | Definition | 1,060.8 | 2,019.5 | 2,464.8 | 1,053.2 | 1,036.3 | 1,584.2 |
| Warm | TypeScript server | References | 1,761.2 | 4,183.5 | 2,982.0 | 2,368.2 | 1,470.7 | 1,877.3 |

Relative to the release, median sampled peak RSS rose by 7.4 MiB cold and
17.3 MiB warm. Median peaks in serial samples A and B rose by 75.8 and
33.3 MiB. Warm edit P95 rose from 5.2 to 10.0 ms. The edit step measures
when a changed declaration appears in the document outline.

## Changes under test

- Keep checked references when a first on-demand parse sees exactly the scanned
  bytes. Validate the actual input digests on reuse, including open buffers.
  Reuse a scratch buffer inside a single request.
- Resolve imports only for candidate export names, including forwarded aliases.
  The resolver still decides which declaration each use reaches.
- Let small queued reads on open scripts run at bounded checkpoints. Stop at
  mutations and other barriers. Cancellation remains per request.
- Parse reserved caller roots and collect receiver import hints on up to four
  workers. Bind the fixed list of compiler inputs without concurrent access
  to the session, checker, registry or workspace reader.

## Correctness and memory outside the timed runs

All of these checks used the executable identified in the reproduction
section. They ran separately from latency measurements and did not open an
editor.

### Unsaved callers and cache lifetime

For `toString`, `getTitle`, `findSectionHeaders` and
`ensureNoDisposablesAreLeakedInTestSuite`, a same-width edit at one call
invalidated the definition and removed exactly that use from references.
Undo restored the original digest, and the second query at each version
agreed with the first. Both on-demand and preloaded sessions passed on the
[release](edits/before/references.json) and [local build](edits/after/references.json).
The local build also returned identical sets of 4,272 ranges for `dispose`
in two fresh sessions, one of which searched for another member first.

A separate [retention run](edits/retention/references.json) used one on-demand
process over 18 cycles of opening both files, looking up `toString`, applying
a distinct unsaved edit, restoring the original and closing both documents.
Each cycle checked three definitions and six sets of references. All
post-close samples had four loaded files, 74,789 estimated TypeScript
index bytes and 1,086,720 bytes of workspace search hints.

| Post-close measure | Median of first 6 (MiB) | Median of last 6 (MiB) | Observed range (MiB) |
| --- | ---: | ---: | ---: |
| Process RSS | 350.45 | 342.54 | 298.66–374.32 |
| Go live heap at the most recent GC | 166.95 | 167.36 | 116.51–204.54 |

The index estimate stayed constant for this workload. The most recent
collection can occur while a graph is still active. No explicit GC was
requested. These samples cannot rule out leaks in longer runs or other
projects.

### Cross-language coverage

- [Six navigation runs](checks/navigation.json) each matched 480 expected
  sets of locations, including 90 empty and 102 multi-target results.
  The matrix covers workspace, snapshot and pinned sessions with both
  on-demand loading and preloading.
- [17 pinned source trees](checks/projects.json.gz) matched 246 of 246
  expected answers per loading mode. [17 language contracts](checks/contracts.json.gz)
  passed 425 checks and 120 edit cycles per language.
- [Workspace symbols](checks/workspace-symbols.json) included the exact
  expected declaration once in all 600 queries. Each loading mode ran
  100 queries from the burst workload and both 100-position samples.
  An absent name returned an empty list in each mode.

### Editing and type-directed navigation

We replayed [two sets of 100 positions](checks/strict.json) with and without
an unrelated document left open. Each case exercised five states. The
original caller was opened, changed to a missing name and restored. Then an
empty unsaved target hid the old disk version until the file was closed.
The test checked the exact destination or empty set expected at each step,
including independently verified [alternate declarations](checks/compiler-alternatives.json)
when an edit exposed another valid target. All 2,000 answers matched.
The raw data covers [A](checks/strict-plans.json.gz), [B](checks/strict-second.json.gz),
[A with an open sibling](checks/retain-plans.json.gz) and
[B with an open sibling](checks/retain-second.json.gz).

The separate [receiver suite](../../navigation/README.md) tested 745
historically ambiguous member accesses with TypeScript 5.9.3 as an
independent check. The expected sets cover 59 empty, 678 single-target
and eight multi-target results. The local build matched all 745 in both
[on-demand](checks/receivers-onDemand.json.gz) and [preload](checks/receivers-preload.json.gz)
runs. The [native server](checks/receivers-native.json.gz) matched
680 of 745. These checks concern definitions only.

The Go suite passed in the main module and its nested TypeScript bridge.
The Go race detector passed on the bridge, and on focused tests in the
server and lexical packages for scheduling, cancellation and script
navigation. The offline benchmark checks passed in the accuracy, performance,
navigation and shared harness suites.

### Repeated editing

For each of [TypeScript](checks/edits-typescript.json.gz) and
[JavaScript](checks/edits-javascript.json.gz), the small cross-file test made
12,000 distinct unsaved edits and checked the destination after each edit.
There were zero wrong targets. The estimated index held at 2,652 bytes for
TypeScript and 2,683 bytes for JavaScript. Each cell below is a median in MiB
of 600 evenly spaced samples in that interval, one every four edits. The
extra sample after the first edit is present in the raw file.

| Process memory | 1–2,400 | 2,401–4,800 | 4,801–7,200 | 7,201–9,600 | 9,601–12,000 |
| --- | ---: | ---: | ---: | ---: | ---: |
| TypeScript RSS | 71.96 | 79.64 | 80.22 | 81.17 | 81.18 |
| TypeScript Go live heap | 21.67 | 21.73 | 21.70 | 21.71 | 21.71 |
| JavaScript RSS | 42.78 | 42.87 | 42.91 | 43.21 | 43.11 |
| JavaScript Go live heap | 3.08 | 3.08 | 3.05 | 3.07 | 3.05 |

To repeat the memory checks, use an empty output directory, the executable
under test and the pinned source directory. The TypeScript corpus is
expected at `$SOURCES/ts`. These commands use LSP over stdio.

```sh
python3 -B bench/contracts.py --one-lsp "$AFTER" --out "$OUT/edits" \
  --rounds 12000 --distinct-edits --languages typescript javascript
python3 -B bench/performance/verify_references.py --sources "$SOURCES" \
  --one-lsp "$AFTER" --out "$OUT/retention" --memory-rounds 18 --check-order
```

### Two isolated costs

These [Go microbenchmarks](checks/microbenchmarks.txt) isolate components
and exclude LSP transport. They used `GOMAXPROCS=2` on the same host.
Allocated bytes measure cumulative allocations per operation. They do
not predict process RSS.

| Test | Variant | Time (ms/op) | Bytes allocated/op | Allocations/op |
| --- | --- | ---: | ---: | ---: |
| Unrelated imports | Resolve all | 25.67 | 10,743,521 | 137,223 |
| Unrelated imports | Filter spellings first | 1.52 | 228,577 | 3,225 |
| Caller scan | Independent read buffers | 6.41 | 6,548,858 | 2,826 |
| Caller scan | One request-local buffer | 4.04 | 167,280 | 2,058 |

The [import test](../../../internal/lexical/ecma_reference_test.go)
resolves 800 references across 400 files with 20 unrelated imports each.
The table uses one benchmark run per variant. The [scan test](../../../internal/server/ts_cache_input_test.go)
uses 256 files and reports the median of three runs per variant.

## Reproduction

- [VS Code source](https://github.com/microsoft/vscode/tree/f1a4fb101478ce6ec82fe9627c43efbf9e98c813) at `f1a4fb101478ce6ec82fe9627c43efbf9e98c813`.
- Linux 6.18.64 x86-64, AMD EPYC 9V74, 4 CPU quota, 32 GiB cgroup,
  `GOMAXPROCS=4`, Go 1.27.5, Python 3.12.14, psutil 7.2.2, Node.js 24.22.3.
- typescript-language-server 6.1.0 with TypeScript 5.9.3. Both One LSP
  executables use the same Linux x64 release build settings and embedded Rust
  archive. Both report version 0.28.0. SHA-256 identifies the exact files.
- Release input `2ba4e52` with binary `053c241b63747a97102a4f1f123cc9261b3155259dd0ecc9ee91b8bff7fb5cc8`.
- Local input `c957262` with binary `75607b56cdd53a1a877cde29c93ba21c9ebac19981493ff0f282ceeef726b058`.
- Cold uses fresh application state. Warm restarts with the same on-disk state.
  Compiler and OS page caches are retained. The host is shared and the runs
  are sequential. Round numbers denote repetitions. The release and native runs
  were recorded once on this host and reused for successive candidate builds.
  These measurements form trials 1–3. For a separate check we ran all three
  executables again, rotating their order across trials 4–6. The orders were
  release → local → native, local → native → release and native → release → local.
  Each server completed both starts before the next one ran. The headline
  numbers include all six trials, with equal numbers of queries. Host load
  can affect the tail, especially in the smaller first-use samples.

Use the [setup and live replay instructions](../../performance/README.md#typescript-navigation-regression)
or recompute the [stored results](result.json) from the raw files without
starting a language server.

```sh
D=bench/results/ts-navigation
python3 -B bench/performance/compare_navigation.py "$D" --trials 6 \
  --serial "$D/serial/1" --serial "$D/serial/2" --serial "$D/serial/3" --verify-gains
```
