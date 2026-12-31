# Contributing to One LSP

Start from `dev` and target `dev` with a focused pull request. Use a small synthetic example and include the expected locations, edits or diagnostics. For a wrong jump, add a same-name negative case and exercise an unsaved change. For index changes, cover cold loading, cache restoration, removal and session isolation.

## Run locally

Use Go 1.26+, a C compiler, Node.js 22+ and npm. Rust tools are optional for the lightweight build. No editor is required.

```sh
ONE_LSP_RUST=0 ./scripts/test-languages.sh
python3 -B -m unittest discover -s integration/benchmark -p 'test_*.py'
go vet ./...
```

For the embedded engine, install Cargo, rustc 1.98+ and rust-src, then run `ONE_LSP_RUST=1 ONE_LSP_TEST_RACE=1 ./scripts/test-languages.sh`. See the [comparison harness](integration/benchmark/README.md) and [project samples](docs/build-navigation.md) for optional external data. Run checks locally. Avoid executing arbitrary build scripts from a sample repository.

Keep the runtime in one process. Use the request's revision and workspace when resolving a symbol. Add new dependencies to [the credits](THIRD_PARTY.md), retain upstream notices and update lockfiles. Both VS Code extensions and their tests live in [One Code](https://github.com/polymorphicat/one-code/tree/dev). Keep the server and its protocol tests independent of that checkout. Include exact test commands and known limitations. See [security reporting](SECURITY.md) for sensitive issues.
