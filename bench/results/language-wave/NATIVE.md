# Navigation at 29 caller positions

[Project results](README.md) · [Control setups](REPORT.md#server-setups) · [Normalized probe replies](probes.json.gz)

Each pair uses the same project revision, source tree, caller position, method and expected targets. The [probe](../../navigation/native_probe.py) opened only the caller, waited two seconds and requested each listed method once per site. Initialization had 120 seconds and each navigation request had 30 seconds. This fixed wait cannot establish readiness.

| Method | Planned | Shared | One LSP on shared | Controls on shared |
| --- | --- | --- | --- | --- |
| definition | 29 | 29 | 29 exact | 14 exact, 7 missing, 4 wrong, 4 timeouts |
| declaration | 29 | 9 | 9 exact | 3 missing, 3 wrong, 3 errors |
| implementation | 24 | 12 | 12 exact | 9 missing, 3 timeouts |
| All | 82 | 50 | 50 exact | 14 exact, 19 missing, 7 wrong, 7 timeouts, 3 errors |

Shared requests exclude unadvertised methods and method-not-found replies. Timeouts and other errors still count. Exact results contain precisely the expected files and zero-based UTF-16 token starts. Missing covers empty or partial replies. Wrong includes extra or different locations. A timeout leaves the eventual result unknown.

## Controls by language

Method columns include unsupported requests. A dash means none was planned. The installed control version came from the test setup. Only some servers reported versions during initialization.

| Language | Installed control | Shared | Definition | Declaration | Implementation |
| --- | --- | --- | --- | --- | --- |
| Clojure | clojure-lsp@2026.10.15-11.42.38 | 9/9 | 3 exact | 3 wrong | 3 missing |
| Elixir | expert@0.2.7 | 9/9 | 1 exact, 2 missing | 3 missing | 3 missing |
| Haskell | haskell-language-server@2.9.0.1+ghc9.6.6 | 2/6 | 2 exact | 2 unsupported | 2 unsupported |
| Julia | LanguageServer.jl@6.0.1 | 3/9 | 2 wrong, 1 timeout | 3 unsupported | 3 unsupported |
| Perl | PerlNavigator@0.8.20 | 3/9 | 1 missing, 2 wrong | 3 unsupported | 3 unsupported |
| PowerShell | PSES@4.7.0+pwsh7.7.1 | 3/9 | 3 exact | 3 unsupported | 3 unsupported |
| R | languageserver@0.3.23 | 6/9 | 3 timeouts | 3 unsupported | 3 timeouts |
| Ruby | ruby-lsp@0.26.11 | 3/7 | 3 exact | 3 unsupported | 1 unsupported |
| SQL | sqls@0.2.48 | 3/6 | 3 missing | 3 unsupported | — |
| Swift | SourceKit-LSP@Swift-6.1.2 | 9/9 | 2 exact, 1 missing | 3 errors | 3 missing |

Julia and Perl returned the expected file and line on all four differing definitions, at column 0 instead of 9 and 4 respectively. Clojure declarations selected imports in the caller. The expected locations were the defining forms. Swift returned declaration error `-32001`. Some servers reserve implementation for callbacks, protocols or dispatch, while these queries include ordinary functions.

## Observed time and process memory

Values are **One LSP / control**. Initialization starts at launch. The first reply or timeout includes the fixed wait. Each median uses only the same definition requests that both servers answered exactly, excluding launch and the fixed wait.

| Language | Initialize (ms) | First reply or timeout (ms) | Peak RSS (MiB) | Paired definitions | Paired median (ms) |
| --- | --- | --- | --- | --- | --- |
| Clojure | 32.4 / 3,196.5 | 2,830.5 / 5,201.6 | 32.5 / 225.5 | 3 | 110.891 / 4.306 |
| Elixir | 33.7 / 4,417.7 | 2,556.9 / 6,469.3 | 38.4 / 253.8 | 1 | 1.781 / 9,477.434 |
| Haskell | 51.5 / 6,953.5 | 2,073.1 / 16,237.5 | 32.9 / 618.0 | 2 | 13.514 / 3,803.273 |
| Julia | 30.7 / 56,071.2 | 2,058.2 / 88,097.7 | 39.0 / 968.7 | 0 | — |
| Perl | 36.4 / 1,521.5 | 4,286.1 / 3,820.9 | 254.0 / 149.4 | 0 | — |
| PowerShell | 33.3 / 5,484.4 | 2,279.3 / 15,337.1 | 46.0 / 285.2 | 3 | 182.632 / 88.572 |
| R | 50.2 / 22,164.9 | 2,089.4 / 54,256.8 | 26.5 / 1,157.5 | 0 | — |
| Ruby | 55.8 / 1,908.8 | 2,497.3 / 4,713.3 | 34.3 / 110.3 | 3 | 409.692 / 629.214 |
| SQL | 147.5 / 51.3 | 4,131.3 / 2,497.2 | 38.9 / 22.5 | 0 | — |
| Swift | 99.7 / 3,442.1 | 2,200.0 / 6,334.0 | 36.3 / 306.1 | 2 | 18.751 / 1,843.890 |

One session per project and server ran on a shared Linux x86-64 host. Two CPUs were available except for the Haskell and Elixir controls, which had one. RSS sums sampled resident memory across the process tree through the query phase. Sampling targeted 50 ms, excluded shutdown and may miss peaks or double-count shared pages. The small samples, setup differences and unequal session durations prevent conclusions about steady-state speed or feature parity.

## Separate trials

These trials used the same caller positions and expected targets. They do not enter the primary totals. The wait is per open and the limit is per request. All separate R and Ruby trials used one CPU.

| Separate trial | Wait / limit (s) | Definition | Declaration | Implementation |
| --- | --- | --- | --- | --- |
| Elixir, longer wait | 75 / 30 | 3 exact | 3 missing | 3 missing |
| Elixir, build and index markers | 2 / 30 | 3 exact | 3 missing | 3 missing |
| Julia, longer request limit | 2 / 120 | 3 wrong | 3 unsupported | 3 unsupported |
| R, automatic, one CPU | 2 / 30 | 3 timeouts | 3 unsupported | 3 timeouts |
| R, automatic, diagnostics off | 40 / 45 | 3 timeouts | 3 unsupported | 3 timeouts |
| R, lazy, default diagnostics | 2 / 30 | 3 exact | 3 unsupported | 3 missing |
| R, lazy, diagnostics off | 2 / 30 | 3 exact | 3 unsupported | 3 missing |
| Ruby, one CPU | 2 / 30 | 2 exact, 1 missing | 3 unsupported | 1 unsupported |
| Ruby, one CPU, longer wait | 15 / 30 | 3 exact | 3 unsupported | 1 unsupported |
| Swift, longer wait | 15 / 30 | 3 exact | 3 errors | 3 missing |

Longer waits improved Swift and Elixir definitions. Expert was still indexing after the 75-second wait. Its marker trial waited an additional 76.4 seconds for build and index evidence. Both longer Elixir trials logged a test-module analysis failure. Lazy R indexing resolved all three definitions. Julia's longer request limit produced a first reply at column zero. A separate Swift index barrier timed out after 265 seconds before navigation began.
