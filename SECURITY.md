# Security and local data

Use a current build from a trusted checkout. Review a project's build files and wrappers before trusting its workspace. The VS Code client requires workspace trust to start One LSP. Direct LSP clients must enforce their own trust boundary.

- The shared service uses per-user local sockets. Clients running as the same OS user are within that user's trust boundary. Session separation prevents accidental mixing of editor versions. Use distinct OS accounts for untrusted clients.
- A normal workspace reads enabled source files and local dependency caches. The SQLite index can contain paths, names, signatures and other source-derived data. Disable persistent indexing with `one-lsp.indexCache` or set `ONE_LSP_INDEX_CACHE=off` before starting the service. [Locations, retention and cleanup](docs/index-cache.md).
- Clicking an explicit JVM import can send allowed public artifact coordinates to Maven Central or Google Maven. Set `one-lsp.autoDownloadSources` to false and reload the window to disable automatic downloads. Explicit dependency sync uses the network. Maven and Gradle import can execute project scripts, wrappers and plugins.
- Use `one-lsp.rpcEnvironment` only for approved endpoint variables. Avoid secrets in configuration, logs or issue examples. Snapshot clients should supply authorized revision files only. [Snapshot behavior](docs/snapshots.md).

## Reporting a concern

Use GitHub's private **Report a vulnerability** action if available. If it is unavailable, ask the maintainers for a private channel without disclosing the details. Avoid public proof-of-concept submissions and never include credentials, proprietary source, cached indexes or full environment dumps.
