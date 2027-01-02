# Navigation by command and target count

[0.29.0 coverage](../results/0.29.0/coverage/REPORT.md) · [Earlier preview results](../results/language-wave/NAVIGATION.md) · [Measured requests in 0.28.0](../results/0.28.0/NAVIGATION.md) · [Source projects](testdata) · [Full benchmark](../results/0.28.0/REPORT.md)

A symbol has no fixed result count. Pin the command, cursor, workspace,
build configuration and unsaved revision first. Check *all* resulting
locations. A list with one good answer and ten unrelated symbols fails.

## Verify the 0.29.0 report offline

One LSP 0.29.0 enables all 27 source languages when the client omits
`initializationOptions.languages`. An explicit list restricts discovery.
The empty list disables all source languages. The navigation clients name
their languages, so the measured scores do not test automatic activation.

Use Python 3.11 or later with `psutil` in the matching trusted checkout.
Run from the repository root. These commands read the compressed evidence,
rebuild the expected locations and scores, compare the three generated
outputs byte for byte and run the offline checks. They start no server.

```sh
report=bench/results/0.29.0/coverage
python3 -B bench/navigation/depth.py --source . --results "$report/evidence" --out "$report" --check
python3 -B bench/navigation/test_depth.py --source . --results "$report/evidence"
python3 -B bench/navigation/test_contrast.py
python3 -B bench/navigation/test_lifecycle.py
python3 -B bench/navigation/test_base_lifecycle.py
```

The [input contract](../results/0.29.0/coverage/INPUT.md) defines the
evidence layout. The [English report](../results/0.29.0/coverage/REPORT.md)
separates unique sites, operations at those sites, repeated replies, edit
checks and lifecycle observations. An empty expected set is a scored case.
An unmeasured operation has no score.

## Which destinations belong?

| LSP method | Typical single target | Multiple targets | Empty result |
| --- | --- | --- | --- |
| `textDocument/definition` | A bound local, parameter, named import, selected overload or an interface member at a call through the interface | A merged declaration, a member on distinct union arms, or a class and its explicit constructor when the language service exposes both | No binding at this position |
| `textDocument/declaration` | The declaring token, such as a C++ prototype or a Rust trait member | Declarations that legally combine into one symbol | No accessible declaration |
| `textDocument/typeDefinition` | The receiver's static type or its narrowed class | Distinct nominal types still possible at this use | No navigable type declaration in scope |
| `textDocument/implementation` | One concrete implementation or the body behind overload signatures | Each distinct eligible type or overriding body in scope | No implementation of the queried contract |
| `textDocument/references` | A single use | All matching uses in scope, including uses in other files | No uses when `includeDeclaration` is false |

Locations are a product policy for these tests. The LSP specifies response
shapes and leaves many choices to the language service. In particular:

* Follow the token under the cursor. In `ids.Caption`, the Go alias name
  goes to its import and the selected name goes to the exported variable.
  A namespace, wildcard or overloaded import needs its own expectation.
* At `p.draw()` with `p: Painter`, F12 targets the declared method. The
  implementation request at the same cursor finds both concrete bodies.
  A same-named method with a different signature does not qualify. For a
  Go embedding, the whole receiver interface matters.
* Distinct receiver types can share one inherited member. Conversely,
  one symbol may have two useful source positions. The TypeScript
  union-call example asks for both possible member declarations even
  when a service selects a single canonical call signature. The separate
  union-property case removes that call-signature ambiguity.
* A new spelling on an unrelated type is a negative. Removing a method
  can expose an inherited definition or a promoted method. Check this
  against the updated sources before using absence as an oracle.
* An unsupported request or protocol error earns no credit, including
  on a negative. A server-wide capability flag does not prove support
  for every language.

## Multiple locations in real source

The two [single-target samples](../accuracy/README.md) deliberately reject
multi-location definitions. A separate [review](alternatives.json) keeps
492 positions from the first seed (20261231), including local uses. Each
entry records the rank in the original candidate stream, the exact source
token and the required definition tokens. A token consists of a repository
path, a zero-based line, a zero-based UTF-16 column and a spelling. A new
native reply cannot change the expectation. Both services are scored against
the reviewed set. An error, missing target, duplicate or extra location fails.

| Project | Selection | What belongs at F12 |
| --- | --- | --- |
| VS Code | All 23 multi-site TypeScript replies from the first draw | 15 class and explicit constructor pairs, five callable properties and their signatures, two callable bindings and their methods, and one getter and setter pair |
| Tokio | The one multi-site Rust reply | The method in the `deref_async_write!` template and the invocation providing it for `&mut T`. These are two spans for one binding. |
| Django | The one multi-site Python reply | Inside the `else` arm, the assignment to `lookup_class` in that arm is the sole reaching definition. Its other assignment is in the mutually exclusive `if` arm. |
| Kong | 467 calls among 515 multi-site LuaLS replies | 463 single positions. Two calls use the same pair of forwarded subsystem functions. The other two multi-site calls use a pair of enumerated fields and alternative DNS modules respectively. |

Selection was conditional on the initial native reply having multiple
locations. Most reviewed Lua positions call for one binding. The sample
therefore favors a narrower result set and cannot measure a server's
general accuracy. Both services use the same exact-set scoring rule.

The Lua review follows the pinned source's normal initialization. It assumes
the HTTP patch is installed for the HTTP response call, and the DNS module
cache refers to the installed client. The public method that replaces an
earlier one takes precedence over its saved private copy. The local name of
a captured function remains a single binding even if the function changes
after the first call. A public field that simply forwards a same-named
function leads to that function. For the AI proxy call at rank 3016 the
[plugin schema](https://github.com/Kong/kong/blob/b8299857f4e3db3ab29cdcc7859b435909de43a1/kong/plugins/ai-proxy/schema.lua#L45)
restricts the entry point to HTTP. The [driver's response](https://github.com/Kong/kong/blob/b8299857f4e3db3ab29cdcc7859b435909de43a1/kong/llm/drivers/cohere.lua#L153)
uses the [HTTP implementation](https://github.com/Kong/kong/blob/b8299857f4e3db3ab29cdcc7859b435909de43a1/kong/pdk/response.lua#L943).
The plan records the runtime assumptions per Lua call. A literal single-entry
strategy table has just one possible method on a successful call. Socket
wrappers require a visible installer and the exact factory return value.

The [other 48 positions](lua-exclusions.json) remain in the replay. Seven
are declarations. Of the 41 calls without a stable named binding, 26 involve
generated or callable loggers, seven depend on the active tracing mode, six
need external runtime functions and two use a dynamic registry. The raw
replies are stored in `ungraded`. Neither an empty response nor a location
at one of those positions changes the score. The harness validates the
partition and the spelling of every token against the pinned checkout.
It makes no claim about custom module injection or arbitrary runtime patches.

Run `--phase alternatives` in the [standard suite](../README.md) or use the
following command after preparing the pinned inputs. Each project gets a
fresh process per profile. An ungraded startup query precedes the calls.
Only the navigation responses are graded. Native disagreement is reported
separately from a transport failure.

```sh
timeout 1h python3 -B bench/navigation/replay_alternatives.py \
  --sources "$work/sources" --one-lsp "$ONE_LSP" --out "$work/alternatives" --require-all
```

## VS Code receiver and documentation checks

A reference disagreement gives us another place to try F12. We froze the
[745 distinct positions](receivers.json) from a development replay on the
same VS Code revision. In the two TypeScript samples at server revision
`9923617`, typescript-language-server reported 2,548 query–position pairs
absent from the candidate's reference replies. We removed 609 declaration
names (including object property definitions), then deduplicated the
remaining 1,939 uses by file and UTF-16 position. The resulting cases span
254 files. We kept them when later builds found more references.

This is a regression test selected for past differences. It covers same-file
targets and cross-file targets. A successful F12 here does not add an entry
to the reference score. Neither the test harness nor the server uses a
native location as a fallback answer.

The [independent check](check-receivers.cjs) uses TypeScript 5.9.3, the
project's `src/tsconfig.json` and the public compiler API.

- For ordinary access and documentation links, use the verified definitions
  at the cursor. Preserve all declarations of a merged symbol.
- At a union, examine the property on each non-null alternative and
  deduplicate inherited declarations. Six calls have two local targets.
  For example, `CellViewModel` can select two different `dispose` bodies.
- Only the submitted workspace can supply an openable file to this check.
  There are 59 standard-library-only names and four mixed library/workspace
  accesses. A native server can return a correct position in a bundled
  library. We record such positions as external and report the difference.

The expected sets are empty at 59 positions, unique at 678 and multiple at 8.
Each profile opens the caller, requests a definition and closes it before
the next query. The two One LSP profiles must pass every case. The runner
rejects malformed or failed native responses too. Run with the
[benchmark tools](../README.md) and pinned checkout.

```sh
NODE_PATH="$tools/node/node_modules" timeout 5m node --max-old-space-size=6144 \
  bench/navigation/check-receivers.cjs "$work/sources/ts"
timeout 90m python3 -B bench/navigation/replay_alternatives.py --receivers \
  --sources "$work/sources" --one-lsp "$ONE_LSP" --require-all \
  --out "$work/results/alternatives/receivers"
```

## Reproduce

Run from the repository root with Python 3.11 or newer and `psutil`.
Use a One LSP build with Rust analysis enabled. The client sends LSP over
stdio to a new process per fixture. The pinned variant also starts a new
process for each changed revision. No editor is involved. Output is JSON.

```sh
work="$(mktemp -d)"
for kind in workspace snapshot pinned; do
  for mode in onDemand preload; do
    python3 -B bench/navigation/replay.py --one-lsp "$ONE_LSP" \
      --session "$kind" --mode "$mode" --out "$work/$kind/$mode" --require-all --fresh
  done
done
```

Each run checks the negotiated index mode and session capabilities.
Workspace runs disable the index cache. Snapshots have their own source
reader and never open the workspace cache.

| Session | Inputs and edits | Published replies |
| --- | --- | --- |
| Workspace | Ordinary stdio and unsaved text edits | [jumps.json.gz](../results/language-wave/jumps.json.gz) |
| Snapshot with overlays | Read-only directory with the same in-memory edits | [snapshots.json.gz](../results/language-wave/snapshots.json.gz) |
| Pinned Git revision | One process per revision, a list of paths and Git blob IDs, no document notifications | [pinned.json.gz](../results/language-wave/pinned.json.gz) |

Only source and supported configuration files are sent in the pinned manifest.
The harness calculates a Git SHA-256 blob ID from each file's exact bytes.
It requests reference coverage v1 and checks the server's acknowledgement to
distinguish a pinned connection from an ordinary snapshot. Offline verification
recomputes every blob ID, including the changed and restored text. These
replays check requested paths, commands and destinations. They make no claim
about access to other files. Separate [snapshot tests](../../internal/server/snapshot_navigation_test.go)
check manifest scope, changed dependencies, retry and shutdown.

Use `--cases go go-receivers` to select just those fixtures.
Without `--require-all`, unsupported requests still appear in the totals
and never earn a pass, but the exit code allows unsupported methods if
at least one method was exercised and every exercised request passed.

To verify the published navigation records without starting a server, use
Python from the `bench` directory. No network or editor is required.

```sh
(cd bench && python3 -B -m navigation.record results/language-wave)
```

This reads the normalized LSP replies, recomputes the expected sets from
source, checks both index modes and compares the rendered report to the
published Markdown. Recheck the older 0.28.0 report with its own revision, since the checked fixture list has grown. Table coordinates are one-based. The source manifests
and JSON replies use zero-based UTF-16 positions.

The [standard suite](../README.md) includes all six runs under
`--phase jumps`. It checks the hash of each fixture source and the
server binary, the request sequence and the recomputed target sets
before building the report.

## Source projects for every language

[Open the test projects](testdata). Each directory is a separate workspace.
Kotlin has both an ordinary source project and a Gradle Kotlin script using
a class from `buildSrc`. Each `case.json` records the source files, the
zero-based UTF-16 positions and spellings of tokens, and the expected
destinations. A row lists the command, the cursor token and then every
allowed destination. An empty tail requires an empty reply.

For example, [C](testdata/c/case.json) sends definition and declaration
from one call. The expected body is in `impl.c` and the prototype is in
`api.h`. [JavaScript](testdata/javascript/case.json) binds the JSDoc parameter,
includes its reference and expects the base method as well as both overrides
when asking for implementations. [Shell](testdata/shellscript/case.json)
resolves only the visible function. It has no nominal type for the scalar.
[Zig](testdata/zig/case.json) distinguishes the local alias and the actual
type. A known Shell or Zig function body is a valid implementation.

The 28 language projects include one for each language plus a separate
Kotlin script project. Each tests a misspelling or a binding that must
remain out of scope.
The client makes one unsaved change, checks definition, declaration and
implementation, restores the original text and checks definition again.
[Rust](testdata/rust/src/aliases.rs) imports two items named `Item` under
the shared name `Handle`. A struct with named fields lives in the type
namespace and the function lives in the value namespace. The import binds
both. The annotation selects the struct and the call selects the function.
Both reference sets include the two tokens in the import. Each set includes
only its own uses. A tuple struct also binds a constructor, but the two
bindings share a single source position. The fixture also checks aliases of a
constant, an enum, a trait, a type alias and a module.

A [separate stdio regression](../../integration/test/reference-edits.test.js)
uses the same 28 projects in both index modes. It checks full reference
ranges with and without the declaration, inserts a second use, undoes
the edit and discards an edit by closing and reopening the document.
A never-called function has exactly one result when counting the
declaration and none when excluding it. These checks run with the
integration suite and stay outside the counts below.

The 28 projects add 506 requests per mode. Four more projects test
[CMake includes](testdata/cmake-include), [Maven properties](testdata/maven-property),
[Groovy tasks](testdata/gradle-task) and [Kotlin tasks](testdata/gradle-kts-task).
Each tests a valid binding and a same-name negative for definition and
declaration. Both commands repeat after changing the use and after undo.
That adds 32 requests. The original 150 inline requests and 26 additional
[Swift](swift.py) and [Haskell](haskell.py) requests bring the total to 714.

With `--fresh`, each of the 574 pre-edit requests across all 49 fixtures
runs again as the only navigation query in a new process and workspace.
This exposes dependencies on prior queries at other sites, even for the
same command. The remaining 140 queries depend on an edit or undo and
stay in the ordered replay. Each of the six configurations checks 714
ordered requests and 574 independent repeats. These repeats do not
increase the number of distinct cases.

Select a particular project with `--cases source-kts` or a list such as
`--cases source-go source-java source-kotlin`. The default run also includes
the inline groups below.

## Cross-file edits in 27 upstream projects

[The request manifest](sites.json) uses project-relative paths and zero-based
UTF-16 coordinates. It holds 47 distinct use sites in 27 pinned archives.
For each command at a site, the client opens a fresh process with only
the caller open. It sends that command first, then the other commands. It
repeats them after an unsaved change to an unknown name and after undo.

In curl and Abseil, declaration targets a prototype in a header. Definition
and implementation target a function body in a separate file. The import
in Scala’s `App.scala` brings a class and a same-name companion object into
scope. The `new ListBuffer` expression selects only the class. The ten new
projects exercise 29 cross-file sites with declared targets. Each lists
the commands it tests. For example, SQL checks definition and declaration
against schema DDL without an implementation query.

There are 120 independent processes and 954 checks per mode. Each site
with *n* commands has *n* choices for the first query and 3 × *n* replies
per choice. The [per-project results](../results/language-wave/README.md)
measure those fixed sites, including edits to a missing name and undo.
They cannot establish a project-wide success rate.

```sh
# From the repository root. Fetches 27 archives and verifies each tree.
work="$(mktemp -d)"
python3 -B bench/prepare.py --sources "$work/inputs" --extended
python3 -B bench/navigation/workspaces.py --one-lsp "$ONE_LSP" \
  --sources "$work/inputs" --out "$work/workspaces"
```

Run either script with `--projects c cpp` to limit the run to curl and
Abseil. Omit `--extended` when using `--projects`. The standard suite
includes this workload as `--phase workspaces`.

## Repeated edits and disk cache

The [original 17 languages](verify_base_lifecycle.py) and the
[ten added languages](verify_lifecycle.py) use the same lifecycle runner
with separate fixtures and output files. Each language runs in both
`onDemand` and `preload`. Two isolated processes use different workspace
copies and one shared cache directory. The second process must reuse
saved data. Unsaved changes must stay in the submitting session despite
an out-of-order edit or premature save notification. Closing a dirty
buffer restores the saved version. A real save updates one entry.
A third process checks restart, file watcher and rescan behavior.

Each run checks 128 definition and reference replies against full ranges,
including 28 expected misses. After two warmup rounds the runner samples
24 pairs of edits, verifies index stability and bounds RSS growth. A pass
requires ten cache checkpoints and three clean exits. The original 17
also check SQLite after shutdown for database integrity and four distinct,
nonempty records. The other ten have no post-exit database inspection.
Short runs cannot establish a long-term memory bound. Offline checks
recompute counts and memory summaries from the archive. The individual
lifecycle replies are available only to the live checker.

## Reproduce the 0.29.0 coverage archive

Run from the repository root with a matching Rust-enabled build at
`ONE_LSP`, its 64-digit source revision in `REVISION` and a directory
`PROJECTS` holding the 27 locked trees from `bench/prepare.py --extended`.
The recorded lifecycle profile uses Linux x86-64 and Python 3.12.14.
The source-only audit needs ripgrep. Keep all results outside those trees.

[Audit the contrast plan](audit_contrast.py) before querying the server.
It verifies locked trees and token positions. Each declaration-only case
must have one whole-word spelling across project text, ignoring case.
The search includes hidden and ignored text and excludes Git metadata.
Implicit calls, computed names, aliases and external users remain outside
that test. The [live contrast replay](contrast.py) also requires a
self-definition at that position and zero references with the declaration
excluded. Comment controls are separate from executable code.

The [C conditions replay](conditions.py) issues 30 additional requests for
two curl sites, three configurations and two index modes. Each configuration
checks a guarded caller and an HTTP field in the same process. An omitted
macro can leave the field unknown. Defining a macro as zero still defines
it. These settings stay separate from the main navigation counts.

```sh
(
  set -eu
  qa="$(mktemp -d)"
  tag=final29
  root="$qa/results/$tag"
  report="$qa/coverage"
  echo "Output directory $qa"
  python3 -B bench/navigation/audit_contrast.py --sources "$PROJECTS" > "$qa/audit.json"
  for pair in workspace:jumps snapshot:snapshots pinned:pinned; do
    for mode in onDemand preload; do
      python3 -B bench/navigation/replay.py --one-lsp "$ONE_LSP" \
        --session "${pair%:*}" --mode "$mode" --require-all --fresh \
        --out "$root/${pair#*:}/$mode"
    done
  done
  python3 -B bench/navigation/workspaces.py --one-lsp "$ONE_LSP" \
    --sources "$PROJECTS" --out "$root/projects"
  for pair in contracts:existing preview_contracts:edits; do
    runner="bench/${pair%:*}.py"
    destination="$qa/$tag-${pair#*:}"
    python3 -B "$runner" --one-lsp "$ONE_LSP" --rounds 120 --out "$destination"
    python3 -B "$runner" --one-lsp "$ONE_LSP" --rounds 120 --out "$destination" --distinct-edits
  done
  python3 -B bench/navigation/verify_lifecycle.py \
    --one-lsp "$ONE_LSP" --out "$qa/$tag-life.json"
  python3 -B bench/navigation/verify_base_lifecycle.py \
    --one-lsp "$ONE_LSP" --out "$qa/$tag-base-life.json"
  python3 -B bench/navigation/contrast.py --one-lsp "$ONE_LSP" \
    --sources "$PROJECTS" --out "$qa/contrast"
  python3 -B bench/navigation/conditions.py --one-lsp "$ONE_LSP" \
    --sources "$PROJECTS" --out "$qa/conditions.json"
  python3 -B bench/navigation/archive_depth.py --source . --qa "$qa" --tag "$tag" \
    --version 0.29.0 --revision "$REVISION" --sha256 "$(sha256sum "$ONE_LSP" | cut -d' ' -f1)" \
    --require-base-life --contrast "$qa/contrast" --conditions "$qa/conditions.json" \
    --out "$report/evidence"
  python3 -B bench/navigation/depth.py --source . --results "$report/evidence" --out "$report"
  python3 -B bench/navigation/depth.py --source . --results "$report/evidence" --out "$report" --check
)
```

The archive tool imports `TAG-base-life.json` when present.
`--require-base-life` rejects a missing capture. A partial or failed capture
cannot certify the original 17. Historical evidence with only the ten
added languages keeps its original denominator. A dash marks missing
evidence. The audit JSON stays separate from server replies.

## Compare an installed server

[The stdio probe](native_probe.py) checks the original cross-file sites in
one project. Run it with an already installed server and a trusted project
copy. Some servers execute project code. Use an isolated test environment
with no credentials and dependencies already installed.

```sh
python3 -B bench/navigation/native_probe.py \
  --project perl --root "$work/inputs/perl" --server-version PerlNavigator@0.8.20 \
  --settle 2 -- perlnavigator --stdio > "$work/perl.json"
```

A fixed delay after opening a caller does not prove the server is ready.
Run a delayed control separately when needed. With SourceKit-LSP,
`--sourcekit-poll-index` waits on `workspace/_pollIndex` after the first
open. The JSON preserves that wait, errors, missing results, incompatible
location sets and unadvertised commands. An exact match requires the
same project-relative path and UTF-16 token start. The reported medians
include empty and incorrect valid replies. A lone server with two or three
example sites cannot support a tail latency or speedup claim.

## Frozen cases and scoring

[The first group](cases.py) includes Go, Java, Java with Kotlin, C#, C++,
Python, Rust and TypeScript. Its 97 source checks and six pairs of unsaved
member replacements and restorations make 109 requests. The
[supplement](supplement.py) adds 25 checks for aliases, shadowed bindings,
interface receivers, narrowed and inherited properties, overloads,
constructors, Python unions and Rust trait objects. A [third group](boundaries.py)
adds 16 requests for merged declarations, unknown members, unused bindings,
conditional re-exports and embedded interfaces. These requests complete
the zero, one and many columns for every command. All three fixture groups
are stored separately so the original 134 requests can be compared unchanged.

For the optional Python import, both named source files exist. Navigation
shows all in-workspace definitions explicitly supplied by the two branches.
The test does not import any module or decide which package runs in an
installed Python environment. A refactoring cannot safely select one branch.

| Method | Zero | One | Several | Total |
| --- | ---: | ---: | ---: | ---: |
| Definition | 7 | 62 | 10 | 79 |
| Declaration | 1 | 15 | 3 | 19 |
| Type definition | 1 | 6 | 2 | 9 |
| Implementation | 7 | 5 | 22 | 34 |
| References | 1 | 1 | 7 | 9 |
| **Requests per mode** | **17** | **89** | **44** | **150** |

The runner strips `«markers»` and records zero-based UTF-16 token starts.
It uses the start of `Location.range` or `LocationLink.targetSelectionRange`,
checks project-relative file paths and ignores order. Duplicate, malformed,
out-of-project and missing positions fail these self-contained fixtures.
All reference requests exclude declarations. Results include the exact
missing and extra sites. A missing position on a positive is a miss.

These cases test explicit expectations. The [real-project sample](../accuracy/README.md)
selects source positions with a single cross-file native target. Its selection excludes
native multi-target responses. Report the two workloads separately.
