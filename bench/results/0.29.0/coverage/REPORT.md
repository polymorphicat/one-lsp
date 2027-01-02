# Navigation breadth, depth and exact results across 27 languages

**Build** `0.29.0` · **Source** `9a234229b1e50430d67ccc78631c498d2688f9b3cfcb8cb66131599c058cabf8`
**Executable SHA-256** `f92cb41bdfa393fc2ea3d278eecb2101a0a71a7f2ae00cef0e654f5d7d47f116`

One LSP 0.29.0 enables all 27 languages by default when the client omits `initializationOptions.languages`. An explicit list restricts discovery, including an empty list. The test clients select languages explicitly, so activation is a server setting outside this score.

| Corpus | Inputs | Files | Positions | Pairs | Ops | Positive | Zero | One | Many | Exact | All replies |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Public repositories | 27 | 122 | 155 | 383 | 4 | 272 | 111 | 266 | 6 | 383/383 (100%) | 2434 |
| Language fixtures | 44 | 74 | 365 | 543 | 5 | 493 | 50 | 361 | 132 | 543/543 (100%) | 7236 |
| Build and script fixtures | 5 | 5 | 18 | 31 | 5 | 23 | 8 | 20 | 3 | 31/31 (100%) | 492 |

The public sample has **155 distinct cursor positions**. The count of positions with at least one original empty expectation is **55**. The count with at least one multi-target expectation is **3**. The 636 replies after breaking the spelling belong to the edit checks. Counting them as new negative examples would overstate coverage.

## What was measured

- A position is a project or fixture, relative query file, line and UTF-16 column on the original input. A pair adds the operation. Query files include declarations as well as callers. Different operations at a position can have different expected sets.
- Inputs are distinct repositories for real projects and distinct controlled workspaces for fixtures. Each public repository is pinned to one revision. Each fixture has a digest of its source files. Distinct examples can still be correlated.
- **Zero, one and many** partition pairs by the expected destination count. Positive means one or many. Multiple reference sites or implementation bodies do not necessarily imply ambiguity. An empty response must be a successful result with no locations.
- **Exact** counts a pair only if every measured original reply matches the entire expected set of relative files and starting positions, in any order. Duplicates, missing or extra targets, malformed results, outside locations, errors and unsupported replies all fail. End ranges, semantic equivalence and the completeness of the handwritten expectations remain unverified.
- Repeated original replies and isolated, edited and restored checks do not create pairs. A dash means there is no observation here. Missing observations and expected empty sets cannot establish that an operation is unsupported or inapplicable.
- Each Java/Kotlin query belongs to the language of its origin file. The shared workspace counts once in each language and once in the overall fixture total. Four build-system cases and the Gradle Kotlin script are listed separately.

## Breadth by language

Each denominator is 27. A language counts once when at least one original pair has the indicated expectation. The last column requires positive and zero expectations for the same operation somewhere in that corpus.

| Corpus | Any | Zero | Positive | Many | Both signs on one op |
| --- | ---: | ---: | ---: | ---: | ---: |
| Public repositories | 27/27 | 27/27 | 27/27 | 1/27 | 27/27 |
| Language fixtures | 27/27 | 17/27 | 27/27 | 27/27 | 17/27 |

## Comparable depth

The original wave contained five kinds of original evidence in every language. The table keeps these five categories fixed for comparison. **D₁** and **C₁** count single-target definition and declaration pairs. **R₂₊** counts references with multiple destinations. Each cell is a number of distinct positions for that operation. A category is all exact only if every pair in it passes. The minimum is the smallest cell. The same position can be used for D and C. The minimum describes sampling depth. It does not grade the language implementation.

| Language | Project D₁ | Project C₁ | Fixture D₁ | Fixture C₁ | Fixture R₂₊ | Seen / 5 | All exact / seen | Minimum |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| C | 3 | 2 | 4 | 2 | 1 | 5/5 | 5/5 | 1 |
| C# | 4 | 3 | 9 | 4 | 2 | 5/5 | 5/5 | 2 |
| C++ | 4 | 3 | 8 | 3 | 2 | 5/5 | 5/5 | 2 |
| Clojure | 6 | 5 | 10 | 2 | 2 | 5/5 | 5/5 | 2 |
| Dart | 4 | 3 | 5 | 2 | 1 | 5/5 | 5/5 | 1 |
| Elixir | 6 | 5 | 9 | 2 | 2 | 5/5 | 5/5 | 2 |
| Go | 4 | 3 | 17 | 5 | 2 | 5/5 | 5/5 | 2 |
| Groovy | 4 | 3 | 6 | 2 | 1 | 5/5 | 5/5 | 1 |
| Haskell | 5 | 4 | 13 | 4 | 4 | 5/5 | 5/5 | 4 |
| Java | 4 | 3 | 14 | 4 | 2 | 5/5 | 5/5 | 2 |
| JavaScript | 4 | 3 | 7 | 2 | 2 | 5/5 | 5/5 | 2 |
| Julia | 6 | 5 | 7 | 2 | 3 | 5/5 | 5/5 | 2 |
| Kotlin | 4 | 3 | 8 | 2 | 1 | 5/5 | 5/5 | 1 |
| Lua | 4 | 3 | 4 | 2 | 1 | 5/5 | 5/5 | 1 |
| Perl | 6 | 5 | 12 | 2 | 4 | 5/5 | 5/5 | 2 |
| PHP | 4 | 3 | 6 | 2 | 1 | 5/5 | 5/5 | 1 |
| PowerShell | 6 | 5 | 8 | 2 | 2 | 5/5 | 5/5 | 2 |
| Python | 4 | 3 | 14 | 4 | 2 | 5/5 | 5/5 | 2 |
| R | 6 | 5 | 6 | 2 | 3 | 5/5 | 5/5 | 2 |
| Ruby | 6 | 5 | 7 | 2 | 2 | 5/5 | 5/5 | 2 |
| Rust | 4 | 3 | 19 | 7 | 11 | 5/5 | 5/5 | 3 |
| Scala | 2 | 1 | 6 | 2 | 1 | 5/5 | 5/5 | 1 |
| Shell | 4 | 3 | 4 | 2 | 1 | 5/5 | 5/5 | 1 |
| SQL | 6 | 5 | 6 | 1 | 4 | 5/5 | 5/5 | 1 |
| Swift | 6 | 5 | 9 | 3 | 5 | 5/5 | 5/5 | 3 |
| TypeScript | 4 | 3 | 17 | 4 | 2 | 5/5 | 5/5 | 2 |
| Zig | 4 | 3 | 6 | 2 | 1 | 5/5 | 5/5 | 1 |

## Public projects

| Language | Public repository | Inputs | Files | Positions | Pairs | Ops | Positive | Zero | One | Many | Exact |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| C | curl/curl | 1 | 4 | 5 | 14 | 4 | 7 | 7 | 7 | 0 | 14/14 (100%) |
| C# | dapperlib/dapper | 1 | 5 | 5 | 11 | 3 | 7 | 4 | 7 | 0 | 11/11 (100%) |
| C++ | abseil/abseil-cpp | 1 | 5 | 5 | 14 | 4 | 10 | 4 | 10 | 0 | 14/14 (100%) |
| Clojure | ring-clojure/ring | 1 | 7 | 7 | 20 | 4 | 16 | 4 | 16 | 0 | 20/20 (100%) |
| Dart | dart-lang/pub | 1 | 4 | 5 | 11 | 3 | 7 | 4 | 7 | 0 | 11/11 (100%) |
| Elixir | elixir-plug/plug | 1 | 5 | 7 | 20 | 4 | 16 | 4 | 16 | 0 | 20/20 (100%) |
| Go | kubernetes/kubernetes | 1 | 5 | 5 | 11 | 3 | 7 | 4 | 7 | 0 | 11/11 (100%) |
| Groovy | codenarc/codenarc | 1 | 4 | 5 | 11 | 3 | 7 | 4 | 7 | 0 | 11/11 (100%) |
| Haskell | haskell/aeson | 1 | 3 | 6 | 17 | 4 | 13 | 4 | 13 | 0 | 17/17 (100%) |
| Java | apache/kafka | 1 | 5 | 5 | 11 | 3 | 7 | 4 | 7 | 0 | 11/11 (100%) |
| JavaScript | webpack/webpack | 1 | 5 | 5 | 11 | 3 | 7 | 4 | 7 | 0 | 11/11 (100%) |
| Julia | juliadata/dataframes.jl | 1 | 6 | 7 | 20 | 4 | 16 | 4 | 16 | 0 | 20/20 (100%) |
| Kotlin | ktorio/ktor | 1 | 4 | 5 | 11 | 3 | 7 | 4 | 7 | 0 | 11/11 (100%) |
| Lua | kong/kong | 1 | 3 | 5 | 11 | 3 | 7 | 4 | 7 | 0 | 11/11 (100%) |
| Perl | mojolicious/mojo | 1 | 6 | 7 | 20 | 4 | 16 | 4 | 16 | 0 | 20/20 (100%) |
| PHP | seldaek/monolog | 1 | 3 | 5 | 11 | 3 | 7 | 4 | 7 | 0 | 11/11 (100%) |
| PowerShell | pester/pester | 1 | 6 | 7 | 20 | 4 | 16 | 4 | 16 | 0 | 20/20 (100%) |
| Python | django/django | 1 | 5 | 5 | 11 | 3 | 7 | 4 | 7 | 0 | 11/11 (100%) |
| R | rstudio/shiny | 1 | 4 | 7 | 20 | 4 | 16 | 4 | 16 | 0 | 20/20 (100%) |
| Ruby | rack/rack | 1 | 7 | 7 | 16 | 4 | 12 | 4 | 12 | 0 | 16/16 (100%) |
| Rust | tokio-rs/tokio | 1 | 2 | 5 | 11 | 3 | 7 | 4 | 7 | 0 | 11/11 (100%) |
| Scala | scala/scala | 1 | 5 | 6 | 13 | 3 | 9 | 4 | 3 | 6 | 13/13 (100%) |
| Shell | bats-core/bats-core | 1 | 3 | 5 | 11 | 3 | 7 | 4 | 7 | 0 | 11/11 (100%) |
| SQL | sqlc-dev/sqlc | 1 | 2 | 7 | 15 | 3 | 11 | 4 | 11 | 0 | 15/15 (100%) |
| Swift | apple/swift-argument-parser | 1 | 5 | 7 | 20 | 4 | 16 | 4 | 16 | 0 | 20/20 (100%) |
| TypeScript | microsoft/vscode | 1 | 5 | 5 | 11 | 3 | 7 | 4 | 7 | 0 | 11/11 (100%) |
| Zig | zigtools/zls | 1 | 4 | 5 | 11 | 3 | 7 | 4 | 7 | 0 | 11/11 (100%) |

## Cross-file results and controls

The cross-file columns require at least one expected destination in another file. A position passes only when all tested cross-file operations there pass. The five control columns count exact pairs over tested pairs within each labelled group. The empty references column covers that operation alone. The declaration check below requires both operations to pass. Extra uses contribute to the cross-file totals. Comments and self-definitions cannot raise the cross-file score. An inactive conditional branch is a separate negative control in the recorded build context.

| Language | Cross-file pairs | Cross-file positions | Extra uses | Comments | Inactive | Declaration self | Empty refs |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| C | 6/6 (100%) | 2/2 | 3/3 | 3/3 | 3/3 | 1/1 | 1/1 |
| C# | 6/6 (100%) | 3/3 | 4/4 | 3/3 | — | 1/1 | 1/1 |
| C++ | 9/9 (100%) | 3/3 | 6/6 | 3/3 | — | 1/1 | 1/1 |
| Clojure | 15/15 (100%) | 5/5 | 6/6 | 3/3 | — | 1/1 | 1/1 |
| Dart | 6/6 (100%) | 3/3 | 4/4 | 3/3 | — | 1/1 | 1/1 |
| Elixir | 15/15 (100%) | 5/5 | 6/6 | 3/3 | — | 1/1 | 1/1 |
| Go | 6/6 (100%) | 3/3 | 4/4 | 3/3 | — | 1/1 | 1/1 |
| Groovy | 6/6 (100%) | 3/3 | 4/4 | 3/3 | — | 1/1 | 1/1 |
| Haskell | 12/12 (100%) | 4/4 | 6/6 | 3/3 | — | 1/1 | 1/1 |
| Java | 6/6 (100%) | 3/3 | 4/4 | 3/3 | — | 1/1 | 1/1 |
| JavaScript | 6/6 (100%) | 3/3 | 4/4 | 3/3 | — | 1/1 | 1/1 |
| Julia | 15/15 (100%) | 5/5 | 6/6 | 3/3 | — | 1/1 | 1/1 |
| Kotlin | 6/6 (100%) | 3/3 | 4/4 | 3/3 | — | 1/1 | 1/1 |
| Lua | 6/6 (100%) | 3/3 | 4/4 | 3/3 | — | 1/1 | 1/1 |
| Perl | 15/15 (100%) | 5/5 | 6/6 | 3/3 | — | 1/1 | 1/1 |
| PHP | 6/6 (100%) | 3/3 | 4/4 | 3/3 | — | 1/1 | 1/1 |
| PowerShell | 15/15 (100%) | 5/5 | 6/6 | 3/3 | — | 1/1 | 1/1 |
| Python | 6/6 (100%) | 3/3 | 4/4 | 3/3 | — | 1/1 | 1/1 |
| R | 15/15 (100%) | 5/5 | 6/6 | 3/3 | — | 1/1 | 1/1 |
| Ruby | 11/11 (100%) | 5/5 | 4/4 | 3/3 | — | 1/1 | 1/1 |
| Rust | 6/6 (100%) | 3/3 | 4/4 | 3/3 | — | 1/1 | 1/1 |
| Scala | 8/8 (100%) | 4/4 | 4/4 | 3/3 | — | 1/1 | 1/1 |
| Shell | 6/6 (100%) | 3/3 | 4/4 | 3/3 | — | 1/1 | 1/1 |
| SQL | 10/10 (100%) | 5/5 | 4/4 | 3/3 | — | 1/1 | 1/1 |
| Swift | 15/15 (100%) | 5/5 | 6/6 | 3/3 | — | 1/1 | 1/1 |
| TypeScript | 6/6 (100%) | 3/3 | 4/4 | 3/3 | — | 1/1 | 1/1 |
| Zig | 6/6 (100%) | 3/3 | 4/4 | 3/3 | — | 1/1 | 1/1 |
| All languages | 245/245 (100%) | 100/100 | 125/125 | 81/81 | 3/3 | 27/27 | 27/27 |

The primary curl control for the field `trailers_bytes_sent` explicitly enables its branch with `-UCURL_DISABLE_HTTP` in a separate session. Other primary queries do not inherit this flag.

## C compilation settings

The additional requests scored **30/30 exact**. Each row covers two curl positions in one session. The caller is `curlx_uztosi` at `lib/krb5.c:153:9`. The field is `trailers_bytes_sent` at `lib/urldata.h:1299:10`. All of these checks are separate from the primary totals.

Expected counts follow the five operation columns. The caller requires `HAVE_GSSAPI` to be defined and `CURL_DISABLE_FTP` to be undefined. For the field, explicit `-UCURL_DISABLE_HTTP` enables the branch. With no HTTP setting the condition is unknown, so both field queries must be empty. A macro set to zero is still defined. These checks exercise navigation with fallback flags. They do not compile or run curl.

| Explicit fallback flags | Mode | HTTP | Expected counts | Call definition | Call declaration | Call implementation | Field definition | Field references |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| -UHAVE_GSSAPI -UCURL_DISABLE_FTP -UCURL_DISABLE_HTTP | onDemand | active | 0 / 0 / 0 / 1 / 0 | exact | exact | exact | exact | exact |
| -UHAVE_GSSAPI -UCURL_DISABLE_FTP -UCURL_DISABLE_HTTP | preload | active | 0 / 0 / 0 / 1 / 0 | exact | exact | exact | exact | exact |
| -DHAVE_GSSAPI=1 -UCURL_DISABLE_FTP | onDemand | unknown | 1 / 1 / 1 / 0 / 0 | exact | exact | exact | exact | exact |
| -DHAVE_GSSAPI=1 -UCURL_DISABLE_FTP | preload | unknown | 1 / 1 / 1 / 0 / 0 | exact | exact | exact | exact | exact |
| -DHAVE_GSSAPI=1 -DCURL_DISABLE_FTP=0 -DCURL_DISABLE_HTTP=0 | onDemand | inactive | 0 / 0 / 0 / 0 / 0 | exact | exact | exact | exact | exact |
| -DHAVE_GSSAPI=1 -DCURL_DISABLE_FTP=0 -DCURL_DISABLE_HTTP=0 | preload | inactive | 0 / 0 / 0 / 0 / 0 | exact | exact | exact | exact | exact |

## Recorded discrepancies

Locations use one-based lines and UTF-16 columns. The table groups identical discrepancies across modes. The machine-readable evidence retains counts, including failed repeats. An error or unsupported response fails even when both location columns are empty.

No discrepancies occurred in the primary tables.

## Where the public empty expectations come from

A site is counted once if any original operation expects an empty set. Inactive positions expect no target in the recorded build configuration. Explicit build configurations are scored separately when provided. The comment-pair column counts operations at comment positions. Such a probe checks lexical filtering. A comment does not establish an unresolved code use. Of 27 declaration sites with an empty expectation, 27 passed the combined check. **Verified empty refs** requires an exact self-definition at that same position in every measured references configuration, plus exact empty references with the declaration excluded. This measures direct explicit workspace references only. Test discovery, signal registration, computed names, external users and runtime dispatch can still reach these declarations. Unclassified positions have no origin-type label.

| Language | All zero sites | Comments | Comment pairs | Inactive | Use sites | Declaration sites | Verified empty refs | Unclassified |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| C | 3 | 1 | 3 | 1 | 0 | 1 | 1 | 0 |
| C# | 2 | 1 | 3 | 0 | 0 | 1 | 1 | 0 |
| C++ | 2 | 1 | 3 | 0 | 0 | 1 | 1 | 0 |
| Clojure | 2 | 1 | 3 | 0 | 0 | 1 | 1 | 0 |
| Dart | 2 | 1 | 3 | 0 | 0 | 1 | 1 | 0 |
| Elixir | 2 | 1 | 3 | 0 | 0 | 1 | 1 | 0 |
| Go | 2 | 1 | 3 | 0 | 0 | 1 | 1 | 0 |
| Groovy | 2 | 1 | 3 | 0 | 0 | 1 | 1 | 0 |
| Haskell | 2 | 1 | 3 | 0 | 0 | 1 | 1 | 0 |
| Java | 2 | 1 | 3 | 0 | 0 | 1 | 1 | 0 |
| JavaScript | 2 | 1 | 3 | 0 | 0 | 1 | 1 | 0 |
| Julia | 2 | 1 | 3 | 0 | 0 | 1 | 1 | 0 |
| Kotlin | 2 | 1 | 3 | 0 | 0 | 1 | 1 | 0 |
| Lua | 2 | 1 | 3 | 0 | 0 | 1 | 1 | 0 |
| Perl | 2 | 1 | 3 | 0 | 0 | 1 | 1 | 0 |
| PHP | 2 | 1 | 3 | 0 | 0 | 1 | 1 | 0 |
| PowerShell | 2 | 1 | 3 | 0 | 0 | 1 | 1 | 0 |
| Python | 2 | 1 | 3 | 0 | 0 | 1 | 1 | 0 |
| R | 2 | 1 | 3 | 0 | 0 | 1 | 1 | 0 |
| Ruby | 2 | 1 | 3 | 0 | 0 | 1 | 1 | 0 |
| Rust | 2 | 1 | 3 | 0 | 0 | 1 | 1 | 0 |
| Scala | 2 | 1 | 3 | 0 | 0 | 1 | 1 | 0 |
| Shell | 2 | 1 | 3 | 0 | 0 | 1 | 1 | 0 |
| SQL | 2 | 1 | 3 | 0 | 0 | 1 | 1 | 0 |
| Swift | 2 | 1 | 3 | 0 | 0 | 1 | 1 | 0 |
| TypeScript | 2 | 1 | 3 | 0 | 0 | 1 | 1 | 0 |
| Zig | 2 | 1 | 3 | 0 | 0 | 1 | 1 | 0 |
| All languages | 55 | 27 | 81 | 1 | 0 | 27 | 27 | 0 |

## Language fixtures

| Language | Inputs | Files | Positions | Pairs | Ops | Positive | Zero | One | Many | Exact |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| C | 1 | 2 | 6 | 9 | 5 | 9 | 0 | 8 | 1 | 9/9 (100%) |
| C# | 2 | 3 | 14 | 23 | 5 | 22 | 1 | 15 | 7 | 23/23 (100%) |
| C++ | 2 | 2 | 10 | 16 | 5 | 16 | 0 | 12 | 4 | 16/16 (100%) |
| Clojure | 1 | 2 | 16 | 22 | 5 | 18 | 4 | 16 | 2 | 22/22 (100%) |
| Dart | 1 | 1 | 6 | 11 | 5 | 11 | 0 | 8 | 3 | 11/11 (100%) |
| Elixir | 1 | 2 | 12 | 17 | 5 | 14 | 3 | 12 | 2 | 17/17 (100%) |
| Go | 4 | 6 | 24 | 36 | 5 | 35 | 1 | 28 | 7 | 36/36 (100%) |
| Groovy | 1 | 1 | 7 | 12 | 5 | 12 | 0 | 9 | 3 | 12/12 (100%) |
| Haskell | 2 | 4 | 22 | 30 | 5 | 23 | 7 | 17 | 6 | 30/30 (100%) |
| Java | 3 | 8 | 22 | 32 | 5 | 30 | 2 | 20 | 10 | 32/32 (100%) |
| JavaScript | 1 | 2 | 9 | 13 | 5 | 13 | 0 | 10 | 3 | 13/13 (100%) |
| Julia | 1 | 2 | 10 | 15 | 5 | 13 | 2 | 10 | 3 | 15/15 (100%) |
| Kotlin | 2 | 2 | 9 | 15 | 5 | 15 | 0 | 11 | 4 | 15/15 (100%) |
| Lua | 1 | 1 | 5 | 9 | 5 | 9 | 0 | 7 | 2 | 9/9 (100%) |
| Perl | 1 | 2 | 17 | 23 | 5 | 19 | 4 | 15 | 4 | 23/23 (100%) |
| PHP | 1 | 1 | 7 | 12 | 5 | 12 | 0 | 9 | 3 | 12/12 (100%) |
| PowerShell | 1 | 3 | 12 | 17 | 5 | 14 | 3 | 12 | 2 | 17/17 (100%) |
| Python | 4 | 6 | 25 | 36 | 5 | 36 | 0 | 20 | 16 | 36/36 (100%) |
| R | 1 | 2 | 10 | 15 | 5 | 12 | 3 | 9 | 3 | 15/15 (100%) |
| Ruby | 1 | 2 | 9 | 15 | 5 | 13 | 2 | 11 | 2 | 15/15 (100%) |
| Rust | 3 | 6 | 33 | 47 | 5 | 46 | 1 | 29 | 17 | 47/47 (100%) |
| Scala | 1 | 1 | 7 | 12 | 5 | 12 | 0 | 9 | 3 | 12/12 (100%) |
| Shell | 1 | 1 | 5 | 10 | 5 | 8 | 2 | 7 | 1 | 10/10 (100%) |
| SQL | 1 | 2 | 12 | 15 | 5 | 11 | 4 | 7 | 4 | 15/15 (100%) |
| Swift | 2 | 4 | 19 | 25 | 5 | 21 | 4 | 16 | 5 | 25/25 (100%) |
| TypeScript | 4 | 5 | 30 | 44 | 5 | 38 | 6 | 24 | 14 | 44/44 (100%) |
| Zig | 1 | 1 | 7 | 12 | 5 | 11 | 1 | 10 | 1 | 12/12 (100%) |

## Build and script fixtures

| Separate fixture | Inputs | Files | Positions | Pairs | Ops | Positive | Zero | One | Many | Exact |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| CMake include | 1 | 1 | 2 | 4 | 2 | 2 | 2 | 2 | 0 | 4/4 (100%) |
| Maven property | 1 | 1 | 2 | 4 | 2 | 2 | 2 | 2 | 0 | 4/4 (100%) |
| Gradle Groovy task | 1 | 1 | 2 | 4 | 2 | 2 | 2 | 2 | 0 | 4/4 (100%) |
| Gradle Kotlin task | 1 | 1 | 2 | 4 | 2 | 2 | 2 | 2 | 0 | 4/4 (100%) |
| Gradle Kotlin script | 1 | 1 | 10 | 15 | 5 | 15 | 0 | 12 | 3 | 15/15 (100%) |

## Position-level expectations

Here **+** means at least one positive operation at a position, **0** at least one empty expectation, and **≥2** at least one multi-target operation. **±** counts positions with both positive and empty expectations across operations. The columns overlap.

| Language | Real + | Real 0 | Real ≥2 | Real ± | Fixture + | Fixture 0 | Fixture ≥2 | Fixture ± |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| C | 3 | 3 | 0 | 1 | 6 | 0 | 1 | 0 |
| C# | 4 | 2 | 0 | 1 | 13 | 1 | 7 | 0 |
| C++ | 4 | 2 | 0 | 1 | 10 | 0 | 4 | 0 |
| Clojure | 6 | 2 | 0 | 1 | 14 | 4 | 2 | 2 |
| Dart | 4 | 2 | 0 | 1 | 6 | 0 | 3 | 0 |
| Elixir | 6 | 2 | 0 | 1 | 11 | 2 | 2 | 1 |
| Go | 4 | 2 | 0 | 1 | 23 | 1 | 7 | 0 |
| Groovy | 4 | 2 | 0 | 1 | 7 | 0 | 3 | 0 |
| Haskell | 5 | 2 | 0 | 1 | 17 | 6 | 6 | 1 |
| Java | 4 | 2 | 0 | 1 | 20 | 2 | 10 | 0 |
| JavaScript | 4 | 2 | 0 | 1 | 9 | 0 | 3 | 0 |
| Julia | 6 | 2 | 0 | 1 | 10 | 1 | 3 | 1 |
| Kotlin | 4 | 2 | 0 | 1 | 9 | 0 | 4 | 0 |
| Lua | 4 | 2 | 0 | 1 | 5 | 0 | 2 | 0 |
| Perl | 6 | 2 | 0 | 1 | 16 | 2 | 4 | 1 |
| PHP | 4 | 2 | 0 | 1 | 7 | 0 | 3 | 0 |
| PowerShell | 6 | 2 | 0 | 1 | 11 | 2 | 2 | 1 |
| Python | 4 | 2 | 0 | 1 | 25 | 0 | 14 | 0 |
| R | 6 | 2 | 0 | 1 | 9 | 2 | 3 | 1 |
| Ruby | 6 | 2 | 0 | 1 | 9 | 1 | 2 | 1 |
| Rust | 4 | 2 | 0 | 1 | 32 | 1 | 15 | 0 |
| Scala | 5 | 2 | 3 | 1 | 7 | 0 | 3 | 0 |
| Shell | 4 | 2 | 0 | 1 | 5 | 1 | 1 | 1 |
| SQL | 6 | 2 | 0 | 1 | 10 | 3 | 4 | 1 |
| Swift | 6 | 2 | 0 | 1 | 16 | 4 | 5 | 1 |
| TypeScript | 4 | 2 | 0 | 1 | 27 | 3 | 13 | 0 |
| Zig | 4 | 2 | 0 | 1 | 7 | 1 | 1 | 1 |

## Operation mix

Values are **real · fixture**. Each triple gives **zero / one / many** independent pairs for definition (D), declaration (C), type definition (T), implementation (I) and references (R). This is an inventory of observations. The fifteen possible operation and cardinality combinations are not a universal target.

| Language | D | C | T | I | R |
| --- | ---: | ---: | ---: | ---: | ---: |
| C | 2/3/0 · 0/4/0 | 2/2/0 · 0/2/0 | — · 0/1/0 | 1/2/0 · 0/1/0 | 2/0/0 · 0/0/1 |
| C# | 1/4/0 · 0/9/0 | 1/3/0 · 0/4/0 | — · 0/2/0 | — · 1/0/5 | 2/0/0 · 0/0/2 |
| C++ | 1/4/0 · 0/8/0 | 1/3/0 · 0/3/0 | — · 0/1/0 | 0/3/0 · 0/0/2 | 2/0/0 · 0/0/2 |
| Clojure | 1/6/0 · 2/10/0 | 1/5/0 · 0/2/0 | — · 1/0/0 | 0/5/0 · 1/2/0 | 2/0/0 · 0/2/2 |
| Dart | 1/4/0 · 0/5/0 | 1/3/0 · 0/2/0 | — · 0/1/0 | — · 0/0/2 | 2/0/0 · 0/0/1 |
| Elixir | 1/6/0 · 1/9/0 | 1/5/0 · 0/2/0 | — · 1/0/0 | 0/5/0 · 1/1/0 | 2/0/0 · 0/0/2 |
| Go | 1/4/0 · 0/17/0 | 1/3/0 · 0/5/0 | — · 0/2/0 | — · 1/3/5 | 2/0/0 · 0/1/2 |
| Groovy | 1/4/0 · 0/6/0 | 1/3/0 · 0/2/0 | — · 0/1/0 | — · 0/0/2 | 2/0/0 · 0/0/1 |
| Haskell | 1/5/0 · 4/13/0 | 1/4/0 · 0/4/0 | — · 2/0/0 | 0/4/0 · 1/0/2 | 2/0/0 · 0/0/4 |
| Java | 1/4/0 · 0/14/0 | 1/3/0 · 0/4/0 | — · 0/2/0 | — · 2/0/8 | 2/0/0 · 0/0/2 |
| JavaScript | 1/4/0 · 0/7/0 | 1/3/0 · 0/2/0 | — · 0/1/0 | — · 0/0/1 | 2/0/0 · 0/0/2 |
| Julia | 1/6/0 · 0/7/0 | 1/5/0 · 0/2/0 | — · 1/0/0 | 0/5/0 · 1/1/0 | 2/0/0 · 0/0/3 |
| Kotlin | 1/4/0 · 0/8/0 | 1/3/0 · 0/2/0 | — · 0/1/0 | — · 0/0/3 | 2/0/0 · 0/0/1 |
| Lua | 1/4/0 · 0/4/0 | 1/3/0 · 0/2/0 | — · 0/1/0 | — · 0/0/1 | 2/0/0 · 0/0/1 |
| Perl | 1/6/0 · 1/12/0 | 1/5/0 · 0/2/0 | — · 1/0/0 | 0/5/0 · 2/1/0 | 2/0/0 · 0/0/4 |
| PHP | 1/4/0 · 0/6/0 | 1/3/0 · 0/2/0 | — · 0/1/0 | — · 0/0/2 | 2/0/0 · 0/0/1 |
| PowerShell | 1/6/0 · 1/8/0 | 1/5/0 · 0/2/0 | — · 1/0/0 | 0/5/0 · 1/1/0 | 2/0/0 · 0/1/2 |
| Python | 1/4/0 · 0/14/5 | 1/3/0 · 0/4/2 | — · 0/2/1 | — · 0/0/6 | 2/0/0 · 0/0/2 |
| R | 1/6/0 · 1/6/0 | 1/5/0 · 0/2/0 | — · 1/0/0 | 0/5/0 · 1/1/0 | 2/0/0 · 0/0/3 |
| Ruby | 1/6/0 · 0/7/0 | 1/5/0 · 0/2/0 | — · 1/0/0 | 0/1/0 · 1/2/0 | 2/0/0 · 0/0/2 |
| Rust | 1/4/0 · 0/19/2 | 1/3/0 · 0/7/1 | — · 0/2/0 | — · 1/1/3 | 2/0/0 · 0/0/11 |
| Scala | 1/2/3 · 0/6/0 | 1/1/3 · 0/2/0 | — · 0/1/0 | — · 0/0/2 | 2/0/0 · 0/0/1 |
| Shell | 1/4/0 · 0/4/0 | 1/3/0 · 0/2/0 | — · 1/0/0 | — · 1/1/0 | 2/0/0 · 0/0/1 |
| SQL | 1/6/0 · 2/6/0 | 1/5/0 · 0/1/0 | — · 1/0/0 | — · 1/0/0 | 2/0/0 · 0/0/4 |
| Swift | 1/6/0 · 3/9/0 | 1/5/0 · 0/3/0 | — · 0/2/0 | 0/5/0 · 1/2/0 | 2/0/0 · 0/0/5 |
| TypeScript | 1/4/0 · 1/17/5 | 1/3/0 · 1/4/1 | — · 1/2/1 | — · 2/1/5 | 2/0/0 · 1/0/2 |
| Zig | 1/4/0 · 0/6/0 | 1/3/0 · 0/2/0 | — · 0/1/0 | — · 1/1/0 | 2/0/0 · 0/0/1 |

## Exact original pairs by operation

Within each cell the first fraction covers public repositories, the second covers fixtures. Every fraction is exact pairs over observed pairs. An unobserved operation has no score.

| Language | D | C | T | I | R |
| --- | ---: | ---: | ---: | ---: | ---: |
| C | 5/5 · 4/4 | 4/4 · 2/2 | — · 1/1 | 3/3 · 1/1 | 2/2 · 1/1 |
| C# | 5/5 · 9/9 | 4/4 · 4/4 | — · 2/2 | — · 6/6 | 2/2 · 2/2 |
| C++ | 5/5 · 8/8 | 4/4 · 3/3 | — · 1/1 | 3/3 · 2/2 | 2/2 · 2/2 |
| Clojure | 7/7 · 12/12 | 6/6 · 2/2 | — · 1/1 | 5/5 · 3/3 | 2/2 · 4/4 |
| Dart | 5/5 · 5/5 | 4/4 · 2/2 | — · 1/1 | — · 2/2 | 2/2 · 1/1 |
| Elixir | 7/7 · 10/10 | 6/6 · 2/2 | — · 1/1 | 5/5 · 2/2 | 2/2 · 2/2 |
| Go | 5/5 · 17/17 | 4/4 · 5/5 | — · 2/2 | — · 9/9 | 2/2 · 3/3 |
| Groovy | 5/5 · 6/6 | 4/4 · 2/2 | — · 1/1 | — · 2/2 | 2/2 · 1/1 |
| Haskell | 6/6 · 17/17 | 5/5 · 4/4 | — · 2/2 | 4/4 · 3/3 | 2/2 · 4/4 |
| Java | 5/5 · 14/14 | 4/4 · 4/4 | — · 2/2 | — · 10/10 | 2/2 · 2/2 |
| JavaScript | 5/5 · 7/7 | 4/4 · 2/2 | — · 1/1 | — · 1/1 | 2/2 · 2/2 |
| Julia | 7/7 · 7/7 | 6/6 · 2/2 | — · 1/1 | 5/5 · 2/2 | 2/2 · 3/3 |
| Kotlin | 5/5 · 8/8 | 4/4 · 2/2 | — · 1/1 | — · 3/3 | 2/2 · 1/1 |
| Lua | 5/5 · 4/4 | 4/4 · 2/2 | — · 1/1 | — · 1/1 | 2/2 · 1/1 |
| Perl | 7/7 · 13/13 | 6/6 · 2/2 | — · 1/1 | 5/5 · 3/3 | 2/2 · 4/4 |
| PHP | 5/5 · 6/6 | 4/4 · 2/2 | — · 1/1 | — · 2/2 | 2/2 · 1/1 |
| PowerShell | 7/7 · 9/9 | 6/6 · 2/2 | — · 1/1 | 5/5 · 2/2 | 2/2 · 3/3 |
| Python | 5/5 · 19/19 | 4/4 · 6/6 | — · 3/3 | — · 6/6 | 2/2 · 2/2 |
| R | 7/7 · 7/7 | 6/6 · 2/2 | — · 1/1 | 5/5 · 2/2 | 2/2 · 3/3 |
| Ruby | 7/7 · 7/7 | 6/6 · 2/2 | — · 1/1 | 1/1 · 3/3 | 2/2 · 2/2 |
| Rust | 5/5 · 21/21 | 4/4 · 8/8 | — · 2/2 | — · 5/5 | 2/2 · 11/11 |
| Scala | 6/6 · 6/6 | 5/5 · 2/2 | — · 1/1 | — · 2/2 | 2/2 · 1/1 |
| Shell | 5/5 · 4/4 | 4/4 · 2/2 | — · 1/1 | — · 2/2 | 2/2 · 1/1 |
| SQL | 7/7 · 8/8 | 6/6 · 1/1 | — · 1/1 | — · 1/1 | 2/2 · 4/4 |
| Swift | 7/7 · 12/12 | 6/6 · 3/3 | — · 2/2 | 5/5 · 3/3 | 2/2 · 5/5 |
| TypeScript | 5/5 · 23/23 | 4/4 · 6/6 | — · 4/4 | — · 8/8 | 2/2 · 3/3 |
| Zig | 5/5 · 6/6 | 4/4 · 2/2 | — · 1/1 | — · 2/2 | 2/2 · 1/1 |

## Replay and edit checks

These columns count actual requests across all configurations. Repeats are the subset of original replies beyond the first per pair. Original, isolated first request, edited and undo columns show **exact replies / requests**. The original public replay rotates which method goes first and repeats each requested operation at every stage in both index modes. The supplemental contrast probes query the unmodified position once per operation and mode. The fixture harness uses six combinations of session and index mode. The C implementation check at the edited caller exists only after the mutation. It contributes no original pair.

| Language | Real repeats | Original | Isolated | Edited | Undo | Fixture repeats | Original | Isolated | Edited | Undo |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| C | 26 | 40/40 | — | 18/18 | 18/18 | 45 | 54/54 | 54/54 | 18/18 | 6/6 |
| C# | 15 | 26/26 | — | 8/8 | 8/8 | 115 | 138/138 | 138/138 | 24/24 | 12/12 |
| C++ | 26 | 40/40 | — | 18/18 | 18/18 | 80 | 96/96 | 96/96 | 18/18 | 6/6 |
| Clojure | 56 | 76/76 | — | 54/54 | 54/54 | 110 | 132/132 | 132/132 | 18/18 | 6/6 |
| Dart | 15 | 26/26 | — | 8/8 | 8/8 | 55 | 66/66 | 66/66 | 18/18 | 6/6 |
| Elixir | 56 | 76/76 | — | 54/54 | 54/54 | 85 | 102/102 | 102/102 | 18/18 | 6/6 |
| Go | 15 | 26/26 | — | 8/8 | 8/8 | 180 | 216/216 | 216/216 | 24/24 | 12/12 |
| Groovy | 15 | 26/26 | — | 8/8 | 8/8 | 60 | 72/72 | 72/72 | 18/18 | 6/6 |
| Haskell | 41 | 58/58 | — | 36/36 | 36/36 | 150 | 180/180 | 180/180 | 18/18 | 6/6 |
| Java | 15 | 26/26 | — | 8/8 | 8/8 | 160 | 192/192 | 192/192 | 30/30 | 18/18 |
| JavaScript | 15 | 26/26 | — | 8/8 | 8/8 | 65 | 78/78 | 78/78 | 18/18 | 6/6 |
| Julia | 56 | 76/76 | — | 54/54 | 54/54 | 75 | 90/90 | 90/90 | 18/18 | 6/6 |
| Kotlin | 15 | 26/26 | — | 8/8 | 8/8 | 75 | 90/90 | 90/90 | 18/18 | 6/6 |
| Lua | 15 | 26/26 | — | 8/8 | 8/8 | 45 | 54/54 | 54/54 | 18/18 | 6/6 |
| Perl | 56 | 76/76 | — | 54/54 | 54/54 | 115 | 138/138 | 138/138 | 18/18 | 6/6 |
| PHP | 15 | 26/26 | — | 8/8 | 8/8 | 60 | 72/72 | 72/72 | 18/18 | 6/6 |
| PowerShell | 56 | 76/76 | — | 54/54 | 54/54 | 85 | 102/102 | 102/102 | 18/18 | 6/6 |
| Python | 15 | 26/26 | — | 8/8 | 8/8 | 180 | 216/216 | 216/216 | 18/18 | 6/6 |
| R | 56 | 76/76 | — | 54/54 | 54/54 | 75 | 90/90 | 90/90 | 18/18 | 6/6 |
| Ruby | 36 | 52/52 | — | 34/34 | 34/34 | 75 | 90/90 | 90/90 | 18/18 | 6/6 |
| Rust | 15 | 26/26 | — | 8/8 | 8/8 | 235 | 282/282 | 282/282 | 24/24 | 12/12 |
| Scala | 21 | 34/34 | — | 16/16 | 16/16 | 60 | 72/72 | 72/72 | 18/18 | 6/6 |
| Shell | 15 | 26/26 | — | 8/8 | 8/8 | 50 | 60/60 | 60/60 | 18/18 | 6/6 |
| SQL | 27 | 42/42 | — | 24/24 | 24/24 | 75 | 90/90 | 90/90 | 12/12 | 12/12 |
| Swift | 56 | 76/76 | — | 54/54 | 54/54 | 125 | 150/150 | 150/150 | 18/18 | 6/6 |
| TypeScript | 15 | 26/26 | — | 8/8 | 8/8 | 220 | 264/264 | 264/264 | 24/24 | 12/12 |
| Zig | 15 | 26/26 | — | 8/8 | 8/8 | 60 | 72/72 | 72/72 | 18/18 | 6/6 |
| All languages | 779 | 1162/1162 | — | 636/636 | 636/636 | 2715 | 3258/3258 | 3258/3258 | 516/516 | 204/204 |

| Corpus · configuration | Exact original pairs | All replies |
| --- | ---: | ---: |
| Public repositories · workspace/onDemand | 383/383 | 1217 |
| Public repositories · workspace/preload | 383/383 | 1217 |
| Language fixtures · pinned/onDemand | 543/543 | 1206 |
| Language fixtures · pinned/preload | 543/543 | 1206 |
| Language fixtures · snapshot/onDemand | 543/543 | 1206 |
| Language fixtures · snapshot/preload | 543/543 | 1206 |
| Language fixtures · workspace/onDemand | 543/543 | 1206 |
| Language fixtures · workspace/preload | 543/543 | 1206 |
| Build and script fixtures · pinned/onDemand | 31/31 | 82 |
| Build and script fixtures · pinned/preload | 31/31 | 82 |
| Build and script fixtures · snapshot/onDemand | 31/31 | 82 |
| Build and script fixtures · snapshot/preload | 31/31 | 82 |
| Build and script fixtures · workspace/onDemand | 31/31 | 82 |
| Build and script fixtures · workspace/preload | 31/31 | 82 |

## Other checks with separate denominators

The editor archive covers 27/27 languages. Each has two 120-edit schedules on one fixture with the same 25 checks. The 1350 check outcomes include repeats across schedules. The harness recorded check flags and samples. The original protocol exchange cannot be reconstructed from a flag alone. Diagnostics for the ten added languages exercise syntax errors. Earlier languages can exercise different diagnostic classes.

**Lifecycle evidence covers 27/27 languages** and 54/54 language and mode combinations. The two lifecycle columns count verified definition and reference requests. The 6,912 requests include 1,512 expected empty sets. Each run checked full ranges during collection, 24 measured edit rounds after two warmups, ten cache checkpoints and three clean process exits. The offline verifier checks recorded counts, fixture digests and memory series. The archive omits individual lifecycle replies.

Post-exit SQLite checks cover 17/27 languages. Each recorded check requires a successful quick check and four distinct nonempty records in each mode. A dash marks missing evidence for that column. These editor and lifecycle counts stay separate from navigation totals. Bounded edit loops cannot rule out longer-term memory growth.

| Language | Editor cycle | Editor distinct | Lifecycle demand | Lifecycle preload | SQLite rows per run |
| --- | ---: | ---: | ---: | ---: | ---: |
| C | 25/25 | 25/25 | 128 | 128 | 4 |
| C# | 25/25 | 25/25 | 128 | 128 | 4 |
| C++ | 25/25 | 25/25 | 128 | 128 | 4 |
| Clojure | 25/25 | 25/25 | 128 | 128 | — |
| Dart | 25/25 | 25/25 | 128 | 128 | 4 |
| Elixir | 25/25 | 25/25 | 128 | 128 | — |
| Go | 25/25 | 25/25 | 128 | 128 | 4 |
| Groovy | 25/25 | 25/25 | 128 | 128 | 4 |
| Haskell | 25/25 | 25/25 | 128 | 128 | — |
| Java | 25/25 | 25/25 | 128 | 128 | 4 |
| JavaScript | 25/25 | 25/25 | 128 | 128 | 4 |
| Julia | 25/25 | 25/25 | 128 | 128 | — |
| Kotlin | 25/25 | 25/25 | 128 | 128 | 4 |
| Lua | 25/25 | 25/25 | 128 | 128 | 4 |
| Perl | 25/25 | 25/25 | 128 | 128 | — |
| PHP | 25/25 | 25/25 | 128 | 128 | 4 |
| PowerShell | 25/25 | 25/25 | 128 | 128 | — |
| Python | 25/25 | 25/25 | 128 | 128 | 4 |
| R | 25/25 | 25/25 | 128 | 128 | — |
| Ruby | 25/25 | 25/25 | 128 | 128 | — |
| Rust | 25/25 | 25/25 | 128 | 128 | 4 |
| Scala | 25/25 | 25/25 | 128 | 128 | 4 |
| Shell | 25/25 | 25/25 | 128 | 128 | 4 |
| SQL | 25/25 | 25/25 | 128 | 128 | — |
| Swift | 25/25 | 25/25 | 128 | 128 | — |
| TypeScript | 25/25 | 25/25 | 128 | 128 | 4 |
| Zig | 25/25 | 25/25 | 128 | 128 | 4 |

## Recheck

Use the trusted source tree containing `bench/navigation/sites.json`, `bench/navigation/contracts.py` and the navigation fixtures. Recorded replies come from the bundled [evidence directory](evidence/). The tool verifies the archive digests, original contracts, modes and replies. It does not start any server. 1 supplementary input with 526 reported replies. See the input hashes in `depth.json`. The importer rescores supplied replies and checks matching build IDs. It cannot independently certify how an external runner collected them. For 526 reported contrast requests the verifier also reconstructs the complete two-mode plan from `bench/navigation/contrast.json`. It checks all expected positions, target sets and request identities, including the absence of missing or duplicate rows.

For a standalone snapshot run the following checks from the matching One LSP repository root.

```sh
report=bench/results/0.29.0/coverage
python3 -B bench/navigation/depth.py --source . --out "$report" --results "$report/evidence" --check
python3 -B bench/navigation/test_depth.py --source . --results "$report/evidence"
```

Supplementary results inside the evidence archive are included automatically. Repeat only separately supplied `--extra` arguments. See [the input contract](INPUT.md) and [normalized observations](depth.json). A [standalone Chinese report](depth.zh-CN.html) includes the individual query positions and expected destinations. The case ledger uses zero-based positions. The results leave unsampled sites, language conformance, user-visible latency and editor feature parity unverified.
