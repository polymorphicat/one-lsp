# One LSP Client

[Installation](https://github.com/polymorphicat/one-code/tree/dev) · [Language coverage](https://github.com/polymorphicat/one-lsp/blob/dev/docs/language-features.md) · [Credits](https://github.com/polymorphicat/one-lsp/blob/dev/THIRD_PARTY.md)

This VS Code extension connects to a separately installed One LSP server. It never installs, downloads or updates a server executable.

- **Already have One LSP?** Install only Client. It looks for `~/.local/share/one-lsp/one-lsp`. If another application installed the executable elsewhere, set `one-lsp.serverPath` to its absolute path in VS Code user settings.
- **New installation?** Install the [One LSP Server extension](https://github.com/polymorphicat/one-lsp/tree/dev/vscode-server) for your platform as well. It provides the shared executable on first trusted activation. Only an explicit, confirmed update can replace an existing installation.
- **Upgrading?** Client keeps the extension ID `rivetcat.one-lsp`. Reload the window. The 13-language client includes the language assets. Disable old One Code language packs to avoid duplicate snippets. Use `one-lsp.bundledLanguages` to narrow the selection.

Open a supported file in a trusted workspace. Click **One LSP** in the status bar to inspect the current document, index activity, server version, PID and memory. If you installed a server after opening a file, run **One LSP: Show Status** to retry. Reload the window after changing a path or language setting.

On macOS and Linux, trusted windows share one local service. Unsaved edits stay in their session. The service exits 30 seconds after the last workspace or snapshot disconnects. Turn off `one-lsp.shareWorkspaceIndex` for a private process. The interface follows the VS Code display language and supports English, 简体中文, Español, Português (Brasil), 日本語 and Deutsch.

## 中文

客户端沿用 `rivetcat.one-lsp`，支持原位升级。默认连接 `~/.local/share/one-lsp/one-lsp`。已有服务时只需装 Client，其他安装位置可在 VS Code 用户设置中填写 `one-lsp.serverPath` 的绝对路径。没有服务时再安装 One LSP Server 扩展。两款扩展可独立安装和更新。

13 语言版可用 `one-lsp.bundledLanguages` 选择语言。已有独立语言包时可停用，避免重复片段。重载窗口后打开受信任项目中的源文件。点击底栏的 One LSP 可查看文件解析状态、索引进度、版本、PID 和内存占用。如果之前没有找到服务，安装后执行 **One LSP: 显示状态** 重试。

来自不同窗口的未保存编辑相互隔离。关闭最后一个工作区和只读快照连接 30 秒后，服务会退出。修改服务路径或语言选择后，请重载窗口。

## 编辑与导航

0.23 在全部 13 种语言上接入 F2。打开受信任工作区，从声明或引用处按 F2 输入新名字，用 Shift+Enter 预览工作区修改。重命名会检查当前会话打开的版本和磁盘索引。普通函数的声明和调用可以跨文件修改，复杂重载、生成代码、别名自身和需要移动文件的类型可能无法重命名。反射或动态调用可能漏掉。只读快照与外部依赖不提供修改。详见[逐语言验证范围](https://github.com/polymorphicat/one-lsp/blob/dev/docs/language-features.md)。

状态栏将 Cargo.toml、Cargo.lock、tsconfig.json 和 jsconfig.json 显示为“配置已同步”，表示当前版本已送达服务器，供项目分析使用。

0.22 新增 TypeScript、JavaScript、Java、Kotlin 类型诊断，Java 和 Kotlin 只覆盖部分基础类型。C 和 C++ 能识别部分不兼容的字面量实参。Rust 可以在本机编译时启用 [rustc 借用检查](https://github.com/polymorphicat/one-lsp/blob/dev/docs/diagnostics.md#借用检查)。点击状态栏可查看最近一次借用检查是否运行，以及输入是否受限。各功能在 One LSP 进程内运行。

0.25 扩充了 13 种语言的上下文补全与格式化，见[真实项目性能对照](https://github.com/polymorphicat/one-lsp/blob/dev/docs/editing-performance.md)。

0.21 支持当前文件高亮、折叠、选区扩展、源码函数签名和 Go 格式化。带内置 Rust 库的服务端支持类型诊断、悬停、补全、参数提示和类型定义。开启 `rust` 后，点击状态栏可查看当前 Rust 分析范围和进程内 Rust 堆占用。首次编译建议安装 rust-src 并在 One LSP 仓库运行 `ONE_LSP_RUST=1 ./install.sh --server-only`。不需要单独启动 rust-analyzer 服务。缺少依赖时会标注分析不完整。

Core 和服务端 0.20 起，在“问题”面板按来源 `one-lsp` 查看语法警告与 Go 错误。Go 支持预览重命名、整理导入及未导入标准库的补全。可在当前窗口的设置 JSON 中指定 `"one-lsp.goBuild": {"tags":["pro"],"mod":"mod","goWork":"off"}`，改为 `{}` 恢复默认。保存设置后自动重新筛选已加载的文件，未保存的编辑仍然保留。

在混合项目中启用调用方和被调用方的语言扩展，即可使用跨语言导航。默认缓存已保存的源码和 JAR 索引。可在用户设置中关闭 `one-lsp.indexCache` 并重载。详情见 [服务端说明](https://github.com/polymorphicat/one-lsp/tree/dev)。

在 Kotlin、KTS 或 Java 的 `import` 路径上按 F12 或 ⌘ 单击。可信项目中会优先用本地源码，必要时按版本下载允许的公开依赖，完成后直接跳转。普通悬停保持离线，按住修饰键预览定义也可能触发下载。没有匹配源码时可查看只读 JAR 签名。

在 `build.gradle.kts` 的 `tasks.test { useJUnitPlatform() }` 中，对 `useJUnitPlatform` 按 F12 可以打开本地 Gradle 源码或签名。底栏显示 **Gradle 离线声明** 时，当前内容仅供参考，未匹配到具体的 Gradle 版本。

在 VS Code 用户设置中用 `one-lsp.sourceDownloadGroups` 指定允许发送到 Maven Central 或 Google Maven 的完整 group ID，或将 `one-lsp.autoDownloadSources` 设为 `false` 关闭自动下载。修改后重载窗口。私有库请用自己的构建工具准备依赖和源码，再执行 **One LSP: Reload Classpath**。显式执行 **One LSP: Sync Dependencies with Sources from Maven Central and Google Maven** 会尝试同步整个工程，可能将所有依赖坐标发送至公共仓库。

## 加载策略

默认 `one-lsp.indexMode` 为 `onDemand`。启动时先发现文件，打开和导航时加载相关源码，查引用会继续加载调用方。`preload` 在启动时处理全部已启用的源码。修改后重新加载窗口。状态栏的「已解析」表示当前文档已处理，「按需加载 3/40」表示当前输入中的 40 个候选文件已处理 3 个。点击状态栏查看详细覆盖情况。

## 模块化安装和开发

使用 One Code 的 `./install.sh kotlin java` 可安装模块化客户端和所选独立语言包。这种安装方式沿用 `one-lsp.navigationLanguages` 和 `one-lsp.typescriptNavigation`。两种客户端使用同一个扩展 ID，选择一种即可。

开发客户端时先准备本机服务，在 One LSP 仓库根目录运行 `npm --prefix vscode ci --ignore-scripts` 和 `npm --prefix vscode test`。直接测试服务端可运行 `go test ./...`。在 One Code 仓库运行 `./scripts/verify-package.sh` 可在临时目录测试两个 VSIX 及共享服务。
