module github.com/polymorphicat/one-lsp

go 1.26.0

require (
	deps.dev/util/maven v0.0.0-20261210221507-d305aa4f6a17
	deps.dev/util/semver v0.0.0-20240109040450-1e316b822bc4
	github.com/Microsoft/go-winio v0.6.2
	github.com/UserNobody14/tree-sitter-dart v0.0.0-20261018035034-0038280b774b
	github.com/dekobon/tree-sitter-groovy v0.9.0
	github.com/golang/snappy v1.0.0
	github.com/mattn/go-sqlite3 v1.14.55
	github.com/microsoft/typescript-go/one-lsp-bridge v0.0.0
	github.com/pelletier/go-toml/v2 v2.3.0
	github.com/tree-sitter-grammars/tree-sitter-kotlin v1.1.0
	github.com/tree-sitter-grammars/tree-sitter-lua v0.5.0
	github.com/tree-sitter-grammars/tree-sitter-zig v1.1.2
	github.com/tree-sitter/go-tree-sitter v0.25.0
	github.com/tree-sitter/tree-sitter-bash v0.23.3
	github.com/tree-sitter/tree-sitter-c v0.23.4
	github.com/tree-sitter/tree-sitter-c-sharp v0.23.5
	github.com/tree-sitter/tree-sitter-cpp v0.23.4
	github.com/tree-sitter/tree-sitter-java v0.23.5
	github.com/tree-sitter/tree-sitter-javascript v0.23.1
	github.com/tree-sitter/tree-sitter-php v0.23.11
	github.com/tree-sitter/tree-sitter-python v0.23.6
	github.com/tree-sitter/tree-sitter-rust v0.23.2
	github.com/tree-sitter/tree-sitter-scala v0.26.15
	github.com/tree-sitter/tree-sitter-typescript v0.23.2
	github.com/uyha/tree-sitter-cmake v0.7.7
	golang.org/x/mod v0.37.0
	golang.org/x/sys v0.46.0
	gopkg.in/yaml.v3 v3.0.1
)

require (
	github.com/alexaandru/go-sitter-forest/clojure v1.9.1
	github.com/alexaandru/go-sitter-forest/perl v1.9.9
	github.com/alexaandru/go-sitter-forest/powershell v1.9.5
	github.com/alexaandru/go-sitter-forest/sql v1.9.13
	github.com/alexaandru/go-sitter-forest/swift v1.9.5
	github.com/go-json-experiment/json v0.0.0-20260623181947-01eb4420fa68 // indirect
	github.com/klauspost/cpuid/v2 v2.2.10 // indirect
	github.com/mattn/go-pointer v0.0.1 // indirect
	github.com/microsoft/typescript-go v0.0.0-20260820064610-89d5d5b2849a // indirect
	github.com/r-lib/tree-sitter-r v1.3.0
	github.com/tree-sitter/tree-sitter-elixir v0.3.5
	github.com/tree-sitter/tree-sitter-haskell v0.24.1
	github.com/tree-sitter/tree-sitter-julia v0.25.0
	github.com/tree-sitter/tree-sitter-ruby v0.23.1
	github.com/zeebo/xxh3 v1.1.0 // indirect
	golang.org/x/sync v0.21.0 // indirect
	golang.org/x/text v0.38.0 // indirect
)

replace github.com/microsoft/typescript-go/one-lsp-bridge => ./internal/tsbridge

replace github.com/tree-sitter/tree-sitter-elixir => github.com/elixir-lang/tree-sitter-elixir v0.3.5
