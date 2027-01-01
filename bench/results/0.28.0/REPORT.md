# One LSP benchmark

`0.28.0` · source `78e15541a8b14268015267513fc46710487e3ef84aa5c93fd350b235aa5d0a1c`

[Raw metrics](results.json) · [Interactive report in English and Chinese](explorer.html) · [Exact targets](NAVIGATION.md) · [Cross-file accuracy](#cross-file-navigation) · [Latency](#request-latency-and-result-quality)

![Cold time to first verified definition, peak and steady memory](overview.svg)

The same client replays LSP messages over stdio. No editor runs. Native language servers differ in diagnostics, inference, dependency analysis and indexing scope. Compare the timings alongside the successful responses and navigation coverage. The Groovy comparator is [a PR build](#groovy-controls).

| Question | Covered here | Outside this comparison |
| --- | --- | --- |
| Navigation | Exact definition targets, reference sets and edit invalidation | Exhaustive correctness across arbitrary projects or build configurations |
| Semantics | A positive and negative editing sequence for each language | Full compiler diagnostics, macro execution or complete overload inference |
| Memory | Process trees, repeated live edits and index accounting | Unique physical pages and indefinite leak freedom |
| Clients | One stdio server or concurrent native servers | Editor UI and agent model latency |

## Exact navigation targets

[All requests and linked source code](NAVIGATION.md) · [Normalized responses](jumps.json.gz)

The same cursor can have different answers. F12 on an interface call selects its declared member. The implementation command can return several concrete bodies. An unrelated type with a matching name must stay out of both sets.

| Command | Empty | Unique | Multiple | On demand | Preload |
| --- | ---: | ---: | ---: | ---: | ---: |
| `definition` | 33 | 195 | 12 | 240 / 240 | 240 / 240 |
| `declaration` | 27 | 61 | 4 | 92 / 92 | 92 / 92 |
| `typeDefinition` | 2 | 23 | 2 | 27 / 27 | 27 / 27 |
| `implementation` | 27 | 8 | 49 | 84 / 84 | 84 / 84 |
| `references` | 1 | 1 | 35 | 37 / 37 | 37 / 37 |
| **Distinct requests** | **90** | **288** | **102** | **480 / 480** | **480 / 480** |

The last two columns show the same scores in each of three independently verified sessions. The [workspace](jumps.json.gz) and [overlay snapshot](snapshots.json.gz) receive unsaved edits. A [pinned snapshot](pinned.json.gz) gets a fresh process and a Git blob manifest for each revision, with no document overlays. Missing, duplicate, malformed or unexpected sites, errors and unsupported methods all fail.

**First request in a fresh process** · On demand 380 / 380 · Preload 380 / 380. Every pre-edit query across the 37 fixtures runs once more with no prior lookup. Disk index caching is disabled. These repeats do not increase the distinct request count.

See the [rules and replay instructions](../../navigation/README.md). These results cover fixed examples. Real project measurements and their selection limits are reported separately.

## Real projects in every language

The [pinned sites](../../navigation/sites.json) exercise one cross-file use per language, plus a second Scala use. Only the caller is open. Each command takes a turn going first in an independent process. Every trial checks all commands before an unsaved name change, after the change to an unknown name and after undo. A wrong location or a stale answer fails.

The counts include repeated queries at the same positions. These checks cannot establish project-wide accuracy. Positions below are one-based.

| Language · project | Caller | Expected definitions | On demand | Preload |
| --- | --- | --- | --- | --- |
| Go · Kubernetes | [IsValidPortNum `76:35`](https://github.com/kubernetes/kubernetes/blob/70d3cc986aa8221cd1dfb1121852688902d3bf53/pkg/apis/networking/validation/validation.go#L76) | [validation.go `302:6`](https://github.com/kubernetes/kubernetes/blob/70d3cc986aa8221cd1dfb1121852688902d3bf53/staging/src/k8s.io/apimachinery/pkg/util/validation/validation.go#L302) | 12 / 12 | 12 / 12 |
| TypeScript · VS Code | [clamp `110:10`](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/editor/common/services/languageFeatureDebounce.ts#L110) | [numbers.ts `6:17`](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/base/common/numbers.ts#L6) | 12 / 12 | 12 / 12 |
| Rust · Tokio | [start_index `98:34`](https://github.com/tokio-rs/tokio/blob/556820ff84030b37e74e11b86b7733f5795770ea/tokio/src/sync/mpsc/list.rs#L98) | [block.rs `72:15`](https://github.com/tokio-rs/tokio/blob/556820ff84030b37e74e11b86b7733f5795770ea/tokio/src/sync/mpsc/block.rs#L72) | 12 / 12 | 12 / 12 |
| Python · Django | [iri_to_uri `636:28`](https://github.com/django/django/blob/8a0005cea04c3df104ca4d3e04c9e7664f2bffc7/django/http/response.py#L636) | [encoding.py `107:5`](https://github.com/django/django/blob/8a0005cea04c3df104ca4d3e04c9e7664f2bffc7/django/utils/encoding.py#L107) | 12 / 12 | 12 / 12 |
| Zig · ZLS | [tokenToRange `81:34`](https://github.com/zigtools/zls/blob/7ca5d2f35aeb996c7ced24213145bdffa48dd2f1/src/features/goto.zig#L81) | [offsets.zig `467:8`](https://github.com/zigtools/zls/blob/7ca5d2f35aeb996c7ced24213145bdffa48dd2f1/src/offsets.zig#L467) | 12 / 12 | 12 / 12 |
| Lua · Kong | [new `174:32`](https://github.com/Kong/kong/blob/b8299857f4e3db3ab29cdcc7859b435909de43a1/kong/plugins/jwt/handler.lua#L174) | [jwt_parser.lua `367:13`](https://github.com/Kong/kong/blob/b8299857f4e3db3ab29cdcc7859b435909de43a1/kong/plugins/jwt/jwt_parser.lua#L367) | 12 / 12 | 12 / 12 |
| Dart · Pub | [validateAndNormalizeHostedUrl `65:23`](https://github.com/dart-lang/pub/blob/6e13d03a741ea3242dda7e7a3d25ad5acbbeae9e/lib/src/authentication/credential.dart#L65) | [hosted.dart `61:5`](https://github.com/dart-lang/pub/blob/6e13d03a741ea3242dda7e7a3d25ad5acbbeae9e/lib/src/source/hosted.dart#L61) | 12 / 12 | 12 / 12 |
| Groovy · CodeNarc | [setPropertyFromString `109:26`](https://github.com/CodeNarc/CodeNarc/blob/3334d9410884e1504bf287feb9ce406cfa1aae2b/src/main/groovy/org/codenarc/ruleset/PropertiesFileRuleSetConfigurer.groovy#L109) | [PropertyUtil.groovy `34:17`](https://github.com/CodeNarc/CodeNarc/blob/3334d9410884e1504bf287feb9ce406cfa1aae2b/src/main/groovy/org/codenarc/util/PropertyUtil.groovy#L34) | 12 / 12 | 12 / 12 |
| JavaScript · webpack | [propertyAccess `69:14`](https://github.com/webpack/webpack/blob/3612d36e44bda5644dc3b353e2cade7fe442ba59/lib/library/AssignLibraryPlugin.js#L69) | [propertyAccess.js `15:7`](https://github.com/webpack/webpack/blob/3612d36e44bda5644dc3b353e2cade7fe442ba59/lib/util/propertyAccess.js#L15) | 12 / 12 | 12 / 12 |
| Java · Kafka | [sleep `46:15`](https://github.com/apache/kafka/blob/84caaa6e9da06435411510a81fa321d4f99c351f/clients/src/main/java/org/apache/kafka/common/utils/SystemTime.java#L46) | [Utils.java `385:24`](https://github.com/apache/kafka/blob/84caaa6e9da06435411510a81fa321d4f99c351f/clients/src/main/java/org/apache/kafka/common/utils/Utils.java#L385) | 12 / 12 | 12 / 12 |
| Kotlin · Ktor | [parseHeaderValue `70:31`](https://github.com/ktorio/ktor/blob/7b5e3138f10d6353ec589fd5fa643bcd23df9c6a/ktor-http/common/src/io/ktor/http/HeaderValueWithParameters.kt#L70) | [HttpHeaderValueParser.kt `85:12`](https://github.com/ktorio/ktor/blob/7b5e3138f10d6353ec589fd5fa643bcd23df9c6a/ktor-http/common/src/io/ktor/http/HttpHeaderValueParser.kt#L85) | 12 / 12 | 12 / 12 |
| C · curl | [curlx_uztosi `196:17`](https://github.com/curl/curl/blob/75a2079d5c28debb2eaa848ca9430f1fe0d7844c/lib/escape.c#L196) | [warnless.c `129:5`](https://github.com/curl/curl/blob/75a2079d5c28debb2eaa848ca9430f1fe0d7844c/lib/warnless.c#L129) | 27 / 27 | 27 / 27 |
| C++ · Abseil | [StrError `404:44`](https://github.com/abseil/abseil-cpp/blob/d9e4955c65cd4367dd6bf46f4ccb8cd3d100540b/absl/status/status.cc#L404) | [strerror.cc `77:13`](https://github.com/abseil/abseil-cpp/blob/d9e4955c65cd4367dd6bf46f4ccb8cd3d100540b/absl/base/internal/strerror.cc#L77) | 27 / 27 | 27 / 27 |
| C# · Dapper | [SanitizeParameterValue `89:37`](https://github.com/DapperLib/Dapper/blob/a0407f36ec3feaeee5619b8aab4db7407646618e/Dapper/DbString.cs#L89) | [SqlMapper.cs `2440:30`](https://github.com/DapperLib/Dapper/blob/a0407f36ec3feaeee5619b8aab4db7407646618e/Dapper/SqlMapper.cs#L2440) | 12 / 12 | 12 / 12 |
| Shell · bats-core | [bats_warn_minimum_guaranteed_version `363:5`](https://github.com/bats-core/bats-core/blob/76427d91811320feb57b36edb6107ef6791af692/lib/bats-core/test_functions.bash#L363) | [warnings.bash `30:1`](https://github.com/bats-core/bats-core/blob/76427d91811320feb57b36edb6107ef6791af692/lib/bats-core/warnings.bash#L30) | 12 / 12 | 12 / 12 |
| PHP · Monolog | [HandlerInterface `215:33`](https://github.com/Seldaek/monolog/blob/b68d165f6e9fe355967ea5d59da48cb0985b25bd/src/Monolog/Logger.php#L215) | [HandlerInterface.php `21:11`](https://github.com/Seldaek/monolog/blob/b68d165f6e9fe355967ea5d59da48cb0985b25bd/src/Monolog/Handler/HandlerInterface.php#L21) | 12 / 12 | 12 / 12 |
| Scala · Scala 2 | [ListBuffer `18:33`](https://github.com/scala/scala/blob/3f6bdaeafde17d790023cc3f299b81eaaf876ca3/src/library/scala/App.scala#L18)<br>[ListBuffer `76:36`](https://github.com/scala/scala/blob/3f6bdaeafde17d790023cc3f299b81eaaf876ca3/src/library/scala/App.scala#L76) | [ListBuffer.scala `40:7`](https://github.com/scala/scala/blob/3f6bdaeafde17d790023cc3f299b81eaaf876ca3/src/library/scala/collection/mutable/ListBuffer.scala#L40) + [ListBuffer.scala `413:8`](https://github.com/scala/scala/blob/3f6bdaeafde17d790023cc3f299b81eaaf876ca3/src/library/scala/collection/mutable/ListBuffer.scala#L413)<br>[ListBuffer.scala `40:7`](https://github.com/scala/scala/blob/3f6bdaeafde17d790023cc3f299b81eaaf876ca3/src/library/scala/collection/mutable/ListBuffer.scala#L40) | 24 / 24 | 24 / 24 |
| **Checks** |  |  | 246 / 246 | 246 / 246 |

In curl and Abseil, definition and implementation target the body. Declaration goes to the header in [curl `40:5`](https://github.com/curl/curl/blob/75a2079d5c28debb2eaa848ca9430f1fe0d7844c/lib/warnless.h#L40) and [Abseil `33:13`](https://github.com/abseil/abseil-cpp/blob/d9e4955c65cd4367dd6bf46f4ccb8cd3d100540b/absl/base/internal/strerror.h#L33). The Scala import binds a class and its companion object. The constructor expression selects only the class.

Raw responses are grouped by [on demand](workspaces/onDemand) and [preload](workspaces/preload). The following larger samples use a different selection rule.

## Multiple locations in real source

These 492 F12 queries came from calls where the first native replay offered several positions. The [pinned expectations](../../navigation/alternatives.json) check every target including its spelling. The two One LSP columns and the fresh native replay are scored against the same [source rules](../../navigation/README.md#multiple-locations-in-real-source). The selection deliberately favors multiple native results. Most Kong calls require one binding, so these numbers cannot rank servers or estimate accuracy on random calls.

| Project | One position | Several positions | On demand | Preload | Native |
| --- | --- | --- | --- | --- | --- |
| VS Code | 0 | 23 | [23/23](alternatives/onDemand/ts.json) | [23/23](alternatives/preload/ts.json) | [23/23](alternatives/native/ts.json) |
| Tokio | 0 | 1 | [1/1](alternatives/onDemand/rs.json) | [1/1](alternatives/preload/rs.json) | [1/1](alternatives/native/rs.json) |
| Django | 1 | 0 | [1/1](alternatives/onDemand/py.json) | [1/1](alternatives/preload/py.json) | [0/1](alternatives/native/py.json) |
| Kong | 463 | 4 | [467/467](alternatives/onDemand/lua.json) | [467/467](alternatives/preload/lua.json) | [0/467](alternatives/native/lua.json) |

A TypeScript class and its constructor can both be useful. A Rust macro can have a declaration and an expansion site. A local Lua variable may still have a single binding even when several functions can run. In Django, only the assignment in the current branch reaches the call. These checks include same-file answers.

Kong contributes 467 calls with explicit expectations under the documented runtime assumptions. The [other 48 positions](../../navigation/lua-exclusions.json) were replayed separately in the same session. Seven are declarations and 41 lack a stable source binding. They earn no credit. The per-profile files preserve these responses in the `ungraded` array.

## Checking uses found through TypeScript references

We opened 745 distinct positions in VS Code from two earlier reference comparisons. These are deliberately difficult examples. They include same-file uses and documentation links. The [locked cases](../../navigation/receivers.json) were selected before the current fixes. They are a regression set and cannot estimate accuracy on a random edit.

| Client profile | Exact workspace sets | Missing sites | Additional sites |
| --- | --- | --- | --- |
| [onDemand](alternatives/receivers/onDemand/ts.json) | 745/745 | 0 | 0 |
| [preload](alternatives/receivers/preload/ts.json) | 745/745 | 0 | 0 |
| [native](alternatives/receivers/native/ts.json) | 680/745 | 6 | 59 |

Expected sets contain 59 empty, 678 single and 8 multiple matches. The [TypeScript 5.9.3 check](../../navigation/check-receivers.cjs) looks at each non-null union member. Six calls have two local declarations even though the native service selects one signature. The two other pairs are documentation links. The 59 empty sets refer to bundled declarations outside the submitted tree. A native client can open those files. This table counts them as additional destinations under One LSP's workspace rule. They are valid library answers. This is a definition check and says nothing about the completeness of the reference lists.

## Workspace search at the declaration

We replayed the search sequence separately without first jumping to the declarations. Each response must include the expected name, file and exact UTF-16 identifier range once. Exact names come before case variants and substrings. The linked records include the rank of each target among all results. Other declarations and overloads are allowed. The timing table uses a name-and-file check for both servers.

| Project | Search sequence | Distinct targets | On demand | Preload |
| --- | --- | --- | --- | --- |
| [TypeScript](symbol-targets/ts.json) | Timed sequence | 11 | 100/100 | 100/100 |
| [TypeScript](symbol-targets/ts.json) | Sample 1 | 100 | 100/100 | 100/100 |
| [TypeScript](symbol-targets/ts.json) | Sample 2 | 100 | 100/100 | 100/100 |
| [Rust](symbol-targets/rs.json) | Timed sequence | 13 | 100/100 | 100/100 |
| [Lua](symbol-targets/lua.json) | Timed sequence | 13 | 100/100 | 100/100 |

The two additional TypeScript samples overlap. The [search replay](../../performance/verify_symbols.py) also checks an absent name. These are target-inclusion checks. They do not measure the relevance of every other search result.

The timed name-and-file check has two [known limitations](../../performance/README.md). In Django a search for the import alias `_` can return `gettext_noop` at its declaration and still miss the requested name. In Dart, matching the class `PackageId` in the right file does not by itself verify the constructor `PackageId.new`. The [protocol tests](../../../integration/test/workspace-members.test.js) check the locations separately.

## Cross-file navigation

The sample contains 100 distinct cross-file targets per project, selected with the native server. Selection excludes ambiguous, external and unresolved locations. A subsequent native replay supplies the comparison sets. A match requires the repository path, line and UTF-16 start to agree. Precision and recall below measure agreement with that replay. An empty native set still counts.

| Source | Native comparator | Exact definitions | Definition P / R | References, same / One / native | Ref P | Ref R | Mean ref recall |
| --- | --- | --- | --- | --- | --- | --- | --- |
| [Kubernetes `70d3cc98`](https://github.com/kubernetes/kubernetes/tree/70d3cc986aa8221cd1dfb1121852688902d3bf53) | gopls v0.25.0 | 100 / 100 | 100.00% / 100.00% | 45,158 / 46,061 / 48,225 | 98.04% | 93.64% | 94.64% |
| [VS Code `f1a4fb10`](https://github.com/microsoft/vscode/tree/f1a4fb101478ce6ec82fe9627c43efbf9e98c813) | typescript-language-server 6.1.0 | 100 / 100 | 100.00% / 100.00% | 89,976 / 89,976 / 91,029 | 100.00% | 98.84% | 95.16% |
| [Tokio `556820ff`](https://github.com/tokio-rs/tokio/tree/556820ff84030b37e74e11b86b7733f5795770ea) | rust-analyzer 1.100.1 | 100 / 100 | 100.00% / 100.00% | 1,487 / 1,487 / 1,487 | 100.00% | 100.00% | 100.00% |
| [Django `8a0005ce`](https://github.com/django/django/tree/8a0005cea04c3df104ca4d3e04c9e7664f2bffc7) | Pyright 1.1.414 | 100 / 100 | 100.00% / 100.00% | 11,305 / 13,335 / 11,392 | 84.78% | 99.24% | 87.04% |
| [ZLS `7ca5d2f3`](https://github.com/zigtools/zls/tree/7ca5d2f35aeb996c7ced24213145bdffa48dd2f1) | ZLS 0.17.1 | 100 / 100 | 100.00% / 100.00% | 371 / 1,567 / 371 | 23.68% | 100.00% | 100.00% |
| [Kong `b8299857`](https://github.com/Kong/kong/tree/b8299857f4e3db3ab29cdcc7859b435909de43a1) | LuaLS 3.19.4 | 99 / 100 | 100.00% / 99.00% | 1,112 / 1,168 / 1,210 | 95.21% | 91.90% | 99.00% |
| [Pub `6e13d03a`](https://github.com/dart-lang/pub/tree/6e13d03a741ea3242dda7e7a3d25ad5acbbeae9e) | Dart SDK 3.14.5 | 100 / 100 | 100.00% / 100.00% | 2,014 / 2,081 / 2,319 | 96.78% | 86.85% | 91.34% |
| [CodeNarc `3334d941`](https://github.com/CodeNarc/CodeNarc/tree/3334d9410884e1504bf287feb9ce406cfa1aae2b) | Groovy LS PR 120 5e8be95ce7 | 100 / 100 | 100.00% / 100.00% | 136 / 171 / 205 | 79.53% | 66.34% | 62.23% |

**Definition agreement** across scored requests was 799 common locations, 799 from One LSP and 800 from the native servers. Micro precision was 100.00% and recall was 99.88%.

**Reference agreement** across scored requests was 151,559 common locations, 155,846 from One LSP and 156,238 from the native servers. Micro precision was 97.25% and recall was 97.01%.

Highly referenced symbols can dominate a micro average. Mean recall weights each nonempty native reference set equally. Native errors and malformed answers remove that comparison from scoring. One LSP failures receive no matches. The JSON reports all exclusions and changes since sampling.

### Differences that matter

| Language | Other-file refs, same / One / native | P | R | Exact ref sets | Native drift | Ref errors, One / native | Extra refs confirmed / checked | Other target | Unconfirmed |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Go | 39,545 / 40,414 / 42,612 | 97.85% | 92.80% | 68 / 100 | 0 | 0 / 0 | 858 / 903 | 0 | 45 |
| TypeScript | 86,967 / 86,967 / 88,020 | 100.00% | 98.80% | 0 / 100 | 0 | 0 / 0 | 0 / 0 | 0 | 0 |
| Rust | 1,059 / 1,059 / 1,059 | 100.00% | 100.00% | 100 / 100 | 0 | 0 / 0 | 0 / 0 | 0 | 0 |
| Python | 10,803 / 12,729 / 10,890 | 84.87% | 99.20% | 0 / 100 | 0 | 0 / 0 | 1,995 / 2,030 | 0 | 35 |
| Zig | 0 / 1,196 / 0 | 0.00% | — | 11 / 100 | 0 | 0 / 0 | 1,195 / 1,196 | 0 | 1 |
| Lua | 848 / 903 / 945 | 93.91% | 89.74% | 90 / 100 | 0 | 0 / 0 | 0 / 56 | 0 | 56 |
| Dart | 1,733 / 1,790 / 2,021 | 96.82% | 85.75% | 91 / 100 | 0 | 0 / 0 | 67 / 67 | 0 | 0 |
| Groovy | 70 / 97 / 133 | 72.16% | 52.63% | 0 / 52 | 0 | 0 / 48 | 21 / 35 | 0 | 14 |

Other-file references exclude uses in the original caller file. For every additional One LSP reference, a separate native definition request checks whether that position leads to the locked declaration. An empty, ambiguous, external or failed response remains unconfirmed. The reverse check leaves the original precision and recall unchanged.

Kong imports `cjson` at [handler.lua line 59](https://github.com/Kong/kong/blob/b8299857f4e3db3ab29cdcc7859b435909de43a1/kong/plugins/udp-log/handler.lua#L59). The default LuaLS profile points to a same-suffix wrapper registered as `kong.tools.cjson`. Neither `cjson.lua` nor `cjson/init.lua` exists at the project root. The strict LuaLS replay and One LSP both return an empty result for this import. The table above retains the disagreement with default LuaLS. [Inspect the two Lua profiles and evidence](accuracy/lua-path/raw/lua-native.json.gz).

Fresh One LSP sessions mapped all 4,287 additional reference locations back to their original declarations. The native services independently confirmed 4,136 of them. Internal consistency cannot settle the unconfirmed locations.

### Groovy controls

The CodeNarc sample uses 54 named imports and 46 static calls in 529 source files. Groovy Language Server at [347d098](https://github.com/GroovyLanguageServer/groovy-language-server/commit/347d098a928707223ce44b52cc45174a6327a5f3) exceeded 120 seconds on the first references request. The tables and chart use [PR 120](https://github.com/GroovyLanguageServer/groovy-language-server/pull/120), a separate candidate build. Its definitions identify whole declarations. For one internal range, the harness locates the declared name in its header. Raw native starts are also saved. One LSP and all reference positions are scored as returned.

The native server failed 48 of 100 references requests. Only 52 enter the reference score. Separately, [One LSP](accuracy/roundtrip-one/gvy.json.gz) mapped 1,094 of 1,094 reported references back to the expected declarations in a fresh session, including sites excluded from the paired reference score. This measures internal consistency. [Groovy LS](accuracy/roundtrip-native/gvy.json.gz) agreed on 564, returned a different start on 458 and returned no single comparable target on 72.

## Definition safety under edits

Each pair is checked with a fresh caller and with an unrelated file kept open. The unmodified caller, restored caller and reopened target must give exactly the declared location. A changed name or blank target must give no location unless a reviewed declaration survives. The single external Lua module must stay empty at every step. Errors, duplicates, extras and missing in-project definitions fail this gate. At first-sample VS Code query 98, blanking an imported class breaks inference. One LSP abstains. TypeScript recovers the generic constraint's method. This gate requires abstention for that broken import. See the [independent TypeScript replay](../../accuracy/check-typescript-edits.cjs). Searches compare on-demand indexing and full preload. The outline column checks the exact UTF-16 token and a containing declaration range, removal on a blank edit and recovery after undo.

| Project | Positive hits | Correct empty results | Wrong jumps | Errors | Equal searches | Outlines |
| --- | --- | --- | --- | --- | --- | --- |
| Go | 600 | 400 | 0 | 0 | 29 | 100/100 |
| TypeScript | 600 | 400 | 0 | 0 | 29 | 100/100 |
| Rust | 600 | 400 | 0 | 0 | 29 | 100/100 |
| Python | 600 | 400 | 0 | 0 | 29 | 100/100 |
| Zig | 600 | 400 | 0 | 0 | 29 | 100/100 |
| Lua | 594 | 406 | 0 | 0 | 29 | 100/100 |
| Dart | 600 | 400 | 0 | 0 | 29 | 100/100 |
| Groovy | 600 | 400 | 0 | 0 | 29 | 100/100 |

### All built-in languages

A separate small fixture checks a correct call, an unimported decoy, unsaved edits, a negative diagnostic and recovery, references, hover, search, rename, completion, formatting and idempotence. Lua and shell use a syntax error. The others use an argument type mismatch. Each language gets a fresh process and 120 edits. File counts and the estimated index bytes must stay stable when the same text recurs. These bounded checks cannot exclude a long-running leak. They do not establish compiler-level equivalence.

| Language | Checks | Edits | Diagnostic code | Peak RSS (MiB) | Processes |
| --- | --- | --- | --- | --- | --- |
| c | 25 / 25 | 120 | native.argument | 29.95 | 1 |
| cpp | 25 / 25 | 120 | native.argument | 30.20 | 1 |
| csharp | 25 / 25 | 120 | CS1503 | 30.99 | 1 |
| dart | 25 / 25 | 120 | dart.argument | 28.50 | 1 |
| go | 25 / 25 | 120 | go.type | 28.20 | 1 |
| groovy | 25 / 25 | 120 | jvm.argument | 28.89 | 1 |
| java | 25 / 25 | 120 | jvm.argument | 27.79 | 1 |
| javascript | 25 / 25 | 120 | TS2345 | 58.53 | 1 |
| kotlin | 25 / 25 | 120 | jvm.argument | 28.61 | 1 |
| lua | 25 / 25 | 120 | syntax | 27.68 | 1 |
| php | 25 / 25 | 120 | php.argument | 29.08 | 1 |
| python | 25 / 25 | 120 | reportArgumentType | 28.46 | 1 |
| rust | 25 / 25 | 120 | E0308 | 410.59 | 1 |
| scala | 25 / 25 | 120 | jvm.argument | 29.66 | 1 |
| shellscript | 25 / 25 | 120 | syntax | 28.03 | 1 |
| typescript | 25 / 25 | 120 | TS2345 | 61.02 | 1 |
| zig | 25 / 25 | 120 | zig.argument | 28.96 | 1 |

## Second navigation sample

A second seed (20270101) selected another 100 cross-file queries in each pinned source tree. These inputs helped identify defects and are now regression cases. The two samples overlap. Together they span 1,509 unique caller positions and 1,263 distinct target positions. All counts below use the second sample only. Both close and retained sessions contribute to the edit columns. The default and strict Lua module paths are reported separately in the [raw data](second/accuracy).

| Language | Unique callers across both | Definition agreement | References, same / One / native | Reference errors, One / native | Extra ref reverse checks, native | Expected hits | Expected empty | Outlines |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Go | 200 | 100/100 | 38,131 / 38,329 / 38,368 | 0 / 0 | 146/198 | 600 | 400 | 100/100 |
| TypeScript | 200 | 100/100 | 87,877 / 87,877 / 89,195 | 0 / 0 | — | 606 | 394 | 100/100 |
| Rust | 196 | 100/100 | 1,717 / 1,717 / 1,717 | 0 / 0 | — | 600 | 400 | 100/100 |
| Python | 197 | 100/100 | 7,781 / 12,016 / 7,883 | 0 / 0 | 4,224/4,235 | 600 | 400 | 100/100 |
| Zig | 190 | 100/100 | 338 / 1,599 / 338 | 0 / 0 | 1,259/1,261 | 600 | 400 | 100/100 |
| Lua | 184 | 99/100 | 1,114 / 1,157 / 1,213 | 0 / 0 | 0/43 | 594 | 406 | 100/100 |
| Dart | 194 | 100/100 | 2,212 / 2,300 / 2,767 | 0 / 0 | 88/88 | 600 | 400 | 100/100 |
| Groovy | 148 | 100/100 | 137 / 174 / 207 | 0 / 47 | 21/37 | 600 | 400 | 100/100 |

The expected hits include 6 replies to edited declarations. For VS Code query 57 (zero-based), TypeScript 5.9.3 selects the explicitly declared interface when a narrowing class is blank. Query 93 resolves `provideInlayHints` to its local method after a name change or when its interface is blank. Treating every edit as a missing symbol would flag 6 jumps. The [reviewed targets](../../accuracy/edit-targets.json) require the exact surviving declaration. The [close](second/strict/close/summary/ts.json) and [retain](second/strict/retain/summary/ts.json) summaries retain both counts.

### Dart reference starts

In Pub the first and second samples contain 67 and 88 unmatched pairs separated by one UTF-16 column on the same line of the same query (155 pairs in total). For example, at [Pubspec.parse](https://github.com/dart-lang/pub/blob/6e13d03a741ea3242dda7e7a3d25ad5acbbeae9e/lib/src/command/add.dart#L282), the Dart server starts the reference at the dot and One LSP at the name. The [reverse definition lookup](accuracy/reverse/dart.json.gz) checks the name. Proximity alone does not establish that two ranges have the same binding. Every offset difference stays in the original score.

### Zig reference scope

In the complete ZLS checkout the benchmark disables the compiler and project builds. ZLS 0.17.1 skips the search for dependants of an unresolved build and found only same-file references in this setup. A [separate replay](../../accuracy/README.md) opens all 41 Zig documents from the same source subtree without the ancestor build file. Each server starts a fresh session. The table shows reference locations across all 100 queries in each sample. It does not change the main scores or measure a configured Zig build.

| Source-only sample | All, same / One / ZLS | Other files, same / One / ZLS | Identical complete sets |
| --- | --- | --- | --- |
| First | 1,566 / 1,567 / 1,566 | 1,195 / 1,196 / 1,195 | 99 / 100 |
| Second | 1,597 / 1,599 / 1,597 | 1,259 / 1,261 / 1,259 | 98 / 100 |

## Which Go declaration does a reference use?

Across both Kubernetes samples (200 queries), a separate `go/types` run bound all 84,390 One LSP direct references to their expected declarations. Counts are query–position pairs. The two samples can overlap. This check covers the union of returned sites and cannot find uses omitted by both servers.

| Position set | Pairs | What was checked |
| --- | --- | --- |
| Both reference replies | 83,289 | Same declaration |
| One LSP references only | 1,101 | Same declaration |
| gopls references only | 3,304 | 0 bound to the queried declaration |
| Also in One LSP associated calls | 3,166 | Subset of the gopls-only row with statically compatible receivers |
| Different generic arguments | 138 | A different instantiation satisfies the interface |
| Associated calls outside both reference replies | 491 | Compatible receivers, distinct declarations |

We requested `oneLsp/impact` on the 27 queries with additional gopls locations. 27 responses marked the result incomplete. Type compatibility does not prove a call will execute at runtime. No related calls are added to direct references or to the native agreement score.

[Reproduce the check](../../README.md#independent-go-bindings) · [Type checks and impact replies](go-bindings.json.gz)

## Additional navigation probes

These probes extend the mutation tests and stay outside the eight-project agreement score.

**Groovy.** 106 calls and imports in CodeNarc ran with on-demand indexing and preloading in both workspace and read-only snapshot sessions. The server followed a moved declaration, rejected nonexistent names and lost bindings, and recovered after changes. All 3,392 location checks passed. [Responses](extra/codenarc)

**C++ in [Abseil](https://github.com/abseil/abseil-cpp/tree/d9e4955c65cd4367dd6bf46f4ccb8cd3d100540b).** Fresh clangd 19.1.7 sessions reproduced 115 of 119 original targets. Clang marked 6 calls inactive. For 7 calls with separate bodies, opening the source file changed the native definition from a prototype to a body. This changes 6 expectations from the original sample. The historical query list and edit sequence remain available for inspection.

| Inputs | Active sites | Missed | Inactive empty | Empty edits | Header fallback | Body and declaration checks |
| --- | --- | --- | --- | --- | --- | --- |
| Include root + C++17 | 90 / 113 | 23 | 6 / 6 | 237 / 237 | 1 / 1 | 42 / 42 |
| Plus measured inputs | 113 / 113 | 0 | 6 / 6 | 237 / 237 | 1 / 1 | 42 / 42 |

Each row is the result in each indexing mode. Active calls must resolve to the exact position before edits, after restoring the spelling and after reverting the target buffer. Inactive calls must stay empty throughout. Blanking a body can leave a valid declaration. The last column separately checks definition and declaration when opening, clearing and restoring each body.

The second row requires 49 independently verified inputs, including initial macro states. One LSP does not execute a compiler or automatically discover these settings. Under the unmodified historical rules the first row passes all five steps on 83 / 119 sites. [Responses](extra/abseil) · [Method and commands](../../accuracy/README.md#additional-projects)

## Repeated edits with distinct text

Each language gets a separate two-file example and an unrelated declaration. 12,000 new revisions per language vary a numeric argument and a fixed-length revision comment. After every change, the definition must still be exact. Each server exposes its loaded file count, estimated index size and memory every fourth edit. Repeated argument values must have identical index estimates and file counts. No garbage collection is forced.

Values are MiB. Triples show medians for edits 2,401–3,600, 6,601–7,800 and 10,801–12,000. Go live bytes describe the last GC, and the Rust column tracks allocations in the linked engine. Peak RSS takes the maximum of status and external process samples. Allocator retention and mappings also contribute to RSS. This test cannot rule out all leaks.

| Language | RSS | Go live | Rust live | Peak RSS | Go GC cycles |
| --- | --- | --- | --- | --- | --- |
| c | 31.29 / 31.53 / 31.44 | 1.68 / 1.70 / 1.67 | — | 32.45 | 131 |
| cpp | 31.18 / 31.36 / 31.62 | 1.65 / 1.67 / 1.71 | — | 32.15 | 145 |
| csharp | 31.68 / 31.56 / 31.57 | 1.57 / 1.58 / 1.60 | — | 32.38 | 147 |
| dart | 30.01 / 30.51 / 30.79 | 1.57 / 1.58 / 1.58 | — | 31.29 | 134 |
| go | 29.40 / 29.65 / 29.71 | 1.61 / 1.58 / 1.58 | — | 30.26 | 232 |
| groovy | 30.24 / 30.64 / 30.59 | 1.63 / 1.61 / 1.64 | — | 31.19 | 134 |
| java | 29.23 / 29.21 / 29.38 | 1.57 / 1.59 / 1.58 | — | 29.93 | 118 |
| javascript | 40.18 / 40.45 / 40.84 | 3.10 / 3.05 / 3.09 | — | 63.30 | 89 |
| kotlin | 30.08 / 30.17 / 30.23 | 1.55 / 1.57 / 1.56 | — | 30.73 | 107 |
| lua | 29.38 / 29.59 / 29.86 | 1.56 / 1.56 / 1.60 | — | 30.27 | 133 |
| php | 30.12 / 30.61 / 30.64 | 1.60 / 1.58 / 1.61 | — | 31.11 | 112 |
| python | 30.04 / 30.55 / 30.71 | 1.56 / 1.56 / 1.57 | — | 31.05 | 115 |
| rust | 401.65 / 402.31 / 402.75 | 1.57 / 1.59 / 1.59 | 96.58 / 96.56 / 96.57 | 407.67 | 116 |
| scala | 31.17 / 31.26 / 31.51 | 1.59 / 1.59 / 1.61 | — | 32.04 | 112 |
| shellscript | 30.55 / 30.88 / 30.88 | 1.56 / 1.56 / 1.54 | — | 31.32 | 89 |
| typescript | 73.63 / 78.84 / 79.17 | 21.71 / 21.86 / 21.71 | — | 79.17 | 12 |
| zig | 29.53 / 30.18 / 30.08 | 1.55 / 1.55 / 1.57 | — | 30.74 | 131 |

A longer run used 120,000 new revisions each for TypeScript and Rust. The two values in each cell compare medians from edits 96,001–108,000 and 108,001–120,000. The figures are for small files in fresh processes. They do not estimate the cost of a large workspace.

| Language | RSS | Go live | Rust live | Peak RSS | Go GC cycles |
| --- | --- | --- | --- | --- | --- |
| typescript | 81.28 / 81.29 | 21.83 / 21.77 | — | 81.30 | 112 |
| rust | 296.41 / 296.46 | 1.60 / 1.59 | 99.03 / 99.04 | 298.51 | 1167 |

## Keeping a second client connected

Client A opens [Apache Kafka](https://github.com/apache/kafka/tree/84caaa6e9da06435411510a81fa321d4f99c351f) and a Java project Y. Client B keeps Y and Z open. In each round A follows a Scala import into Java and queries 11,784 references. The test checks for the known Scala use. This count describes the workload, not the accuracy of every reference.

The same daemon handles every round. The client never requests a collection. We record RSS after the reply, at the first check with released files and a completed GC at least two seconds after disconnect, and two seconds later. Returning pages to the OS can outlast GC. Only the last reading tests retention. Values are MiB for the daemon alone. Live heap refers to Go's last completed collection.

| Round | A disconnects | Resident files | RSS active → early → final | Live heap after | Sample times (s) |
| --- | --- | --- | --- | --- | --- |
| 1 | Shutdown | 5,584 → 2 | 934.42 → 85.25 → 85.25 | 4.65 | 2.18 / 4.48 |
| 2 | Socket lost | 5,584 → 2 | 874.85 → 87.55 → 87.55 | 4.66 | 2.17 / 4.28 |
| 3 | Owner exited | 5,584 → 2 | 931.12 → 495.11 → 86.34 | 4.65 | 2.18 / 5.04 |
| 4 | Shutdown | 5,584 → 2 | 892.29 → 86.35 → 86.35 | 4.65 | 2.02 / 5.35 |
| 5 | Socket lost | 5,584 → 2 | 851.91 → 86.30 → 86.31 | 4.65 | 2.58 / 4.66 |
| 6 | Owner exited | 5,584 → 2 | 880.04 → 86.26 → 86.27 | 4.66 | 2.14 / 4.15 |
| 7 | Shutdown | 5,584 → 2 | 933.64 → 85.05 → 85.06 | 2.03 | 2.26 / 5.31 |
| 8 | Socket lost | 5,584 → 2 | 843.53 → 87.62 → 87.63 | 4.66 | 2.22 / 5.52 |
| 9 | Owner exited | 5,584 → 2 | 910.13 → 86.17 → 86.17 | 4.66 | 2.03 / 4.13 |
| 10 | Shutdown | 5,584 → 2 | 900.77 → 86.31 → 86.31 | 4.66 | 2.37 / 4.44 |
| 11 | Socket lost | 5,584 → 2 | 880.74 → 86.38 → 86.38 | 4.66 | 2.25 / 4.90 |
| 12 | Owner exited | 5,584 → 2 | 874.54 → 86.21 → 86.09 | 4.65 | 2.12 / 4.64 |
| 13 | Shutdown | 5,584 → 2 | 874.43 → 86.05 → 86.06 | 4.66 | 2.59 / 4.64 |
| 14 | Socket lost | 5,584 → 2 | 938.47 → 86.14 → 86.14 | 4.66 | 2.31 / 4.39 |
| 15 | Owner exited | 5,584 → 2 | 856.13 → 86.25 → 86.25 | 4.66 | 2.19 / 4.26 |

After each disconnect both of B’s jumps still worked. Closing B released the remaining two scans. The service exited after 30.46 seconds. These samples cannot exclude slower growth. [Raw counters](service/kafka.json) · [Test and assertions](../../../integration/test/kafka-service.js)

## Memory during the navigation comparison

This is the 100-definition and 100-reference replay per project, one server at a time. Target sampling interval is 75 ms. The table below separates this run from the concurrent editing workload. Tokio uses all Cargo targets and features with build scripts and procedural macros disabled. The listed process count is the maximum observed across the full server tree.

| Language | Peak MiB, One / native | Steady MiB, One / native | Processes, One / native |
| --- | --- | --- | --- |
| Go | 1,742.41 / 5,409.32 | 1,614.23 / 5,409.32 | 1 / 6 |
| TypeScript | 612.61 / 3,851.99 | 500.34 / 3,740.81 | 1 / 4 |
| Rust | 1,060.66 / 1,712.44 | 1,060.66 / 1,712.44 | 1 / 6 |
| Python | 281.55 / 2,278.23 | 281.55 / 2,278.23 | 1 / 2 |
| Zig | 94.73 / 26.85 | 90.50 / 26.85 | 1 / 1 |
| Lua | 125.19 / 1,044.79 | 125.19 / 1,044.79 | 1 / 1 |
| Dart | 93.16 / 249.37 | 93.16 / 222.02 | 1 / 1 |
| Groovy | 52.92 / 1,243.94 | 52.92 / 1,243.94 | 1 / 1 |

## Concurrent workload

There were 3 paired cold/warm trials per side. Both processes restart for each trial. A cold run uses empty server cache directories. The warm run reuses those directories. Both retain compiler dependencies and the operating system page cache. Each trial opens 20 files, applies 50 live edits, then issues 100 requests per operation with up to eight requests in flight. Mixed runs put separate projects in one multi-root session or in concurrent native servers, sharing the same total request budget.

TTFR measures time from sending `initialize` through the first verified definition. A mixed run waits for all roots. A dash marks a missing measurement or an incomplete set of hits. RSS sums every live server process and its descendants at each sample. Shared pages can appear more than once and short spikes can fall between samples. The target interval is 50 ms. Steady RSS is the median between two and four seconds after the workload. The main figures are medians across runs. Max RSS and process counts are maxima.

### Cold start

| Workload | Server | TTFR ms | TTFR per run (ms) | Peak MiB | Steady MiB | Max MiB | Processes |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Kubernetes · Go | One LSP | 711.77 | 711.77 / 1,030.38 / 578.39 | 1,510.02 | 1,510.02 | 1,519.11 | 1 |
| Kubernetes · Go | Native | 25,354.96 | 25,354.96 / 36,395.90 / 16,549.71 | 5,896.48 | 5,787.38 | 6,001.41 | 6 |
| VS Code · TypeScript | One LSP | 145.50 | 79.88 / 1,013.79 / 145.50 | 490.09 | 430.00 | 509.38 | 1 |
| VS Code · TypeScript | Native | 32,801.72 | 26,422.46 / 33,104.69 / 32,801.72 | 3,195.78 | 3,149.63 | 3,196.39 | 4 |
| Tokio · Rust | One LSP | 14,474.47 | 14,771.72 / 14,474.47 / 11,457.53 | 1,069.96 | 1,069.96 | 1,075.06 | 1 |
| Tokio · Rust | Native | 26,391.92 | 29,814.97 / 19,328.82 / 26,391.92 | 1,682.80 | 1,682.80 | 1,695.94 | 6 |
| Django · Python | One LSP | 118.98 | 127.57 / 118.08 / 118.98 | 388.50 | 370.11 | 392.65 | 1 |
| Django · Python | Native | 3,249.98 | 3,249.98 / 3,779.77 / 2,756.90 | 2,864.00 | 2,830.52 | 2,866.53 | 2 |
| ZLS · Zig | One LSP | 198.92 | 153.05 / 287.53 / 198.92 | 105.44 | 104.52 | 105.76 | 1 |
| ZLS · Zig | Native | 109.54 | 109.54 / 28.47 / 126.11 | 30.00 | 30.00 | 30.76 | 1 |
| Kong · Lua | One LSP | 79.99 | 79.99 / 92.43 / 61.80 | 130.85 | 130.85 | 133.54 | 1 |
| Kong · Lua | Native | 22,961.13 | 35,010.03 / 17,014.47 / 22,961.13 | 734.89 | 734.89 | 762.95 | 1 |
| Pub · Dart | One LSP | 240.84 | 363.55 / 240.84 / 205.47 | 98.86 | 97.66 | 99.03 | 1 |
| Pub · Dart | Native | 5,204.70 | 5,204.70 / 6,150.49 / 1,737.94 | 449.19 | 449.19 | 449.67 | 1 |
| CodeNarc · Groovy (PR 120) | One LSP | 43.98 | 43.98 / 22.55 / 44.39 | 63.73 | 62.57 | 64.87 | 1 |
| CodeNarc · Groovy (PR 120) | Native | 13,044.64 | 17,862.83 / 13,044.64 / 11,260.85 | 1,194.84 | 1,180.86 | 1,417.05 | 1 |
| Go + TS + Rust + Python | One LSP | 12,547.40 | 16,566.51 / 12,547.40 / 12,102.17 | 1,414.36 | 1,284.62 | 1,438.69 | 1 |
| Go + TS + Rust + Python | Native | 49,954.24 | 61,401.02 / 49,954.24 / 40,134.41 | 12,732.41 | 12,711.92 | 12,748.62 | 14 |
| Zig + Lua + Dart + Groovy | One LSP | 221.31 | 379.73 / 200.66 / 221.31 | 268.54 | 268.54 | 279.46 | 1 |
| Zig + Lua + Dart + Groovy | Native | 74,175.05 | 96,222.37 / 74,175.05 / 67,068.25 | 2,866.13 | 2,866.13 | 3,036.52 | 4 |

### Warm start

| Workload | Server | TTFR ms | TTFR per run (ms) | Peak MiB | Steady MiB | Max MiB | Processes |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Kubernetes · Go | One LSP | 1,792.88 | 2,056.37 / 599.62 / 1,792.88 | 1,451.81 | 1,451.81 | 1,480.44 | 1 |
| Kubernetes · Go | Native | 35,442.55 | 44,307.57 / 35,442.55 / 24,245.65 | 1,771.25 | 1,771.24 | 1,815.37 | 6 |
| VS Code · TypeScript | One LSP | 188.18 | 933.28 / 188.18 / 80.51 | 463.25 | 354.27 | 478.24 | 1 |
| VS Code · TypeScript | Native | 42,489.81 | 51,495.69 / 42,489.81 / 35,044.83 | 3,185.23 | 3,092.87 | 3,204.76 | 4 |
| Tokio · Rust | One LSP | 11,862.15 | 11,397.00 / 13,233.35 / 11,862.15 | 1,251.79 | 1,056.21 | 1,257.31 | 1 |
| Tokio · Rust | Native | 18,544.54 | 18,544.54 / 20,738.35 / 12,793.28 | 1,685.11 | 1,685.11 | 1,701.25 | 6 |
| Django · Python | One LSP | 165.76 | 168.39 / 130.43 / 165.76 | 346.05 | 307.79 | 355.37 | 1 |
| Django · Python | Native | 2,934.83 | 2,934.83 / 6,789.05 / 1,342.71 | 2,859.54 | 2,826.41 | 2,869.16 | 2 |
| ZLS · Zig | One LSP | 75.04 | 78.36 / 75.04 / 40.51 | 107.02 | 107.02 | 116.62 | 1 |
| ZLS · Zig | Native | 165.52 | 42.70 / 174.32 / 165.52 | 29.82 | 29.82 | 30.45 | 1 |
| Kong · Lua | One LSP | 47.77 | 61.86 / 40.67 / 47.77 | 118.86 | 118.86 | 119.18 | 1 |
| Kong · Lua | Native | 18,493.65 | 18,493.65 / 25,013.81 / 14,194.79 | 755.91 | 755.91 | 1,002.75 | 1 |
| Pub · Dart | One LSP | 54.36 | 54.36 / 47.17 / 134.17 | 83.36 | 83.36 | 87.65 | 1 |
| Pub · Dart | Native | 968.55 | 968.55 / 961.95 / 1,914.45 | 253.81 | 248.31 | 326.34 | 1 |
| CodeNarc · Groovy (PR 120) | One LSP | 63.56 | 40.18 / 66.27 / 63.56 | 64.92 | 64.44 | 66.31 | 1 |
| CodeNarc · Groovy (PR 120) | Native | 16,788.08 | 28,213.26 / 16,788.08 / 15,440.55 | 1,379.18 | 1,369.45 | 1,711.28 | 1 |
| Go + TS + Rust + Python | One LSP | 14,033.95 | 14,529.82 / 13,508.78 / 14,033.95 | 1,383.54 | 1,246.24 | 1,415.12 | 1 |
| Go + TS + Rust + Python | Native | 98,495.90 | 111,018.75 / 98,495.90 / 90,442.61 | 8,209.29 | 8,208.41 | 8,430.19 | 13 |
| Zig + Lua + Dart + Groovy | One LSP | 183.76 | 94.68 / 320.17 / 183.76 | 244.21 | 244.21 | 248.56 | 1 |
| Zig + Lua + Dart + Groovy | Native | 25,847.11 | 25,847.11 / 29,706.03 / 25,734.38 | 2,580.77 | 2,548.63 | 2,642.12 | 4 |

### Request latency and result quality

All times are milliseconds. Percentiles use nearest ranks pooled over runs. Response times include empty and mismatched replies. Errors and timeouts have separate counts. The verified column uses successful results only. Subsets can differ. Definitions require the unique frozen target, references must include the known caller when queried from its declaration, outlines must contain a document symbol, and workspace results must include the expected name and file. Edit latency ends when the outline shows the marker for the new version. It says nothing about when background type checking finishes.

#### Kubernetes · Go

| Cache | Operation | Server | Verified / sent | Empty / mismatch | Errors / timeouts | Response P50 / P95 / P99 | Verified P50 / P95 / P99 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| cold | Definition | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 87.41 / 3,273.50 / 26,833.56 | 87.41 / 3,273.50 / 26,833.56 |
| cold | Definition | Native | 300 / 300 | 0 / 0 | 0 / 0 | 246.48 / 2,096.46 / 34,547.57 | 246.48 / 2,096.46 / 34,547.57 |
| cold | References | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 131.18 / 4,961.73 / 26,892.84 | 131.18 / 4,961.73 / 26,892.84 |
| cold | References | Native | 300 / 300 | 0 / 0 | 0 / 0 | 422.26 / 2,533.80 / 34,983.75 | 422.26 / 2,533.80 / 34,983.75 |
| cold | Outline | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 130.78 / 347.87 / 485.93 | 130.78 / 347.87 / 485.93 |
| cold | Outline | Native | 300 / 300 | 0 / 0 | 0 / 0 | 321.96 / 1,868.71 / 5,249.05 | 321.96 / 1,868.71 / 5,249.05 |
| cold | Workspace symbols | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 215.51 / 522.76 / 893.66 | 215.51 / 522.76 / 893.66 |
| cold | Workspace symbols | Native | 256 / 300 | 0 / 44 | 0 / 0 | 552.95 / 3,388.13 / 5,439.99 | 507.25 / 3,704.71 / 8,239.81 |
| cold | Edit → outline | One LSP | 150 / 150 | 0 / 0 | 0 / 0 | 2.69 / 12.88 / 22.18 | 2.69 / 12.88 / 22.18 |
| cold | Edit → outline | Native | 150 / 150 | 0 / 0 | 0 / 0 | 6.91 / 18.70 / 24.96 | 6.91 / 18.70 / 24.96 |
| warm | Definition | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 91.97 / 3,281.04 / 29,673.67 | 91.97 / 3,281.04 / 29,673.67 |
| warm | Definition | Native | 300 / 300 | 0 / 0 | 0 / 0 | 122.73 / 5,777.62 / 11,931.22 | 122.73 / 5,777.62 / 11,931.22 |
| warm | References | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 136.31 / 4,077.61 / 29,720.96 | 136.31 / 4,077.61 / 29,720.96 |
| warm | References | Native | 300 / 300 | 0 / 0 | 0 / 0 | 209.92 / 6,013.06 / 12,011.18 | 209.92 / 6,013.06 / 12,011.18 |
| warm | Outline | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 95.52 / 282.49 / 401.94 | 95.52 / 282.49 / 401.94 |
| warm | Outline | Native | 300 / 300 | 0 / 0 | 0 / 0 | 277.73 / 1,068.71 / 2,589.10 | 277.73 / 1,068.71 / 2,589.10 |
| warm | Workspace symbols | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 158.17 / 423.16 / 632.58 | 158.17 / 423.16 / 632.58 |
| warm | Workspace symbols | Native | 258 / 300 | 0 / 42 | 0 / 0 | 487.50 / 1,583.43 / 2,932.99 | 445.49 / 1,442.21 / 2,932.99 |
| warm | Edit → outline | One LSP | 150 / 150 | 0 / 0 | 0 / 0 | 2.74 / 6.83 / 12.50 | 2.74 / 6.83 / 12.50 |
| warm | Edit → outline | Native | 150 / 150 | 0 / 0 | 0 / 0 | 18.48 / 106.83 / 748.04 | 18.48 / 106.83 / 748.04 |

#### VS Code · TypeScript

| Cache | Operation | Server | Verified / sent | Empty / mismatch | Errors / timeouts | Response P50 / P95 / P99 | Verified P50 / P95 / P99 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| cold | Definition | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 160.25 / 3,560.18 / 13,555.88 | 160.25 / 3,560.18 / 13,555.88 |
| cold | Definition | Native | 300 / 300 | 0 / 0 | 0 / 0 | 237.48 / 1,999.22 / 8,750.83 | 237.48 / 1,999.22 / 8,750.83 |
| cold | References | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 266.92 / 13,359.22 / 29,075.08 | 266.92 / 13,359.22 / 29,075.08 |
| cold | References | Native | 300 / 300 | 0 / 0 | 0 / 0 | 511.99 / 3,034.11 / 11,794.31 | 511.99 / 3,034.11 / 11,794.31 |
| cold | Outline | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 34.52 / 207.70 / 3,014.12 | 34.52 / 207.70 / 3,014.12 |
| cold | Outline | Native | 300 / 300 | 0 / 0 | 0 / 0 | 29.16 / 153.79 / 231.80 | 29.16 / 153.79 / 231.80 |
| cold | Workspace symbols | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 47.56 / 283.82 / 5,459.61 | 47.56 / 283.82 / 5,459.61 |
| cold | Workspace symbols | Native | 300 / 300 | 0 / 0 | 0 / 0 | 2,651.34 / 6,332.17 / 7,591.91 | 2,651.34 / 6,332.17 / 7,591.91 |
| cold | Edit → outline | One LSP | 150 / 150 | 0 / 0 | 0 / 0 | 10.57 / 57.69 / 99.02 | 10.57 / 57.69 / 99.02 |
| cold | Edit → outline | Native | 150 / 150 | 0 / 0 | 0 / 0 | 9.41 / 23.28 / 32.39 | 9.41 / 23.28 / 32.39 |
| warm | Definition | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 151.23 / 2,668.84 / 10,774.16 | 151.23 / 2,668.84 / 10,774.16 |
| warm | Definition | Native | 300 / 300 | 0 / 0 | 0 / 0 | 219.43 / 1,439.38 / 6,758.78 | 219.43 / 1,439.38 / 6,758.78 |
| warm | References | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 262.75 / 10,500.06 / 22,937.63 | 262.75 / 10,500.06 / 22,937.63 |
| warm | References | Native | 300 / 300 | 0 / 0 | 0 / 0 | 426.65 / 2,369.61 / 8,428.15 | 426.65 / 2,369.61 / 8,428.15 |
| warm | Outline | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 31.23 / 171.39 / 857.64 | 31.23 / 171.39 / 857.64 |
| warm | Outline | Native | 300 / 300 | 0 / 0 | 0 / 0 | 28.38 / 149.13 / 182.23 | 28.38 / 149.13 / 182.23 |
| warm | Workspace symbols | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 37.53 / 214.78 / 1,508.87 | 37.53 / 214.78 / 1,508.87 |
| warm | Workspace symbols | Native | 300 / 300 | 0 / 0 | 0 / 0 | 2,638.66 / 6,257.67 / 8,836.00 | 2,638.66 / 6,257.67 / 8,836.00 |
| warm | Edit → outline | One LSP | 150 / 150 | 0 / 0 | 0 / 0 | 5.90 / 22.25 / 36.07 | 5.90 / 22.25 / 36.07 |
| warm | Edit → outline | Native | 150 / 150 | 0 / 0 | 0 / 0 | 8.09 / 30.07 / 53.09 | 8.09 / 30.07 / 53.09 |

#### Tokio · Rust

| Cache | Operation | Server | Verified / sent | Empty / mismatch | Errors / timeouts | Response P50 / P95 / P99 | Verified P50 / P95 / P99 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| cold | Definition | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 27.87 / 1,275.13 / 3,823.03 | 27.87 / 1,275.13 / 3,823.03 |
| cold | Definition | Native | 300 / 300 | 0 / 0 | 0 / 0 | 8.80 / 273.98 / 4,193.68 | 8.80 / 273.98 / 4,193.68 |
| cold | References | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 61.37 / 2,865.97 / 7,941.20 | 61.37 / 2,865.97 / 7,941.20 |
| cold | References | Native | 300 / 300 | 0 / 0 | 0 / 0 | 30.28 / 1,123.73 / 4,581.72 | 30.28 / 1,123.73 / 4,581.72 |
| cold | Outline | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 22.98 / 58.31 / 81.21 | 22.98 / 58.31 / 81.21 |
| cold | Outline | Native | 300 / 300 | 0 / 0 | 0 / 0 | 9.93 / 24.69 / 37.87 | 9.93 / 24.69 / 37.87 |
| cold | Workspace symbols | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 24.29 / 60.34 / 81.94 | 24.29 / 60.34 / 81.94 |
| cold | Workspace symbols | Native | 135 / 300 | 0 / 165 | 0 / 0 | 22.82 / 64.91 / 2,360.16 | 25.24 / 114.31 / 2,360.16 |
| cold | Edit → outline | One LSP | 150 / 150 | 0 / 0 | 0 / 0 | 11.51 / 26.46 / 41.77 | 11.51 / 26.46 / 41.77 |
| cold | Edit → outline | Native | 150 / 150 | 0 / 0 | 0 / 0 | 14.32 / 55.51 / 141.38 | 14.32 / 55.51 / 141.38 |
| warm | Definition | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 26.76 / 1,464.98 / 3,079.99 | 26.76 / 1,464.98 / 3,079.99 |
| warm | Definition | Native | 300 / 300 | 0 / 0 | 0 / 0 | 7.19 / 347.23 / 1,191.25 | 7.19 / 347.23 / 1,191.25 |
| warm | References | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 62.15 / 2,659.69 / 3,427.24 | 62.15 / 2,659.69 / 3,427.24 |
| warm | References | Native | 300 / 300 | 0 / 0 | 0 / 0 | 18.71 / 838.71 / 1,542.95 | 18.71 / 838.71 / 1,542.95 |
| warm | Outline | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 21.77 / 59.25 / 87.51 | 21.77 / 59.25 / 87.51 |
| warm | Outline | Native | 300 / 300 | 0 / 0 | 0 / 0 | 11.35 / 26.56 / 42.08 | 11.35 / 26.56 / 42.08 |
| warm | Workspace symbols | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 22.72 / 59.82 / 88.25 | 22.72 / 59.82 / 88.25 |
| warm | Workspace symbols | Native | 135 / 300 | 0 / 165 | 0 / 0 | 28.78 / 96.55 / 2,146.65 | 33.48 / 118.30 / 2,156.98 |
| warm | Edit → outline | One LSP | 150 / 150 | 0 / 0 | 0 / 0 | 10.60 / 18.55 / 33.47 | 10.60 / 18.55 / 33.47 |
| warm | Edit → outline | Native | 150 / 150 | 0 / 0 | 0 / 0 | 11.55 / 52.97 / 124.30 | 11.55 / 52.97 / 124.30 |

#### Django · Python

| Cache | Operation | Server | Verified / sent | Empty / mismatch | Errors / timeouts | Response P50 / P95 / P99 | Verified P50 / P95 / P99 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| cold | Definition | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 37.05 / 1,219.35 / 3,123.40 | 37.05 / 1,219.35 / 3,123.40 |
| cold | Definition | Native | 300 / 300 | 0 / 0 | 0 / 0 | 4.23 / 1,136.76 / 3,020.16 | 4.23 / 1,136.76 / 3,020.16 |
| cold | References | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 62.59 / 2,629.77 / 4,166.56 | 62.59 / 2,629.77 / 4,166.56 |
| cold | References | Native | 273 / 300 | 0 / 27 | 0 / 0 | 478.81 / 5,453.72 / 15,041.05 | 485.41 / 6,413.54 / 15,086.47 |
| cold | Outline | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 51.31 / 563.85 / 5,275.68 | 51.31 / 563.85 / 5,275.68 |
| cold | Outline | Native | 300 / 300 | 0 / 0 | 0 / 0 | 4,490.54 / 9,455.22 / 11,475.65 | 4,490.54 / 9,455.22 / 11,475.65 |
| cold | Workspace symbols | One LSP | 273 / 300 | 0 / 27 | 0 / 0 | 81.72 / 714.26 / 5,276.03 | 72.85 / 654.05 / 5,276.03 |
| cold | Workspace symbols | Native | 273 / 300 | 0 / 27 | 0 / 0 | 6,075.73 / 10,794.05 / 13,892.09 | 5,683.84 / 11,113.08 / 15,017.38 |
| cold | Edit → outline | One LSP | 150 / 150 | 0 / 0 | 0 / 0 | 33.70 / 89.65 / 119.96 | 33.70 / 89.65 / 119.96 |
| cold | Edit → outline | Native | 150 / 150 | 0 / 0 | 0 / 0 | 20.45 / 65.96 / 276.23 | 20.45 / 65.96 / 276.23 |
| warm | Definition | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 28.91 / 286.09 / 1,101.71 | 28.91 / 286.09 / 1,101.71 |
| warm | Definition | Native | 300 / 300 | 0 / 0 | 0 / 0 | 2.77 / 682.29 / 4,427.89 | 2.77 / 682.29 / 4,427.89 |
| warm | References | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 44.77 / 411.69 / 1,166.61 | 44.77 / 411.69 / 1,166.61 |
| warm | References | Native | 273 / 300 | 0 / 27 | 0 / 0 | 332.99 / 5,100.69 / 14,293.88 | 335.35 / 5,102.34 / 14,298.18 |
| warm | Outline | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 46.41 / 538.88 / 1,893.26 | 46.41 / 538.88 / 1,893.26 |
| warm | Outline | Native | 300 / 300 | 0 / 0 | 0 / 0 | 1,796.80 / 9,304.93 / 11,912.56 | 1,796.80 / 9,304.93 / 11,912.56 |
| warm | Workspace symbols | One LSP | 273 / 300 | 0 / 27 | 0 / 0 | 77.44 / 605.01 / 1,893.78 | 68.79 / 597.13 / 1,894.29 |
| warm | Workspace symbols | Native | 263 / 300 | 10 / 27 | 0 / 0 | 2,991.82 / 10,253.69 / 12,182.91 | 2,996.56 / 10,253.69 / 12,370.82 |
| warm | Edit → outline | One LSP | 150 / 150 | 0 / 0 | 0 / 0 | 26.47 / 79.81 / 109.25 | 26.47 / 79.81 / 109.25 |
| warm | Edit → outline | Native | 150 / 150 | 0 / 0 | 0 / 0 | 32.84 / 284.29 / 1,633.67 | 32.84 / 284.29 / 1,633.67 |

#### ZLS · Zig

| Cache | Operation | Server | Verified / sent | Empty / mismatch | Errors / timeouts | Response P50 / P95 / P99 | Verified P50 / P95 / P99 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| cold | Definition | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 66.78 / 341.54 / 593.77 | 66.78 / 341.54 / 593.77 |
| cold | Definition | Native | 300 / 300 | 0 / 0 | 0 / 0 | 2.76 / 16.80 / 33.85 | 2.76 / 16.80 / 33.85 |
| cold | References | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 114.74 / 465.01 / 646.60 | 114.74 / 465.01 / 646.60 |
| cold | References | Native | 0 / 300 | 123 / 177 | 0 / 0 | 5.44 / 22.42 / 45.08 | — / — / — |
| cold | Outline | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 48.38 / 179.99 / 224.30 | 48.38 / 179.99 / 224.30 |
| cold | Outline | Native | 300 / 300 | 0 / 0 | 0 / 0 | 4.49 / 18.73 / 30.82 | 4.49 / 18.73 / 30.82 |
| cold | Workspace symbols | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 51.05 / 182.84 / 232.60 | 51.05 / 182.84 / 232.60 |
| cold | Workspace symbols | Native | 282 / 300 | 15 / 3 | 0 / 0 | 3.98 / 20.56 / 73.43 | 4.13 / 21.02 / 74.35 |
| cold | Edit → outline | One LSP | 150 / 150 | 0 / 0 | 0 / 0 | 14.64 / 31.23 / 58.71 | 14.64 / 31.23 / 58.71 |
| cold | Edit → outline | Native | 150 / 150 | 0 / 0 | 0 / 0 | 1.62 / 17.02 / 26.87 | 1.62 / 17.02 / 26.87 |
| warm | Definition | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 63.84 / 214.23 / 337.20 | 63.84 / 214.23 / 337.20 |
| warm | Definition | Native | 300 / 300 | 0 / 0 | 0 / 0 | 1.91 / 39.81 / 198.95 | 1.91 / 39.81 / 198.95 |
| warm | References | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 103.16 / 256.92 / 427.91 | 103.16 / 256.92 / 427.91 |
| warm | References | Native | 0 / 300 | 123 / 177 | 0 / 0 | 4.08 / 54.26 / 181.67 | — / — / — |
| warm | Outline | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 54.71 / 205.57 / 289.91 | 54.71 / 205.57 / 289.91 |
| warm | Outline | Native | 300 / 300 | 0 / 0 | 0 / 0 | 1.76 / 10.54 / 39.85 | 1.76 / 10.54 / 39.85 |
| warm | Workspace symbols | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 56.23 / 211.24 / 307.75 | 56.23 / 211.24 / 307.75 |
| warm | Workspace symbols | Native | 282 / 300 | 15 / 3 | 0 / 0 | 1.76 / 28.45 / 115.94 | 1.82 / 28.89 / 129.61 |
| warm | Edit → outline | One LSP | 150 / 150 | 0 / 0 | 0 / 0 | 14.15 / 21.59 / 25.87 | 14.15 / 21.59 / 25.87 |
| warm | Edit → outline | Native | 150 / 150 | 0 / 0 | 0 / 0 | 1.29 / 6.65 / 13.38 | 1.29 / 6.65 / 13.38 |

#### Kong · Lua

| Cache | Operation | Server | Verified / sent | Empty / mismatch | Errors / timeouts | Response P50 / P95 / P99 | Verified P50 / P95 / P99 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| cold | Definition | One LSP | 276 / 300 | 24 / 0 | 0 / 0 | 30.07 / 87.27 / 4,824.65 | 30.07 / 82.32 / 4,824.65 |
| cold | Definition | Native | 300 / 300 | 0 / 0 | 0 / 0 | 4.76 / 206.40 / 367.58 | 4.76 / 206.40 / 367.58 |
| cold | References | One LSP | 276 / 300 | 24 / 0 | 0 / 0 | 46.00 / 145.64 / 5,960.83 | 45.97 / 128.38 / 5,960.83 |
| cold | References | Native | 300 / 300 | 0 / 0 | 0 / 0 | 212.59 / 1,484.34 / 3,019.41 | 212.59 / 1,484.34 / 3,019.41 |
| cold | Outline | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 21.30 / 71.08 / 100.82 | 21.30 / 71.08 / 100.82 |
| cold | Outline | Native | 300 / 300 | 0 / 0 | 0 / 0 | 3,331.88 / 4,915.01 / 5,986.89 | 3,331.88 / 4,915.01 / 5,986.89 |
| cold | Workspace symbols | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 28.59 / 77.32 / 107.69 | 28.59 / 77.32 / 107.69 |
| cold | Workspace symbols | Native | 300 / 300 | 0 / 0 | 0 / 0 | 3,210.80 / 4,833.92 / 5,836.94 | 3,210.80 / 4,833.92 / 5,836.94 |
| cold | Edit → outline | One LSP | 150 / 150 | 0 / 0 | 0 / 0 | 8.76 / 19.20 / 31.29 | 8.76 / 19.20 / 31.29 |
| cold | Edit → outline | Native | 149 / 150 | 0 / 0 | 0 / 1 | 998.74 / 3,149.74 / 4,482.32 | 998.74 / 3,149.74 / 4,482.32 |
| warm | Definition | One LSP | 276 / 300 | 24 / 0 | 0 / 0 | 21.45 / 160.77 / 287.54 | 21.34 / 157.08 / 302.70 |
| warm | Definition | Native | 300 / 300 | 0 / 0 | 0 / 0 | 4.29 / 205.09 / 311.23 | 4.29 / 205.09 / 311.23 |
| warm | References | One LSP | 276 / 300 | 24 / 0 | 0 / 0 | 36.55 / 236.13 / 313.38 | 35.91 / 230.81 / 320.97 |
| warm | References | Native | 300 / 300 | 0 / 0 | 0 / 0 | 212.22 / 689.30 / 3,661.74 | 212.22 / 689.30 / 3,661.74 |
| warm | Outline | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 18.91 / 63.52 / 90.06 | 18.91 / 63.52 / 90.06 |
| warm | Outline | Native | 300 / 300 | 0 / 0 | 0 / 0 | 3,408.03 / 4,495.58 / 5,089.42 | 3,408.03 / 4,495.58 / 5,089.42 |
| warm | Workspace symbols | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 23.85 / 69.33 / 100.28 | 23.85 / 69.33 / 100.28 |
| warm | Workspace symbols | Native | 300 / 300 | 0 / 0 | 0 / 0 | 3,353.70 / 4,446.42 / 5,000.46 | 3,353.70 / 4,446.42 / 5,000.46 |
| warm | Edit → outline | One LSP | 150 / 150 | 0 / 0 | 0 / 0 | 7.96 / 14.19 / 19.18 | 7.96 / 14.19 / 19.18 |
| warm | Edit → outline | Native | 150 / 150 | 0 / 0 | 0 / 0 | 1,007.92 / 2,359.57 / 3,535.99 | 1,007.92 / 2,359.57 / 3,535.99 |

#### Pub · Dart

| Cache | Operation | Server | Verified / sent | Empty / mismatch | Errors / timeouts | Response P50 / P95 / P99 | Verified P50 / P95 / P99 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| cold | Definition | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 62.75 / 377.13 / 1,460.48 | 62.75 / 377.13 / 1,460.48 |
| cold | Definition | Native | 300 / 300 | 0 / 0 | 0 / 0 | 34.71 / 245.93 / 373.84 | 34.71 / 245.93 / 373.84 |
| cold | References | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 114.01 / 912.70 / 1,579.62 | 114.01 / 912.70 / 1,579.62 |
| cold | References | Native | 246 / 300 | 0 / 54 | 0 / 0 | 67.05 / 1,051.52 / 4,993.49 | 67.33 / 765.25 / 3,413.21 |
| cold | Outline | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 35.27 / 96.55 / 143.60 | 35.27 / 96.55 / 143.60 |
| cold | Outline | Native | 300 / 300 | 0 / 0 | 0 / 0 | 64.33 / 192.75 / 373.07 | 64.33 / 192.75 / 373.07 |
| cold | Workspace symbols | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 37.48 / 99.05 / 147.04 | 37.48 / 99.05 / 147.04 |
| cold | Workspace symbols | Native | 300 / 300 | 0 / 0 | 0 / 0 | 70.77 / 217.67 / 772.61 | 70.77 / 217.67 / 772.61 |
| cold | Edit → outline | One LSP | 150 / 150 | 0 / 0 | 0 / 0 | 11.49 / 57.85 / 78.47 | 11.49 / 57.85 / 78.47 |
| cold | Edit → outline | Native | 150 / 150 | 0 / 0 | 0 / 0 | 457.63 / 1,615.94 / 2,340.49 | 457.63 / 1,615.94 / 2,340.49 |
| warm | Definition | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 36.58 / 111.16 / 255.27 | 36.58 / 111.16 / 255.27 |
| warm | Definition | Native | 300 / 300 | 0 / 0 | 0 / 0 | 10.72 / 182.61 / 974.28 | 10.72 / 182.61 / 974.28 |
| warm | References | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 59.54 / 199.43 / 317.28 | 59.54 / 199.43 / 317.28 |
| warm | References | Native | 246 / 300 | 0 / 54 | 0 / 0 | 17.45 / 312.68 / 974.94 | 16.95 / 256.42 / 975.04 |
| warm | Outline | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 31.77 / 79.29 / 93.60 | 31.77 / 79.29 / 93.60 |
| warm | Outline | Native | 300 / 300 | 0 / 0 | 0 / 0 | 59.47 / 143.22 / 392.56 | 59.47 / 143.22 / 392.56 |
| warm | Workspace symbols | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 32.64 / 79.91 / 94.64 | 32.64 / 79.91 / 94.64 |
| warm | Workspace symbols | Native | 300 / 300 | 0 / 0 | 0 / 0 | 64.10 / 418.13 / 902.90 | 64.10 / 418.13 / 902.90 |
| warm | Edit → outline | One LSP | 150 / 150 | 0 / 0 | 0 / 0 | 8.58 / 17.10 / 30.74 | 8.58 / 17.10 / 30.74 |
| warm | Edit → outline | Native | 150 / 150 | 0 / 0 | 0 / 0 | 651.61 / 2,585.11 / 3,829.22 | 651.61 / 2,585.11 / 3,829.22 |

#### CodeNarc · Groovy (PR 120)

| Cache | Operation | Server | Verified / sent | Empty / mismatch | Errors / timeouts | Response P50 / P95 / P99 | Verified P50 / P95 / P99 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| cold | Definition | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 8.67 / 40.86 / 352.15 | 8.67 / 40.86 / 352.15 |
| cold | Definition | Native | 300 / 300 | 0 / 0 | 0 / 0 | 198.28 / 583.75 / 763.33 | 198.28 / 583.75 / 763.33 |
| cold | References | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 13.63 / 103.27 / 376.20 | 13.63 / 103.27 / 376.20 |
| cold | References | Native | 0 / 300 | 0 / 111 | 189 / 0 | 309.67 / 720.06 / 907.78 | — / — / — |
| cold | Outline | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 7.00 / 43.41 / 104.70 | 7.00 / 43.41 / 104.70 |
| cold | Outline | Native | 300 / 300 | 0 / 0 | 0 / 0 | 88.11 / 232.44 / 314.70 | 88.11 / 232.44 / 314.70 |
| cold | Workspace symbols | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 11.34 / 57.49 / 124.62 | 11.34 / 57.49 / 124.62 |
| cold | Workspace symbols | Native | 300 / 300 | 0 / 0 | 0 / 0 | 102.75 / 253.74 / 336.69 | 102.75 / 253.74 / 336.69 |
| cold | Edit → outline | One LSP | 150 / 150 | 0 / 0 | 0 / 0 | 1.74 / 5.35 / 7.67 | 1.74 / 5.35 / 7.67 |
| cold | Edit → outline | Native | 150 / 150 | 0 / 0 | 0 / 0 | 23.95 / 54.80 / 85.07 | 23.95 / 54.80 / 85.07 |
| warm | Definition | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 10.51 / 40.75 / 111.64 | 10.51 / 40.75 / 111.64 |
| warm | Definition | Native | 300 / 300 | 0 / 0 | 0 / 0 | 209.12 / 682.26 / 1,066.13 | 209.12 / 682.26 / 1,066.13 |
| warm | References | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 17.32 / 83.11 / 119.80 | 17.32 / 83.11 / 119.80 |
| warm | References | Native | 0 / 300 | 0 / 111 | 189 / 0 | 354.77 / 1,118.00 / 1,548.63 | — / — / — |
| warm | Outline | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 7.52 / 36.92 / 69.61 | 7.52 / 36.92 / 69.61 |
| warm | Outline | Native | 300 / 300 | 0 / 0 | 0 / 0 | 85.61 / 189.17 / 261.71 | 85.61 / 189.17 / 261.71 |
| warm | Workspace symbols | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 12.93 / 45.00 / 197.03 | 12.93 / 45.00 / 197.03 |
| warm | Workspace symbols | Native | 300 / 300 | 0 / 0 | 0 / 0 | 98.09 / 207.71 / 271.23 | 98.09 / 207.71 / 271.23 |
| warm | Edit → outline | One LSP | 150 / 150 | 0 / 0 | 0 / 0 | 2.10 / 6.59 / 8.84 | 2.10 / 6.59 / 8.84 |
| warm | Edit → outline | Native | 150 / 150 | 0 / 0 | 0 / 0 | 26.86 / 164.29 / 270.91 | 26.86 / 164.29 / 270.91 |

#### Go + TS + Rust + Python

| Cache | Operation | Server | Verified / sent | Empty / mismatch | Errors / timeouts | Response P50 / P95 / P99 | Verified P50 / P95 / P99 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| cold | Definition | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 239.84 / 1,775.17 / 12,589.35 | 239.84 / 1,775.17 / 12,589.35 |
| cold | Definition | Native | 300 / 300 | 0 / 0 | 0 / 0 | 10.14 / 79.64 / 1,187.67 | 10.14 / 79.64 / 1,187.67 |
| cold | References | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 301.16 / 3,216.24 / 13,334.42 | 301.16 / 3,216.24 / 13,334.42 |
| cold | References | Native | 300 / 300 | 0 / 0 | 0 / 0 | 230.17 / 1,786.74 / 9,996.76 | 230.17 / 1,786.74 / 9,996.76 |
| cold | Outline | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 58.06 / 564.86 / 3,933.26 | 58.06 / 564.86 / 3,933.26 |
| cold | Outline | Native | 300 / 300 | 0 / 0 | 0 / 0 | 23.76 / 2,602.94 / 7,617.57 | 23.76 / 2,602.94 / 7,617.57 |
| cold | Workspace symbols | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 87.73 / 2,496.90 / 4,843.16 | 87.73 / 2,496.90 / 4,843.16 |
| cold | Workspace symbols | Native | 276 / 300 | 0 / 24 | 0 / 0 | 700.14 / 5,459.94 / 28,755.89 | 984.99 / 6,353.41 / 29,073.93 |
| cold | Edit → outline | One LSP | 150 / 150 | 0 / 0 | 0 / 0 | 6.34 / 29.17 / 46.11 | 6.34 / 29.17 / 46.11 |
| cold | Edit → outline | Native | 150 / 150 | 0 / 0 | 0 / 0 | 13.23 / 53.40 / 885.61 | 13.23 / 53.40 / 885.61 |
| warm | Definition | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 217.88 / 1,540.27 / 10,432.69 | 217.88 / 1,540.27 / 10,432.69 |
| warm | Definition | Native | 300 / 300 | 0 / 0 | 0 / 0 | 4.27 / 112.92 / 866.57 | 4.27 / 112.92 / 866.57 |
| warm | References | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 264.79 / 2,795.10 / 10,708.06 | 264.79 / 2,795.10 / 10,708.06 |
| warm | References | Native | 300 / 300 | 0 / 0 | 0 / 0 | 122.76 / 853.25 / 4,435.12 | 122.76 / 853.25 / 4,435.12 |
| warm | Outline | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 46.60 / 693.48 / 2,470.47 | 46.60 / 693.48 / 2,470.47 |
| warm | Outline | Native | 300 / 300 | 0 / 0 | 0 / 0 | 14.83 / 2,350.81 / 4,444.23 | 14.83 / 2,350.81 / 4,444.23 |
| warm | Workspace symbols | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 71.67 / 1,614.06 / 2,964.32 | 71.67 / 1,614.06 / 2,964.32 |
| warm | Workspace symbols | Native | 276 / 300 | 0 / 24 | 0 / 0 | 469.45 / 2,536.98 / 5,067.61 | 537.46 / 2,843.00 / 11,416.89 |
| warm | Edit → outline | One LSP | 150 / 150 | 0 / 0 | 0 / 0 | 7.02 / 33.68 / 50.78 | 7.02 / 33.68 / 50.78 |
| warm | Edit → outline | Native | 150 / 150 | 0 / 0 | 0 / 0 | 14.28 / 67.93 / 1,514.96 | 14.28 / 67.93 / 1,514.96 |

#### Zig + Lua + Dart + Groovy

| Cache | Operation | Server | Verified / sent | Empty / mismatch | Errors / timeouts | Response P50 / P95 / P99 | Verified P50 / P95 / P99 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| cold | Definition | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 78.11 / 998.73 / 6,899.46 | 78.11 / 998.73 / 6,899.46 |
| cold | Definition | Native | 300 / 300 | 0 / 0 | 0 / 0 | 8.58 / 175.36 / 199.09 | 8.58 / 175.36 / 199.09 |
| cold | References | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 107.83 / 1,656.08 / 7,311.19 | 107.83 / 1,656.08 / 7,311.19 |
| cold | References | Native | 114 / 300 | 60 / 90 | 36 / 0 | 24.79 / 407.45 / 4,038.00 | 42.57 / 556.15 / 4,280.60 |
| cold | Outline | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 67.58 / 424.80 / 4,778.40 | 67.58 / 424.80 / 4,778.40 |
| cold | Outline | Native | 300 / 300 | 0 / 0 | 0 / 0 | 27.66 / 973.48 / 1,304.40 | 27.66 / 973.48 / 1,304.40 |
| cold | Workspace symbols | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 87.13 / 630.32 / 4,813.46 | 87.13 / 630.32 / 4,813.46 |
| cold | Workspace symbols | Native | 279 / 300 | 15 / 6 | 0 / 0 | 40.31 / 970.02 / 1,755.94 | 43.77 / 978.87 / 1,776.11 |
| cold | Edit → outline | One LSP | 150 / 150 | 0 / 0 | 0 / 0 | 10.71 / 56.77 / 146.53 | 10.71 / 56.77 / 146.53 |
| cold | Edit → outline | Native | 148 / 150 | 0 / 0 | 0 / 2 | 62.54 / 1,405.16 / 3,535.21 | 62.54 / 1,405.16 / 3,535.21 |
| warm | Definition | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 62.28 / 316.11 / 789.03 | 62.28 / 316.11 / 789.03 |
| warm | Definition | Native | 300 / 300 | 0 / 0 | 0 / 0 | 8.25 / 185.47 / 231.04 | 8.25 / 185.47 / 231.04 |
| warm | References | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 81.92 / 459.88 / 911.67 | 81.92 / 459.88 / 911.67 |
| warm | References | Native | 114 / 300 | 60 / 90 | 36 / 0 | 23.25 / 271.39 / 3,800.95 | 71.35 / 365.75 / 3,869.52 |
| warm | Outline | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 46.16 / 168.84 / 194.39 | 46.16 / 168.84 / 194.39 |
| warm | Outline | Native | 300 / 300 | 0 / 0 | 0 / 0 | 24.44 / 1,002.29 / 1,449.73 | 24.44 / 1,002.29 / 1,449.73 |
| warm | Workspace symbols | One LSP | 300 / 300 | 0 / 0 | 0 / 0 | 58.09 / 178.06 / 207.66 | 58.09 / 178.06 / 207.66 |
| warm | Workspace symbols | Native | 279 / 300 | 15 / 6 | 0 / 0 | 35.60 / 931.63 / 1,442.94 | 38.62 / 944.50 / 1,496.33 |
| warm | Edit → outline | One LSP | 150 / 150 | 0 / 0 | 0 / 0 | 8.76 / 33.70 / 57.98 | 8.76 / 33.70 / 57.98 |
| warm | Edit → outline | Native | 150 / 150 | 0 / 0 | 0 / 0 | 59.21 / 1,171.61 / 1,607.30 | 59.21 / 1,171.61 / 1,607.30 |

## Environment and raw data

- Debian GNU/Linux 13 (trixie) · x86_64 · kernel `6.18.64`
- AMD EPYC 9V74 80-Core Processor · CPU affinity 5 · CPU quota 4.0 · `GOMAXPROCS=4` · memory quota 32 GiB
- python 3.12.14 · psutil 7.2.2 · node v24.22.3 · go go1.27.5 · rustc 1.100.1 · zig 0.17.1 · typescript 5.9.3
- One LSP SHA-256 `1be2f3344fc4b7c27140ab820333a6db778fbb0fc0f71ae52f8e7777af33614f`

Use [environment.json](environment.json) for exact tool output. The `accuracy` folder contains paired sets and reverse lookups, `jumps.json.gz` contains the handwritten request sets, `snapshots.json.gz` and `pinned.json.gz` repeat them on review sessions, `workspaces` covers the cross-file edits, `second` repeats the navigation checks, `strict` contains mutations, `search` contains symbol fingerprints, `contracts` and `soak` contain index samples and `performance` contains each trial. Run `python3 -B bench/report.py --results OUTPUT_DIRECTORY` from the matching source tree to recheck the raw observations and regenerate this report.
