# TypeScript navigation on VS Code · 0.29.0

[Reproduce or verify](README.md) · [Idle memory](README.md#idle-memory) · [Range comparison](#what-matched)

Three trials per server and workload. Each latency cell pools individual requests from three fresh processes. P95 and P99 use nearest rank in milliseconds. Lower is faster. Native means typescript-language-server 6.1.0 with TypeScript 5.9.3.

The 0.28.0 and native controls come from earlier runs of this workload on the same host. The new build ran separately. Trials match by plan and order within a trace. Machine load and cache history can differ between runs. This is a single-workspace replay.

## Navigation latency

Across six reference workloads, 0.29.0 had lower P95 than 0.28.0 in 6/6 and lower P99 in 3/6. Against native, the corresponding counts were 6/6 and 4/6. The workloads reuse the same workspace and some queries.

| Workload | Method | 0.28.0 P95 / P99 | 0.29.0 P95 / P99 | Native P95 / P99 |
| --- | --- | ---: | ---: | ---: |
| Refs only A | References | 6,121.4 / 7,694.2 | 1,905.0 / 4,685.3 | 3,528.0 / 16,065.9 |
| Refs only B | References | 5,948.6 / 7,187.1 | 2,070.4 / 9,166.0 | 2,787.2 / 16,023.1 |
| Paired A | Definition | 449.5 / 859.3 | 297.3 / 1,255.3 | 439.1 / 874.0 |
| Paired A | References | 8,230.9 / 12,600.9 | 1,783.1 / 4,177.0 | 4,513.9 / 12,834.9 |
| Paired B | Definition | 501.4 / 950.3 | 269.5 / 776.4 | 416.2 / 989.6 |
| Paired B | References | 6,078.8 / 7,378.1 | 2,487.4 / 9,896.7 | 3,830.0 / 13,341.1 |
| Cold burst | Definition | 621.9 / 3,026.6 | 761.2 / 3,544.7 | 1,456.8 / 7,056.5 |
| Cold burst | References | 3,107.5 / 20,092.6 | 1,523.6 / 13,528.4 | 1,760.9 / 9,232.1 |
| Warm burst | Definition | 274.8 / 729.6 | 491.5 / 4,331.8 | 1,657.4 / 6,441.5 |
| Warm burst | References | 1,852.7 / 11,437.7 | 1,756.5 / 17,698.5 | 2,178.3 / 8,475.0 |

Each cell has 300 observations per method. Samples A and B contain 100 different cross-file caller positions each, with no overlap between the samples. Repetitions add timing observations, not new positions. The pooled P99 is observation 297 in sorted order, so the three longest waits can all exceed it.

- **Refs only** starts a new server without a definition probe. Every lookup starts at a caller. The first lookup retries until its known caller appears. Retry waits of up to 300 ms each count toward that one observation. Every final reference reply must equal the same server’s paired reply at that slot and trial.
- **Paired** runs a startup check, then looks up a definition and references in sequence at each caller. Each method has its own timer. Both serial profiles open files as needed without editing. One LSP uses on-demand indexing with the disk cache disabled. Ordinary request timers include normalization and sorting and exclude digest computation. The first references-only timer wraps the whole readiness loop, including digest computation.
- **Burst** opens 20 files and makes 50 unsaved edits. It sends four definitions and four reference requests per batch, cycling through 11 positions per method. Definitions start at callers and references at declarations. Times include queueing through receipt of the full reply frame. A second phase covers document and workspace symbols. Memory includes both phases.
- **Cold** uses fresh application state. **Warm** starts new processes against the preceding state. Both keep the installed toolchains, dependencies and OS page cache.

### Reference latency differences

Percentage change for 0.29.0 relative to each control. Positive means a longer wait.

| Workload | Method | P95 vs 0.28.0 | P99 vs 0.28.0 | P95 vs native | P99 vs native |
| --- | --- | ---: | ---: | ---: | ---: |
| Refs only A | References | -68.9% | -39.1% | -46.0% | -70.8% |
| Refs only B | References | -65.2% | +27.5% | -25.7% | -42.8% |
| Paired A | References | -78.3% | -66.9% | -60.5% | -67.5% |
| Paired B | References | -59.1% | +34.1% | -35.1% | -25.8% |
| Cold burst | References | -51.0% | -32.7% | -13.5% | +46.5% |
| Warm burst | References | -5.2% | +54.7% | -19.4% | +108.8% |

## First responses

The three entries in each cell follow trial order. The launch clock begins before process startup. The reference clock starts at the first request, after opening the caller. Both end at the first verified reference answer. The number of attempts includes the successful one.

| Sample | Server | From launch, ms | From request, ms | Attempts |
| --- | --- | ---: | ---: | ---: |
| A | 0.28.0 | 9,211.3 / 6,545.8 / 5,601.8 | 9,187.5 / 6,528.0 / 5,569.6 | 1 / 1 / 1 |
| A | 0.29.0 | 16,599.5 / 14,565.5 / 12,541.5 | 16,569.5 / 14,535.6 / 12,450.0 | 1 / 1 / 1 |
| A | Native | 20,394.2 / 24,157.0 / 22,665.9 | 20,236.2 / 24,015.8 / 22,464.2 | 47 / 58 / 54 |
| B | 0.28.0 | 3,396.4 / 7,159.6 / 7,104.3 | 3,382.5 / 7,143.5 / 7,069.7 | 1 / 1 / 1 |
| B | 0.29.0 | 7,407.5 / 9,162.5 / 9,541.0 | 7,382.4 / 9,136.5 / 9,495.3 | 1 / 1 / 1 |
| B | Native | 27,581.7 / 25,339.5 / 35,601.2 | 27,428.7 / 25,180.7 / 35,474.0 | 56 / 53 / 57 |

Paired serial first calls at the first caller, in trial order. These times begin after the startup definition check. The first reference follows the timed definition.

| Sample | Server | First definition, ms | First references, ms |
| --- | --- | ---: | ---: |
| A | 0.28.0 | 277.4 / 297.5 / 202.0 | 11,603.3 / 12,380.9 / 12,235.7 |
| A | 0.29.0 | 2,343.9 / 672.8 / 1,255.3 | 8,877.9 / 23,790.8 / 12,327.8 |
| A | Native | 33.6 / 98.6 / 103.2 | 6,352.4 / 7,833.2 / 5,336.3 |
| B | 0.28.0 | 313.4 / 289.4 / 95.7 | 6,131.0 / 3,853.0 / 3,147.4 |
| B | 0.29.0 | 370.7 / 143.6 / 610.6 | 6,411.2 / 9,950.1 / 9,896.7 |
| B | Native | 33.6 / 50.7 / 99.6 | 9,390.0 / 4,509.0 / 3,615.3 |

The burst startup clock runs from initialization to a verified definition, including any startup polling. First-use and repeat P95 / P99 describe the navigation phase separately. Per cell, 33 first visits cover each of 11 positions in each trial. The remaining 267 are repeat visits. Startup can already have touched one position. With 33 observations P99 is the maximum.

| Start | Server | Startup median | First def | Repeat def | First refs | Repeat refs |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| Cold burst | 0.28.0 | 170.4 | 3,186.0 / 3,406.3 | 126.5 / 367.2 | 26,470.0 / 37,666.0 | 396.8 / 887.4 |
| Cold burst | 0.29.0 | 111.6 | 4,307.9 / 4,665.1 | 595.9 / 1,393.6 | 16,065.5 / 17,870.0 | 1,128.9 / 1,580.3 |
| Cold burst | Native | 22,176.3 | 7,972.2 / 9,232.9 | 1,013.7 / 1,629.1 | 9,836.0 / 11,377.1 | 1,250.3 / 1,754.1 |
| Warm burst | 0.28.0 | 71.7 | 869.4 / 980.9 | 129.3 / 272.6 | 17,781.7 / 17,932.9 | 423.7 / 636.9 |
| Warm burst | 0.29.0 | 514.4 | 5,415.9 / 5,789.1 | 243.3 / 720.4 | 18,185.2 / 19,993.1 | 829.2 / 2,143.8 |
| Warm burst | Native | 36,095.1 | 7,053.4 / 8,519.8 | 979.1 / 1,657.4 | 8,796.7 / 10,608.9 | 1,392.8 / 1,804.2 |

<details>
<summary>Reference P95 / P99 by individual trial, in milliseconds</summary>

| Workload | Server | Trial 1 | Trial 2 | Trial 3 |
| --- | --- | ---: | ---: | ---: |
| Refs only A | 0.28.0 | 6,783.7 / 11,831.0 | 5,564.8 / 6,845.9 | 5,569.6 / 7,212.4 |
| Refs only A | 0.29.0 | 2,038.0 / 3,065.6 | 1,124.5 / 4,309.4 | 1,905.0 / 4,685.3 |
| Refs only A | Native | 3,482.6 / 10,203.4 | 3,582.1 / 16,065.9 | 3,041.8 / 10,956.9 |
| Refs only B | 0.28.0 | 5,402.2 / 7,035.0 | 5,948.6 / 7,143.5 | 5,855.7 / 7,810.0 |
| Refs only B | 0.29.0 | 2,098.0 / 7,382.4 | 1,801.0 / 9,136.5 | 1,782.4 / 9,495.3 |
| Refs only B | Native | 2,610.0 / 12,824.9 | 3,313.0 / 15,246.8 | 3,440.5 / 16,023.1 |
| Paired A | 0.28.0 | 9,498.8 / 12,600.9 | 5,773.3 / 12,380.9 | 6,990.3 / 12,235.7 |
| Paired A | 0.29.0 | 2,117.1 / 3,695.5 | 1,783.1 / 4,177.0 | 1,478.1 / 2,828.3 |
| Paired A | Native | 4,873.8 / 12,834.9 | 4,513.9 / 14,680.2 | 2,960.7 / 10,121.9 |
| Paired B | 0.28.0 | 6,131.0 / 8,456.9 | 5,972.9 / 7,378.1 | 5,357.1 / 6,499.4 |
| Paired B | 0.29.0 | 2,046.0 / 6,411.2 | 2,058.6 / 8,469.1 | 2,783.6 / 9,896.7 |
| Paired B | Native | 3,209.3 / 11,176.8 | 4,509.0 / 14,557.1 | 2,567.1 / 10,586.6 |
| Cold burst | 0.28.0 | 1,745.5 / 13,952.8 | 2,256.8 / 24,528.9 | 3,525.0 / 15,911.8 |
| Cold burst | 0.29.0 | 1,580.3 / 10,766.8 | 1,199.1 / 15,521.7 | 1,161.5 / 13,528.4 |
| Cold burst | Native | 1,547.7 / 9,232.4 | 1,754.1 / 7,053.2 | 1,920.8 / 7,970.5 |
| Warm burst | 0.28.0 | 1,027.0 / 11,437.7 | 1,160.4 / 11,229.2 | 1,852.7 / 9,630.4 |
| Warm burst | 0.29.0 | 2,143.8 / 16,101.4 | 1,434.1 / 15,990.9 | 1,294.5 / 17,698.5 |
| Warm burst | Native | 2,051.6 / 6,841.9 | 3,027.8 / 8,475.0 | 1,879.3 / 6,440.5 |

</details>

## Memory and other operations

RSS in MiB sums the server process tree at each sample, counting each PID once. The first three values are the sampled maximum in each trial. The last column is the median of three settled values, each a median over two seconds after two idle seconds. The sampling target is 75 ms for serial runs and 50 ms for bursts. Short spikes can be missed, shared pages can be counted more than once, and these peaks are observations rather than enforced memory limits.

| Workload | Server | Peak 1 | Peak 2 | Peak 3 | Median settled |
| --- | --- | ---: | ---: | ---: | ---: |
| Refs only A | 0.28.0 | 677.2 | 694.4 | 672.8 | 569.9 |
| Refs only A | 0.29.0 | 1,906.0 | 1,917.3 | 1,950.4 | 1,878.3 |
| Refs only A | Native | 3,857.6 | 4,039.6 | 3,986.5 | 3,891.7 |
| Refs only B | 0.28.0 | 636.9 | 650.0 | 627.4 | 353.5 |
| Refs only B | 0.29.0 | 1,907.5 | 1,932.7 | 1,922.9 | 1,878.9 |
| Refs only B | Native | 3,737.3 | 3,719.6 | 3,875.3 | 3,722.4 |
| Paired A | 0.28.0 | 677.5 | 628.4 | 626.4 | 558.8 |
| Paired A | 0.29.0 | 1,952.5 | 1,971.3 | 1,976.3 | 1,891.0 |
| Paired A | Native | 3,648.8 | 3,719.8 | 3,712.8 | 3,689.3 |
| Paired B | 0.28.0 | 629.8 | 677.9 | 671.9 | 368.4 |
| Paired B | 0.29.0 | 1,929.1 | 1,952.9 | 1,918.9 | 1,885.4 |
| Paired B | Native | 3,949.6 | 3,872.6 | 4,019.8 | 3,878.5 |
| Cold burst | 0.28.0 | 451.9 | 447.3 | 465.3 | 436.8 |
| Cold burst | 0.29.0 | 1,977.4 | 1,981.7 | 1,954.8 | 1,952.2 |
| Cold burst | Native | 3,528.2 | 3,315.8 | 3,255.7 | 3,201.9 |
| Warm burst | 0.28.0 | 515.0 | 520.3 | 498.2 | 371.8 |
| Warm burst | 0.29.0 | 1,975.7 | 1,973.2 | 1,986.9 | 1,894.8 |
| Warm burst | Native | 3,202.9 | 3,256.5 | 3,172.3 | 3,151.0 |

Burst controls in milliseconds, P95 / P99. Each server and start has 300 document-symbol requests, 300 workspace searches and 150 edit-to-outline observations. Search checks the expected name and file. Edit timing ends when the new outline symbol appears. These controls do not establish whole-response equality.

| Start | Server | Document symbols | Workspace search | Edit visibility |
| --- | --- | ---: | ---: | ---: |
| Cold burst | 0.28.0 | 129.7 / 2,671.6 | 143.6 / 4,448.3 | 10.9 / 13.6 |
| Cold burst | 0.29.0 | 176.4 / 529.2 | 575.8 / 6,992.7 | 32.1 / 356.5 |
| Cold burst | Native | 140.9 / 403.0 | 5,405.0 / 7,600.5 | 19.8 / 31.7 |
| Warm burst | 0.28.0 | 239.3 / 951.5 | 310.3 / 1,836.2 | 6.9 / 9.4 |
| Warm burst | 0.29.0 | 133.5 / 487.6 | 356.0 / 2,046.6 | 15.0 / 100.9 |
| Warm burst | Native | 122.3 / 352.2 | 7,663.5 / 11,639.9 | 13.1 / 17.7 |

## What matched

All timed navigation replies were valid and nonempty. Startup retries are recorded separately. Serial definitions and burst definitions each matched the planned target and both controls in all 600 calls. A burst reference must contain a known caller. Serial reference replies are tested against another process of the same server and separately against native.

The table compares 300 reference replies per row. Each comparison uses the sorted local range digest (repository-relative path and both UTF-16 endpoints) and the counts of results, duplicates, malformed entries and external hits. An external count cannot identify an external location. The independent profile repeats the paired comparison and is counted only once below.

| Workload | Replies | Same as 0.28.0 | Same as native | Verified expansions |
| --- | --- | ---: | ---: | ---: |
| Cold burst | 300 | 246 | 300 | 54 |
| Warm burst | 300 | 246 | 300 | 54 |
| Paired A | 300 | 249 | 0 | 51 |
| Paired B | 300 | 246 | 3 | 54 |

Across the two paired samples, 105 changed replies retained every measured 0.28.0 range and added 577 distinct local ranges confirmed by native. For each change, reconstructing all ranges with the identifier’s UTF-16 width had to reproduce all three observed local range digests. Changed burst replies also had to agree with native at the declaration and with both One LSP digests from the corresponding serial evidence. Changed burst plan indices (zero-based) were 5, 8.

### Remaining serial differences

Counts below compare repository-local starts within each query and trial. Repeated locations across replies are counted repeatedly. The columns for matched starts and native-only starts use native as a comparator. They do not establish an independent ground truth.

| Sample | Replies | 0.28.0 starts | 0.29.0 starts | Native starts | Shared | New build only | Native only | Native external |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| A | 300 | 269,985 | 272,724 | 273,087 | 272,724 | 0 | 363 | 0 |
| B | 300 | 263,691 | 266,805 | 267,585 | 266,805 | 0 | 780 | 9 |

| Sample | Replies | Same starts | Only extra declaration in native | Other differences | Native-only declaration starts | Other native-only starts |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| A | 300 | 0 | 264 | 36 | 285 | 78 |
| B | 300 | 3 | 267 | 30 | 288 | 492 |

All three servers receive reference queries with `includeDeclaration: false`. Only 3/600 paired reference replies match native under the full check. In 531/600, the local start sets differ only by the planned declaration appearing in native. 66/600 have other start-set differences. The next table counts queries whose own caller appears in the result. Aggregate overlap can be dominated by large result sets.

| Sample | Server | Caller present / 300 | Varying reference slots / 100 |
| --- | --- | ---: | ---: |
| A | 0.28.0 | 297 | 0 |
| A | 0.29.0 | 297 | 0 |
| A | Native | 297 | 0 |
| B | 0.28.0 | 294 | 0 |
| B | 0.29.0 | 294 | 0 |
| B | Native | 294 | 0 |

## Recheck the figures

The [numerical record](result.json) covers Linux x86-64, Python 3.12.14, and [VS Code at f1a4fb1014](https://github.com/microsoft/vscode/tree/f1a4fb101478ce6ec82fe9627c43efbf9e98c813). The 0.28.0 control, new build, input file sets, query plans and burst workload are identified by SHA-256. The native control is identified by its reported versions.

- 0.28.0 executable `75607b56cdd53a1a877cde29c93ba21c9ebac19981493ff0f282ceeef726b058`
- 0.29.0 executable `f92cb41bdfa393fc2ea3d278eecb2101a0a71a7f2ae00cef0e654f5d7d47f116`
- Source revision supplied for the new executable `9a234229b1e50430d67ccc78631c498d2688f9b3cfcb8cb66131599c058cabf8`

The replay scripts set Go parallelism to four. The [performance protocol](../../../performance/README.md#typescript-navigation-regression) describes the trace and comparison commands. Use three trials for each profile and both [A](../../../accuracy/plans/ts.json) and [B](../../../accuracy/second/ts.json). Run the [comparison](../../../performance/compare_navigation.py) with `--verify-gains`, plus one paired and one independent folder per trial.

In `result.json`, `groups` stores three ordered trials per server. Each `us` array holds individual request times in integer microseconds. Pool a method’s three arrays and take the sorted element at one-based rank `ceil(p × n / 100)`, then divide by 1,000 for milliseconds. `serialChecks` rows follow the two frozen plans in each trial. `serialFields` names their columns. The payload checksum covers the compact sorted-key JSON without its own checksum field. A value of 1 in a flag column means the condition held. `burstChecks` stores per-trial agreement counts. This compact record supports numeric review. Independently verifying actual response ranges and RSS samples requires the original traces or a fresh replay.
