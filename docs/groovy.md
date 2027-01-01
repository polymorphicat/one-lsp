# Groovy and Gradle

Include `groovy` in `initializationOptions.languages` for `.groovy`, `.gvy`, `.gy`, `.gsh` and files named `Jenkinsfile`. Enable `java` or `kotlin` as well to index sources in those languages. JVM workspaces continue to recognize `.gradle` files. The Groovy parser handles those scripts, and Kotlin handles `.gradle.kts`.

The server uses [tree-sitter-groovy v0.9.0](https://github.com/dekobon/tree-sitter-groovy/tree/v0.9.0) in the existing Go process. It reads declarations, references and Gradle links from source. Navigation and diagnostics do not run scripts, load AST transformations, start a JVM or call Gradle.

## Navigation and editing

The JVM index links package and import bindings, including aliases, to classes, traits, methods, properties and scoped locals. It follows declared receiver types and simple initializers such as `def client = new Client()`. Groovy properties can link to their generated Java getter and setter spellings. Identifiers inside GString interpolations have their own UTF-16 ranges. Plain text and comments contribute no references.

In a static method, a direct collection predicate such as `rows.any { valid(it) }` can link to a unique static `valid` method in the same class. This also covers recursive calls inside `every`. A local variable takes precedence. The index skips this lookup for nested closures, explicit delegate changes, untyped receivers and overloaded methods.

Gradle links cover literal project paths, includes, applied scripts, tasks and version catalog accessors. The nearest indexed settings file determines the build root. A project reference can point to a subproject build script or a unique project block in the root build. These links do not establish a resolved Gradle classpath.

An unknown dynamic receiver, implicit closure delegate, spread operation or tied overload can yield no location. Static navigation cannot account for metaprogramming, runtime bindings, reflection or generated declarations. Rename requires a unique editable target and rejects unresolved conflicting uses, generated properties and Groovy type renames that could require file or constructor changes.

Formatting edits whitespace in complete syntax trees. Diagnostics report syntax errors and a subset of literal mismatches in explicit `@CompileStatic` and `@TypeChecked` regions. The server marks type checking as incomplete. Dynamic assignments, implicit conversions and calls with unknown parameter types can pass without a diagnostic.

The same parser serves preloaded files, on-demand reads, open buffers and snapshots. Workspace scans use a separate Groovy SQLite namespace. Snapshots use their revision-bound reader. Memory reports count Groovy sources in `groovy`, Gradle Groovy scripts in `jvmBuild`, and Kotlin DSL scripts in `gradleKts`.

## Reproducing the source probes

The [stdio tests](../integration/test/groovy.test.js) include synthetic mixed-language edits, cache reloads and watcher events. The [project probe](../integration/test/groovy-projects.js) takes local source trees from [CodeNarc 3334d941](https://github.com/CodeNarc/CodeNarc/tree/3334d9410884e1504bf287feb9ce406cfa1aae2b) and [Kafka 84caaa6e](https://github.com/apache/kafka/tree/84caaa6e9da06435411510a81fa321d4f99c351f). It copies only the relevant source files to temporary directories. The CodeNarc checks cover a cold same-package constructor inside a closure, five calls to `PropertyUtil.setPropertyFromString`, two predicate calls and the exact reference sets for both predicates' target methods. A separate check distinguishes the imported GMetrics interface from two fully qualified uses of CodeNarc’s own `SourceCode` type. The Kafka checks cover five Gradle build links.

From the repository root, with the integration dependencies installed, set `CODENARC` and `KAFKA` to those directories and run the following on Linux.

```sh
timeout 180s go test -trimpath -buildvcs=false -p 1 ./internal/jvm ./internal/server ./internal/syntax
timeout 180s npm --prefix integration run build
timeout 90s node --test integration/test/groovy.test.js
timeout 150s node integration/test/groovy-projects.js "$CODENARC" "$KAFKA"
```
