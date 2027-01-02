# Ten languages added in One LSP 0.29.0

All ten are included and enabled by default in One LSP 0.29.0. To restrict an ordinary LSP session, pass `initializationOptions.languages` with a list such as `["ruby", "r", "swift"]`. An empty list disables indexing for every language.

The new engines parse workspace source in process, without building projects or loading installed packages. Unresolved or ambiguous names can yield empty results.

## Scope by language

The examples come from editor and Go tests. The limits reflect negative tests and code review. All renames require the checks below.

| Language ID and files | Navigation and completion | Tested rename target | Main limits |
|---|---|---|---|
| `ruby` · `.rb` | Locals, blocks, fields, nested constants and literal `require_relative`. Complete members on `self`, known classes and direct `.new` results. | Singleton method such as `def self.scale` | No rename of instance methods, load-path search or receiver inference through custom constructors. |
| `r` · `.R` `.r` | Ordered assignments, closures, parameters and literal top-level `source()`. Complete visible dotted names and filter for functions at calls. | Top-level function used in direct calls | No package search, data-mask resolution or computed sources. `UseMethod` or `NextMethod` can block rename. |
| `swift` · `.swift` | Explicit types, same-target names and imported public names in conventional SwiftPM layouts. Complete locals and direct `self.` members. | Public free function | No overload selection by type, arbitrary receiver inference or build-flag evaluation. |
| `sql` · `.sql` | Tables, columns, aliases, derived queries, nonrecursive CTEs and unique schema-qualified DDL. Complete local relations and known columns. | Unquoted table in `CREATE TABLE shop.products` | No live catalog, inferred search path or migration ordering. A separate `DROP` can invalidate a binding. No column rename. |
| `powershell` · `.ps1` `.psm1` | Case-insensitive names, literal dot-sourcing, selected Pester `BeforeAll` imports and static `build.ps1` module inputs. Complete commands and variables with sigils intact. | `.ps1` function such as `Convert-Reading` | No rename of variables or `.psm1` declarations. No computed paths or `Import-Module` resolution. |
| `perl` · `.pl` `.pm` and `.t` under `t/` or `xt/` | Lexicals by sigil, signatures, package subs and literal Exporter lists, including multiple `qw` groups. Complete variables and known package members after `::` or `->`. | Named package subroutine | No rename of `my sub`, arbitrary `@INC` search, custom imports or object dispatch. |
| `elixir` · `.ex` `.exs` | Patterns, aliases, clauses, pipes and captures by arity. Complete locals and public functions of known modules. | Public `def` with a unique binding | No rename of private functions, dynamic modules or macro expansion. |
| `haskell` · `.hs` | Patterns, recursive bindings, signatures, equations, instance method definitions, exports, qualified imports and `hiding`. Complete locals and explicitly listed imports. | Exported function, including its explicit import | No package resolution, typeclass dispatch or completion of all names from open imports. |
| `julia` · `.jl` | Block and function locals, type parameters, modules, sibling files explicitly included by one module, literal `include` and relative imports. Complete lexical names in the current file. | Function in a named module | No function rename outside modules, method selection by type or environment resolution. |
| `clojure` · `.clj` `.cljc` | Vars, arities, sequential bindings, literal `ns` imports and named `clojure.test/deftest` declarations. Complete local and referred symbols, including punctuation. | Public `defn` with direct calls and `:refer` | No rename of private functions, reader-feature selection, destructuring inference or dynamic namespace changes. |

## Editor behavior

- **Navigation** uses static bindings for definitions, references and highlights. Declaration follows definition except in Haskell, where it can select a signature. Implementation finds identifiable function bodies, including separate Haskell equations. SQL has no implementation lookup. Swift also follows selected explicit types.
- **Hover** shows a verified source declaration of up to 4,096 bytes from the same root, without inferring types. Ruby, R, Swift, Elixir and Julia also offer signature help for simple positional calls. Tests cover refusals for splats, named arguments and pipes.
- **Diagnostics** report syntax warnings only. Formatting changes selected horizontal whitespace and skips broken parses. Tests cover argument, assignment or operator spacing and simple one-argument calls in PowerShell, Haskell and Clojure.
- **Rename** requires an editable workspace and a unique indexed export. Local variables are excluded. Both names must start with a letter and use at most 128 unquoted ASCII characters. The proposed name must pass a reserved-word check. Ruby, Elixir and Haskell require lowercase initials. PowerShell requires one hyphen. R permits dots and Clojure permits hyphens. Each of these separators must be followed by a letter. SQL and PowerShell reject case-only changes. The server checks for stale or incomplete files, scans for both spellings and rechecks bindings after reparse. Even a comment or string can prevent edits. Review external callers and runtime-generated names separately.

## Try the source build

Use One Code 0.29.0 with the matching server. To use a [local server build](../README.md#run-the-server-directly), set `one-lsp.serverPath` to the executable’s absolute path. To test in a separate process, disable `one-lsp.shareWorkspaceIndex`. An explicit `one-lsp.bundledLanguages` setting restricts activation. Reset that setting and reload VS Code to use all languages. The server provides navigation independently of syntax coloring.

See [the pinned workspaces, expected misses and editor checks](../bench/results/0.29.0/coverage/REPORT.md) for reproducible results. A successful result applies to those specific bindings and edits. Dynamic dispatch, external dependencies and compiler diagnostics still require language-specific tooling.
