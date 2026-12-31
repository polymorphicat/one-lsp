# One service, multiple clients and revisions

| What varies | How it works |
| --- | --- |
| VS Code windows | Trusted windows with sharing enabled use one per-user service via Unix sockets on macOS and Linux or local named pipes on Windows. They have separate LSP connections, open documents and workspace settings. Disabling `one-lsp.shareWorkspaceIndex` and reloading starts a private process. |
| Project versions | Saved file identity includes the path, content and parser context. Two clients can have different in-memory edits to the same path. Use separate Git worktrees for simultaneous on-disk checkouts. Replacing a branch in one directory changes the disk view for all clients using that directory. |
| Review revisions | A snapshot uses an isolated read-only session and its own supplied files. A missing file cannot be inferred from a change list. One LSP does not silently read a different checkout to fill the gap. |
| Closing clients | If A has X and Y, and B has Y and Z, disconnecting A releases X and its private edits. B retains Y and Z. The shared daemon exits after 30 seconds with no workspace or snapshot connections. A quiet connected client still counts. SQLite has its own retention policy. |
| Server releases | One shared endpoint has one running binary at a time. A normal connection reuses the live process. `service ensure` checks availability. It does not compare or select versions. |

## Connecting after idle shutdown

Use `service ensure` before connecting or reconnecting. An idle service gives the caller a fresh 30-second window to connect. A new connection cancels the timer. After a disconnect, open a new LSP session and resynchronize any open documents. Polling `service status` or `service memory` does not prolong the grace period.

On Windows, run `& "$env:LOCALAPPDATA\one-lsp\one-lsp.exe" service ensure` in PowerShell. Parse the JSON output and use `workspacePipe` for a trusted workspace or `snapshotPipe` for a read-only revision. Both carry standard LSP framing. Never cache these names across restarts. Each process creates fresh named pipes, allows only the current user's SID and rejects remote connections. The `--socket` flag is Unix-only.

The default installation does not register a service. The optional Client registration commands create a per-user LaunchAgent without RunAtLoad or KeepAlive, a static systemd user unit, or a triggerless Windows scheduled task. Registration does not start a process at login. Client first checks for an existing daemon, then requests a start from the manager when needed. Other local applications can use `service ensure` directly. The same lifetime lock and idle policy apply in both cases. On macOS, leave `KeepAlive` off if using a LaunchAgent. Repeated restarts or scheduled `service ensure` calls can defeat idle shutdown. Dedicated stdio processes and explicit `--socket` listeners retain their own lifetimes.

## Check an upgrade

```sh
lsp="$HOME/.local/share/one-lsp/one-lsp"
"$lsp" --version
"$lsp" service status
```

The first command reads the installed binary. The second reports the running service, including the PID, version and session counts when running. Older binaries may lack `--version`. One Code pins the server by commit. The extension can use an existing executable at an absolute path set in `one-lsp.serverPath`. The universal VSIX asks before downloading a missing server by default. It verifies the archive against a pinned digest, checks the version and runs a self-test before installation. An explicit **One LSP: Update Server** or `./install.sh --server-only` replaces the default executable. A running server upgrades under a lock, keeping the previous executable for rollback. Shared clients reconnect after a restart. Reload the window after updating the extension itself.

For incompatible server builds, launch an explicit binary with `--stdio`, or use an isolated private socket and a separate `ONE_LSP_INDEX_CACHE`. Running an older checkout's installer can replace the shared version. A VS Code profile alone does not change the per-user daemon path.

[Session and upgrade tests](../integration/test/service.test.js) · [Shared index tests](../integration/test/shared.test.js) · [File identity](file-identity.md) · [Cache and retention](index-cache.md)
