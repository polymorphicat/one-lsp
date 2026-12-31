# One LSP Server

This optional extension installs the local One LSP executable for the current user.
It contributes no language providers. Install **One LSP Client** separately for VS Code navigation.

Open a trusted workspace once. If `~/.local/share/one-lsp/one-lsp` is missing,
the extension verifies and installs its bundled server there. An existing file is
left alone. To replace it deliberately, run **One LSP Server: Install or Update**
and confirm. This restarts a running service and disconnects active sessions.

If a package manager or another application manages your server, leave this
extension uninstalled. Removing this extension preserves the shared server and
cache for other local clients. The service starts on demand and exits 30 seconds
after the last workspace or snapshot disconnects.

## 中文

这是可选的服务端安装扩展。第一次打开受信任工作区时，仅在缺少服务端时安装。
若已有外部安装的 One LSP，只需安装客户端。要手动替换服务端，请在命令面板执行
**One LSP Server: 安装或更新** 并确认。卸载此扩展会保留其他程序共用的服务端和缓存。
