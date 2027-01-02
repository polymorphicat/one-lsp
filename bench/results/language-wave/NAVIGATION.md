# One LSP navigation checks

[Full benchmark](REPORT.md) · [Normalized responses](jumps.json.gz) · [Environment](environment.json)

Server **0.28.0** · revision `ce244774a780ad90532037bfbd4468266b8aed986f255946c7f288feafd8ee44`

Executable SHA-256 `f65c24a09355fb5e44d12a660d937bbc5163051bbbb02a78f00a560b7a01079b`

The same cursor can have different answers. F12 on an interface call selects its declared member. The implementation command can return several concrete bodies. An unrelated type with a matching name must stay out of both sets.

| Command | Empty | Unique | Multiple | On demand | Preload |
| --- | ---: | ---: | ---: | ---: | ---: |
| `definition` | 58 | 292 | 12 | 362 / 362 | 362 / 362 |
| `declaration` | 37 | 84 | 4 | 125 / 125 | 125 / 125 |
| `typeDefinition` | 12 | 25 | 2 | 39 / 39 | 39 / 39 |
| `implementation` | 47 | 19 | 51 | 117 / 117 | 117 / 117 |
| `references` | 1 | 4 | 66 | 71 / 71 | 71 / 71 |
| **Distinct requests** | **155** | **424** | **135** | **714 / 714** | **714 / 714** |

The last two columns show the same scores in each of three independently verified sessions. The [workspace](jumps.json.gz) and [overlay snapshot](snapshots.json.gz) receive unsaved edits. A [pinned snapshot](pinned.json.gz) gets a fresh process and a Git blob manifest for each revision, with no document overlays. Missing, duplicate, malformed or unexpected sites, errors and unsupported methods all fail.

**First request in a fresh process** · On demand 574 / 574 · Preload 574 / 574. Every pre-edit query across the 49 fixtures runs once more with no prior lookup. Disk index caching is disabled. These repeats do not increase the distinct request count.

See the [rules and replay instructions](../../navigation/README.md). These results cover fixed examples. Real project measurements and their selection limits are reported separately.

## Source projects

Each project has a separate workspace and a same-name decoy. The last column counts first requests per mode. Shell’s type query expects an empty result for a scalar. Shell and Zig implementation checks use directly bound functions. The four build script projects check only definition and declaration, including edit and undo.

| Source and expected sites | Empty | Unique | Multiple | On demand | Preload | Fresh (each mode) |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| [C](../../navigation/testdata/c/case.json) | 3 | 9 | 1 | 13 / 13 | 13 / 13 | 9 / 9 |
| [Clojure](../../navigation/testdata/clojure/case.json) | 7 | 17 | 2 | 26 / 26 | 26 / 26 | 22 / 22 |
| [CMake include](../../navigation/testdata/cmake-include/case.json) | 4 | 4 | 0 | 8 / 8 | 8 / 8 | 4 / 4 |
| [C++](../../navigation/testdata/cpp/case.json) | 3 | 9 | 3 | 15 / 15 | 15 / 15 | 11 / 11 |
| [C#](../../navigation/testdata/csharp/case.json) | 3 | 9 | 3 | 15 / 15 | 15 / 15 | 11 / 11 |
| [Dart](../../navigation/testdata/dart/case.json) | 3 | 9 | 3 | 15 / 15 | 15 / 15 | 11 / 11 |
| [Elixir](../../navigation/testdata/elixir/case.json) | 6 | 13 | 2 | 21 / 21 | 21 / 21 | 17 / 17 |
| [Go](../../navigation/testdata/go/case.json) | 3 | 9 | 3 | 15 / 15 | 15 / 15 | 11 / 11 |
| [Gradle Kotlin task](../../navigation/testdata/gradle-kts-task/case.json) | 4 | 4 | 0 | 8 / 8 | 8 / 8 | 4 / 4 |
| [Gradle Groovy task](../../navigation/testdata/gradle-task/case.json) | 4 | 4 | 0 | 8 / 8 | 8 / 8 | 4 / 4 |
| [Groovy](../../navigation/testdata/groovy/case.json) | 3 | 10 | 3 | 16 / 16 | 16 / 16 | 12 / 12 |
| [Haskell](../../navigation/testdata/haskell/case.json) | 5 | 13 | 3 | 21 / 21 | 21 / 21 | 17 / 17 |
| [Java](../../navigation/testdata/java/case.json) | 3 | 10 | 3 | 16 / 16 | 16 / 16 | 12 / 12 |
| [JavaScript](../../navigation/testdata/javascript/case.json) | 3 | 11 | 3 | 17 / 17 | 17 / 17 | 13 / 13 |
| [Julia](../../navigation/testdata/julia/case.json) | 5 | 11 | 3 | 19 / 19 | 19 / 19 | 15 / 15 |
| [Kotlin](../../navigation/testdata/kotlin/case.json) | 3 | 10 | 3 | 16 / 16 | 16 / 16 | 12 / 12 |
| [Gradle KTS](../../navigation/testdata/kts/case.json) | 3 | 13 | 3 | 19 / 19 | 19 / 19 | 15 / 15 |
| [Lua](../../navigation/testdata/lua/case.json) | 3 | 8 | 2 | 13 / 13 | 13 / 13 | 9 / 9 |
| [Maven property](../../navigation/testdata/maven-property/case.json) | 4 | 4 | 0 | 8 / 8 | 8 / 8 | 4 / 4 |
| [Perl](../../navigation/testdata/perl/case.json) | 7 | 16 | 4 | 27 / 27 | 27 / 27 | 23 / 23 |
| [PHP](../../navigation/testdata/php/case.json) | 3 | 10 | 3 | 16 / 16 | 16 / 16 | 12 / 12 |
| [PowerShell](../../navigation/testdata/powershell/case.json) | 6 | 13 | 2 | 21 / 21 | 21 / 21 | 17 / 17 |
| [Python](../../navigation/testdata/python/case.json) | 3 | 10 | 3 | 16 / 16 | 16 / 16 | 12 / 12 |
| [R](../../navigation/testdata/r/case.json) | 6 | 10 | 3 | 19 / 19 | 19 / 19 | 15 / 15 |
| [Ruby](../../navigation/testdata/ruby/case.json) | 5 | 12 | 2 | 19 / 19 | 19 / 19 | 15 / 15 |
| [Rust](../../navigation/testdata/rust/case.json) | 3 | 17 | 14 | 34 / 34 | 34 / 34 | 30 / 30 |
| [Scala](../../navigation/testdata/scala/case.json) | 3 | 10 | 3 | 16 / 16 | 16 / 16 | 12 / 12 |
| [Shell](../../navigation/testdata/shellscript/case.json) | 5 | 8 | 1 | 14 / 14 | 14 / 14 | 10 / 10 |
| [SQL](../../navigation/testdata/sql/case.json) | 6 | 9 | 4 | 19 / 19 | 19 / 19 | 15 / 15 |
| [Swift](../../navigation/testdata/swift/case.json) | 4 | 10 | 2 | 16 / 16 | 16 / 16 | 12 / 12 |
| [TypeScript](../../navigation/testdata/typescript/case.json) | 3 | 10 | 3 | 16 / 16 | 16 / 16 | 12 / 12 |
| [Zig](../../navigation/testdata/zig/case.json) | 4 | 11 | 1 | 16 / 16 | 16 / 16 | 12 / 12 |

## Every checked destination

Each row passed in both modes. Paths are relative to the named fixture. Lines and UTF-16 columns are one-based here and zero-based in the JSON. The symbol ∅ requires a successful empty reply. A row marked `absent` follows a temporary rename to an unrelated spelling. A `restored` row follows an undo. Links show the source before the temporary edit.

### [go](../../navigation/cases.py)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | `caller.go:6:10` | source | `caller.go:5:12` |
| `declaration` | `caller.go:6:10` | source | `caller.go:5:12` |
| `typeDefinition` | `caller.go:6:10` | source | `palette.go:3:6` |
| `references` | `caller.go:5:12` | source | `caller.go:6:10`<br>`caller.go:7:16` |
| `definition` | `caller.go:6:12` | source | `palette.go:4:5` |
| `declaration` | `caller.go:6:12` | source | `palette.go:4:5` |
| `implementation` | `caller.go:6:12` | source | `palette.go:10:12`<br>`palette.go:13:14` |
| `implementation` | `palette.go:4:5` | source | `palette.go:10:12`<br>`palette.go:13:14` |
| `definition` | `caller.go:9:33` | source | `palette.go:10:12` |
| `definition` | `caller.go:7:12` | source | `caller.go:6:5` |
| `implementation` | `palette.go:3:6` | source | `palette.go:9:6`<br>`palette.go:12:6` |
| `implementation` | `palette.go:7:6` | source | ∅ |
| `definition` | `caller.go:7:29` | source | `shade/shade.go:3:6` |
| `definition` | `caller.go:7:23` | source | `caller.go:3:8` |
| `definition` | `caller.go:6:12` | absent | ∅ |
| `definition` | `caller.go:6:12` | restored | `palette.go:4:5` |

### [typescript](../../navigation/cases.py)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | `caller.ts:3:15` | source | `caller.ts:2:23` |
| `declaration` | `caller.ts:3:15` | source | `caller.ts:2:23` |
| `typeDefinition` | `caller.ts:3:15` | source | `palette.ts:1:18` |
| `references` | `caller.ts:2:23` | source | `caller.ts:3:15`<br>`caller.ts:4:16` |
| `definition` | `caller.ts:3:17` | source | `palette.ts:1:28` |
| `declaration` | `caller.ts:3:17` | source | `palette.ts:1:28` |
| `implementation` | `caller.ts:3:17` | source | `palette.ts:4:5`<br>`palette.ts:7:5` |
| `implementation` | `palette.ts:1:28` | source | `palette.ts:4:5`<br>`palette.ts:7:5` |
| `definition` | `caller.ts:6:41` | source | `palette.ts:4:5` |
| `definition` | `caller.ts:4:12` | source | `caller.ts:3:11` |
| `implementation` | `palette.ts:1:18` | source | `palette.ts:3:14`<br>`palette.ts:6:14` |
| `implementation` | `palette.ts:2:18` | source | ∅ |
| `definition` | `caller.ts:1:43` | source | `palette.ts:10:17` |
| `definition` | `caller.ts:4:23` | source | `palette.ts:10:17` |
| `definition` | `caller.ts:7:55` | source | `palette.ts:11:24`<br>`palette.ts:12:25` |
| `definition` | `caller.ts:8:30` | source | `palette.ts:14:18`<br>`palette.ts:15:18` |
| `definition` | `caller.ts:3:17` | absent | ∅ |
| `definition` | `caller.ts:3:17` | restored | `palette.ts:1:28` |

### [python](../../navigation/cases.py)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | `caller.py:4:9` | source | `caller.py:3:11` |
| `declaration` | `caller.py:4:9` | source | `caller.py:3:11` |
| `typeDefinition` | `caller.py:4:9` | source | `palette.py:3:7` |
| `references` | `caller.py:3:11` | source | `caller.py:4:9`<br>`caller.py:5:16` |
| `definition` | `caller.py:4:11` | source | `palette.py:5:9` |
| `declaration` | `caller.py:4:11` | source | `palette.py:5:9` |
| `implementation` | `caller.py:4:11` | source | `palette.py:9:9`<br>`palette.py:13:9` |
| `implementation` | `palette.py:5:9` | source | `palette.py:9:9`<br>`palette.py:13:9` |
| `definition` | `caller.py:8:14` | source | `palette.py:9:9` |
| `definition` | `caller.py:5:12` | source | `caller.py:4:5` |
| `implementation` | `palette.py:3:7` | source | `palette.py:8:7`<br>`palette.py:12:7` |
| `definition` | `caller.py:1:41` | source | `palette.py:20:5` |
| `definition` | `caller.py:5:23` | source | `palette.py:20:5` |
| `definition` | `caller.py:11:14` | source | `palette.py:9:9`<br>`palette.py:13:9` |

### [rust](../../navigation/cases.py)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | `src/lib.rs:5:13` | source | `src/lib.rs:4:14` |
| `declaration` | `src/lib.rs:5:13` | source | `src/lib.rs:4:14` |
| `typeDefinition` | `src/lib.rs:5:13` | source | `src/palette.rs:1:11` |
| `references` | `src/lib.rs:4:14` | source | `src/lib.rs:5:13`<br>`src/lib.rs:6:9` |
| `definition` | `src/lib.rs:5:15` | source | `src/palette.rs:1:24` |
| `declaration` | `src/lib.rs:5:15` | source | `src/palette.rs:1:24` |
| `implementation` | `src/lib.rs:5:15` | source | `src/palette.rs:6:8`<br>`src/palette.rs:9:8` |
| `implementation` | `src/palette.rs:1:24` | source | `src/palette.rs:6:8`<br>`src/palette.rs:9:8` |
| `definition` | `src/lib.rs:8:32` | source | `src/palette.rs:6:8` |
| `definition` | `src/lib.rs:6:5` | source | `src/lib.rs:5:9` |
| `implementation` | `src/palette.rs:2:11` | source | ∅ |
| `definition` | `src/lib.rs:2:29` | source | `src/palette.rs:13:8` |
| `definition` | `src/lib.rs:6:16` | source | `src/palette.rs:13:8` |
| `definition` | `src/lib.rs:5:15` | absent | ∅ |
| `definition` | `src/lib.rs:5:15` | restored | `src/palette.rs:1:24` |

### [java](../../navigation/cases.py)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | `src/colors/Runner.java:4:17` | source | `src/colors/Runner.java:3:23` |
| `declaration` | `src/colors/Runner.java:4:17` | source | `src/colors/Runner.java:3:23` |
| `typeDefinition` | `src/colors/Runner.java:4:17` | source | `src/colors/Painter.java:2:18` |
| `references` | `src/colors/Runner.java:3:23` | source | `src/colors/Runner.java:4:17`<br>`src/colors/Runner.java:5:20` |
| `definition` | `src/colors/Runner.java:4:19` | source | `src/colors/Painter.java:3:9` |
| `declaration` | `src/colors/Runner.java:4:19` | source | `src/colors/Painter.java:3:9` |
| `implementation` | `src/colors/Runner.java:4:19` | source | `src/colors/Blue.java:3:16`<br>`src/colors/Red.java:3:16` |
| `implementation` | `src/colors/Painter.java:3:9` | source | `src/colors/Blue.java:3:16`<br>`src/colors/Red.java:3:16` |
| `definition` | `src/colors/Runner.java:7:32` | source | `src/colors/Red.java:3:16` |
| `definition` | `src/colors/Runner.java:5:16` | source | `src/colors/Runner.java:4:13` |
| `implementation` | `src/colors/Painter.java:2:18` | source | `src/colors/Blue.java:2:14`<br>`src/colors/Red.java:2:14` |
| `implementation` | `src/colors/Eraser.java:2:18` | source | ∅ |
| `definition` | `src/colors/Runner.java:3:15` | source | `src/colors/Painter.java:2:18` |
| `definition` | `src/colors/Shapes.java:5:22` | source | `src/colors/Shapes.java:3:9` |
| `definition` | `src/colors/Shapes.java:6:22` | source | `src/colors/Shapes.java:4:9` |
| `definition` | `src/colors/Runner.java:4:19` | absent | ∅ |
| `definition` | `src/colors/Runner.java:4:19` | restored | `src/colors/Painter.java:3:9` |

### [java-kotlin](../../navigation/cases.py)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | `src/colors/Runner.java:4:19` | source | `src/colors/Painter.java:3:9` |
| `definition` | `src/colors/Blue.kt:5:26` | source | `src/colors/Painter.java:3:9` |
| `definition` | `src/colors/Blue.kt:6:23` | source | `src/colors/Red.java:3:16` |
| `implementation` | `src/colors/Painter.java:3:9` | source | `src/colors/Blue.kt:3:18`<br>`src/colors/Red.java:3:16` |
| `implementation` | `src/colors/Runner.java:4:19` | source | `src/colors/Blue.kt:3:18`<br>`src/colors/Red.java:3:16` |
| `implementation` | `src/colors/Blue.kt:5:26` | source | `src/colors/Blue.kt:3:18`<br>`src/colors/Red.java:3:16` |
| `implementation` | `src/colors/Painter.java:2:18` | source | `src/colors/Blue.kt:2:7`<br>`src/colors/Red.java:2:14` |
| `implementation` | `src/colors/Eraser.java:2:18` | source | ∅ |
| `definition` | `src/colors/Runner.java:4:19` | absent | ∅ |
| `definition` | `src/colors/Runner.java:4:19` | restored | `src/colors/Painter.java:3:9` |

### [csharp](../../navigation/cases.py)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | `Call.cs:4:21` | source | `Call.cs:3:28` |
| `declaration` | `Call.cs:4:21` | source | `Call.cs:3:28` |
| `typeDefinition` | `Call.cs:4:21` | source | `Palette.cs:2:22` |
| `references` | `Call.cs:3:28` | source | `Call.cs:4:21`<br>`Call.cs:5:24` |
| `definition` | `Call.cs:4:23` | source | `Palette.cs:2:37` |
| `declaration` | `Call.cs:4:23` | source | `Palette.cs:2:37` |
| `implementation` | `Call.cs:4:23` | source | `Palette.cs:4:46`<br>`Palette.cs:5:47` |
| `implementation` | `Palette.cs:2:37` | source | `Palette.cs:4:46`<br>`Palette.cs:5:47` |
| `definition` | `Call.cs:7:36` | source | `Palette.cs:4:46` |
| `definition` | `Call.cs:5:20` | source | `Call.cs:4:17` |
| `implementation` | `Palette.cs:2:22` | source | `Palette.cs:4:18`<br>`Palette.cs:5:18` |
| `implementation` | `Palette.cs:3:22` | source | ∅ |
| `definition` | `Call.cs:4:23` | absent | ∅ |
| `definition` | `Call.cs:4:23` | restored | `Palette.cs:2:37` |

### [cpp](../../navigation/cases.py)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | `caller.cpp:4:18` | source | `ink.cpp:2:10` |
| `declaration` | `caller.cpp:4:18` | source | `ink.hpp:3:5` |
| `definition` | `caller.cpp:4:24` | source | `caller.cpp:3:13` |
| `definition` | `caller.cpp:5:12` | source | `caller.cpp:4:9` |
| `references` | `caller.cpp:3:13` | source | `caller.cpp:4:24`<br>`caller.cpp:5:16` |

### [swift](../../navigation/swift.py)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | `Sources/App/Run.swift:4:21` | source | `Sources/Ink/Pen.swift:2:13` |
| `declaration` | `Sources/App/Run.swift:9:20` | source | `Sources/Ink/Pen.swift:2:13` |
| `implementation` | `Sources/App/Run.swift:4:21` | source | `Sources/Ink/Pen.swift:2:13` |
| `references` | `Sources/Ink/Pen.swift:2:13` | source | `Sources/App/Run.swift:4:21`<br>`Sources/App/Run.swift:9:20` |
| `definition` | `Sources/App/Run.swift:3:21` | source | `Sources/Ink/Pen.swift:1:15` |
| `typeDefinition` | `Sources/App/Run.swift:4:26` | source | `Sources/Ink/Pen.swift:1:15` |
| `references` | `Sources/App/Run.swift:3:14` | source | `Sources/App/Run.swift:4:26`<br>`Sources/App/Run.swift:9:25` |
| `definition` | `Sources/App/Run.swift:6:21` | source | `Sources/App/Run.swift:4:9` |
| `definition` | `Sources/App/Run.swift:7:16` | source | `Sources/App/Run.swift:6:13` |
| `references` | `Sources/App/Run.swift:4:9` | source | `Sources/App/Run.swift:6:21`<br>`Sources/App/Run.swift:9:12` |
| `definition` | `Sources/App/Run.swift:11:38` | source | ∅ |
| `definition` | `Sources/App/Run.swift:12:17` | source | ∅ |
| `definition` | `Sources/App/Run.swift:12:27` | source | ∅ |

### [haskell](../../navigation/haskell.py)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | `Main.hs:7:15` | source | `src/Paint/Ink.hs:4:1` |
| `declaration` | `Main.hs:7:15` | source | `src/Paint/Ink.hs:3:1` |
| `implementation` | `Main.hs:7:15` | source | `src/Paint/Ink.hs:4:1`<br>`src/Paint/Ink.hs:5:1` |
| `definition` | `Main.hs:3:19` | source | `src/Paint/Ink.hs:4:1` |
| `references` | `src/Paint/Ink.hs:4:1` | source | `Main.hs:3:19`<br>`Main.hs:7:15`<br>`src/Paint/Ink.hs:1:19`<br>`src/Paint/Ink.hs:3:1`<br>`src/Paint/Ink.hs:5:1`<br>`src/Paint/Ink.hs:5:10` |
| `definition` | `Main.hs:8:13` | source | `Main.hs:8:9` |
| `definition` | `Main.hs:8:17` | source | `Main.hs:7:7` |
| `references` | `Main.hs:6:7` | source | `Main.hs:7:20`<br>`Main.hs:9:8` |
| `typeDefinition` | `Main.hs:7:20` | source | ∅ |
| `definition` | `Main.hs:10:13` | source | ∅ |
| `definition` | `Main.hs:11:11` | source | ∅ |
| `definition` | `Main.hs:12:16` | source | ∅ |
| `definition` | `Main.hs:12:31` | source | ∅ |

### [go-receivers](../../navigation/supplement.py)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | `caller.go:7:17` | source | `caller.go:3:8` |
| `definition` | `caller.go:7:21` | source | `labels/labels.go:3:5` |
| `definition` | `caller.go:8:16` | source | `caller.go:7:9` |
| `definition` | `caller.go:10:12` | source | `caller.go:5:12` |
| `references` | `caller.go:7:9` | source | `caller.go:8:16` |
| `definition` | `caller.go:12:30` | source | `api.go:3:26` |
| `implementation` | `caller.go:12:30` | source | `api.go:5:17` |
| `implementation` | `api.go:3:6` | source | `api.go:4:6` |

### [typescript-properties](../../navigation/supplement.py)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | `caller.ts:2:52` | source | `models.ts:2:48`<br>`models.ts:3:48` |
| `definition` | `caller.ts:3:43` | source | `models.ts:1:20` |
| `definition` | `caller.ts:5:34` | source | `models.ts:2:48` |
| `definition` | `caller.ts:6:14` | source | `models.ts:3:48` |
| `definition` | `caller.ts:8:28` | source | `models.ts:5:14`<br>`models.ts:5:24` |
| `definition` | `caller.ts:9:22` | source | `models.ts:6:17` |
| `definition` | `caller.ts:9:34` | source | `models.ts:7:17` |
| `implementation` | `caller.ts:9:34` | source | `models.ts:8:17` |

### [python-inheritance](../../navigation/supplement.py)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | `caller.py:4:14` | source | `models.py:4:9`<br>`models.py:6:9` |
| `typeDefinition` | `caller.py:4:12` | source | `models.py:3:7`<br>`models.py:5:7` |
| `definition` | `caller.py:6:14` | source | `models.py:2:9` |
| `definition` | `caller.py:9:18` | source | `models.py:4:9` |
| `implementation` | `models.py:1:7` | source | `models.py:3:7`<br>`models.py:5:7` |

### [rust-trait](../../navigation/supplement.py)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | `src/lib.rs:3:37` | source | `src/palette.rs:3:25` |
| `declaration` | `src/lib.rs:3:37` | source | `src/palette.rs:1:22` |
| `definition` | `src/lib.rs:4:43` | source | `src/palette.rs:1:22` |
| `implementation` | `src/lib.rs:4:43` | source | `src/palette.rs:3:25` |

### [typescript-merged](../../navigation/boundaries.py)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | `caller.ts:3:26` | source | `models.ts:1:18`<br>`models.ts:2:18` |
| `declaration` | `caller.ts:3:26` | source | `models.ts:1:18`<br>`models.ts:2:18` |
| `typeDefinition` | `caller.ts:3:41` | source | `models.ts:1:18`<br>`models.ts:2:18` |
| `definition` | `caller.ts:4:45` | source | ∅ |
| `declaration` | `caller.ts:4:45` | source | ∅ |
| `typeDefinition` | `caller.ts:4:45` | source | ∅ |
| `implementation` | `caller.ts:4:45` | source | ∅ |
| `references` | `caller.ts:2:7` | source | ∅ |

### [python-optional](../../navigation/boundaries.py)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | `caller.py:1:18` | source | `current.py:1:5`<br>`legacy.py:1:5` |
| `definition` | `caller.py:3:5` | source | `current.py:1:5`<br>`legacy.py:1:5` |
| `definition` | `caller.py:4:10` | source | `current.py:1:5`<br>`legacy.py:1:5` |
| `declaration` | `caller.py:3:5` | source | `current.py:1:5`<br>`legacy.py:1:5` |
| `declaration` | `caller.py:4:10` | source | `current.py:1:5`<br>`legacy.py:1:5` |

### [go-embedded](../../navigation/boundaries.py)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | `caller.go:2:42` | source | `source.go:2:24` |
| `declaration` | `caller.go:2:42` | source | `source.go:2:24` |
| `implementation` | `caller.go:2:42` | source | `source.go:8:13` |

### [source-c](../../navigation/testdata/c/case.json)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | [`caller.c:4:15`](../../navigation/testdata/c/caller.c#L4) | source | [`impl.c:3:5`](../../navigation/testdata/c/impl.c#L3) |
| `declaration` | [`caller.c:4:15`](../../navigation/testdata/c/caller.c#L4) | source | [`api.h:3:5`](../../navigation/testdata/c/api.h#L3) |
| `definition` | [`caller.c:4:20`](../../navigation/testdata/c/caller.c#L4) | source | [`caller.c:3:15`](../../navigation/testdata/c/caller.c#L3) |
| `declaration` | [`caller.c:4:20`](../../navigation/testdata/c/caller.c#L4) | source | [`caller.c:3:15`](../../navigation/testdata/c/caller.c#L3) |
| `references` | [`caller.c:3:15`](../../navigation/testdata/c/caller.c#L3) | source | [`caller.c:4:20`](../../navigation/testdata/c/caller.c#L4)<br>[`caller.c:5:23`](../../navigation/testdata/c/caller.c#L5) |
| `definition` | [`caller.c:5:12`](../../navigation/testdata/c/caller.c#L5) | source | [`caller.c:4:9`](../../navigation/testdata/c/caller.c#L4) |
| `definition` | [`caller.c:5:18`](../../navigation/testdata/c/caller.c#L5) | source | [`impl.c:3:5`](../../navigation/testdata/c/impl.c#L3) |
| `typeDefinition` | [`caller.c:4:20`](../../navigation/testdata/c/caller.c#L4) | source | [`api.h:2:36`](../../navigation/testdata/c/api.h#L2) |
| `implementation` | [`api.h:3:5`](../../navigation/testdata/c/api.h#L3) | source | [`impl.c:3:5`](../../navigation/testdata/c/impl.c#L3) |
| `definition` | [`caller.c:4:15`](../../navigation/testdata/c/caller.c#L4) | absent | ∅ |
| `declaration` | [`caller.c:4:15`](../../navigation/testdata/c/caller.c#L4) | absent | ∅ |
| `implementation` | [`caller.c:4:15`](../../navigation/testdata/c/caller.c#L4) | absent | ∅ |
| `definition` | [`caller.c:4:15`](../../navigation/testdata/c/caller.c#L4) | restored | [`impl.c:3:5`](../../navigation/testdata/c/impl.c#L3) |

### [source-clojure](../../navigation/testdata/clojure/case.json)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | [`src/paint/caller.clj:5:20`](../../navigation/testdata/clojure/src/paint/caller.clj#L5) | source | [`src/paint/ink.clj:3:7`](../../navigation/testdata/clojure/src/paint/ink.clj#L3) |
| `declaration` | [`src/paint/caller.clj:5:20`](../../navigation/testdata/clojure/src/paint/caller.clj#L5) | source | [`src/paint/ink.clj:3:7`](../../navigation/testdata/clojure/src/paint/ink.clj#L3) |
| `implementation` | [`src/paint/caller.clj:5:20`](../../navigation/testdata/clojure/src/paint/caller.clj#L5) | source | [`src/paint/ink.clj:3:7`](../../navigation/testdata/clojure/src/paint/ink.clj#L3) |
| `definition` | [`src/paint/caller.clj:5:16`](../../navigation/testdata/clojure/src/paint/caller.clj#L5) | source | [`src/paint/caller.clj:2:28`](../../navigation/testdata/clojure/src/paint/caller.clj#L2) |
| `references` | [`src/paint/caller.clj:2:28`](../../navigation/testdata/clojure/src/paint/caller.clj#L2) | source | [`src/paint/caller.clj:5:16`](../../navigation/testdata/clojure/src/paint/caller.clj#L5) |
| `definition` | [`src/paint/caller.clj:2:40`](../../navigation/testdata/clojure/src/paint/caller.clj#L2) | source | [`src/paint/ink.clj:3:7`](../../navigation/testdata/clojure/src/paint/ink.clj#L3) |
| `definition` | [`src/paint/caller.clj:6:16`](../../navigation/testdata/clojure/src/paint/caller.clj#L6) | source | [`src/paint/ink.clj:3:7`](../../navigation/testdata/clojure/src/paint/ink.clj#L3) |
| `references` | [`src/paint/ink.clj:3:7`](../../navigation/testdata/clojure/src/paint/ink.clj#L3) | source | [`src/paint/caller.clj:2:40`](../../navigation/testdata/clojure/src/paint/caller.clj#L2)<br>[`src/paint/caller.clj:5:20`](../../navigation/testdata/clojure/src/paint/caller.clj#L5)<br>[`src/paint/caller.clj:6:16`](../../navigation/testdata/clojure/src/paint/caller.clj#L6) |
| `definition` | [`src/paint/caller.clj:5:25`](../../navigation/testdata/clojure/src/paint/caller.clj#L5) | source | [`src/paint/caller.clj:4:15`](../../navigation/testdata/clojure/src/paint/caller.clj#L4) |
| `declaration` | [`src/paint/caller.clj:5:25`](../../navigation/testdata/clojure/src/paint/caller.clj#L5) | source | [`src/paint/caller.clj:4:15`](../../navigation/testdata/clojure/src/paint/caller.clj#L4) |
| `definition` | [`src/paint/caller.clj:6:21`](../../navigation/testdata/clojure/src/paint/caller.clj#L6) | source | [`src/paint/caller.clj:4:15`](../../navigation/testdata/clojure/src/paint/caller.clj#L4) |
| `references` | [`src/paint/caller.clj:4:15`](../../navigation/testdata/clojure/src/paint/caller.clj#L4) | source | [`src/paint/caller.clj:5:25`](../../navigation/testdata/clojure/src/paint/caller.clj#L5)<br>[`src/paint/caller.clj:6:21`](../../navigation/testdata/clojure/src/paint/caller.clj#L6) |
| `definition` | [`src/paint/caller.clj:7:6`](../../navigation/testdata/clojure/src/paint/caller.clj#L7) | source | [`src/paint/caller.clj:5:9`](../../navigation/testdata/clojure/src/paint/caller.clj#L5) |
| `definition` | [`src/paint/caller.clj:7:12`](../../navigation/testdata/clojure/src/paint/caller.clj#L7) | source | [`src/paint/caller.clj:6:9`](../../navigation/testdata/clojure/src/paint/caller.clj#L6) |
| `references` | [`src/paint/caller.clj:6:9`](../../navigation/testdata/clojure/src/paint/caller.clj#L6) | source | [`src/paint/caller.clj:7:12`](../../navigation/testdata/clojure/src/paint/caller.clj#L7) |
| `definition` | [`src/paint/caller.clj:10:4`](../../navigation/testdata/clojure/src/paint/caller.clj#L10) | source | [`src/paint/caller.clj:9:15`](../../navigation/testdata/clojure/src/paint/caller.clj#L9) |
| `implementation` | [`src/paint/caller.clj:10:4`](../../navigation/testdata/clojure/src/paint/caller.clj#L10) | source | ∅ |
| `typeDefinition` | [`src/paint/caller.clj:5:25`](../../navigation/testdata/clojure/src/paint/caller.clj#L5) | source | ∅ |
| `definition` | [`src/paint/caller.clj:13:13`](../../navigation/testdata/clojure/src/paint/caller.clj#L13) | source | [`src/paint/caller.clj:4:7`](../../navigation/testdata/clojure/src/paint/caller.clj#L4) |
| `implementation` | [`src/paint/caller.clj:13:13`](../../navigation/testdata/clojure/src/paint/caller.clj#L13) | source | [`src/paint/caller.clj:4:7`](../../navigation/testdata/clojure/src/paint/caller.clj#L4) |
| `definition` | [`src/paint/caller.clj:15:8`](../../navigation/testdata/clojure/src/paint/caller.clj#L15) | source | ∅ |
| `definition` | [`src/paint/caller.clj:16:7`](../../navigation/testdata/clojure/src/paint/caller.clj#L16) | source | ∅ |
| `definition` | [`src/paint/caller.clj:5:20`](../../navigation/testdata/clojure/src/paint/caller.clj#L5) | absent | ∅ |
| `declaration` | [`src/paint/caller.clj:5:20`](../../navigation/testdata/clojure/src/paint/caller.clj#L5) | absent | ∅ |
| `implementation` | [`src/paint/caller.clj:5:20`](../../navigation/testdata/clojure/src/paint/caller.clj#L5) | absent | ∅ |
| `definition` | [`src/paint/caller.clj:5:20`](../../navigation/testdata/clojure/src/paint/caller.clj#L5) | restored | [`src/paint/ink.clj:3:7`](../../navigation/testdata/clojure/src/paint/ink.clj#L3) |

### [source-cmake-include](../../navigation/testdata/cmake-include/case.json)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | [`CMakeLists.txt:2:1`](../../navigation/testdata/cmake-include/CMakeLists.txt#L2) | source | [`api.cmake:1:10`](../../navigation/testdata/cmake-include/api.cmake#L1) |
| `declaration` | [`CMakeLists.txt:2:1`](../../navigation/testdata/cmake-include/CMakeLists.txt#L2) | source | [`api.cmake:1:10`](../../navigation/testdata/cmake-include/api.cmake#L1) |
| `definition` | [`CMakeLists.txt:3:1`](../../navigation/testdata/cmake-include/CMakeLists.txt#L3) | source | ∅ |
| `declaration` | [`CMakeLists.txt:3:1`](../../navigation/testdata/cmake-include/CMakeLists.txt#L3) | source | ∅ |
| `definition` | [`CMakeLists.txt:2:1`](../../navigation/testdata/cmake-include/CMakeLists.txt#L2) | absent | ∅ |
| `declaration` | [`CMakeLists.txt:2:1`](../../navigation/testdata/cmake-include/CMakeLists.txt#L2) | absent | ∅ |
| `definition` | [`CMakeLists.txt:2:1`](../../navigation/testdata/cmake-include/CMakeLists.txt#L2) | restored | [`api.cmake:1:10`](../../navigation/testdata/cmake-include/api.cmake#L1) |
| `declaration` | [`CMakeLists.txt:2:1`](../../navigation/testdata/cmake-include/CMakeLists.txt#L2) | restored | [`api.cmake:1:10`](../../navigation/testdata/cmake-include/api.cmake#L1) |

### [source-cpp](../../navigation/testdata/cpp/case.json)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | [`caller.cpp:4:19`](../../navigation/testdata/cpp/caller.cpp#L4) | source | [`api.hpp:4:17`](../../navigation/testdata/cpp/api.hpp#L4) |
| `declaration` | [`caller.cpp:4:19`](../../navigation/testdata/cpp/caller.cpp#L4) | source | [`api.hpp:4:17`](../../navigation/testdata/cpp/api.hpp#L4) |
| `definition` | [`caller.cpp:4:13`](../../navigation/testdata/cpp/caller.cpp#L4) | source | [`caller.cpp:3:19`](../../navigation/testdata/cpp/caller.cpp#L3) |
| `declaration` | [`caller.cpp:4:13`](../../navigation/testdata/cpp/caller.cpp#L4) | source | [`caller.cpp:3:19`](../../navigation/testdata/cpp/caller.cpp#L3) |
| `references` | [`caller.cpp:3:19`](../../navigation/testdata/cpp/caller.cpp#L3) | source | [`caller.cpp:4:13`](../../navigation/testdata/cpp/caller.cpp#L4)<br>[`caller.cpp:5:16`](../../navigation/testdata/cpp/caller.cpp#L5) |
| `definition` | [`caller.cpp:5:12`](../../navigation/testdata/cpp/caller.cpp#L5) | source | [`caller.cpp:4:9`](../../navigation/testdata/cpp/caller.cpp#L4) |
| `definition` | [`caller.cpp:5:22`](../../navigation/testdata/cpp/caller.cpp#L5) | source | [`api.hpp:4:17`](../../navigation/testdata/cpp/api.hpp#L4) |
| `typeDefinition` | [`caller.cpp:4:13`](../../navigation/testdata/cpp/caller.cpp#L4) | source | [`api.hpp:3:8`](../../navigation/testdata/cpp/api.hpp#L3) |
| `implementation` | [`caller.cpp:4:19`](../../navigation/testdata/cpp/caller.cpp#L4) | source | [`blue.cpp:4:9`](../../navigation/testdata/cpp/blue.cpp#L4)<br>[`red.cpp:5:9`](../../navigation/testdata/cpp/red.cpp#L5) |
| `implementation` | [`caller.cpp:3:14`](../../navigation/testdata/cpp/caller.cpp#L3) | source | [`blue.cpp:3:8`](../../navigation/testdata/cpp/blue.cpp#L3)<br>[`red.cpp:4:8`](../../navigation/testdata/cpp/red.cpp#L4) |
| `definition` | [`caller.cpp:3:14`](../../navigation/testdata/cpp/caller.cpp#L3) | source | [`api.hpp:3:8`](../../navigation/testdata/cpp/api.hpp#L3) |
| `definition` | [`caller.cpp:4:19`](../../navigation/testdata/cpp/caller.cpp#L4) | absent | ∅ |
| `declaration` | [`caller.cpp:4:19`](../../navigation/testdata/cpp/caller.cpp#L4) | absent | ∅ |
| `implementation` | [`caller.cpp:4:19`](../../navigation/testdata/cpp/caller.cpp#L4) | absent | ∅ |
| `definition` | [`caller.cpp:4:19`](../../navigation/testdata/cpp/caller.cpp#L4) | restored | [`api.hpp:4:17`](../../navigation/testdata/cpp/api.hpp#L4) |

### [source-csharp](../../navigation/testdata/csharp/case.json)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | [`Caller.cs:4:27`](../../navigation/testdata/csharp/Caller.cs#L4) | source | [`IPen.cs:3:13`](../../navigation/testdata/csharp/IPen.cs#L3) |
| `declaration` | [`Caller.cs:4:27`](../../navigation/testdata/csharp/Caller.cs#L4) | source | [`IPen.cs:3:13`](../../navigation/testdata/csharp/IPen.cs#L3) |
| `definition` | [`Caller.cs:4:21`](../../navigation/testdata/csharp/Caller.cs#L4) | source | [`Caller.cs:3:29`](../../navigation/testdata/csharp/Caller.cs#L3) |
| `declaration` | [`Caller.cs:4:21`](../../navigation/testdata/csharp/Caller.cs#L4) | source | [`Caller.cs:3:29`](../../navigation/testdata/csharp/Caller.cs#L3) |
| `references` | [`Caller.cs:3:29`](../../navigation/testdata/csharp/Caller.cs#L3) | source | [`Caller.cs:4:21`](../../navigation/testdata/csharp/Caller.cs#L4)<br>[`Caller.cs:5:24`](../../navigation/testdata/csharp/Caller.cs#L5) |
| `definition` | [`Caller.cs:5:20`](../../navigation/testdata/csharp/Caller.cs#L5) | source | [`Caller.cs:4:17`](../../navigation/testdata/csharp/Caller.cs#L4) |
| `definition` | [`Caller.cs:5:30`](../../navigation/testdata/csharp/Caller.cs#L5) | source | [`IPen.cs:3:13`](../../navigation/testdata/csharp/IPen.cs#L3) |
| `typeDefinition` | [`Caller.cs:4:21`](../../navigation/testdata/csharp/Caller.cs#L4) | source | [`IPen.cs:2:22`](../../navigation/testdata/csharp/IPen.cs#L2) |
| `implementation` | [`Caller.cs:4:27`](../../navigation/testdata/csharp/Caller.cs#L4) | source | [`Blue.cs:3:20`](../../navigation/testdata/csharp/Blue.cs#L3)<br>[`Red.cs:3:20`](../../navigation/testdata/csharp/Red.cs#L3) |
| `definition` | [`Caller.cs:3:24`](../../navigation/testdata/csharp/Caller.cs#L3) | source | [`IPen.cs:2:22`](../../navigation/testdata/csharp/IPen.cs#L2) |
| `implementation` | [`Caller.cs:3:24`](../../navigation/testdata/csharp/Caller.cs#L3) | source | [`Blue.cs:2:18`](../../navigation/testdata/csharp/Blue.cs#L2)<br>[`Red.cs:2:18`](../../navigation/testdata/csharp/Red.cs#L2) |
| `definition` | [`Caller.cs:4:27`](../../navigation/testdata/csharp/Caller.cs#L4) | absent | ∅ |
| `declaration` | [`Caller.cs:4:27`](../../navigation/testdata/csharp/Caller.cs#L4) | absent | ∅ |
| `implementation` | [`Caller.cs:4:27`](../../navigation/testdata/csharp/Caller.cs#L4) | absent | ∅ |
| `definition` | [`Caller.cs:4:27`](../../navigation/testdata/csharp/Caller.cs#L4) | restored | [`IPen.cs:3:13`](../../navigation/testdata/csharp/IPen.cs#L3) |

### [source-dart](../../navigation/testdata/dart/case.json)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | [`lib/caller.dart:4:19`](../../navigation/testdata/dart/lib/caller.dart#L4) | source | [`lib/pen.dart:2:7`](../../navigation/testdata/dart/lib/pen.dart#L2) |
| `declaration` | [`lib/caller.dart:4:19`](../../navigation/testdata/dart/lib/caller.dart#L4) | source | [`lib/pen.dart:2:7`](../../navigation/testdata/dart/lib/pen.dart#L2) |
| `definition` | [`lib/caller.dart:4:13`](../../navigation/testdata/dart/lib/caller.dart#L4) | source | [`lib/caller.dart:3:15`](../../navigation/testdata/dart/lib/caller.dart#L3) |
| `declaration` | [`lib/caller.dart:4:13`](../../navigation/testdata/dart/lib/caller.dart#L4) | source | [`lib/caller.dart:3:15`](../../navigation/testdata/dart/lib/caller.dart#L3) |
| `references` | [`lib/caller.dart:3:15`](../../navigation/testdata/dart/lib/caller.dart#L3) | source | [`lib/caller.dart:4:13`](../../navigation/testdata/dart/lib/caller.dart#L4)<br>[`lib/caller.dart:5:14`](../../navigation/testdata/dart/lib/caller.dart#L5) |
| `definition` | [`lib/caller.dart:5:10`](../../navigation/testdata/dart/lib/caller.dart#L5) | source | [`lib/caller.dart:4:9`](../../navigation/testdata/dart/lib/caller.dart#L4) |
| `definition` | [`lib/caller.dart:5:20`](../../navigation/testdata/dart/lib/caller.dart#L5) | source | [`lib/pen.dart:2:7`](../../navigation/testdata/dart/lib/pen.dart#L2) |
| `typeDefinition` | [`lib/caller.dart:4:13`](../../navigation/testdata/dart/lib/caller.dart#L4) | source | [`lib/pen.dart:1:26`](../../navigation/testdata/dart/lib/pen.dart#L1) |
| `implementation` | [`lib/caller.dart:4:19`](../../navigation/testdata/dart/lib/caller.dart#L4) | source | [`lib/blue.dart:5:7`](../../navigation/testdata/dart/lib/blue.dart#L5)<br>[`lib/red.dart:5:7`](../../navigation/testdata/dart/lib/red.dart#L5) |
| `definition` | [`lib/caller.dart:3:11`](../../navigation/testdata/dart/lib/caller.dart#L3) | source | [`lib/pen.dart:1:26`](../../navigation/testdata/dart/lib/pen.dart#L1) |
| `implementation` | [`lib/caller.dart:3:11`](../../navigation/testdata/dart/lib/caller.dart#L3) | source | [`lib/blue.dart:3:7`](../../navigation/testdata/dart/lib/blue.dart#L3)<br>[`lib/red.dart:3:7`](../../navigation/testdata/dart/lib/red.dart#L3) |
| `definition` | [`lib/caller.dart:4:19`](../../navigation/testdata/dart/lib/caller.dart#L4) | absent | ∅ |
| `declaration` | [`lib/caller.dart:4:19`](../../navigation/testdata/dart/lib/caller.dart#L4) | absent | ∅ |
| `implementation` | [`lib/caller.dart:4:19`](../../navigation/testdata/dart/lib/caller.dart#L4) | absent | ∅ |
| `definition` | [`lib/caller.dart:4:19`](../../navigation/testdata/dart/lib/caller.dart#L4) | restored | [`lib/pen.dart:2:7`](../../navigation/testdata/dart/lib/pen.dart#L2) |

### [source-elixir](../../navigation/testdata/elixir/case.json)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | [`caller.exs:7:19`](../../navigation/testdata/elixir/caller.exs#L7) | source | [`lib/pen.ex:2:7`](../../navigation/testdata/elixir/lib/pen.ex#L2) |
| `declaration` | [`caller.exs:7:19`](../../navigation/testdata/elixir/caller.exs#L7) | source | [`lib/pen.ex:2:7`](../../navigation/testdata/elixir/lib/pen.ex#L2) |
| `implementation` | [`caller.exs:7:19`](../../navigation/testdata/elixir/caller.exs#L7) | source | [`lib/pen.ex:2:7`](../../navigation/testdata/elixir/lib/pen.ex#L2) |
| `definition` | [`caller.exs:4:9`](../../navigation/testdata/elixir/caller.exs#L4) | source | [`lib/pen.ex:1:11`](../../navigation/testdata/elixir/lib/pen.ex#L1) |
| `definition` | [`caller.exs:7:13`](../../navigation/testdata/elixir/caller.exs#L7) | source | [`lib/pen.ex:1:11`](../../navigation/testdata/elixir/lib/pen.ex#L1) |
| `definition` | [`caller.exs:7:24`](../../navigation/testdata/elixir/caller.exs#L7) | source | [`caller.exs:6:13`](../../navigation/testdata/elixir/caller.exs#L6) |
| `declaration` | [`caller.exs:7:24`](../../navigation/testdata/elixir/caller.exs#L7) | source | [`caller.exs:6:13`](../../navigation/testdata/elixir/caller.exs#L6) |
| `references` | [`caller.exs:6:13`](../../navigation/testdata/elixir/caller.exs#L6) | source | [`caller.exs:7:24`](../../navigation/testdata/elixir/caller.exs#L7)<br>[`caller.exs:8:14`](../../navigation/testdata/elixir/caller.exs#L8) |
| `definition` | [`caller.exs:9:15`](../../navigation/testdata/elixir/caller.exs#L9) | source | [`caller.exs:7:5`](../../navigation/testdata/elixir/caller.exs#L7) |
| `definition` | [`caller.exs:9:54`](../../navigation/testdata/elixir/caller.exs#L9) | source | [`caller.exs:9:34`](../../navigation/testdata/elixir/caller.exs#L9) |
| `definition` | [`caller.exs:8:29`](../../navigation/testdata/elixir/caller.exs#L8) | source | [`lib/pen.ex:3:7`](../../navigation/testdata/elixir/lib/pen.ex#L3) |
| `definition` | [`caller.exs:16:24`](../../navigation/testdata/elixir/caller.exs#L16) | source | [`lib/pen.ex:2:7`](../../navigation/testdata/elixir/lib/pen.ex#L2) |
| `references` | [`lib/pen.ex:2:7`](../../navigation/testdata/elixir/lib/pen.ex#L2) | source | [`caller.exs:7:19`](../../navigation/testdata/elixir/caller.exs#L7)<br>[`caller.exs:9:49`](../../navigation/testdata/elixir/caller.exs#L9)<br>[`caller.exs:16:24`](../../navigation/testdata/elixir/caller.exs#L16) |
| `definition` | [`lib/pen.ex:2:24`](../../navigation/testdata/elixir/lib/pen.ex#L2) | source | [`lib/pen.ex:5:8`](../../navigation/testdata/elixir/lib/pen.ex#L5) |
| `definition` | [`caller.exs:12:40`](../../navigation/testdata/elixir/caller.exs#L12) | source | ∅ |
| `typeDefinition` | [`caller.exs:7:24`](../../navigation/testdata/elixir/caller.exs#L7) | source | ∅ |
| `implementation` | [`caller.exs:7:24`](../../navigation/testdata/elixir/caller.exs#L7) | source | ∅ |
| `definition` | [`caller.exs:7:19`](../../navigation/testdata/elixir/caller.exs#L7) | absent | ∅ |
| `declaration` | [`caller.exs:7:19`](../../navigation/testdata/elixir/caller.exs#L7) | absent | ∅ |
| `implementation` | [`caller.exs:7:19`](../../navigation/testdata/elixir/caller.exs#L7) | absent | ∅ |
| `definition` | [`caller.exs:7:19`](../../navigation/testdata/elixir/caller.exs#L7) | restored | [`lib/pen.ex:2:7`](../../navigation/testdata/elixir/lib/pen.ex#L2) |

### [source-go](../../navigation/testdata/go/case.json)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | [`caller.go:4:13`](../../navigation/testdata/go/caller.go#L4) | source | [`pen.go:4:2`](../../navigation/testdata/go/pen.go#L4) |
| `declaration` | [`caller.go:4:13`](../../navigation/testdata/go/caller.go#L4) | source | [`pen.go:4:2`](../../navigation/testdata/go/pen.go#L4) |
| `definition` | [`caller.go:4:7`](../../navigation/testdata/go/caller.go#L4) | source | [`caller.go:3:10`](../../navigation/testdata/go/caller.go#L3) |
| `declaration` | [`caller.go:4:7`](../../navigation/testdata/go/caller.go#L4) | source | [`caller.go:3:10`](../../navigation/testdata/go/caller.go#L3) |
| `references` | [`caller.go:3:10`](../../navigation/testdata/go/caller.go#L3) | source | [`caller.go:4:7`](../../navigation/testdata/go/caller.go#L4)<br>[`caller.go:5:13`](../../navigation/testdata/go/caller.go#L5) |
| `definition` | [`caller.go:5:9`](../../navigation/testdata/go/caller.go#L5) | source | [`caller.go:4:2`](../../navigation/testdata/go/caller.go#L4) |
| `definition` | [`caller.go:5:19`](../../navigation/testdata/go/caller.go#L5) | source | [`pen.go:4:2`](../../navigation/testdata/go/pen.go#L4) |
| `typeDefinition` | [`caller.go:4:7`](../../navigation/testdata/go/caller.go#L4) | source | [`pen.go:3:6`](../../navigation/testdata/go/pen.go#L3) |
| `implementation` | [`caller.go:4:13`](../../navigation/testdata/go/caller.go#L4) | source | [`blue.go:5:14`](../../navigation/testdata/go/blue.go#L5)<br>[`red.go:5:12`](../../navigation/testdata/go/red.go#L5) |
| `definition` | [`caller.go:3:16`](../../navigation/testdata/go/caller.go#L3) | source | [`pen.go:3:6`](../../navigation/testdata/go/pen.go#L3) |
| `implementation` | [`caller.go:3:16`](../../navigation/testdata/go/caller.go#L3) | source | [`blue.go:3:6`](../../navigation/testdata/go/blue.go#L3)<br>[`red.go:3:6`](../../navigation/testdata/go/red.go#L3) |
| `definition` | [`caller.go:4:13`](../../navigation/testdata/go/caller.go#L4) | absent | ∅ |
| `declaration` | [`caller.go:4:13`](../../navigation/testdata/go/caller.go#L4) | absent | ∅ |
| `implementation` | [`caller.go:4:13`](../../navigation/testdata/go/caller.go#L4) | absent | ∅ |
| `definition` | [`caller.go:4:13`](../../navigation/testdata/go/caller.go#L4) | restored | [`pen.go:4:2`](../../navigation/testdata/go/pen.go#L4) |

### [source-gradle-kts-task](../../navigation/testdata/gradle-kts-task/case.json)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | [`build.gradle.kts:2:14`](../../navigation/testdata/gradle-kts-task/build.gradle.kts#L2) | source | [`build.gradle.kts:1:17`](../../navigation/testdata/gradle-kts-task/build.gradle.kts#L1) |
| `declaration` | [`build.gradle.kts:2:14`](../../navigation/testdata/gradle-kts-task/build.gradle.kts#L2) | source | [`build.gradle.kts:1:17`](../../navigation/testdata/gradle-kts-task/build.gradle.kts#L1) |
| `definition` | [`build.gradle.kts:3:14`](../../navigation/testdata/gradle-kts-task/build.gradle.kts#L3) | source | ∅ |
| `declaration` | [`build.gradle.kts:3:14`](../../navigation/testdata/gradle-kts-task/build.gradle.kts#L3) | source | ∅ |
| `definition` | [`build.gradle.kts:2:14`](../../navigation/testdata/gradle-kts-task/build.gradle.kts#L2) | absent | ∅ |
| `declaration` | [`build.gradle.kts:2:14`](../../navigation/testdata/gradle-kts-task/build.gradle.kts#L2) | absent | ∅ |
| `definition` | [`build.gradle.kts:2:14`](../../navigation/testdata/gradle-kts-task/build.gradle.kts#L2) | restored | [`build.gradle.kts:1:17`](../../navigation/testdata/gradle-kts-task/build.gradle.kts#L1) |
| `declaration` | [`build.gradle.kts:2:14`](../../navigation/testdata/gradle-kts-task/build.gradle.kts#L2) | restored | [`build.gradle.kts:1:17`](../../navigation/testdata/gradle-kts-task/build.gradle.kts#L1) |

### [source-gradle-task](../../navigation/testdata/gradle-task/case.json)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | [`build.gradle:2:14`](../../navigation/testdata/gradle-task/build.gradle#L2) | source | [`build.gradle:1:17`](../../navigation/testdata/gradle-task/build.gradle#L1) |
| `declaration` | [`build.gradle:2:14`](../../navigation/testdata/gradle-task/build.gradle#L2) | source | [`build.gradle:1:17`](../../navigation/testdata/gradle-task/build.gradle#L1) |
| `definition` | [`build.gradle:3:14`](../../navigation/testdata/gradle-task/build.gradle#L3) | source | ∅ |
| `declaration` | [`build.gradle:3:14`](../../navigation/testdata/gradle-task/build.gradle#L3) | source | ∅ |
| `definition` | [`build.gradle:2:14`](../../navigation/testdata/gradle-task/build.gradle#L2) | absent | ∅ |
| `declaration` | [`build.gradle:2:14`](../../navigation/testdata/gradle-task/build.gradle#L2) | absent | ∅ |
| `definition` | [`build.gradle:2:14`](../../navigation/testdata/gradle-task/build.gradle#L2) | restored | [`build.gradle:1:17`](../../navigation/testdata/gradle-task/build.gradle#L1) |
| `declaration` | [`build.gradle:2:14`](../../navigation/testdata/gradle-task/build.gradle#L2) | restored | [`build.gradle:1:17`](../../navigation/testdata/gradle-task/build.gradle#L1) |

### [source-groovy](../../navigation/testdata/groovy/case.json)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | [`src/client/Caller.groovy:7:23`](../../navigation/testdata/groovy/src/client/Caller.groovy#L7) | source | [`src/art/Pen.groovy:4:9`](../../navigation/testdata/groovy/src/art/Pen.groovy#L4) |
| `declaration` | [`src/client/Caller.groovy:7:23`](../../navigation/testdata/groovy/src/client/Caller.groovy#L7) | source | [`src/art/Pen.groovy:4:9`](../../navigation/testdata/groovy/src/art/Pen.groovy#L4) |
| `definition` | [`src/client/Caller.groovy:7:17`](../../navigation/testdata/groovy/src/client/Caller.groovy#L7) | source | [`src/client/Caller.groovy:6:19`](../../navigation/testdata/groovy/src/client/Caller.groovy#L6) |
| `declaration` | [`src/client/Caller.groovy:7:17`](../../navigation/testdata/groovy/src/client/Caller.groovy#L7) | source | [`src/client/Caller.groovy:6:19`](../../navigation/testdata/groovy/src/client/Caller.groovy#L6) |
| `references` | [`src/client/Caller.groovy:6:19`](../../navigation/testdata/groovy/src/client/Caller.groovy#L6) | source | [`src/client/Caller.groovy:7:17`](../../navigation/testdata/groovy/src/client/Caller.groovy#L7)<br>[`src/client/Caller.groovy:8:20`](../../navigation/testdata/groovy/src/client/Caller.groovy#L8) |
| `definition` | [`src/client/Caller.groovy:8:16`](../../navigation/testdata/groovy/src/client/Caller.groovy#L8) | source | [`src/client/Caller.groovy:7:13`](../../navigation/testdata/groovy/src/client/Caller.groovy#L7) |
| `definition` | [`src/client/Caller.groovy:8:26`](../../navigation/testdata/groovy/src/client/Caller.groovy#L8) | source | [`src/art/Pen.groovy:4:9`](../../navigation/testdata/groovy/src/art/Pen.groovy#L4) |
| `typeDefinition` | [`src/client/Caller.groovy:7:17`](../../navigation/testdata/groovy/src/client/Caller.groovy#L7) | source | [`src/art/Pen.groovy:3:11`](../../navigation/testdata/groovy/src/art/Pen.groovy#L3) |
| `implementation` | [`src/client/Caller.groovy:7:23`](../../navigation/testdata/groovy/src/client/Caller.groovy#L7) | source | [`src/art/Blue.groovy:5:9`](../../navigation/testdata/groovy/src/art/Blue.groovy#L5)<br>[`src/art/Red.groovy:5:9`](../../navigation/testdata/groovy/src/art/Red.groovy#L5) |
| `definition` | [`src/client/Caller.groovy:6:15`](../../navigation/testdata/groovy/src/client/Caller.groovy#L6) | source | [`src/art/Pen.groovy:3:11`](../../navigation/testdata/groovy/src/art/Pen.groovy#L3) |
| `implementation` | [`src/client/Caller.groovy:6:15`](../../navigation/testdata/groovy/src/client/Caller.groovy#L6) | source | [`src/art/Blue.groovy:3:7`](../../navigation/testdata/groovy/src/art/Blue.groovy#L3)<br>[`src/art/Red.groovy:3:7`](../../navigation/testdata/groovy/src/art/Red.groovy#L3) |
| `definition` | [`src/client/Caller.groovy:3:12`](../../navigation/testdata/groovy/src/client/Caller.groovy#L3) | source | [`src/art/Pen.groovy:3:11`](../../navigation/testdata/groovy/src/art/Pen.groovy#L3) |
| `definition` | [`src/client/Caller.groovy:7:23`](../../navigation/testdata/groovy/src/client/Caller.groovy#L7) | absent | ∅ |
| `declaration` | [`src/client/Caller.groovy:7:23`](../../navigation/testdata/groovy/src/client/Caller.groovy#L7) | absent | ∅ |
| `implementation` | [`src/client/Caller.groovy:7:23`](../../navigation/testdata/groovy/src/client/Caller.groovy#L7) | absent | ∅ |
| `definition` | [`src/client/Caller.groovy:7:23`](../../navigation/testdata/groovy/src/client/Caller.groovy#L7) | restored | [`src/art/Pen.groovy:4:9`](../../navigation/testdata/groovy/src/art/Pen.groovy#L4) |

### [source-haskell](../../navigation/testdata/haskell/case.json)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | [`Main.hs:7:20`](../../navigation/testdata/haskell/Main.hs#L7) | source | [`Palette/Ink.hs:4:1`](../../navigation/testdata/haskell/Palette/Ink.hs#L4) |
| `declaration` | [`Main.hs:7:20`](../../navigation/testdata/haskell/Main.hs#L7) | source | [`Palette/Ink.hs:3:1`](../../navigation/testdata/haskell/Palette/Ink.hs#L3) |
| `implementation` | [`Main.hs:7:20`](../../navigation/testdata/haskell/Main.hs#L7) | source | [`Palette/Ink.hs:4:1`](../../navigation/testdata/haskell/Palette/Ink.hs#L4)<br>[`Palette/Ink.hs:5:1`](../../navigation/testdata/haskell/Palette/Ink.hs#L5) |
| `definition` | [`Palette/Ink.hs:3:1`](../../navigation/testdata/haskell/Palette/Ink.hs#L3) | source | [`Palette/Ink.hs:4:1`](../../navigation/testdata/haskell/Palette/Ink.hs#L4) |
| `references` | [`Palette/Ink.hs:4:1`](../../navigation/testdata/haskell/Palette/Ink.hs#L4) | source | [`Main.hs:7:20`](../../navigation/testdata/haskell/Main.hs#L7)<br>[`Main.hs:12:29`](../../navigation/testdata/haskell/Main.hs#L12)<br>[`Palette/Ink.hs:1:21`](../../navigation/testdata/haskell/Palette/Ink.hs#L1)<br>[`Palette/Ink.hs:3:1`](../../navigation/testdata/haskell/Palette/Ink.hs#L3)<br>[`Palette/Ink.hs:5:1`](../../navigation/testdata/haskell/Palette/Ink.hs#L5) |
| `definition` | [`Main.hs:7:16`](../../navigation/testdata/haskell/Main.hs#L7) | source | [`Main.hs:4:33`](../../navigation/testdata/haskell/Main.hs#L4) |
| `definition` | [`Main.hs:3:21`](../../navigation/testdata/haskell/Main.hs#L3) | source | [`Palette/Ink.hs:9:1`](../../navigation/testdata/haskell/Palette/Ink.hs#L9) |
| `definition` | [`Main.hs:8:22`](../../navigation/testdata/haskell/Main.hs#L8) | source | [`Palette/Ink.hs:9:1`](../../navigation/testdata/haskell/Palette/Ink.hs#L9) |
| `declaration` | [`Main.hs:8:22`](../../navigation/testdata/haskell/Main.hs#L8) | source | [`Palette/Ink.hs:8:1`](../../navigation/testdata/haskell/Palette/Ink.hs#L8) |
| `definition` | [`Main.hs:7:25`](../../navigation/testdata/haskell/Main.hs#L7) | source | [`Main.hs:6:7`](../../navigation/testdata/haskell/Main.hs#L6) |
| `declaration` | [`Main.hs:7:25`](../../navigation/testdata/haskell/Main.hs#L7) | source | [`Main.hs:6:7`](../../navigation/testdata/haskell/Main.hs#L6) |
| `references` | [`Main.hs:6:7`](../../navigation/testdata/haskell/Main.hs#L6) | source | [`Main.hs:7:25`](../../navigation/testdata/haskell/Main.hs#L7)<br>[`Main.hs:9:22`](../../navigation/testdata/haskell/Main.hs#L9) |
| `definition` | [`Main.hs:9:6`](../../navigation/testdata/haskell/Main.hs#L9) | source | [`Main.hs:7:7`](../../navigation/testdata/haskell/Main.hs#L7) |
| `definition` | [`Palette/Ink.hs:5:28`](../../navigation/testdata/haskell/Palette/Ink.hs#L5) | source | [`Palette/Ink.hs:6:9`](../../navigation/testdata/haskell/Palette/Ink.hs#L6) |
| `definition` | [`Main.hs:8:28`](../../navigation/testdata/haskell/Main.hs#L8) | source | [`Main.hs:8:14`](../../navigation/testdata/haskell/Main.hs#L8) |
| `typeDefinition` | [`Main.hs:7:25`](../../navigation/testdata/haskell/Main.hs#L7) | source | ∅ |
| `implementation` | [`Main.hs:7:25`](../../navigation/testdata/haskell/Main.hs#L7) | source | ∅ |
| `definition` | [`Main.hs:7:20`](../../navigation/testdata/haskell/Main.hs#L7) | absent | ∅ |
| `declaration` | [`Main.hs:7:20`](../../navigation/testdata/haskell/Main.hs#L7) | absent | ∅ |
| `implementation` | [`Main.hs:7:20`](../../navigation/testdata/haskell/Main.hs#L7) | absent | ∅ |
| `definition` | [`Main.hs:7:20`](../../navigation/testdata/haskell/Main.hs#L7) | restored | [`Palette/Ink.hs:4:1`](../../navigation/testdata/haskell/Palette/Ink.hs#L4) |

### [source-java](../../navigation/testdata/java/case.json)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | [`src/client/Caller.java:7:23`](../../navigation/testdata/java/src/client/Caller.java#L7) | source | [`src/art/Pen.java:4:9`](../../navigation/testdata/java/src/art/Pen.java#L4) |
| `declaration` | [`src/client/Caller.java:7:23`](../../navigation/testdata/java/src/client/Caller.java#L7) | source | [`src/art/Pen.java:4:9`](../../navigation/testdata/java/src/art/Pen.java#L4) |
| `definition` | [`src/client/Caller.java:7:17`](../../navigation/testdata/java/src/client/Caller.java#L7) | source | [`src/client/Caller.java:6:24`](../../navigation/testdata/java/src/client/Caller.java#L6) |
| `declaration` | [`src/client/Caller.java:7:17`](../../navigation/testdata/java/src/client/Caller.java#L7) | source | [`src/client/Caller.java:6:24`](../../navigation/testdata/java/src/client/Caller.java#L6) |
| `references` | [`src/client/Caller.java:6:24`](../../navigation/testdata/java/src/client/Caller.java#L6) | source | [`src/client/Caller.java:7:17`](../../navigation/testdata/java/src/client/Caller.java#L7)<br>[`src/client/Caller.java:8:20`](../../navigation/testdata/java/src/client/Caller.java#L8) |
| `definition` | [`src/client/Caller.java:8:16`](../../navigation/testdata/java/src/client/Caller.java#L8) | source | [`src/client/Caller.java:7:13`](../../navigation/testdata/java/src/client/Caller.java#L7) |
| `definition` | [`src/client/Caller.java:8:26`](../../navigation/testdata/java/src/client/Caller.java#L8) | source | [`src/art/Pen.java:4:9`](../../navigation/testdata/java/src/art/Pen.java#L4) |
| `typeDefinition` | [`src/client/Caller.java:7:17`](../../navigation/testdata/java/src/client/Caller.java#L7) | source | [`src/art/Pen.java:3:18`](../../navigation/testdata/java/src/art/Pen.java#L3) |
| `implementation` | [`src/client/Caller.java:7:23`](../../navigation/testdata/java/src/client/Caller.java#L7) | source | [`src/art/Blue.java:5:16`](../../navigation/testdata/java/src/art/Blue.java#L5)<br>[`src/art/Red.java:5:16`](../../navigation/testdata/java/src/art/Red.java#L5) |
| `definition` | [`src/client/Caller.java:6:20`](../../navigation/testdata/java/src/client/Caller.java#L6) | source | [`src/art/Pen.java:3:18`](../../navigation/testdata/java/src/art/Pen.java#L3) |
| `implementation` | [`src/client/Caller.java:6:20`](../../navigation/testdata/java/src/client/Caller.java#L6) | source | [`src/art/Blue.java:3:14`](../../navigation/testdata/java/src/art/Blue.java#L3)<br>[`src/art/Red.java:3:14`](../../navigation/testdata/java/src/art/Red.java#L3) |
| `definition` | [`src/client/Caller.java:3:12`](../../navigation/testdata/java/src/client/Caller.java#L3) | source | [`src/art/Pen.java:3:18`](../../navigation/testdata/java/src/art/Pen.java#L3) |
| `definition` | [`src/client/Caller.java:7:23`](../../navigation/testdata/java/src/client/Caller.java#L7) | absent | ∅ |
| `declaration` | [`src/client/Caller.java:7:23`](../../navigation/testdata/java/src/client/Caller.java#L7) | absent | ∅ |
| `implementation` | [`src/client/Caller.java:7:23`](../../navigation/testdata/java/src/client/Caller.java#L7) | absent | ∅ |
| `definition` | [`src/client/Caller.java:7:23`](../../navigation/testdata/java/src/client/Caller.java#L7) | restored | [`src/art/Pen.java:4:9`](../../navigation/testdata/java/src/art/Pen.java#L4) |

### [source-javascript](../../navigation/testdata/javascript/case.json)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | [`caller.js:5:21`](../../navigation/testdata/javascript/caller.js#L5) | source | [`api.js:2:5`](../../navigation/testdata/javascript/api.js#L2) |
| `declaration` | [`caller.js:5:21`](../../navigation/testdata/javascript/caller.js#L5) | source | [`api.js:2:5`](../../navigation/testdata/javascript/api.js#L2) |
| `definition` | [`caller.js:5:15`](../../navigation/testdata/javascript/caller.js#L5) | source | [`caller.js:4:21`](../../navigation/testdata/javascript/caller.js#L4) |
| `declaration` | [`caller.js:5:15`](../../navigation/testdata/javascript/caller.js#L5) | source | [`caller.js:4:21`](../../navigation/testdata/javascript/caller.js#L4) |
| `references` | [`caller.js:4:21`](../../navigation/testdata/javascript/caller.js#L4) | source | [`caller.js:3:18`](../../navigation/testdata/javascript/caller.js#L3)<br>[`caller.js:5:15`](../../navigation/testdata/javascript/caller.js#L5)<br>[`caller.js:6:16`](../../navigation/testdata/javascript/caller.js#L6) |
| `definition` | [`caller.js:6:12`](../../navigation/testdata/javascript/caller.js#L6) | source | [`caller.js:5:11`](../../navigation/testdata/javascript/caller.js#L5) |
| `definition` | [`caller.js:6:22`](../../navigation/testdata/javascript/caller.js#L6) | source | [`api.js:2:5`](../../navigation/testdata/javascript/api.js#L2) |
| `typeDefinition` | [`caller.js:5:15`](../../navigation/testdata/javascript/caller.js#L5) | source | [`api.js:1:14`](../../navigation/testdata/javascript/api.js#L1) |
| `implementation` | [`caller.js:5:21`](../../navigation/testdata/javascript/caller.js#L5) | source | [`api.js:2:5`](../../navigation/testdata/javascript/api.js#L2)<br>[`blue.js:3:5`](../../navigation/testdata/javascript/blue.js#L3)<br>[`red.js:3:5`](../../navigation/testdata/javascript/red.js#L3) |
| `definition` | [`caller.js:3:18`](../../navigation/testdata/javascript/caller.js#L3) | source | [`caller.js:4:21`](../../navigation/testdata/javascript/caller.js#L4) |
| `definition` | [`caller.js:1:10`](../../navigation/testdata/javascript/caller.js#L1) | source | [`api.js:1:14`](../../navigation/testdata/javascript/api.js#L1) |
| `definition` | [`caller.js:3:13`](../../navigation/testdata/javascript/caller.js#L3) | source | [`api.js:1:14`](../../navigation/testdata/javascript/api.js#L1) |
| `references` | [`api.js:2:5`](../../navigation/testdata/javascript/api.js#L2) | source | [`blue.js:3:5`](../../navigation/testdata/javascript/blue.js#L3)<br>[`caller.js:5:21`](../../navigation/testdata/javascript/caller.js#L5)<br>[`caller.js:6:22`](../../navigation/testdata/javascript/caller.js#L6)<br>[`red.js:3:5`](../../navigation/testdata/javascript/red.js#L3) |
| `definition` | [`caller.js:5:21`](../../navigation/testdata/javascript/caller.js#L5) | absent | ∅ |
| `declaration` | [`caller.js:5:21`](../../navigation/testdata/javascript/caller.js#L5) | absent | ∅ |
| `implementation` | [`caller.js:5:21`](../../navigation/testdata/javascript/caller.js#L5) | absent | ∅ |
| `definition` | [`caller.js:5:21`](../../navigation/testdata/javascript/caller.js#L5) | restored | [`api.js:2:5`](../../navigation/testdata/javascript/api.js#L2) |

### [source-julia](../../navigation/testdata/julia/case.json)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | [`caller.jl:4:17`](../../navigation/testdata/julia/caller.jl#L4) | source | [`lib/ink.jl:3:10`](../../navigation/testdata/julia/lib/ink.jl#L3) |
| `declaration` | [`caller.jl:4:17`](../../navigation/testdata/julia/caller.jl#L4) | source | [`lib/ink.jl:3:10`](../../navigation/testdata/julia/lib/ink.jl#L3) |
| `implementation` | [`caller.jl:4:17`](../../navigation/testdata/julia/caller.jl#L4) | source | [`lib/ink.jl:3:10`](../../navigation/testdata/julia/lib/ink.jl#L3) |
| `references` | [`lib/ink.jl:3:10`](../../navigation/testdata/julia/lib/ink.jl#L3) | source | [`caller.jl:4:17`](../../navigation/testdata/julia/caller.jl#L4)<br>[`caller.jl:5:24`](../../navigation/testdata/julia/caller.jl#L5) |
| `definition` | [`caller.jl:5:24`](../../navigation/testdata/julia/caller.jl#L5) | source | [`lib/ink.jl:3:10`](../../navigation/testdata/julia/lib/ink.jl#L3) |
| `definition` | [`caller.jl:4:13`](../../navigation/testdata/julia/caller.jl#L4) | source | [`lib/ink.jl:1:8`](../../navigation/testdata/julia/lib/ink.jl#L1) |
| `references` | [`lib/ink.jl:1:8`](../../navigation/testdata/julia/lib/ink.jl#L1) | source | [`caller.jl:4:13`](../../navigation/testdata/julia/caller.jl#L4)<br>[`caller.jl:5:20`](../../navigation/testdata/julia/caller.jl#L5) |
| `definition` | [`caller.jl:4:22`](../../navigation/testdata/julia/caller.jl#L4) | source | [`caller.jl:3:16`](../../navigation/testdata/julia/caller.jl#L3) |
| `declaration` | [`caller.jl:4:22`](../../navigation/testdata/julia/caller.jl#L4) | source | [`caller.jl:3:16`](../../navigation/testdata/julia/caller.jl#L3) |
| `references` | [`caller.jl:3:16`](../../navigation/testdata/julia/caller.jl#L3) | source | [`caller.jl:4:22`](../../navigation/testdata/julia/caller.jl#L4)<br>[`caller.jl:5:29`](../../navigation/testdata/julia/caller.jl#L5) |
| `definition` | [`caller.jl:5:12`](../../navigation/testdata/julia/caller.jl#L5) | source | [`caller.jl:4:5`](../../navigation/testdata/julia/caller.jl#L4) |
| `definition` | [`caller.jl:8:30`](../../navigation/testdata/julia/caller.jl#L8) | source | [`caller.jl:8:9`](../../navigation/testdata/julia/caller.jl#L8) |
| `definition` | [`caller.jl:9:11`](../../navigation/testdata/julia/caller.jl#L9) | source | [`caller.jl:8:22`](../../navigation/testdata/julia/caller.jl#L8) |
| `typeDefinition` | [`caller.jl:4:22`](../../navigation/testdata/julia/caller.jl#L4) | source | ∅ |
| `implementation` | [`caller.jl:4:22`](../../navigation/testdata/julia/caller.jl#L4) | source | ∅ |
| `definition` | [`caller.jl:4:17`](../../navigation/testdata/julia/caller.jl#L4) | absent | ∅ |
| `declaration` | [`caller.jl:4:17`](../../navigation/testdata/julia/caller.jl#L4) | absent | ∅ |
| `implementation` | [`caller.jl:4:17`](../../navigation/testdata/julia/caller.jl#L4) | absent | ∅ |
| `definition` | [`caller.jl:4:17`](../../navigation/testdata/julia/caller.jl#L4) | restored | [`lib/ink.jl:3:10`](../../navigation/testdata/julia/lib/ink.jl#L3) |

### [source-kotlin](../../navigation/testdata/kotlin/case.json)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | [`src/client/Caller.kt:6:19`](../../navigation/testdata/kotlin/src/client/Caller.kt#L6) | source | [`src/art/Pen.kt:4:9`](../../navigation/testdata/kotlin/src/art/Pen.kt#L4) |
| `declaration` | [`src/client/Caller.kt:6:19`](../../navigation/testdata/kotlin/src/client/Caller.kt#L6) | source | [`src/art/Pen.kt:4:9`](../../navigation/testdata/kotlin/src/art/Pen.kt#L4) |
| `definition` | [`src/client/Caller.kt:6:13`](../../navigation/testdata/kotlin/src/client/Caller.kt#L6) | source | [`src/client/Caller.kt:5:11`](../../navigation/testdata/kotlin/src/client/Caller.kt#L5) |
| `declaration` | [`src/client/Caller.kt:6:13`](../../navigation/testdata/kotlin/src/client/Caller.kt#L6) | source | [`src/client/Caller.kt:5:11`](../../navigation/testdata/kotlin/src/client/Caller.kt#L5) |
| `references` | [`src/client/Caller.kt:5:11`](../../navigation/testdata/kotlin/src/client/Caller.kt#L5) | source | [`src/client/Caller.kt:6:13`](../../navigation/testdata/kotlin/src/client/Caller.kt#L6)<br>[`src/client/Caller.kt:7:16`](../../navigation/testdata/kotlin/src/client/Caller.kt#L7) |
| `definition` | [`src/client/Caller.kt:7:12`](../../navigation/testdata/kotlin/src/client/Caller.kt#L7) | source | [`src/client/Caller.kt:6:9`](../../navigation/testdata/kotlin/src/client/Caller.kt#L6) |
| `definition` | [`src/client/Caller.kt:7:22`](../../navigation/testdata/kotlin/src/client/Caller.kt#L7) | source | [`src/art/Pen.kt:4:9`](../../navigation/testdata/kotlin/src/art/Pen.kt#L4) |
| `typeDefinition` | [`src/client/Caller.kt:6:13`](../../navigation/testdata/kotlin/src/client/Caller.kt#L6) | source | [`src/art/Pen.kt:3:11`](../../navigation/testdata/kotlin/src/art/Pen.kt#L3) |
| `implementation` | [`src/client/Caller.kt:6:19`](../../navigation/testdata/kotlin/src/client/Caller.kt#L6) | source | [`src/art/Blue.kt:4:18`](../../navigation/testdata/kotlin/src/art/Blue.kt#L4)<br>[`src/art/Red.kt:4:18`](../../navigation/testdata/kotlin/src/art/Red.kt#L4) |
| `definition` | [`src/client/Caller.kt:5:18`](../../navigation/testdata/kotlin/src/client/Caller.kt#L5) | source | [`src/art/Pen.kt:3:11`](../../navigation/testdata/kotlin/src/art/Pen.kt#L3) |
| `implementation` | [`src/client/Caller.kt:5:18`](../../navigation/testdata/kotlin/src/client/Caller.kt#L5) | source | [`src/art/Blue.kt:3:7`](../../navigation/testdata/kotlin/src/art/Blue.kt#L3)<br>[`src/art/Red.kt:3:7`](../../navigation/testdata/kotlin/src/art/Red.kt#L3) |
| `definition` | [`src/client/Caller.kt:3:12`](../../navigation/testdata/kotlin/src/client/Caller.kt#L3) | source | [`src/art/Pen.kt:3:11`](../../navigation/testdata/kotlin/src/art/Pen.kt#L3) |
| `definition` | [`src/client/Caller.kt:6:19`](../../navigation/testdata/kotlin/src/client/Caller.kt#L6) | absent | ∅ |
| `declaration` | [`src/client/Caller.kt:6:19`](../../navigation/testdata/kotlin/src/client/Caller.kt#L6) | absent | ∅ |
| `implementation` | [`src/client/Caller.kt:6:19`](../../navigation/testdata/kotlin/src/client/Caller.kt#L6) | absent | ∅ |
| `definition` | [`src/client/Caller.kt:6:19`](../../navigation/testdata/kotlin/src/client/Caller.kt#L6) | restored | [`src/art/Pen.kt:4:9`](../../navigation/testdata/kotlin/src/art/Pen.kt#L4) |

### [source-kts](../../navigation/testdata/kts/case.json)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | [`build.gradle.kts:7:19`](../../navigation/testdata/kts/build.gradle.kts#L7) | source | [`buildSrc/src/main/kotlin/art/Pen.kt:4:9`](../../navigation/testdata/kts/buildSrc/src/main/kotlin/art/Pen.kt#L4) |
| `declaration` | [`build.gradle.kts:7:19`](../../navigation/testdata/kts/build.gradle.kts#L7) | source | [`buildSrc/src/main/kotlin/art/Pen.kt:4:9`](../../navigation/testdata/kts/buildSrc/src/main/kotlin/art/Pen.kt#L4) |
| `definition` | [`build.gradle.kts:7:13`](../../navigation/testdata/kts/build.gradle.kts#L7) | source | [`build.gradle.kts:6:11`](../../navigation/testdata/kts/build.gradle.kts#L6) |
| `declaration` | [`build.gradle.kts:7:13`](../../navigation/testdata/kts/build.gradle.kts#L7) | source | [`build.gradle.kts:6:11`](../../navigation/testdata/kts/build.gradle.kts#L6) |
| `references` | [`build.gradle.kts:6:11`](../../navigation/testdata/kts/build.gradle.kts#L6) | source | [`build.gradle.kts:7:13`](../../navigation/testdata/kts/build.gradle.kts#L7)<br>[`build.gradle.kts:8:16`](../../navigation/testdata/kts/build.gradle.kts#L8) |
| `definition` | [`build.gradle.kts:8:12`](../../navigation/testdata/kts/build.gradle.kts#L8) | source | [`build.gradle.kts:7:9`](../../navigation/testdata/kts/build.gradle.kts#L7) |
| `definition` | [`build.gradle.kts:8:22`](../../navigation/testdata/kts/build.gradle.kts#L8) | source | [`buildSrc/src/main/kotlin/art/Pen.kt:4:9`](../../navigation/testdata/kts/buildSrc/src/main/kotlin/art/Pen.kt#L4) |
| `typeDefinition` | [`build.gradle.kts:7:13`](../../navigation/testdata/kts/build.gradle.kts#L7) | source | [`buildSrc/src/main/kotlin/art/Pen.kt:3:11`](../../navigation/testdata/kts/buildSrc/src/main/kotlin/art/Pen.kt#L3) |
| `implementation` | [`build.gradle.kts:7:19`](../../navigation/testdata/kts/build.gradle.kts#L7) | source | [`buildSrc/src/main/kotlin/art/Blue.kt:4:18`](../../navigation/testdata/kts/buildSrc/src/main/kotlin/art/Blue.kt#L4)<br>[`buildSrc/src/main/kotlin/art/Red.kt:4:18`](../../navigation/testdata/kts/buildSrc/src/main/kotlin/art/Red.kt#L4) |
| `definition` | [`build.gradle.kts:6:18`](../../navigation/testdata/kts/build.gradle.kts#L6) | source | [`buildSrc/src/main/kotlin/art/Pen.kt:3:11`](../../navigation/testdata/kts/buildSrc/src/main/kotlin/art/Pen.kt#L3) |
| `implementation` | [`build.gradle.kts:6:18`](../../navigation/testdata/kts/build.gradle.kts#L6) | source | [`buildSrc/src/main/kotlin/art/Blue.kt:3:7`](../../navigation/testdata/kts/buildSrc/src/main/kotlin/art/Blue.kt#L3)<br>[`buildSrc/src/main/kotlin/art/Red.kt:3:7`](../../navigation/testdata/kts/buildSrc/src/main/kotlin/art/Red.kt#L3) |
| `definition` | [`build.gradle.kts:1:12`](../../navigation/testdata/kts/build.gradle.kts#L1) | source | [`buildSrc/src/main/kotlin/art/Pen.kt:3:11`](../../navigation/testdata/kts/buildSrc/src/main/kotlin/art/Pen.kt#L3) |
| `definition` | [`build.gradle.kts:2:12`](../../navigation/testdata/kts/build.gradle.kts#L2) | source | [`buildSrc/src/main/kotlin/art/Red.kt:3:7`](../../navigation/testdata/kts/buildSrc/src/main/kotlin/art/Red.kt#L3) |
| `definition` | [`build.gradle.kts:13:28`](../../navigation/testdata/kts/build.gradle.kts#L13) | source | [`buildSrc/src/main/kotlin/art/Red.kt:3:7`](../../navigation/testdata/kts/buildSrc/src/main/kotlin/art/Red.kt#L3) |
| `definition` | [`build.gradle.kts:13:22`](../../navigation/testdata/kts/build.gradle.kts#L13) | source | [`build.gradle.kts:6:5`](../../navigation/testdata/kts/build.gradle.kts#L6) |
| `definition` | [`build.gradle.kts:7:19`](../../navigation/testdata/kts/build.gradle.kts#L7) | absent | ∅ |
| `declaration` | [`build.gradle.kts:7:19`](../../navigation/testdata/kts/build.gradle.kts#L7) | absent | ∅ |
| `implementation` | [`build.gradle.kts:7:19`](../../navigation/testdata/kts/build.gradle.kts#L7) | absent | ∅ |
| `definition` | [`build.gradle.kts:7:19`](../../navigation/testdata/kts/build.gradle.kts#L7) | restored | [`buildSrc/src/main/kotlin/art/Pen.kt:4:9`](../../navigation/testdata/kts/buildSrc/src/main/kotlin/art/Pen.kt#L4) |

### [source-lua](../../navigation/testdata/lua/case.json)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | [`main.lua:2:17`](../../navigation/testdata/lua/main.lua#L2) | source | [`lib/pen.lua:4:14`](../../navigation/testdata/lua/lib/pen.lua#L4) |
| `declaration` | [`main.lua:2:17`](../../navigation/testdata/lua/main.lua#L2) | source | [`lib/pen.lua:4:14`](../../navigation/testdata/lua/lib/pen.lua#L4) |
| `definition` | [`main.lua:2:11`](../../navigation/testdata/lua/main.lua#L2) | source | [`main.lua:1:7`](../../navigation/testdata/lua/main.lua#L1) |
| `declaration` | [`main.lua:2:11`](../../navigation/testdata/lua/main.lua#L2) | source | [`main.lua:1:7`](../../navigation/testdata/lua/main.lua#L1) |
| `references` | [`main.lua:1:7`](../../navigation/testdata/lua/main.lua#L1) | source | [`main.lua:2:11`](../../navigation/testdata/lua/main.lua#L2)<br>[`main.lua:3:12`](../../navigation/testdata/lua/main.lua#L3) |
| `definition` | [`main.lua:3:8`](../../navigation/testdata/lua/main.lua#L3) | source | [`main.lua:2:7`](../../navigation/testdata/lua/main.lua#L2) |
| `definition` | [`main.lua:3:18`](../../navigation/testdata/lua/main.lua#L3) | source | [`lib/pen.lua:4:14`](../../navigation/testdata/lua/lib/pen.lua#L4) |
| `typeDefinition` | [`main.lua:2:11`](../../navigation/testdata/lua/main.lua#L2) | source | [`lib/pen.lua:1:7`](../../navigation/testdata/lua/lib/pen.lua#L1) |
| `implementation` | [`main.lua:2:17`](../../navigation/testdata/lua/main.lua#L2) | source | [`lib/blue.lua:5:15`](../../navigation/testdata/lua/lib/blue.lua#L5)<br>[`lib/red.lua:5:14`](../../navigation/testdata/lua/lib/red.lua#L5) |
| `definition` | [`main.lua:2:17`](../../navigation/testdata/lua/main.lua#L2) | absent | ∅ |
| `declaration` | [`main.lua:2:17`](../../navigation/testdata/lua/main.lua#L2) | absent | ∅ |
| `implementation` | [`main.lua:2:17`](../../navigation/testdata/lua/main.lua#L2) | absent | ∅ |
| `definition` | [`main.lua:2:17`](../../navigation/testdata/lua/main.lua#L2) | restored | [`lib/pen.lua:4:14`](../../navigation/testdata/lua/lib/pen.lua#L4) |

### [source-maven-property](../../navigation/testdata/maven-property/case.json)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | [`pom.xml:7:11`](../../navigation/testdata/maven-property/pom.xml#L7) | source | [`pom.xml:6:16`](../../navigation/testdata/maven-property/pom.xml#L6) |
| `declaration` | [`pom.xml:7:11`](../../navigation/testdata/maven-property/pom.xml#L7) | source | [`pom.xml:6:16`](../../navigation/testdata/maven-property/pom.xml#L6) |
| `definition` | [`pom.xml:8:18`](../../navigation/testdata/maven-property/pom.xml#L8) | source | ∅ |
| `declaration` | [`pom.xml:8:18`](../../navigation/testdata/maven-property/pom.xml#L8) | source | ∅ |
| `definition` | [`pom.xml:7:11`](../../navigation/testdata/maven-property/pom.xml#L7) | absent | ∅ |
| `declaration` | [`pom.xml:7:11`](../../navigation/testdata/maven-property/pom.xml#L7) | absent | ∅ |
| `definition` | [`pom.xml:7:11`](../../navigation/testdata/maven-property/pom.xml#L7) | restored | [`pom.xml:6:16`](../../navigation/testdata/maven-property/pom.xml#L6) |
| `declaration` | [`pom.xml:7:11`](../../navigation/testdata/maven-property/pom.xml#L7) | restored | [`pom.xml:6:16`](../../navigation/testdata/maven-property/pom.xml#L6) |

### [source-perl](../../navigation/testdata/perl/case.json)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | [`caller.pl:5:29`](../../navigation/testdata/perl/caller.pl#L5) | source | [`lib/Ink/Pen.pm:7:5`](../../navigation/testdata/perl/lib/Ink/Pen.pm#L7) |
| `declaration` | [`caller.pl:5:29`](../../navigation/testdata/perl/caller.pl#L5) | source | [`lib/Ink/Pen.pm:7:5`](../../navigation/testdata/perl/lib/Ink/Pen.pm#L7) |
| `implementation` | [`caller.pl:5:29`](../../navigation/testdata/perl/caller.pl#L5) | source | [`lib/Ink/Pen.pm:7:5`](../../navigation/testdata/perl/lib/Ink/Pen.pm#L7) |
| `references` | [`lib/Ink/Pen.pm:7:5`](../../navigation/testdata/perl/lib/Ink/Pen.pm#L7) | source | [`caller.pl:5:29`](../../navigation/testdata/perl/caller.pl#L5)<br>[`caller.pl:18:15`](../../navigation/testdata/perl/caller.pl#L18)<br>[`lib/Ink/Pen.pm:14:12`](../../navigation/testdata/perl/lib/Ink/Pen.pm#L14) |
| `definition` | [`caller.pl:2:5`](../../navigation/testdata/perl/caller.pl#L2) | source | [`lib/Ink/Pen.pm:1:9`](../../navigation/testdata/perl/lib/Ink/Pen.pm#L1) |
| `definition` | [`caller.pl:5:19`](../../navigation/testdata/perl/caller.pl#L5) | source | [`lib/Ink/Pen.pm:1:9`](../../navigation/testdata/perl/lib/Ink/Pen.pm#L1) |
| `definition` | [`caller.pl:8:27`](../../navigation/testdata/perl/caller.pl#L8) | source | [`lib/Ink/Pen.pm:12:5`](../../navigation/testdata/perl/lib/Ink/Pen.pm#L12) |
| `definition` | [`caller.pl:2:17`](../../navigation/testdata/perl/caller.pl#L2) | source | [`lib/Ink/Pen.pm:12:5`](../../navigation/testdata/perl/lib/Ink/Pen.pm#L12) |
| `references` | [`lib/Ink/Pen.pm:12:5`](../../navigation/testdata/perl/lib/Ink/Pen.pm#L12) | source | [`caller.pl:2:17`](../../navigation/testdata/perl/caller.pl#L2)<br>[`caller.pl:8:27`](../../navigation/testdata/perl/caller.pl#L8)<br>[`lib/Ink/Pen.pm:5:21`](../../navigation/testdata/perl/lib/Ink/Pen.pm#L5) |
| `definition` | [`lib/Ink/Pen.pm:8:20`](../../navigation/testdata/perl/lib/Ink/Pen.pm#L8) | source | [`lib/Ink/Pen.pm:7:11`](../../navigation/testdata/perl/lib/Ink/Pen.pm#L7) |
| `definition` | [`lib/Ink/Pen.pm:14:17`](../../navigation/testdata/perl/lib/Ink/Pen.pm#L14) | source | [`lib/Ink/Pen.pm:13:9`](../../navigation/testdata/perl/lib/Ink/Pen.pm#L13) |
| `definition` | [`caller.pl:5:34`](../../navigation/testdata/perl/caller.pl#L5) | source | [`caller.pl:4:12`](../../navigation/testdata/perl/caller.pl#L4) |
| `declaration` | [`caller.pl:5:34`](../../navigation/testdata/perl/caller.pl#L5) | source | [`caller.pl:4:12`](../../navigation/testdata/perl/caller.pl#L4) |
| `references` | [`caller.pl:4:12`](../../navigation/testdata/perl/caller.pl#L4) | source | [`caller.pl:5:34`](../../navigation/testdata/perl/caller.pl#L5)<br>[`caller.pl:7:24`](../../navigation/testdata/perl/caller.pl#L7)<br>[`caller.pl:10:24`](../../navigation/testdata/perl/caller.pl#L10) |
| `definition` | [`caller.pl:7:24`](../../navigation/testdata/perl/caller.pl#L7) | source | [`caller.pl:4:12`](../../navigation/testdata/perl/caller.pl#L4) |
| `definition` | [`caller.pl:8:33`](../../navigation/testdata/perl/caller.pl#L8) | source | [`caller.pl:7:12`](../../navigation/testdata/perl/caller.pl#L7) |
| `definition` | [`caller.pl:10:13`](../../navigation/testdata/perl/caller.pl#L10) | source | [`caller.pl:5:8`](../../navigation/testdata/perl/caller.pl#L5) |
| `references` | [`caller.pl:5:8`](../../navigation/testdata/perl/caller.pl#L5) | source | [`caller.pl:8:9`](../../navigation/testdata/perl/caller.pl#L8)<br>[`caller.pl:10:13`](../../navigation/testdata/perl/caller.pl#L10) |
| `definition` | [`caller.pl:17:5`](../../navigation/testdata/perl/caller.pl#L17) | source | [`caller.pl:4:5`](../../navigation/testdata/perl/caller.pl#L4) |
| `definition` | [`caller.pl:14:19`](../../navigation/testdata/perl/caller.pl#L14) | source | ∅ |
| `implementation` | [`caller.pl:14:19`](../../navigation/testdata/perl/caller.pl#L14) | source | ∅ |
| `typeDefinition` | [`caller.pl:5:34`](../../navigation/testdata/perl/caller.pl#L5) | source | ∅ |
| `implementation` | [`caller.pl:5:34`](../../navigation/testdata/perl/caller.pl#L5) | source | ∅ |
| `definition` | [`caller.pl:5:29`](../../navigation/testdata/perl/caller.pl#L5) | absent | ∅ |
| `declaration` | [`caller.pl:5:29`](../../navigation/testdata/perl/caller.pl#L5) | absent | ∅ |
| `implementation` | [`caller.pl:5:29`](../../navigation/testdata/perl/caller.pl#L5) | absent | ∅ |
| `definition` | [`caller.pl:5:29`](../../navigation/testdata/perl/caller.pl#L5) | restored | [`lib/Ink/Pen.pm:7:5`](../../navigation/testdata/perl/lib/Ink/Pen.pm#L7) |

### [source-php](../../navigation/testdata/php/case.json)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | [`client.php:7:18`](../../navigation/testdata/php/client.php#L7) | source | [`src/Pen.php:5:21`](../../navigation/testdata/php/src/Pen.php#L5) |
| `declaration` | [`client.php:7:18`](../../navigation/testdata/php/client.php#L7) | source | [`src/Pen.php:5:21`](../../navigation/testdata/php/src/Pen.php#L5) |
| `definition` | [`client.php:7:10`](../../navigation/testdata/php/client.php#L7) | source | [`client.php:6:20`](../../navigation/testdata/php/client.php#L6) |
| `declaration` | [`client.php:7:10`](../../navigation/testdata/php/client.php#L7) | source | [`client.php:6:20`](../../navigation/testdata/php/client.php#L6) |
| `references` | [`client.php:6:20`](../../navigation/testdata/php/client.php#L6) | source | [`client.php:7:10`](../../navigation/testdata/php/client.php#L7)<br>[`client.php:8:17`](../../navigation/testdata/php/client.php#L8) |
| `definition` | [`client.php:8:12`](../../navigation/testdata/php/client.php#L8) | source | [`client.php:7:5`](../../navigation/testdata/php/client.php#L7) |
| `definition` | [`client.php:8:25`](../../navigation/testdata/php/client.php#L8) | source | [`src/Pen.php:5:21`](../../navigation/testdata/php/src/Pen.php#L5) |
| `typeDefinition` | [`client.php:7:10`](../../navigation/testdata/php/client.php#L7) | source | [`src/Pen.php:4:11`](../../navigation/testdata/php/src/Pen.php#L4) |
| `implementation` | [`client.php:7:18`](../../navigation/testdata/php/client.php#L7) | source | [`src/Blue.php:5:21`](../../navigation/testdata/php/src/Blue.php#L5)<br>[`src/Red.php:5:21`](../../navigation/testdata/php/src/Red.php#L5) |
| `definition` | [`client.php:6:16`](../../navigation/testdata/php/client.php#L6) | source | [`src/Pen.php:4:11`](../../navigation/testdata/php/src/Pen.php#L4) |
| `implementation` | [`client.php:6:16`](../../navigation/testdata/php/client.php#L6) | source | [`src/Blue.php:4:7`](../../navigation/testdata/php/src/Blue.php#L4)<br>[`src/Red.php:4:7`](../../navigation/testdata/php/src/Red.php#L4) |
| `definition` | [`client.php:4:9`](../../navigation/testdata/php/client.php#L4) | source | [`src/Pen.php:4:11`](../../navigation/testdata/php/src/Pen.php#L4) |
| `definition` | [`client.php:7:18`](../../navigation/testdata/php/client.php#L7) | absent | ∅ |
| `declaration` | [`client.php:7:18`](../../navigation/testdata/php/client.php#L7) | absent | ∅ |
| `implementation` | [`client.php:7:18`](../../navigation/testdata/php/client.php#L7) | absent | ∅ |
| `definition` | [`client.php:7:18`](../../navigation/testdata/php/client.php#L7) | restored | [`src/Pen.php:5:21`](../../navigation/testdata/php/src/Pen.php#L5) |

### [source-powershell](../../navigation/testdata/powershell/case.json)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | [`caller.ps1:5:15`](../../navigation/testdata/powershell/caller.ps1#L5) | source | [`lib/ink.ps1:1:10`](../../navigation/testdata/powershell/lib/ink.ps1#L1) |
| `declaration` | [`caller.ps1:5:15`](../../navigation/testdata/powershell/caller.ps1#L5) | source | [`lib/ink.ps1:1:10`](../../navigation/testdata/powershell/lib/ink.ps1#L1) |
| `implementation` | [`caller.ps1:5:15`](../../navigation/testdata/powershell/caller.ps1#L5) | source | [`lib/ink.ps1:1:10`](../../navigation/testdata/powershell/lib/ink.ps1#L1) |
| `definition` | [`caller.ps1:10:1`](../../navigation/testdata/powershell/caller.ps1#L10) | source | [`lib/ink.ps1:1:10`](../../navigation/testdata/powershell/lib/ink.ps1#L1) |
| `references` | [`lib/ink.ps1:1:10`](../../navigation/testdata/powershell/lib/ink.ps1#L1) | source | [`caller.ps1:5:15`](../../navigation/testdata/powershell/caller.ps1#L5)<br>[`caller.ps1:10:1`](../../navigation/testdata/powershell/caller.ps1#L10) |
| `definition` | [`lib/ink.ps1:3:9`](../../navigation/testdata/powershell/lib/ink.ps1#L3) | source | [`lib/ink.ps1:2:19`](../../navigation/testdata/powershell/lib/ink.ps1#L2) |
| `definition` | [`caller.ps1:5:26`](../../navigation/testdata/powershell/caller.ps1#L5) | source | [`caller.ps1:4:31`](../../navigation/testdata/powershell/caller.ps1#L4) |
| `declaration` | [`caller.ps1:5:26`](../../navigation/testdata/powershell/caller.ps1#L5) | source | [`caller.ps1:4:31`](../../navigation/testdata/powershell/caller.ps1#L4) |
| `references` | [`caller.ps1:4:31`](../../navigation/testdata/powershell/caller.ps1#L4) | source | [`caller.ps1:5:26`](../../navigation/testdata/powershell/caller.ps1#L5)<br>[`caller.ps1:6:16`](../../navigation/testdata/powershell/caller.ps1#L6) |
| `definition` | [`caller.ps1:6:6`](../../navigation/testdata/powershell/caller.ps1#L6) | source | [`caller.ps1:5:5`](../../navigation/testdata/powershell/caller.ps1#L5) |
| `definition` | [`caller.ps1:9:1`](../../navigation/testdata/powershell/caller.ps1#L9) | source | [`caller.ps1:4:10`](../../navigation/testdata/powershell/caller.ps1#L4) |
| `definition` | [`caller.ps1:9:14`](../../navigation/testdata/powershell/caller.ps1#L9) | source | [`caller.ps1:3:1`](../../navigation/testdata/powershell/caller.ps1#L3) |
| `references` | [`caller.ps1:3:1`](../../navigation/testdata/powershell/caller.ps1#L3) | source | [`caller.ps1:9:14`](../../navigation/testdata/powershell/caller.ps1#L9) |
| `definition` | [`caller.ps1:10:13`](../../navigation/testdata/powershell/caller.ps1#L10) | source | ∅ |
| `definition` | [`noise.ps1:9:1`](../../navigation/testdata/powershell/noise.ps1#L9) | source | [`noise.ps1:1:10`](../../navigation/testdata/powershell/noise.ps1#L1) |
| `typeDefinition` | [`caller.ps1:5:26`](../../navigation/testdata/powershell/caller.ps1#L5) | source | ∅ |
| `implementation` | [`caller.ps1:5:26`](../../navigation/testdata/powershell/caller.ps1#L5) | source | ∅ |
| `definition` | [`caller.ps1:5:15`](../../navigation/testdata/powershell/caller.ps1#L5) | absent | ∅ |
| `declaration` | [`caller.ps1:5:15`](../../navigation/testdata/powershell/caller.ps1#L5) | absent | ∅ |
| `implementation` | [`caller.ps1:5:15`](../../navigation/testdata/powershell/caller.ps1#L5) | absent | ∅ |
| `definition` | [`caller.ps1:5:15`](../../navigation/testdata/powershell/caller.ps1#L5) | restored | [`lib/ink.ps1:1:10`](../../navigation/testdata/powershell/lib/ink.ps1#L1) |

### [source-python](../../navigation/testdata/python/case.json)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | [`caller.py:5:15`](../../navigation/testdata/python/caller.py#L5) | source | [`api.py:6:9`](../../navigation/testdata/python/api.py#L6) |
| `declaration` | [`caller.py:5:15`](../../navigation/testdata/python/caller.py#L5) | source | [`api.py:6:9`](../../navigation/testdata/python/api.py#L6) |
| `definition` | [`caller.py:5:9`](../../navigation/testdata/python/caller.py#L5) | source | [`caller.py:4:9`](../../navigation/testdata/python/caller.py#L4) |
| `declaration` | [`caller.py:5:9`](../../navigation/testdata/python/caller.py#L5) | source | [`caller.py:4:9`](../../navigation/testdata/python/caller.py#L4) |
| `references` | [`caller.py:4:9`](../../navigation/testdata/python/caller.py#L4) | source | [`caller.py:5:9`](../../navigation/testdata/python/caller.py#L5)<br>[`caller.py:6:16`](../../navigation/testdata/python/caller.py#L6) |
| `definition` | [`caller.py:6:12`](../../navigation/testdata/python/caller.py#L6) | source | [`caller.py:5:5`](../../navigation/testdata/python/caller.py#L5) |
| `definition` | [`caller.py:6:22`](../../navigation/testdata/python/caller.py#L6) | source | [`api.py:6:9`](../../navigation/testdata/python/api.py#L6) |
| `typeDefinition` | [`caller.py:5:9`](../../navigation/testdata/python/caller.py#L5) | source | [`api.py:4:7`](../../navigation/testdata/python/api.py#L4) |
| `implementation` | [`caller.py:5:15`](../../navigation/testdata/python/caller.py#L5) | source | [`blue.py:5:9`](../../navigation/testdata/python/blue.py#L5)<br>[`red.py:5:9`](../../navigation/testdata/python/red.py#L5) |
| `definition` | [`caller.py:4:16`](../../navigation/testdata/python/caller.py#L4) | source | [`api.py:4:7`](../../navigation/testdata/python/api.py#L4) |
| `implementation` | [`caller.py:4:16`](../../navigation/testdata/python/caller.py#L4) | source | [`blue.py:4:7`](../../navigation/testdata/python/blue.py#L4)<br>[`red.py:4:7`](../../navigation/testdata/python/red.py#L4) |
| `definition` | [`caller.py:1:17`](../../navigation/testdata/python/caller.py#L1) | source | [`api.py:4:7`](../../navigation/testdata/python/api.py#L4) |
| `definition` | [`caller.py:5:15`](../../navigation/testdata/python/caller.py#L5) | absent | ∅ |
| `declaration` | [`caller.py:5:15`](../../navigation/testdata/python/caller.py#L5) | absent | ∅ |
| `implementation` | [`caller.py:5:15`](../../navigation/testdata/python/caller.py#L5) | absent | ∅ |
| `definition` | [`caller.py:5:15`](../../navigation/testdata/python/caller.py#L5) | restored | [`api.py:6:9`](../../navigation/testdata/python/api.py#L6) |

### [source-r](../../navigation/testdata/r/case.json)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | [`caller.R:4:12`](../../navigation/testdata/r/caller.R#L4) | source | [`R/scale.R:2:1`](../../navigation/testdata/r/R/scale.R#L2) |
| `declaration` | [`caller.R:4:12`](../../navigation/testdata/r/caller.R#L4) | source | [`R/scale.R:2:1`](../../navigation/testdata/r/R/scale.R#L2) |
| `implementation` | [`caller.R:4:12`](../../navigation/testdata/r/caller.R#L4) | source | [`R/scale.R:2:1`](../../navigation/testdata/r/R/scale.R#L2) |
| `references` | [`R/scale.R:2:1`](../../navigation/testdata/r/R/scale.R#L2) | source | [`caller.R:4:12`](../../navigation/testdata/r/caller.R#L4)<br>[`caller.R:5:11`](../../navigation/testdata/r/caller.R#L5) |
| `definition` | [`caller.R:4:19`](../../navigation/testdata/r/caller.R#L4) | source | [`caller.R:3:21`](../../navigation/testdata/r/caller.R#L3) |
| `declaration` | [`caller.R:4:19`](../../navigation/testdata/r/caller.R#L4) | source | [`caller.R:3:21`](../../navigation/testdata/r/caller.R#L3) |
| `references` | [`caller.R:3:21`](../../navigation/testdata/r/caller.R#L3) | source | [`caller.R:4:19`](../../navigation/testdata/r/caller.R#L4)<br>[`caller.R:5:18`](../../navigation/testdata/r/caller.R#L5) |
| `definition` | [`caller.R:5:3`](../../navigation/testdata/r/caller.R#L5) | source | [`caller.R:4:3`](../../navigation/testdata/r/caller.R#L4) |
| `definition` | [`caller.R:5:11`](../../navigation/testdata/r/caller.R#L5) | source | [`R/scale.R:2:1`](../../navigation/testdata/r/R/scale.R#L2) |
| `definition` | [`caller.R:5:26`](../../navigation/testdata/r/caller.R#L5) | source | [`R/scale.R:1:1`](../../navigation/testdata/r/R/scale.R#L1) |
| `references` | [`R/scale.R:1:1`](../../navigation/testdata/r/R/scale.R#L1) | source | [`R/scale.R:2:34`](../../navigation/testdata/r/R/scale.R#L2)<br>[`caller.R:5:26`](../../navigation/testdata/r/caller.R#L5) |
| `definition` | [`caller.R:8:38`](../../navigation/testdata/r/caller.R#L8) | source | [`caller.R:8:23`](../../navigation/testdata/r/caller.R#L8) |
| `definition` | [`caller.R:9:36`](../../navigation/testdata/r/caller.R#L9) | source | ∅ |
| `typeDefinition` | [`caller.R:4:19`](../../navigation/testdata/r/caller.R#L4) | source | ∅ |
| `implementation` | [`caller.R:4:19`](../../navigation/testdata/r/caller.R#L4) | source | ∅ |
| `definition` | [`caller.R:4:12`](../../navigation/testdata/r/caller.R#L4) | absent | ∅ |
| `declaration` | [`caller.R:4:12`](../../navigation/testdata/r/caller.R#L4) | absent | ∅ |
| `implementation` | [`caller.R:4:12`](../../navigation/testdata/r/caller.R#L4) | absent | ∅ |
| `definition` | [`caller.R:4:12`](../../navigation/testdata/r/caller.R#L4) | restored | [`R/scale.R:2:1`](../../navigation/testdata/r/R/scale.R#L2) |

### [source-ruby](../../navigation/testdata/ruby/case.json)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | [`caller.rb:4:22`](../../navigation/testdata/ruby/caller.rb#L4) | source | [`lib/ink.rb:3:14`](../../navigation/testdata/ruby/lib/ink.rb#L3) |
| `declaration` | [`caller.rb:4:22`](../../navigation/testdata/ruby/caller.rb#L4) | source | [`lib/ink.rb:3:14`](../../navigation/testdata/ruby/lib/ink.rb#L3) |
| `implementation` | [`caller.rb:4:22`](../../navigation/testdata/ruby/caller.rb#L4) | source | [`lib/ink.rb:3:14`](../../navigation/testdata/ruby/lib/ink.rb#L3) |
| `definition` | [`caller.rb:4:13`](../../navigation/testdata/ruby/caller.rb#L4) | source | [`lib/ink.rb:1:8`](../../navigation/testdata/ruby/lib/ink.rb#L1) |
| `definition` | [`caller.rb:4:18`](../../navigation/testdata/ruby/caller.rb#L4) | source | [`lib/ink.rb:2:9`](../../navigation/testdata/ruby/lib/ink.rb#L2) |
| `definition` | [`caller.rb:4:27`](../../navigation/testdata/ruby/caller.rb#L4) | source | [`caller.rb:3:11`](../../navigation/testdata/ruby/caller.rb#L3) |
| `declaration` | [`caller.rb:4:27`](../../navigation/testdata/ruby/caller.rb#L4) | source | [`caller.rb:3:11`](../../navigation/testdata/ruby/caller.rb#L3) |
| `references` | [`caller.rb:3:11`](../../navigation/testdata/ruby/caller.rb#L3) | source | [`caller.rb:4:27`](../../navigation/testdata/ruby/caller.rb#L4)<br>[`caller.rb:5:30`](../../navigation/testdata/ruby/caller.rb#L5) |
| `definition` | [`caller.rb:6:6`](../../navigation/testdata/ruby/caller.rb#L6) | source | [`caller.rb:4:3`](../../navigation/testdata/ruby/caller.rb#L4) |
| `definition` | [`caller.rb:9:15`](../../navigation/testdata/ruby/caller.rb#L9) | source | [`lib/ink.rb:3:14`](../../navigation/testdata/ruby/lib/ink.rb#L3) |
| `references` | [`lib/ink.rb:3:14`](../../navigation/testdata/ruby/lib/ink.rb#L3) | source | [`caller.rb:4:22`](../../navigation/testdata/ruby/caller.rb#L4)<br>[`caller.rb:9:15`](../../navigation/testdata/ruby/caller.rb#L9) |
| `definition` | [`caller.rb:5:25`](../../navigation/testdata/ruby/caller.rb#L5) | source | [`lib/ink.rb:7:9`](../../navigation/testdata/ruby/lib/ink.rb#L7) |
| `implementation` | [`caller.rb:5:25`](../../navigation/testdata/ruby/caller.rb#L5) | source | [`lib/ink.rb:7:9`](../../navigation/testdata/ruby/lib/ink.rb#L7) |
| `typeDefinition` | [`caller.rb:4:27`](../../navigation/testdata/ruby/caller.rb#L4) | source | ∅ |
| `implementation` | [`caller.rb:4:27`](../../navigation/testdata/ruby/caller.rb#L4) | source | ∅ |
| `definition` | [`caller.rb:4:22`](../../navigation/testdata/ruby/caller.rb#L4) | absent | ∅ |
| `declaration` | [`caller.rb:4:22`](../../navigation/testdata/ruby/caller.rb#L4) | absent | ∅ |
| `implementation` | [`caller.rb:4:22`](../../navigation/testdata/ruby/caller.rb#L4) | absent | ∅ |
| `definition` | [`caller.rb:4:22`](../../navigation/testdata/ruby/caller.rb#L4) | restored | [`lib/ink.rb:3:14`](../../navigation/testdata/ruby/lib/ink.rb#L3) |

### [source-rust](../../navigation/testdata/rust/case.json)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | [`src/lib.rs:9:19`](../../navigation/testdata/rust/src/lib.rs#L9) | source | [`src/api.rs:2:8`](../../navigation/testdata/rust/src/api.rs#L2) |
| `declaration` | [`src/lib.rs:9:19`](../../navigation/testdata/rust/src/lib.rs#L9) | source | [`src/api.rs:2:8`](../../navigation/testdata/rust/src/api.rs#L2) |
| `definition` | [`src/lib.rs:9:13`](../../navigation/testdata/rust/src/lib.rs#L9) | source | [`src/lib.rs:8:14`](../../navigation/testdata/rust/src/lib.rs#L8) |
| `declaration` | [`src/lib.rs:9:13`](../../navigation/testdata/rust/src/lib.rs#L9) | source | [`src/lib.rs:8:14`](../../navigation/testdata/rust/src/lib.rs#L8) |
| `references` | [`src/lib.rs:8:14`](../../navigation/testdata/rust/src/lib.rs#L8) | source | [`src/lib.rs:9:13`](../../navigation/testdata/rust/src/lib.rs#L9)<br>[`src/lib.rs:10:9`](../../navigation/testdata/rust/src/lib.rs#L10) |
| `definition` | [`src/lib.rs:10:5`](../../navigation/testdata/rust/src/lib.rs#L10) | source | [`src/lib.rs:9:9`](../../navigation/testdata/rust/src/lib.rs#L9) |
| `definition` | [`src/lib.rs:10:15`](../../navigation/testdata/rust/src/lib.rs#L10) | source | [`src/api.rs:2:8`](../../navigation/testdata/rust/src/api.rs#L2) |
| `typeDefinition` | [`src/lib.rs:9:13`](../../navigation/testdata/rust/src/lib.rs#L9) | source | [`src/api.rs:1:11`](../../navigation/testdata/rust/src/api.rs#L1) |
| `implementation` | [`src/lib.rs:9:19`](../../navigation/testdata/rust/src/lib.rs#L9) | source | [`src/blue.rs:6:8`](../../navigation/testdata/rust/src/blue.rs#L6)<br>[`src/red.rs:6:8`](../../navigation/testdata/rust/src/red.rs#L6) |
| `definition` | [`src/lib.rs:8:26`](../../navigation/testdata/rust/src/lib.rs#L8) | source | [`src/api.rs:1:11`](../../navigation/testdata/rust/src/api.rs#L1) |
| `definition` | [`src/lib.rs:6:10`](../../navigation/testdata/rust/src/lib.rs#L6) | source | [`src/api.rs:1:11`](../../navigation/testdata/rust/src/api.rs#L1) |
| `definition` | [`src/aliases.rs:1:20`](../../navigation/testdata/rust/src/aliases.rs#L1) | source | [`src/values.rs:1:12`](../../navigation/testdata/rust/src/values.rs#L1)<br>[`src/values.rs:6:8`](../../navigation/testdata/rust/src/values.rs#L6) |
| `definition` | [`src/aliases.rs:1:28`](../../navigation/testdata/rust/src/aliases.rs#L1) | source | [`src/values.rs:1:12`](../../navigation/testdata/rust/src/values.rs#L1)<br>[`src/values.rs:6:8`](../../navigation/testdata/rust/src/values.rs#L6) |
| `declaration` | [`src/aliases.rs:1:28`](../../navigation/testdata/rust/src/aliases.rs#L1) | source | [`src/values.rs:1:12`](../../navigation/testdata/rust/src/values.rs#L1)<br>[`src/values.rs:6:8`](../../navigation/testdata/rust/src/values.rs#L6) |
| `definition` | [`src/aliases.rs:8:16`](../../navigation/testdata/rust/src/aliases.rs#L8) | source | [`src/values.rs:1:12`](../../navigation/testdata/rust/src/values.rs#L1) |
| `definition` | [`src/aliases.rs:8:25`](../../navigation/testdata/rust/src/aliases.rs#L8) | source | [`src/values.rs:6:8`](../../navigation/testdata/rust/src/values.rs#L6) |
| `declaration` | [`src/aliases.rs:8:16`](../../navigation/testdata/rust/src/aliases.rs#L8) | source | [`src/values.rs:1:12`](../../navigation/testdata/rust/src/values.rs#L1) |
| `declaration` | [`src/aliases.rs:8:25`](../../navigation/testdata/rust/src/aliases.rs#L8) | source | [`src/values.rs:6:8`](../../navigation/testdata/rust/src/values.rs#L6) |
| `references` | [`src/values.rs:1:12`](../../navigation/testdata/rust/src/values.rs#L1) | source | [`src/aliases.rs:1:20`](../../navigation/testdata/rust/src/aliases.rs#L1)<br>[`src/aliases.rs:1:28`](../../navigation/testdata/rust/src/aliases.rs#L1)<br>[`src/aliases.rs:8:16`](../../navigation/testdata/rust/src/aliases.rs#L8)<br>[`src/values.rs:6:18`](../../navigation/testdata/rust/src/values.rs#L6)<br>[`src/values.rs:7:5`](../../navigation/testdata/rust/src/values.rs#L7) |
| `references` | [`src/values.rs:6:8`](../../navigation/testdata/rust/src/values.rs#L6) | source | [`src/aliases.rs:1:20`](../../navigation/testdata/rust/src/aliases.rs#L1)<br>[`src/aliases.rs:1:28`](../../navigation/testdata/rust/src/aliases.rs#L1)<br>[`src/aliases.rs:8:25`](../../navigation/testdata/rust/src/aliases.rs#L8) |
| `references` | [`src/aliases.rs:1:28`](../../navigation/testdata/rust/src/aliases.rs#L1) | source | [`src/aliases.rs:1:20`](../../navigation/testdata/rust/src/aliases.rs#L1)<br>[`src/aliases.rs:1:28`](../../navigation/testdata/rust/src/aliases.rs#L1)<br>[`src/aliases.rs:8:16`](../../navigation/testdata/rust/src/aliases.rs#L8)<br>[`src/aliases.rs:8:25`](../../navigation/testdata/rust/src/aliases.rs#L8)<br>[`src/values.rs:6:18`](../../navigation/testdata/rust/src/values.rs#L6)<br>[`src/values.rs:7:5`](../../navigation/testdata/rust/src/values.rs#L7) |
| `references` | [`src/values.rs:17:12`](../../navigation/testdata/rust/src/values.rs#L17) | source | [`src/aliases.rs:3:23`](../../navigation/testdata/rust/src/aliases.rs#L3)<br>[`src/aliases.rs:3:32`](../../navigation/testdata/rust/src/aliases.rs#L3)<br>[`src/aliases.rs:9:13`](../../navigation/testdata/rust/src/aliases.rs#L9) |
| `references` | [`src/values.rs:16:11`](../../navigation/testdata/rust/src/values.rs#L16) | source | [`src/aliases.rs:3:5`](../../navigation/testdata/rust/src/aliases.rs#L3)<br>[`src/aliases.rs:3:15`](../../navigation/testdata/rust/src/aliases.rs#L3)<br>[`src/aliases.rs:7:19`](../../navigation/testdata/rust/src/aliases.rs#L7) |
| `references` | [`src/values.rs:11:10`](../../navigation/testdata/rust/src/values.rs#L11) | source | [`src/aliases.rs:3:40`](../../navigation/testdata/rust/src/aliases.rs#L3)<br>[`src/aliases.rs:3:49`](../../navigation/testdata/rust/src/aliases.rs#L3)<br>[`src/aliases.rs:7:32`](../../navigation/testdata/rust/src/aliases.rs#L7) |
| `references` | [`src/values.rs:10:11`](../../navigation/testdata/rust/src/values.rs#L10) | source | [`src/aliases.rs:3:56`](../../navigation/testdata/rust/src/aliases.rs#L3)<br>[`src/aliases.rs:3:63`](../../navigation/testdata/rust/src/aliases.rs#L3)<br>[`src/aliases.rs:12:5`](../../navigation/testdata/rust/src/aliases.rs#L12) |
| `references` | [`src/values.rs:12:10`](../../navigation/testdata/rust/src/values.rs#L12) | source | [`src/aliases.rs:3:68`](../../navigation/testdata/rust/src/aliases.rs#L3)<br>[`src/aliases.rs:3:76`](../../navigation/testdata/rust/src/aliases.rs#L3)<br>[`src/aliases.rs:10:13`](../../navigation/testdata/rust/src/aliases.rs#L10) |
| `references` | [`src/values.rs:18:9`](../../navigation/testdata/rust/src/values.rs#L18) | source | [`src/aliases.rs:4:5`](../../navigation/testdata/rust/src/aliases.rs#L4)<br>[`src/aliases.rs:4:14`](../../navigation/testdata/rust/src/aliases.rs#L4)<br>[`src/aliases.rs:11:5`](../../navigation/testdata/rust/src/aliases.rs#L11) |
| `definition` | [`src/aliases.rs:3:23`](../../navigation/testdata/rust/src/aliases.rs#L3) | source | [`src/values.rs:17:12`](../../navigation/testdata/rust/src/values.rs#L17) |
| `definition` | [`src/aliases.rs:9:13`](../../navigation/testdata/rust/src/aliases.rs#L9) | source | [`src/values.rs:17:12`](../../navigation/testdata/rust/src/values.rs#L17) |
| `definition` | [`src/aliases.rs:12:5`](../../navigation/testdata/rust/src/aliases.rs#L12) | source | [`src/values.rs:10:11`](../../navigation/testdata/rust/src/values.rs#L10) |
| `definition` | [`src/lib.rs:9:19`](../../navigation/testdata/rust/src/lib.rs#L9) | absent | ∅ |
| `declaration` | [`src/lib.rs:9:19`](../../navigation/testdata/rust/src/lib.rs#L9) | absent | ∅ |
| `implementation` | [`src/lib.rs:9:19`](../../navigation/testdata/rust/src/lib.rs#L9) | absent | ∅ |
| `definition` | [`src/lib.rs:9:19`](../../navigation/testdata/rust/src/lib.rs#L9) | restored | [`src/api.rs:2:8`](../../navigation/testdata/rust/src/api.rs#L2) |

### [source-scala](../../navigation/testdata/scala/case.json)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | [`src/client/Caller.scala:7:19`](../../navigation/testdata/scala/src/client/Caller.scala#L7) | source | [`src/art/Pen.scala:4:7`](../../navigation/testdata/scala/src/art/Pen.scala#L4) |
| `declaration` | [`src/client/Caller.scala:7:19`](../../navigation/testdata/scala/src/client/Caller.scala#L7) | source | [`src/art/Pen.scala:4:7`](../../navigation/testdata/scala/src/art/Pen.scala#L4) |
| `definition` | [`src/client/Caller.scala:7:13`](../../navigation/testdata/scala/src/client/Caller.scala#L7) | source | [`src/client/Caller.scala:6:13`](../../navigation/testdata/scala/src/client/Caller.scala#L6) |
| `declaration` | [`src/client/Caller.scala:7:13`](../../navigation/testdata/scala/src/client/Caller.scala#L7) | source | [`src/client/Caller.scala:6:13`](../../navigation/testdata/scala/src/client/Caller.scala#L6) |
| `references` | [`src/client/Caller.scala:6:13`](../../navigation/testdata/scala/src/client/Caller.scala#L6) | source | [`src/client/Caller.scala:7:13`](../../navigation/testdata/scala/src/client/Caller.scala#L7)<br>[`src/client/Caller.scala:8:9`](../../navigation/testdata/scala/src/client/Caller.scala#L8) |
| `definition` | [`src/client/Caller.scala:8:5`](../../navigation/testdata/scala/src/client/Caller.scala#L8) | source | [`src/client/Caller.scala:7:9`](../../navigation/testdata/scala/src/client/Caller.scala#L7) |
| `definition` | [`src/client/Caller.scala:8:15`](../../navigation/testdata/scala/src/client/Caller.scala#L8) | source | [`src/art/Pen.scala:4:7`](../../navigation/testdata/scala/src/art/Pen.scala#L4) |
| `typeDefinition` | [`src/client/Caller.scala:7:13`](../../navigation/testdata/scala/src/client/Caller.scala#L7) | source | [`src/art/Pen.scala:3:7`](../../navigation/testdata/scala/src/art/Pen.scala#L3) |
| `implementation` | [`src/client/Caller.scala:7:19`](../../navigation/testdata/scala/src/client/Caller.scala#L7) | source | [`src/art/Blue.scala:4:16`](../../navigation/testdata/scala/src/art/Blue.scala#L4)<br>[`src/art/Red.scala:4:16`](../../navigation/testdata/scala/src/art/Red.scala#L4) |
| `definition` | [`src/client/Caller.scala:6:20`](../../navigation/testdata/scala/src/client/Caller.scala#L6) | source | [`src/art/Pen.scala:3:7`](../../navigation/testdata/scala/src/art/Pen.scala#L3) |
| `implementation` | [`src/client/Caller.scala:6:20`](../../navigation/testdata/scala/src/client/Caller.scala#L6) | source | [`src/art/Blue.scala:3:7`](../../navigation/testdata/scala/src/art/Blue.scala#L3)<br>[`src/art/Red.scala:3:7`](../../navigation/testdata/scala/src/art/Red.scala#L3) |
| `definition` | [`src/client/Caller.scala:3:12`](../../navigation/testdata/scala/src/client/Caller.scala#L3) | source | [`src/art/Pen.scala:3:7`](../../navigation/testdata/scala/src/art/Pen.scala#L3) |
| `definition` | [`src/client/Caller.scala:7:19`](../../navigation/testdata/scala/src/client/Caller.scala#L7) | absent | ∅ |
| `declaration` | [`src/client/Caller.scala:7:19`](../../navigation/testdata/scala/src/client/Caller.scala#L7) | absent | ∅ |
| `implementation` | [`src/client/Caller.scala:7:19`](../../navigation/testdata/scala/src/client/Caller.scala#L7) | absent | ∅ |
| `definition` | [`src/client/Caller.scala:7:19`](../../navigation/testdata/scala/src/client/Caller.scala#L7) | restored | [`src/art/Pen.scala:4:7`](../../navigation/testdata/scala/src/art/Pen.scala#L4) |

### [source-shellscript](../../navigation/testdata/shellscript/case.json)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | [`caller.sh:5:5`](../../navigation/testdata/shellscript/caller.sh#L5) | source | [`ink.sh:1:1`](../../navigation/testdata/shellscript/ink.sh#L1) |
| `declaration` | [`caller.sh:5:5`](../../navigation/testdata/shellscript/caller.sh#L5) | source | [`ink.sh:1:1`](../../navigation/testdata/shellscript/ink.sh#L1) |
| `definition` | [`caller.sh:5:12`](../../navigation/testdata/shellscript/caller.sh#L5) | source | [`caller.sh:4:1`](../../navigation/testdata/shellscript/caller.sh#L4) |
| `declaration` | [`caller.sh:5:12`](../../navigation/testdata/shellscript/caller.sh#L5) | source | [`caller.sh:4:1`](../../navigation/testdata/shellscript/caller.sh#L4) |
| `references` | [`caller.sh:4:1`](../../navigation/testdata/shellscript/caller.sh#L4) | source | [`caller.sh:5:12`](../../navigation/testdata/shellscript/caller.sh#L5)<br>[`caller.sh:7:8`](../../navigation/testdata/shellscript/caller.sh#L7) |
| `definition` | [`caller.sh:6:17`](../../navigation/testdata/shellscript/caller.sh#L6) | source | [`caller.sh:5:1`](../../navigation/testdata/shellscript/caller.sh#L5) |
| `definition` | [`caller.sh:7:1`](../../navigation/testdata/shellscript/caller.sh#L7) | source | [`ink.sh:1:1`](../../navigation/testdata/shellscript/ink.sh#L1) |
| `implementation` | [`caller.sh:5:5`](../../navigation/testdata/shellscript/caller.sh#L5) | source | [`ink.sh:1:1`](../../navigation/testdata/shellscript/ink.sh#L1) |
| `typeDefinition` | [`caller.sh:5:12`](../../navigation/testdata/shellscript/caller.sh#L5) | source | ∅ |
| `implementation` | [`caller.sh:5:12`](../../navigation/testdata/shellscript/caller.sh#L5) | source | ∅ |
| `definition` | [`caller.sh:5:5`](../../navigation/testdata/shellscript/caller.sh#L5) | absent | ∅ |
| `declaration` | [`caller.sh:5:5`](../../navigation/testdata/shellscript/caller.sh#L5) | absent | ∅ |
| `implementation` | [`caller.sh:5:5`](../../navigation/testdata/shellscript/caller.sh#L5) | absent | ∅ |
| `definition` | [`caller.sh:5:5`](../../navigation/testdata/shellscript/caller.sh#L5) | restored | [`ink.sh:1:1`](../../navigation/testdata/shellscript/ink.sh#L1) |

### [source-sql](../../navigation/testdata/sql/case.json)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | [`query.sql:3:15`](../../navigation/testdata/sql/query.sql#L3) | source | [`catalog.sql:1:19`](../../navigation/testdata/sql/catalog.sql#L1) |
| `definition` | [`query.sql:2:14`](../../navigation/testdata/sql/query.sql#L2) | source | [`catalog.sql:2:5`](../../navigation/testdata/sql/catalog.sql#L2) |
| `declaration` | [`query.sql:2:14`](../../navigation/testdata/sql/query.sql#L2) | source | [`catalog.sql:2:5`](../../navigation/testdata/sql/catalog.sql#L2) |
| `references` | [`catalog.sql:2:5`](../../navigation/testdata/sql/catalog.sql#L2) | source | [`query.sql:2:14`](../../navigation/testdata/sql/query.sql#L2)<br>[`query.sql:4:13`](../../navigation/testdata/sql/query.sql#L4)<br>[`query.sql:12:30`](../../navigation/testdata/sql/query.sql#L12) |
| `references` | [`catalog.sql:1:19`](../../navigation/testdata/sql/catalog.sql#L1) | source | [`query.sql:3:15`](../../navigation/testdata/sql/query.sql#L3)<br>[`query.sql:11:24`](../../navigation/testdata/sql/query.sql#L11) |
| `definition` | [`query.sql:2:12`](../../navigation/testdata/sql/query.sql#L2) | source | [`query.sql:3:27`](../../navigation/testdata/sql/query.sql#L3) |
| `references` | [`query.sql:3:27`](../../navigation/testdata/sql/query.sql#L3) | source | [`query.sql:2:12`](../../navigation/testdata/sql/query.sql#L2)<br>[`query.sql:2:33`](../../navigation/testdata/sql/query.sql#L2)<br>[`query.sql:4:11`](../../navigation/testdata/sql/query.sql#L4) |
| `definition` | [`query.sql:6:17`](../../navigation/testdata/sql/query.sql#L6) | source | [`query.sql:2:28`](../../navigation/testdata/sql/query.sql#L2) |
| `definition` | [`query.sql:7:6`](../../navigation/testdata/sql/query.sql#L7) | source | [`query.sql:1:6`](../../navigation/testdata/sql/query.sql#L1) |
| `references` | [`query.sql:1:6`](../../navigation/testdata/sql/query.sql#L1) | source | [`query.sql:6:8`](../../navigation/testdata/sql/query.sql#L6)<br>[`query.sql:7:6`](../../navigation/testdata/sql/query.sql#L7) |
| `definition` | [`query.sql:9:10`](../../navigation/testdata/sql/query.sql#L9) | source | [`archive.sql:3:5`](../../navigation/testdata/sql/archive.sql#L3) |
| `definition` | [`query.sql:10:19`](../../navigation/testdata/sql/query.sql#L10) | source | ∅ |
| `definition` | [`query.sql:11:8`](../../navigation/testdata/sql/query.sql#L11) | source | ∅ |
| `typeDefinition` | [`query.sql:2:14`](../../navigation/testdata/sql/query.sql#L2) | source | ∅ |
| `implementation` | [`query.sql:2:14`](../../navigation/testdata/sql/query.sql#L2) | source | ∅ |
| `definition` | [`query.sql:2:14`](../../navigation/testdata/sql/query.sql#L2) | absent | ∅ |
| `declaration` | [`query.sql:2:14`](../../navigation/testdata/sql/query.sql#L2) | absent | ∅ |
| `definition` | [`query.sql:2:14`](../../navigation/testdata/sql/query.sql#L2) | restored | [`catalog.sql:2:5`](../../navigation/testdata/sql/catalog.sql#L2) |
| `declaration` | [`query.sql:2:14`](../../navigation/testdata/sql/query.sql#L2) | restored | [`catalog.sql:2:5`](../../navigation/testdata/sql/catalog.sql#L2) |

### [source-swift](../../navigation/testdata/swift/case.json)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | [`Sources/App/Caller.swift:4:17`](../../navigation/testdata/swift/Sources/App/Caller.swift#L4) | source | [`Sources/Ink/Pen.swift:6:13`](../../navigation/testdata/swift/Sources/Ink/Pen.swift#L6) |
| `declaration` | [`Sources/App/Caller.swift:4:17`](../../navigation/testdata/swift/Sources/App/Caller.swift#L4) | source | [`Sources/Ink/Pen.swift:6:13`](../../navigation/testdata/swift/Sources/Ink/Pen.swift#L6) |
| `implementation` | [`Sources/App/Caller.swift:4:17`](../../navigation/testdata/swift/Sources/App/Caller.swift#L4) | source | [`Sources/Ink/Pen.swift:6:13`](../../navigation/testdata/swift/Sources/Ink/Pen.swift#L6) |
| `definition` | [`Sources/App/Caller.swift:4:22`](../../navigation/testdata/swift/Sources/App/Caller.swift#L4) | source | [`Sources/App/Caller.swift:3:14`](../../navigation/testdata/swift/Sources/App/Caller.swift#L3) |
| `declaration` | [`Sources/App/Caller.swift:4:22`](../../navigation/testdata/swift/Sources/App/Caller.swift#L4) | source | [`Sources/App/Caller.swift:3:14`](../../navigation/testdata/swift/Sources/App/Caller.swift#L3) |
| `references` | [`Sources/App/Caller.swift:3:14`](../../navigation/testdata/swift/Sources/App/Caller.swift#L3) | source | [`Sources/App/Caller.swift:4:22`](../../navigation/testdata/swift/Sources/App/Caller.swift#L4)<br>[`Sources/App/Caller.swift:5:21`](../../navigation/testdata/swift/Sources/App/Caller.swift#L5) |
| `definition` | [`Sources/App/Caller.swift:5:12`](../../navigation/testdata/swift/Sources/App/Caller.swift#L5) | source | [`Sources/App/Caller.swift:4:9`](../../navigation/testdata/swift/Sources/App/Caller.swift#L4) |
| `definition` | [`Sources/App/Caller.swift:5:16`](../../navigation/testdata/swift/Sources/App/Caller.swift#L5) | source | [`Sources/Ink/Pen.swift:6:13`](../../navigation/testdata/swift/Sources/Ink/Pen.swift#L6) |
| `references` | [`Sources/Ink/Pen.swift:6:13`](../../navigation/testdata/swift/Sources/Ink/Pen.swift#L6) | source | [`Sources/App/Caller.swift:4:17`](../../navigation/testdata/swift/Sources/App/Caller.swift#L4)<br>[`Sources/App/Caller.swift:5:16`](../../navigation/testdata/swift/Sources/App/Caller.swift#L5) |
| `typeDefinition` | [`Sources/App/Caller.swift:4:22`](../../navigation/testdata/swift/Sources/App/Caller.swift#L4) | source | [`Sources/Ink/Pen.swift:1:15`](../../navigation/testdata/swift/Sources/Ink/Pen.swift#L1) |
| `definition` | [`Sources/App/Caller.swift:3:21`](../../navigation/testdata/swift/Sources/App/Caller.swift#L3) | source | [`Sources/Ink/Pen.swift:1:15`](../../navigation/testdata/swift/Sources/Ink/Pen.swift#L1) |
| `implementation` | [`Sources/App/Caller.swift:4:22`](../../navigation/testdata/swift/Sources/App/Caller.swift#L4) | source | ∅ |
| `definition` | [`Sources/App/Caller.swift:4:17`](../../navigation/testdata/swift/Sources/App/Caller.swift#L4) | absent | ∅ |
| `declaration` | [`Sources/App/Caller.swift:4:17`](../../navigation/testdata/swift/Sources/App/Caller.swift#L4) | absent | ∅ |
| `implementation` | [`Sources/App/Caller.swift:4:17`](../../navigation/testdata/swift/Sources/App/Caller.swift#L4) | absent | ∅ |
| `definition` | [`Sources/App/Caller.swift:4:17`](../../navigation/testdata/swift/Sources/App/Caller.swift#L4) | restored | [`Sources/Ink/Pen.swift:6:13`](../../navigation/testdata/swift/Sources/Ink/Pen.swift#L6) |

### [source-typescript](../../navigation/testdata/typescript/case.json)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | [`caller.ts:4:21`](../../navigation/testdata/typescript/caller.ts#L4) | source | [`api.ts:2:5`](../../navigation/testdata/typescript/api.ts#L2) |
| `declaration` | [`caller.ts:4:21`](../../navigation/testdata/typescript/caller.ts#L4) | source | [`api.ts:2:5`](../../navigation/testdata/typescript/api.ts#L2) |
| `definition` | [`caller.ts:4:15`](../../navigation/testdata/typescript/caller.ts#L4) | source | [`caller.ts:3:21`](../../navigation/testdata/typescript/caller.ts#L3) |
| `declaration` | [`caller.ts:4:15`](../../navigation/testdata/typescript/caller.ts#L4) | source | [`caller.ts:3:21`](../../navigation/testdata/typescript/caller.ts#L3) |
| `references` | [`caller.ts:3:21`](../../navigation/testdata/typescript/caller.ts#L3) | source | [`caller.ts:4:15`](../../navigation/testdata/typescript/caller.ts#L4)<br>[`caller.ts:5:16`](../../navigation/testdata/typescript/caller.ts#L5) |
| `definition` | [`caller.ts:5:12`](../../navigation/testdata/typescript/caller.ts#L5) | source | [`caller.ts:4:11`](../../navigation/testdata/typescript/caller.ts#L4) |
| `definition` | [`caller.ts:5:22`](../../navigation/testdata/typescript/caller.ts#L5) | source | [`api.ts:2:5`](../../navigation/testdata/typescript/api.ts#L2) |
| `typeDefinition` | [`caller.ts:4:15`](../../navigation/testdata/typescript/caller.ts#L4) | source | [`api.ts:1:18`](../../navigation/testdata/typescript/api.ts#L1) |
| `implementation` | [`caller.ts:4:21`](../../navigation/testdata/typescript/caller.ts#L4) | source | [`blue.ts:4:5`](../../navigation/testdata/typescript/blue.ts#L4)<br>[`red.ts:4:5`](../../navigation/testdata/typescript/red.ts#L4) |
| `definition` | [`caller.ts:3:28`](../../navigation/testdata/typescript/caller.ts#L3) | source | [`api.ts:1:18`](../../navigation/testdata/typescript/api.ts#L1) |
| `implementation` | [`caller.ts:3:28`](../../navigation/testdata/typescript/caller.ts#L3) | source | [`blue.ts:3:14`](../../navigation/testdata/typescript/blue.ts#L3)<br>[`red.ts:3:14`](../../navigation/testdata/typescript/red.ts#L3) |
| `definition` | [`caller.ts:1:15`](../../navigation/testdata/typescript/caller.ts#L1) | source | [`api.ts:1:18`](../../navigation/testdata/typescript/api.ts#L1) |
| `definition` | [`caller.ts:4:21`](../../navigation/testdata/typescript/caller.ts#L4) | absent | ∅ |
| `declaration` | [`caller.ts:4:21`](../../navigation/testdata/typescript/caller.ts#L4) | absent | ∅ |
| `implementation` | [`caller.ts:4:21`](../../navigation/testdata/typescript/caller.ts#L4) | absent | ∅ |
| `definition` | [`caller.ts:4:21`](../../navigation/testdata/typescript/caller.ts#L4) | restored | [`api.ts:2:5`](../../navigation/testdata/typescript/api.ts#L2) |

### [source-zig](../../navigation/testdata/zig/case.json)

| Request | Cursor | Revision | Exact returned sites in both modes |
| --- | --- | --- | --- |
| `definition` | [`caller.zig:4:21`](../../navigation/testdata/zig/caller.zig#L4) | source | [`pen.zig:4:12`](../../navigation/testdata/zig/pen.zig#L4) |
| `declaration` | [`caller.zig:4:21`](../../navigation/testdata/zig/caller.zig#L4) | source | [`pen.zig:4:12`](../../navigation/testdata/zig/pen.zig#L4) |
| `definition` | [`caller.zig:4:15`](../../navigation/testdata/zig/caller.zig#L4) | source | [`caller.zig:3:14`](../../navigation/testdata/zig/caller.zig#L3) |
| `declaration` | [`caller.zig:4:15`](../../navigation/testdata/zig/caller.zig#L4) | source | [`caller.zig:3:14`](../../navigation/testdata/zig/caller.zig#L3) |
| `references` | [`caller.zig:3:14`](../../navigation/testdata/zig/caller.zig#L3) | source | [`caller.zig:4:15`](../../navigation/testdata/zig/caller.zig#L4)<br>[`caller.zig:5:16`](../../navigation/testdata/zig/caller.zig#L5) |
| `definition` | [`caller.zig:5:12`](../../navigation/testdata/zig/caller.zig#L5) | source | [`caller.zig:4:11`](../../navigation/testdata/zig/caller.zig#L4) |
| `definition` | [`caller.zig:5:22`](../../navigation/testdata/zig/caller.zig#L5) | source | [`pen.zig:4:12`](../../navigation/testdata/zig/pen.zig#L4) |
| `typeDefinition` | [`caller.zig:4:15`](../../navigation/testdata/zig/caller.zig#L4) | source | [`pen.zig:1:11`](../../navigation/testdata/zig/pen.zig#L1) |
| `implementation` | [`caller.zig:4:21`](../../navigation/testdata/zig/caller.zig#L4) | source | [`pen.zig:4:12`](../../navigation/testdata/zig/pen.zig#L4) |
| `definition` | [`caller.zig:1:32`](../../navigation/testdata/zig/caller.zig#L1) | source | [`pen.zig:1:11`](../../navigation/testdata/zig/pen.zig#L1) |
| `definition` | [`caller.zig:3:21`](../../navigation/testdata/zig/caller.zig#L3) | source | [`caller.zig:1:7`](../../navigation/testdata/zig/caller.zig#L1) |
| `implementation` | [`caller.zig:4:15`](../../navigation/testdata/zig/caller.zig#L4) | source | ∅ |
| `definition` | [`caller.zig:4:21`](../../navigation/testdata/zig/caller.zig#L4) | absent | ∅ |
| `declaration` | [`caller.zig:4:21`](../../navigation/testdata/zig/caller.zig#L4) | absent | ∅ |
| `implementation` | [`caller.zig:4:21`](../../navigation/testdata/zig/caller.zig#L4) | absent | ∅ |
| `definition` | [`caller.zig:4:21`](../../navigation/testdata/zig/caller.zig#L4) | restored | [`pen.zig:4:12`](../../navigation/testdata/zig/pen.zig#L4) |
