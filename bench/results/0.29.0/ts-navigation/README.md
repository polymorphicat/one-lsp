# TypeScript navigation measurements for 0.29.0

[Timing and range comparisons](REPORT.md) · [Numeric measurements](result.json) · [Process memory after inactivity](idle.json)

These measurements use the Linux x64 release executable in one VS Code source checkout. All clients send LSP directly over stdio. The 0.28.0 and native measurements were collected in earlier sessions on the same host. The workstation was configured with four CPUs and 32 GiB RAM. Machine load, compiler dependencies and OS file caches may vary.

## Verify without a server

From the repository root, use Python 3.10 or later.

```sh
report=bench/results/0.29.0/ts-navigation
python3 -B "$report/make_report.py" --check "$report/result.json"
python3 -B "$report/test_make_report.py"
python3 -B "$report/chart.py" --check
```

The check recalculates nearest-rank percentiles, per-query agreement and summary tables, verifies the payload checksum and regenerates the report text. The tests exercise the archived measurements and reject inconsistent input. Aggregate counts cannot recover the original replies. Use the full replay to check exact ranges independently.

## Repeat the benchmark

Prepare the pinned public source, 0.28.0 binary, TypeScript 5.9.3 and typescript-language-server 6.1.0 as described in the [benchmark setup](../../../README.md). Follow the [navigation replay](../../../performance/README.md#typescript-navigation-regression) with three trials for each profile. Use a fresh server for each serial sample, both with and without a preceding definition query. Set `GOMAXPROCS=4`. Keep the controls and all RSS traces.

Run the following commands with `OUT` pointing to the captured trials and `AFTER` pointing to the 0.29.0 executable. The new report goes in a separate directory. Supply `--revision` with the complete source commit if known.

```bash
python3 -B bench/performance/compare_navigation.py "$OUT" --trials 3 \
  --serial "$OUT/serial/1" --serial "$OUT/serial/2" --serial "$OUT/serial/3" \
  --references-only "$OUT/solo/1" --references-only "$OUT/solo/2" \
  --references-only "$OUT/solo/3" --verify-gains > "$OUT/report.json"
python3 -B "$report/make_report.py" "$OUT" --out "$OUT/summary" --bench bench \
  --sha256 "$(sha256sum "$AFTER" | cut -d ' ' -f 1)"
python3 -B "$report/make_report.py" --check "$OUT/summary/result.json"
```

The full comparison verifies both endpoints of retained and newly added local ranges. It requires the same definition targets across the three servers. Newly added reference ranges must also appear in the native replies. This check is independent of elapsed time. The reference queries ask to exclude declarations. See the [remaining differences](REPORT.md#remaining-serial-differences) before using these numbers as a measure of correctness.

## Idle memory

In a separate run, the same server stayed connected for five cycles. Each cycle opened the first caller in sample A, requested references twice, closed the unchanged document, then polled status every 300 ms. The two replies and all five cycles returned the same 117 ranges. No child process appeared in the samples. Status polling did not renew the 15-second project lifetime.

| Cycle | Active RSS, MiB | Reclaimed RSS, MiB | Live Go heap after GC, MiB | Seconds until reclamation |
| ---: | ---: | ---: | ---: | ---: |
| 1 | 1,436.0 | 67.8 | 3.28 | 16.95 |
| 2 | 1,442.4 | 68.5 | 3.25 | 16.55 |
| 3 | 1,439.4 | 68.7 | 3.25 | 16.63 |
| 4 | 1,441.3 | 69.6 | 3.27 | 16.46 |
| 5 | 1,434.8 | 69.7 | 3.27 | 17.62 |

Reclamation requires an expired project, a completed sweep, a higher collection count and RSS below half the active reading. The clock starts after the active sample. The live-heap check allows up to 32 MiB of growth above the first idle reading. These five cycles exercise the release path for this particular project. They cannot exclude all leaks or predict peak RSS on other projects.

```sh
python3 -B bench/performance/verify_project_idle.py \
  --sources "$SOURCES" --one-lsp "$AFTER" --rounds 5 --out "$OUT/idle"
```

## Which reference starts differ?

The same 200 paired queries ran three times each. All local starts per query were stable across those trials. The table counts **one trial per query** to avoid counting repetitions. A start shared by different queries counts once per query. External locations are shown separately.

| Sample | Shared | Only in One LSP | Only in native | Planned declaration | Other declaration name | Different declaration target | JSDoc link to target | External in native |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| A | 90,908 | 0 | 121 | 95 | 24 | 0 | 2 | 0 |
| B | 88,935 | 0 | 260 | 96 | 68 | 96 | 0 | 3 |

Of the 381 native-only local starts, 191 coincide with the planned declaration and 92 are other declaration names. Both clients requested `includeDeclaration: false`. Two JSDoc links to `autorun` resolve to the expected declaration but One LSP missed them. The 96 remaining starts come from one `toString` query. The TypeScript checker resolves those tokens to named declarations outside the planned target. Related methods, including inherited methods, can still be useful results. These classifications describe what differs and do not establish which answer a user would prefer.

To reproduce, use the exact VS Code snapshot and paired trials above, with TypeScript 5.9.3 available to Node. Set `VSCODE` to the checkout root. The following command reads `src/tsconfig.json` and checks both sets of starts against the published counts. It requires the measured 0.29.0 executable digest and identical starts in all three trials.

```sh
node --max-old-space-size=7088 "$report/classify.cjs" "$VSCODE" "$OUT"
```

[Classification script](classify.cjs) · [Sample A](../../../accuracy/plans/ts.json) · [Sample B](../../../accuracy/second/ts.json)
