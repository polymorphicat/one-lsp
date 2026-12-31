# Offline license sources

The build reads installed modules and Cargo packages first. Keep these upstream copies for distributions that omit license files. The files retain the original wording.

| Local file | Upstream text and use |
| --- | --- |
| Go-LICENSE | [Go license](https://go.dev/LICENSE) for Go installations missing the standard notice |
| Rust-LICENSE-MIT | [Rust 1.100.1 MIT](https://github.com/rust-lang/rust/blob/1.100.1/LICENSE-MIT) for the standard library and Rust compiler crates |
| Rust-LICENSE-APACHE | [Rust 1.100.1 Apache-2.0](https://github.com/rust-lang/rust/blob/1.100.1/LICENSE-APACHE) including the Apache terms used by [pulldown-cmark-to-cmark](https://github.com/Byron/pulldown-cmark-to-cmark) |
| rust-analyzer-LICENSE-MIT | [rust-analyzer](https://github.com/rust-lang/rust-analyzer/blob/28ea28964d5e8630bceedf6edb1bc86b325add4a/LICENSE-MIT), including line-index and la-arena. [perf-event](https://github.com/jimblandy/perf-event) and [perf-event-open-sys](https://github.com/jimblandy/perf-event-open-sys) supply identical MIT text. |

Verify the upstream grant and update the package mapping in [rust-notices](../rust-notices/main.go) when changing a dependency that omits its license text. Retain separate NOTICE, copyright and exception files.
