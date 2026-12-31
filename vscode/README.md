# One LSP · Core

[Install the matching language packs](https://github.com/polymorphicat/one-code/tree/dev) · [Examples and limits](https://github.com/polymorphicat/one-lsp/blob/dev/docs/language-features.md) · [Credits](https://github.com/polymorphicat/one-lsp/blob/dev/THIRD_PARTY.md)

Core 0.25 shares one local service across trusted VS Code windows on macOS and Linux. Select the languages you use in One Code. Click **One LSP** in the status bar to see the current document, index progress and memory. Commands, settings and live status follow the VS Code display language. Change it with **Configure Display Language** and reload the window. Supported locales include English, 简体中文, Español, Português (Brasil), 日本語 and Deutsch.

0.25 支持六种界面语言。通过 VS Code 的 **配置显示语言** 命令切换并重载。每个窗口独立选择语言，原始编译诊断和构建日志保留原文。13 种语言已支持基础补全、声明高亮和有限的空白整理。高级语义支持按语言区分。

这是 One LSP 共用的 VS Code 核心扩展。扩展 ID 沿用 `rivetcat.one-lsp`。核心负责启动服务、索引、RPC、依赖管理、状态栏和工作区信任。macOS 和 Linux 上同一用户的受信任窗口默认共用一个后台服务，同一份已保存源码可直接复用。未保存的修改始终隔离。窗口关闭或异常退出时，只有该窗口独占的文件索引会被释放。如需独立进程，关闭 `one-lsp.shareWorkspaceIndex` 并重载窗口。

在 [One Code 的 dev 分支](https://github.com/polymorphicat/one-code/tree/dev) 运行 `./install.sh --all` 安装 Core 和全部 13 个独立语言扩展。默认 `./install.sh` 安装 Core、Go、Java 和 Kotlin（含 KTS）。可以只选需要的扩展，例如 `./install.sh rust python typescript`。从 0.12 升级时也要安装需要的语言扩展。单独安装核心不会自动接管任何语言。

0.23 在全部 13 种语言上接入 F2。打开受信任工作区，从声明或引用处按 F2 输入新名字，用 Shift+Enter 预览工作区修改。重命名会检查当前会话打开的版本和磁盘索引。普通函数的声明和调用可以跨文件修改，复杂重载、生成代码、别名自身和需要移动文件的类型可能无法重命名。反射或动态调用可能漏掉。只读快照与外部依赖不提供修改。详见[逐语言验证范围](https://github.com/polymorphicat/one-lsp/blob/dev/docs/language-features.md)。

语言扩展与下方的旧用户设置同时生效。停用语言包后如果仍能导航，请检查两处设置，修改后重载窗口。状态栏将 Cargo.toml、Cargo.lock、tsconfig.json 和 jsconfig.json 显示为“配置已同步”，表示当前版本已送达服务器，供项目分析使用。

0.22 新增 TypeScript、JavaScript、Java、Kotlin 类型诊断，Java 和 Kotlin 只覆盖部分基础类型。C 和 C++ 能识别部分不兼容的字面量实参。Rust 可以在本机编译时启用 [rustc 借用检查](https://github.com/polymorphicat/one-lsp/blob/dev/docs/diagnostics.md#借用检查)。点击状态栏可查看最近一次借用检查是否运行，以及输入是否受限。各功能在 One LSP 进程内运行。

0.25 扩充了 13 种语言的上下文补全与格式化，见[真实项目性能对照](../docs/editing-performance.md)。

0.21 支持当前文件高亮、折叠、选区扩展、源码函数签名和 Go 格式化。带内置 Rust 库的服务端支持类型诊断、悬停、补全、参数提示和类型定义。开启 `rust` 后，点击状态栏可查看当前 Rust 分析范围和进程内 Rust 堆占用。首次编译建议安装 rust-src 并在 One LSP 仓库运行 `ONE_LSP_RUST=1 ./install.sh --vscode`。不需要单独启动 rust-analyzer 服务。缺少依赖时会标注分析不完整。

Core 和服务端 0.20 起，在“问题”面板按来源 `one-lsp` 查看语法警告与 Go 错误。Go 支持预览重命名、整理导入及未导入标准库的补全。可在当前窗口的设置 JSON 中指定 `"one-lsp.goBuild": {"tags":["pro"],"mod":"mod","goWork":"off"}`，改为 `{}` 恢复默认。保存设置后自动重新筛选已加载的文件，未保存的编辑仍然保留。

Core 和服务端 0.19 起，在用户设置中加入以下配置即可按需启用 9 种语言的基础导航。保留所需语言，运行 **Developer: Reload Window**。配置默认关闭，支持定义、引用和符号查询。JS 包含 JSX。Scala 包含 sbt。启用 JVM 语言后可查 POM 属性和 Gradle 项目引用。启用 C 或 C++ 后可查 CMake。C/C++ 可跳到头文件声明。C# 和 PHP 查找跨文件命名空间时可能加载同根下的全部同语言文件。当前未提供这些语言的完整类型检查和补全。其他语言扩展也可能返回导航结果。

```json
{
  "one-lsp.navigationLanguages": ["javascript", "python", "c", "cpp", "rust", "csharp", "php", "shellscript", "scala"]
}
```

Core 和服务端 0.17 起，可在 VS Code 用户设置中开启 `one-lsp.typescriptNavigation` 并重载窗口。可信工作区里的 TypeScript、TSX、MTS 和 CTS 文件可使用 F12、查找引用和顶层符号搜索。默认关闭，使用 VS Code 自带的语法。导航支持相对导入和具名重导出。0.22 起，类型检查支持项目内的路径映射，尚未接入 npm 依赖树。内置 TypeScript 服务也可能提供导航结果。

从旧版迁移到 Core 0.16 时，请先完整安装一次并重载窗口。此后可在 One Code 或 One LSP 的 dev 分支运行 `git pull --ff-only && ./install.sh --server-only`，只更新服务端。VS Code 会自动重连、恢复未保存的文档并重新注册文件监听。点击状态栏可查看服务端版本与 PID。只读快照使用同一进程内的独立会话。

| 语言扩展 | 文件 |
| --- | --- |
| `rivetcat.one-code-go` | `.go` |
| `rivetcat.one-code-java` | `.java` |
| `rivetcat.one-code-kotlin` | `.kt`、`.kts`、`*.gradle.kts` 和 Gradle 版本目录 |

安装、启用或停用语言扩展后运行 **Developer: Reload Window**。打开匹配的源文件后，点击底栏的 One LSP 查看版本确认、各语言索引估算、缓存命中和服务端进程 RSS。受限工作区只使用语言扩展的静态功能。导入构建会执行项目脚本，需在可信工作区手动发起。

在混合项目中启用调用方和被调用方的语言扩展，即可使用跨语言导航。默认缓存已保存的源码和 JAR 索引。可在用户设置中关闭 `one-lsp.indexCache` 并重载。详情见 [服务端说明](https://github.com/polymorphicat/one-lsp/tree/dev)。

在 Kotlin、KTS 或 Java 的 `import` 路径上按 F12 或 ⌘ 单击。可信项目中会优先用本地源码，必要时按版本下载允许的公开依赖，完成后直接跳转。普通悬停保持离线，按住修饰键预览定义也可能触发下载。没有匹配源码时可查看只读 JAR 签名。

在 `build.gradle.kts` 的 `tasks.test { useJUnitPlatform() }` 中，对 `useJUnitPlatform` 按 F12 可以打开本地 Gradle 源码或签名。底栏显示 **Gradle 离线声明** 时，当前内容仅供参考，未匹配到具体的 Gradle 版本。

在 VS Code 用户设置中用 `one-lsp.sourceDownloadGroups` 指定允许发送到 Maven Central 或 Google Maven 的完整 group ID，或将 `one-lsp.autoDownloadSources` 设为 `false` 关闭自动下载。修改后重载窗口。私有库请用自己的构建工具准备依赖和源码，再执行 **One LSP: Reload Classpath**。显式执行 **One LSP: Sync Dependencies with Sources from Maven Central and Google Maven** 会尝试同步整个工程，可能将所有依赖坐标发送至公共仓库。

## 加载策略

默认 `one-lsp.indexMode` 为 `onDemand`。启动时先发现文件，打开和导航时加载相关源码，查引用会继续加载调用方。`preload` 在启动时处理全部已启用的源码。修改后重新加载窗口。状态栏的「已解析」表示当前文档已处理，「按需加载 3/40」表示当前输入中的 40 个候选文件已处理 3 个。点击状态栏查看详细覆盖情况。

## 本地开发

在 One LSP 仓库根目录运行 `npm --prefix vscode ci --ignore-scripts`、`npm --prefix vscode run build` 和 `code vscode`，按 F5 启动开发宿主。测试时请启用对应的 One Code 语言扩展或 TypeScript 导航开关。初始化参数 `languages` 只列出已启用的语言。直接测试服务端时可运行 `go test ./...`，不需要语言扩展。
