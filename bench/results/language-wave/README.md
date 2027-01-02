# Navigation and editing on 27 languages

[Preview scope and limits](../../../docs/language-preview.md) · [Every fixture lookup](NAVIGATION.md) · [Language-server comparison](NATIVE.md) · [Methods and reproduction](REPORT.md)

**Source build after 0.28.0** · Debian 13.7 x86-64 · [Build and archive digests](environment.json)

Source revision `ce244774a780ad90532037bfbd4468266b8aed986f255946c7f288feafd8ee44`

## Cross-file navigation in public projects

| Projects | Sites | Site and method pairs | Expected empty | Exact per mode |
| --- | --- | --- | --- | --- |
| Previews (10) | 29 | 82 | 236 | 708 / 708 |
| Earlier languages (17) | 18 | 38 | 82 | 246 / 246 |
| All (27) | 47 | 120 | 318 | 954 / 954 |

The [pinned sites](../../navigation/sites.json) test selected definitions, declarations and implementations. Each site with *n* methods starts *n* fresh processes per mode, varying which method runs first. All methods run on the original caller, after an unsaved change to an unknown name and after undo. That gives 3 × *n*² replies per site. The repeat count measures stability under these changes. It cannot establish accuracy across each project.

## Editor and navigation fixtures

- The ten previews passed **234/234** ordered requests in each configuration, including 65 expected empty replies. Each configuration also passed 194 isolated first requests. The full suite passed **714 / 714** ordered requests and **574 / 574** isolated first requests. Each used a workspace, overlay snapshot and pinned snapshot in both `onDemand` and `preload` modes.
- Each preview passed **25/25 [editor checks](editors.json.gz)** on one fixture with an unrelated same-name declaration. Both the three-buffer cycle and the distinct-edit run used 120 edits. The checks include hover, symbol search, syntax repair, exact rename edits and formatting stability. R, Swift and Julia complete a local name in this fixture. SQL completes a CTE.
- All **20 [cache and isolation runs](lifecycle.json.gz)** passed across the two modes. Each used 24 measured edit rounds and three clean exits. The largest sampled process RSS during the measured edit pairs was 32.9 MiB. The largest change between the first and last quarter medians was 2.6 MiB. A bounded run cannot rule out memory leaks.

## Project results

The ten previews appear first. The [normalized replies](projects.json.gz) retain exact revision and tree digests. File numbers refer to [the request manifest](../../navigation/sites.json). Each mode was checked independently.

| Language | Project | Revision prefix | Sites | Pairs | On demand | Preload |
| --- | --- | --- | --- | --- | --- | --- |
| Clojure | Ring | `5f745bbc7dae` | 3 | 9 | 81 / 81 | 81 / 81 |
| Elixir | Plug | `41d2f0f9b4e7` | 3 | 9 | 81 / 81 | 81 / 81 |
| Haskell | aeson | `3b8e49cf4cde` | 2 | 6 | 54 / 54 | 54 / 54 |
| Julia | DataFrames.jl | `f995e957e0b9` | 3 | 9 | 81 / 81 | 81 / 81 |
| Perl | Mojo | `5d49ee6d31f2` | 3 | 9 | 81 / 81 | 81 / 81 |
| PowerShell | Pester | `3c2bdb56b5f2` | 3 | 9 | 81 / 81 | 81 / 81 |
| R | Shiny | `bc4f150de1eb` | 3 | 9 | 81 / 81 | 81 / 81 |
| Ruby | Rack | `9ea4721aa55c` | 3 | 7 | 51 / 51 | 51 / 51 |
| SQL | sqlc | `e00d2d517e0d` | 3 | 6 | 36 / 36 | 36 / 36 |
| Swift | swift-argument-parser | `56a2bc5f22e0` | 3 | 9 | 81 / 81 | 81 / 81 |
| C# | Dapper | `a0407f36ec3f` | 1 | 2 | 12 / 12 | 12 / 12 |
| Shell | bats-core | `76427d918113` | 1 | 2 | 12 / 12 | 12 / 12 |
| C | curl | `75a2079d5c28` | 1 | 3 | 27 / 27 | 27 / 27 |
| C++ | Abseil | `d9e4955c65cd` | 1 | 3 | 27 / 27 | 27 / 27 |
| Dart | Pub | `6e13d03a741e` | 1 | 2 | 12 / 12 | 12 / 12 |
| Go | Kubernetes | `70d3cc986aa8` | 1 | 2 | 12 / 12 | 12 / 12 |
| Groovy | CodeNarc | `3334d9410884` | 1 | 2 | 12 / 12 | 12 / 12 |
| Java | Kafka | `84caaa6e9da0` | 1 | 2 | 12 / 12 | 12 / 12 |
| JavaScript | webpack | `3612d36e44bd` | 1 | 2 | 12 / 12 | 12 / 12 |
| Kotlin | Ktor | `7b5e3138f10d` | 1 | 2 | 12 / 12 | 12 / 12 |
| Lua | Kong | `b8299857f4e3` | 1 | 2 | 12 / 12 | 12 / 12 |
| PHP | Monolog | `b68d165f6e9f` | 1 | 2 | 12 / 12 | 12 / 12 |
| Python | Django | `8a0005cea04c` | 1 | 2 | 12 / 12 | 12 / 12 |
| Rust | Tokio | `556820ff8403` | 1 | 2 | 12 / 12 | 12 / 12 |
| Scala | Scala 2 | `3f6bdaeafde1` | 2 | 4 | 24 / 24 | 24 / 24 |
| TypeScript | VS Code | `f1a4fb101478` | 1 | 2 | 12 / 12 | 12 / 12 |
| Zig | ZLS | `7ca5d2f35aeb` | 1 | 2 | 12 / 12 | 12 / 12 |

## Offline check

From the repository root, run

```sh
cd bench
python3 -B -m navigation.wave_report results/language-wave
```

This rechecks the recorded replies, summaries and generated tables in memory. It starts no servers and downloads no dependencies. See [the evidence guide](REPORT.md) for what can be independently recomputed.
