# Evidence and reproduction

[Results](README.md) · [Navigation](NAVIGATION.md) · [Comparison](NATIVE.md) · [Language limits](../../../docs/language-preview.md)

The tested source build printed 0.28.0. The [environment](environment.json) identifies the source commit and executable separately. The release download predates the previews. Testing used Debian 13.7 on Linux x86-64, Python 3.12.14 and psutil 7.2.2. This report includes no Windows or macOS run.

## Verify the recorded results

From the repository root, use the checkout containing these fixtures and reports.

```sh
cd bench
python3 -B -m navigation.wave_report results/language-wave
python3 -B -m navigation.record results/language-wave
python3 -B -m unittest navigation.test_wave_report
```

The [verifier](../../navigation/wave_report.py) reads the evidence in memory. It checks archive digests and regenerates the results tables without launching a server. The second command independently checks the standard fixture report. The tests also change inputs and replies in memory to check rejection.

The compressed files contain JSON. Each position uses a zero-based line and UTF-16 character. In the two upstream archives, the first element of each position is a zero-based file number. For one project, sort the unique file names in its [site manifest](../../navigation/sites.json) across caller positions and all expected destinations. The verifier maps the numbers back to that list. It rejects unknown files.

| Evidence | Offline checks |
|---|---|
| [Workspace](jumps.json.gz), [overlay](snapshots.json.gz), [pinned](pinned.json.gz) | Recompute fixture and revision identities, advertised commands, request order, exact location sets, first-request repeats and totals in both modes. |
| [Upstream projects](projects.json.gz) | Check each [project](../../projects.lock.json) or [additional project](../../navigation/repositories.lock.json) against its lock, request manifest, query order, edit stage and expected destinations. |
| [Server probes](probes.json.gz) | Rescore each normalized reply and exclusion against the original caller and expected targets. Check the time limits, advertised capabilities, project identities and method summaries. |
| [Editor checks](editors.json.gz) | Check each language, edit schedule, target, set of outcomes and reported process count. |
| [Cache and edits](lifecycle.json.gz) | Check fixture digests, cache transitions, clean exits and repeated-edit memory samples. Recompute the first-to-last quarter change in median RSS using the larger sample in each restored/edited pair. |

Editor and lifecycle records retain check outcomes and samples. Rerun their drivers to inspect live editor responses. A recorded digest identifies the measured inputs. It cannot establish a reproducible binary build by itself. The paired probes recorded the server version and a launch label, without independently hashing the executable.

## Repeat the measurements

Use a trusted source build. Follow [the navigation commands](../../navigation/README.md) for the six fixture configurations, the 27 pinned projects and the lifecycle test. The project replay uses a fresh process per first method with the disk cache disabled. The lifecycle test shares saved cache entries between isolated sessions and checks edits, discard, save, restart, watched-file changes and rescan. It uses 24 measured rounds after two warm-up rounds. The growth limits are 32 MiB for the change in median RSS and 64 MiB for the highest sample above the first-quarter baseline.

Run the [preview editor driver](../../preview_contracts.py) from the repository root with `ONE_LSP` set to the executable and `work` set to a new results directory.

```sh
python3 -B bench/preview_contracts.py --one-lsp "$ONE_LSP" --out "$work/edits"
python3 -B bench/preview_contracts.py --one-lsp "$ONE_LSP" --out "$work/edits" --distinct-edits
```

The paired One LSP probe ran over `--stdio` with one language enabled at a time. Its JSON configuration for Ruby was `{"initializationOptions":{"languages":["ruby"],"indexMode":"onDemand","disableIndexCache":true}}`. The control setups below intentionally preserve readiness differences and incomplete dependency environments.

## Running and interpreting the probe

Run from the repository root with a trusted server on `PATH`. Set `project` to the verified checkout, `language` to the language ID, `label` to the server version and the Bash array `server` to the launch command. Use `options=()` or `options=(--config "$config")` for a JSON file containing the settings below. Dotted configuration names denote nested JSON keys. The probe starts the command in a temporary project copy. A launcher can stage extra files there before starting the server.

```bash
python3 -B bench/navigation/native_probe.py \
  --project "$language" --root "$project" --server-version "$label" \
  --settle 2 --startup-timeout 120 --timeout 30 \
  "${options[@]}" -- "${server[@]}"
```

The probe checks both source trees and the spelling at each pinned position. Each run uses one server session and a private home. For each site in order it opens the caller alone, waits two seconds, queries the listed methods once each and closes the caller. A fixed delay cannot establish readiness. SQL has no implementation queries. Rack includes implementation only for `extract_multipart`.

The probe requests definition, declaration and implementation when advertised. Unadvertised methods and method-not-found errors are unsupported. A match requires exactly the expected files and zero-based UTF-16 start positions, using the selection range for location links. Missing includes empty or partial replies. Extra or different locations count as wrong. Duplicates and malformed locations are invalid. Errors and timeouts stay separate. A different declaration convention can affect this strict score.

The main launcher cleared inherited settings, allowed two CPUs and blocked new IPv4 and IPv6 sockets. Haskell, Elixir and separate Ruby and R trials used one CPU. Expert required local Erlang networking. Project tools can run code, so use trusted inputs. The raw probe medians include valid empty and wrong answers. The paired definition medians use only requests answered exactly by both servers. Sampled peak RSS sums the process tree, can double-count shared pages and can miss short peaks. The host was shared. These few observations cannot establish steady-state speed or project-wide accuracy.

## Server setups

### Clojure · Ring

Run the native Linux build of **clojure-lsp 2026.10.15-11.42.38** with `clojure-lsp listen`. In `initializationOptions`, set `project-specs` and `source-aliases` to empty arrays, `analysis.type` to `project-only` and `source-paths` to the `src` directories under `ring-bench`, `ring-core-protocols`, `ring-core`, `ring-devel`, `ring-jakarta-servlet`, `ring-jetty-adapter`, `ring-servlet` and `ring-websocket-protocols`. This source-only setup skipped Leiningen resolution. Declaration replies pointed into the callers’ namespace imports. The expected positions were the defining forms.

### Elixir · Plug

Run **Expert 0.2.7** with `expert_linux_amd64 --stdio`, Elixir 1.18.3, Erlang/OTP 27.3.4.1, Hex 2.8.0 and rebar3 3.22.0. Use `MIX_ENV=dev`, `HEX_OFFLINE=1`, one scheduler and loopback for Erlang distribution. Retain the prepared Expert engine. Stage the locked sources for mime 1.6.0, plug_crypto 2.0.0 and telemetry 0.4.3 in both `deps` and `.expert/deps`, with the project lockfile also in `.expert`. Each run starts without a Plug build or project index.

Exclude the 15-second setup trial during engine construction and the 45-second trial with a broken Erlang launcher path. After correction, the two-second run overlapped initialization. A 75-second delay per open still overlapped indexing on the first query.

A separate two-second diagnostic polled every 200 ms for up to 120 seconds before the first query. It required ordered log markers for engine initialization, Plug generation, compilation and index refresh, plus the compiled `Plug.Conn` BEAM. This version-specific check added 76.4 seconds and reached the markers 84.3 seconds after launch. Both longer trials resolved all three definitions but logged an XPSpitfire 0.4.3 analysis failure in `Plug.Router.UtilsTest`. Empty declaration and implementation replies on ordinary functions may reflect Expert’s callback and protocol semantics.

### Haskell · aeson

Use **HLS 2.9.0.1** with the ABI-matched upstream GHC 9.6.6 and `haskell-language-server-9.6.6 --lsp +RTS -N1 -RTS`. Put the compiler on `PATH`. Expose hashable, text-short, QuickCheck, unordered-containers, these, indexed-traversable, semialign and witherable through `GHC_PACKAGE_PATH`.

In a temporary `hie.yaml`, set `cradle.direct.arguments` to `-isrc`, `-XHaskell2010`, `-DUSE_ORDEREDMAP=1`, `src/Data/Aeson/Key.hs` and `src/Data/Aeson/KeyMap.hs`. Both modules passed `ghc -fno-code -fforce-recomp` with those arguments. This direct cradle used Debian hashable 1.4.4.0, below the full project's dependency bound. No full Cabal build was attempted.

### Julia · DataFrames.jl

Use **LanguageServer.jl 6.0.1** from the registered package tree with conda-forge Julia 1.13.6. The `v6.0.1` Git tag declared 6.0.2-DEV. The manually staged package directory included 21 dependencies, some at development revisions. The first import failed without an active project. Set `JULIA_PROJECT` to an empty active environment and `JULIA_LOAD_PATH=@:<packages>:@stdlib`, substituting the staged package directory. Put a writable depot first in `JULIA_DEPOT_PATH`. Set `JULIA_PKG_OFFLINE=true`, clear `JULIA_PKG_SERVER` and use one BLAS thread. Run `julia --threads=1 --startup-file=no --history-file=no -e 'using LanguageServer; runserver()' "$PWD"` inside the copy.

Under `settings.julia`, set `enableDynamicIndexing`, `enableWorkspaceEnvironmentResolution` and `symbolCacheDownload` to false and `maxConcurrentIndexingProcesses` to 1. The probe did not instantiate DataFrames dependencies. The first definition timed out at 30 seconds. With `--timeout 120` and the same two-second delay, the first reply took 36.95 seconds. Every returned definition in both runs used the expected file and line at column 0 instead of 9.

### Perl · Mojo

Run **PerlNavigator 0.8.20** from `perlnavigator-server` with `perlnavigator --stdio`, Node.js 24.22.3 and Perl 5.40.1. In `settings.perlnavigator`, enable `includeLib` and disable `perlcriticEnabled`, `perltidyEnabled`, `perlimportsLintEnabled` and `logging`. Two definitions returned the expected lines at column 0 instead of the identifier at column 4.

### PowerShell · Pester

Use **PowerShell Editor Services 4.7.0** with portable PowerShell 7.7.1. Set `POWERSHELL_TELEMETRY_OPTOUT=1` and `DOTNET_CLI_TELEMETRY_OPTOUT=1`. Run `pwsh -NoLogo -NoProfile -NonInteractive -File "$bundle/PowerShellEditorServices/Start-EditorServices.ps1" -Stdio -LogLevel Error`. The sites are in Pester test sources. Only definition was advertised among the requested methods.

### R · Shiny

Run **languageserver 0.3.23** with `Rscript --vanilla -e 'languageserver::run()'`. Debian R 4.5.0 loaded conda-forge builds of languageserver and collections 0.3.12 compiled with R 4.5.3. Use a private site library with the server’s required dependencies and single-threaded math libraries. The probe used Shiny source without installing the project or its dependencies. The optional lint backend requested lintr 3.3.0-1 or newer.

Automatic indexing timed out on the advertised requests. A separate trial set `options(languageserver.diagnostics=FALSE)` before startup, with 40 seconds per open, 45 seconds per request and 65 seconds for initialization. It also timed out. A small diagnostic workspace resolved local and sourced definitions. In Shiny, a trace showed promotion to a 103-file package catalog. A separate uninterrupted `appdirs` request was still queued at its 420-second deadline.

Two configured trials used `options(languageserver.index_mode="lazy")` before `languageserver::run()`, once with default diagnostics and once with diagnostics disabled. Both retained the two-second delay and 30-second request limit. Definitions resolved despite the lint warning in the default-diagnostics trial. Implementations were empty for these ordinary functions. The server documents implementation lookup for static S3 dispatch. The command-line options are outside the JSON settings digest.

### Ruby · Rack

Use **Ruby LSP 0.26.11**, Ruby 3.3.8, Bundler 2.6.7, Prism 1.9.0, RBS 3.4.0 and language_server-protocol 3.17.0.6. Rack had no lockfile. Prepare a local `.ruby-lsp/Gemfile` and lock with the Rack path gem and the pinned server dependencies, omitting development and documentation groups. Put Prism 1.9.0 ahead of the bundled version. Set `BUNDLE_GEMFILE` to that Gemfile and `BUNDLE_FROZEN=true`, then run `bundle exec ruby-lsp`. The one-CPU two-second trial missed the first definition. The two-CPU run at the same delay and a separate one-CPU 15-second trial resolved it.

### SQL · sqlc

Run **sqls 0.2.48** with `sqls` and no database connection. These PostgreSQL sites target schema-qualified table and column definitions in a separate DDL file. The run advertised definition only and returned empty locations. Local alias lookup and a live catalog were outside this test.

### Swift · swift-argument-parser

Use **SourceKit-LSP from Swift 6.1.2** with the matching SwiftPM, compiler, libraries and `clangd` on the toolchain path. Run `sourcekit-lsp` from the package root. An initial partial extraction omitted `clangd` and build-system creation failed. Exclude those trials, including the diagnostic that prebuilt `ArgumentParser`. The corrected two-second run missed the first definition. The 15-second rerun resolved it. Both returned declaration error `-32001` and empty implementation replies.

A separate diagnostic enabled `--experimental-feature background-indexing` and ran the probe with `--sourcekit-poll-index --settle 6 --startup-timeout 265`. The first `workspace/_pollIndex` request timed out before any navigation request. This was a setup timeout.
