# Ten opt-in language previews

The 0.28.0 download covers the earlier 17 languages. Build this checkout with Go 1.26+ and a C compiler. Select language IDs in `initializationOptions.languages`, for example `["ruby", "r", "swift"]`. An explicit list replaces the default selection of Go, Java and Kotlin.

These previews parse workspace source in process, without building projects or loading installed packages. Unresolved or ambiguous names can yield empty results.

## Scope by language

The examples come from editor and Go tests. The limits reflect negative tests and code review. All renames require the checks below.

| Language ID and files | Navigation and completion | Tested rename target | Main limits |
|---|---|---|---|
| `ruby` · `.rb` | Locals, blocks, fields, nested constants and literal `require_relative`. Complete members on `self`, known classes and direct `.new` results. | Singleton method such as `def self.scale` | No rename of instance methods, load-path search or receiver inference through custom constructors. |
| `r` · `.R` `.r` | Ordered assignments, closures, parameters and literal top-level `source()`. Complete visible dotted names and filter for functions at calls. | Top-level function used in direct calls | No package search, data-mask resolution or computed sources. `UseMethod` or `NextMethod` can block rename. |
| `swift` · `.swift` | Explicit types, same-target names and imported public names in conventional SwiftPM layouts. Complete locals and direct `self.` members. | Public free function | No overload selection by type, arbitrary receiver inference or build-flag evaluation. |
| `sql` · `.sql` | Tables, columns, aliases, derived queries, nonrecursive CTEs and unique schema-qualified DDL. Complete local relations and known columns. | Unquoted table in `CREATE TABLE shop.products` | No live catalog, inferred search path or migration ordering. A separate `DROP` can invalidate a binding. No column rename. |
| `powershell` · `.ps1` `.psm1` | Case-insensitive names, literal dot-sourcing and selected Pester `BeforeAll` imports. Complete commands and variables with sigils intact. | `.ps1` function such as `Convert-Reading` | No rename of variables or `.psm1` declarations. No computed paths or `Import-Module` resolution. |
| `perl` · `.pl` `.pm` | Lexicals by sigil, signatures, package subs and simple Exporter imports. Complete variables and known package members after `::` or `->`. | Named package subroutine | No rename of `my sub`, arbitrary `@INC` search, custom imports or object dispatch. |
| `elixir` · `.ex` `.exs` | Patterns, aliases, clauses, pipes and captures by arity. Complete locals and public functions of known modules. | Public `def` with a unique binding | No rename of private functions, dynamic modules or macro expansion. |
| `haskell` · `.hs` | Patterns, recursive bindings, signatures, equations, exports, qualified imports and `hiding`. Complete locals and explicitly listed imports. | Exported function, including its explicit import | No package resolution, typeclass dispatch or completion of all names from open imports. |
| `julia` · `.jl` | Block and function locals, type parameters, modules, literal `include` and relative imports. Complete lexical names in the current file. | Function in a named module | No function rename outside modules, method selection by type or environment resolution. |
| `clojure` · `.clj` `.cljc` | Vars, arities, sequential bindings and literal `ns` imports. Complete local and referred symbols, including punctuation. | Public `defn` with direct calls and `:refer` | No rename of private functions, reader-feature selection, destructuring inference or dynamic namespace changes. |

## Editor behavior

- **Navigation** uses static bindings for definitions, references and highlights. Declaration follows definition except in Haskell, where it can select a signature. Implementation finds identifiable function bodies, including separate Haskell equations. SQL has no implementation lookup. Swift also follows selected explicit types.
- **Hover** shows a verified source declaration of up to 4,096 bytes from the same root, without inferring types. Ruby, R, Swift, Elixir and Julia also offer signature help for simple positional calls. Tests cover refusals for splats, named arguments and pipes.
- **Diagnostics** report syntax warnings only. Formatting changes selected horizontal whitespace and skips broken parses. Tests cover argument, assignment or operator spacing and simple one-argument calls in PowerShell, Haskell and Clojure.
- **Rename** requires an editable workspace and a unique indexed export. Local variables are excluded. Both names must start with a letter and use at most 128 unquoted ASCII characters. The proposed name must pass a reserved-word check. Ruby, Elixir and Haskell require lowercase initials. PowerShell requires one hyphen. R permits dots and Clojure permits hyphens before letters. SQL and PowerShell reject case-only changes. The server checks for stale or incomplete files, scans for both spellings and rechecks bindings after reparse. Even a comment or string can prevent edits. Review external callers and runtime-generated names separately.

## Try the source build

Build the [server from source](../README.md) and use a client that sends the language IDs above. In the matching One Code preview, set `one-lsp.serverPath` to your build and disable `one-lsp.shareWorkspaceIndex` for a separate test process. Enable only the preview IDs you need under `one-lsp.bundledLanguages`. The extension may rely on another extension for syntax colors. The server provides navigation independently of that coloring.

See [the pinned workspaces, expected misses and editor checks](../bench/results/language-wave/README.md) for reproducible results. A successful result applies to those specific bindings and edits. Dynamic dispatch, external dependencies and compiler diagnostics still require language-specific tooling.
