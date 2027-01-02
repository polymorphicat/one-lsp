# One LSP

[English](README.md) · [性能实测](#性能实测) · [0.25 补全与格式化实测](docs/editing-performance.md) · [0.24 功能对照](docs/language-features.md) · [授权与致谢](THIRD_PARTY.md) · [试用准备](docs/public-preview.md)

**VS Code 插件 One Code**（`polymorphicat.one-code`）由 [one-code 仓库](https://github.com/polymorphicat/one-code) 提供。[安装指南](https://github.com/polymorphicat/one-code/blob/main/README.zh-CN.md#安装-vs-code-扩展) · [插件源码](https://github.com/polymorphicat/one-code/tree/main/vscode-client)

**开发预览版 · One LSP 0.29.0 · Windows、macOS 和 Linux**

One Code 和 One LSP 0.29.0 默认启用全部 27 种语言。升级时会保留用户已有的语言列表。需要全部启用时，在 VS Code 中重置 `one-lsp.bundledLanguages` 后重新加载窗口。发布包尚未上线时可以从源码安装。

扩展支持中文、英语、西班牙语、葡萄牙语、日语和德语界面。扩展跟随每个窗口的 VS Code 显示语言。两个窗口可使用不同界面语言，共用同一个服务。原始诊断、构建日志和协议字段保留原文。

One LSP 的主服务用 Go 实现，可静态链接 Rust 语义引擎。[语言和文件类型](docs/navigation.md)列出了各语言的解析范围。普通 KTS 与 Gradle Kotlin DSL 归入 Kotlin。跨服务 RPC 导航与语言索引共享一个服务进程。日常索引与查询无需启动 JVM。Maven 和 Gradle 构建导入仅在可信项目中显式执行。

**本次新增的 10 种语言**中，Ruby、Swift、R、SQL、PowerShell、Perl、Elixir、Haskell、Julia 和 Clojure 使用进程内解析器，支持部分跨文件定义和引用、语法诊断及有限补全。重命名仅覆盖能唯一确定的部分导出符号。[能力边界](docs/language-preview.md) · [27 种语言实测报告](bench/results/0.29.0/coverage/REPORT.md) · [离线交互报告](bench/results/0.29.0/coverage/depth.zh-CN.html?raw=1)

维护入口见[请求路径、扩展点和代码整理报告](docs/cleanup-report.md)。

## 性能实测

### 0.29.0 · TypeScript 跳转

[首次响应与 P99](bench/results/0.29.0/ts-navigation/REPORT.md) · [空闲内存回收](bench/results/0.29.0/ts-navigation/README.md#idle-memory) · [复现步骤](bench/results/0.29.0/ts-navigation/README.md) · [27 种语言的跳转覆盖](bench/results/0.29.0/coverage/REPORT.md)

27 个公开工程、语言用例和构建脚本共 **957/957** 组固定位置与操作返回了预期目标集合，包含零目标和多目标。下方另列 TypeScript 引用结果与原生服务的差异。

在 VS Code 源码上，每次启动新进程，在 100 个不同的调用点逐个查引用，查询前不做定义跳转预热。合并三轮实测，A、B 两组的 P95 分别是 **1.91 秒** 和 **2.07 秒**，原生对照为 3.53 秒和 2.79 秒。One LSP 从启动到首次返回仍需 **7.4～16.6 秒**。两个对照版本均为同一台 Linux x64 主机上较早的测量。并发查引用的 P99 仍慢于原生，冷启动为 13.53 秒对 9.23 秒，暖启动为 17.70 秒对 8.48 秒。

![独立串行查引用的 P95、P99、首次响应及进程树内存峰值](bench/results/0.29.0/ts-navigation/references.svg)

全部六组负载中的进程树 RSS 采样峰值，按 0.28.0、0.29.0、原生服务的顺序为 **694.4 / 1,986.9 / 4,039.6 MiB**。另做的五轮空闲测试中，客户端始终保持连接，TypeScript 工程过期并回收后，RSS 降到 68～70 MiB。

<details>
<summary>展开查看定义、引用和工作区搜索的 P95 / P99，单位为毫秒</summary>

每格合计 300 次请求。A、B 各有 100 个不同调用点。成对测试在每个位置先查定义再查引用。并发测试在 50 次编辑后反复查询 11 个位置，最多同时处理 8 个请求，耗时包含排队。原生对照使用 typescript-language-server 6.1.0 和 TypeScript 5.9.3。

| 负载 | 操作 | 0.28.0 | 0.29.0 | 原生 |
| --- | --- | ---: | ---: | ---: |
| 独立 A | 引用 | 6,121.4 / 7,694.2 | 1,905.0 / 4,685.3 | 3,528.0 / 16,065.9 |
| 独立 B | 引用 | 5,948.6 / 7,187.1 | 2,070.4 / 9,166.0 | 2,787.2 / 16,023.1 |
| 成对 A | 定义 | 449.5 / 859.3 | 297.3 / 1,255.3 | 439.1 / 874.0 |
| 成对 A | 引用 | 8,230.9 / 12,600.9 | 1,783.1 / 4,177.0 | 4,513.9 / 12,834.9 |
| 成对 B | 定义 | 501.4 / 950.3 | 269.5 / 776.4 | 416.2 / 989.6 |
| 成对 B | 引用 | 6,078.8 / 7,378.1 | 2,487.4 / 9,896.7 | 3,830.0 / 13,341.1 |
| 并发冷启动 | 搜索 | 143.6 / 4,448.3 | 575.8 / 6,992.7 | 5,405.0 / 7,600.5 |
| 并发冷启动 | 定义 | 621.9 / 3,026.6 | 761.2 / 3,544.7 | 1,456.8 / 7,056.5 |
| 并发冷启动 | 引用 | 3,107.5 / 20,092.6 | 1,523.6 / 13,528.4 | 1,760.9 / 9,232.1 |
| 并发暖启动 | 搜索 | 310.3 / 1,836.2 | 356.0 / 2,046.6 | 7,663.5 / 11,639.9 |
| 并发暖启动 | 定义 | 274.8 / 729.6 | 491.5 / 4,331.8 | 1,657.4 / 6,441.5 |
| 并发暖启动 | 引用 | 1,852.7 / 11,437.7 | 1,756.5 / 17,698.5 | 2,178.3 / 8,475.0 |

600 次串行定义查询都命中预期位置。新版保留旧版的所有实测引用范围，并新增 577 处原生服务也返回的本地位置。在 `includeDeclaration: false` 下比较 600 次串行查引用的本地起点集合，其中 531 次仅因原生服务多返回预期声明而有差异，另有 66 次存在其他差异。[逐项核对方法](bench/results/0.29.0/ts-navigation/README.md#which-reference-starts-differ)

</details>

### 0.28.0 · 八个独立工程与两组混合负载

[完整报告](bench/results/0.28.0/REPORT.md) · [跳转用例](bench/results/0.28.0/NAVIGATION.md) · [下载中英文离线交互报告](bench/results/0.28.0/explorer.html?raw=1) · [复现方法](bench/README.md)

**One LSP 0.28.0** 在单项目冷启动对照中，有 **7/8** 组更早返回正确的定义，**7/8** 组进程树峰值 RSS 更低。在 Zig 项目上，ZLS 首次跳转更快，峰值 RSS 也更低。另有两组混合负载，比较一个多根工作区进程和四个并发原生服务。两侧都要在四个工程里各自命中正确目标才算就绪。

![八个单项目和两组混合负载下的首次正确跳转时间、峰值和稳定期内存](bench/results/0.28.0/overview.svg)

测试在 Linux x86-64 上直接发送 LSP 请求，资源上限为 4 核和 32 GiB。图中取三次运行的中位数。计时从发送 `initialize` 开始。冷启动使用新建的应用缓存，系统页缓存和编译器依赖可能已预热。RSS 包括子进程，共享页可能重复计入。

<details>
<summary>冷、热启动和编辑延迟</summary>

每格按 One LSP / 对照服务排列，时间单位为毫秒。编辑延迟从未保存修改算到文档大纲出现新标记，仅统计冷启动组中结果正确的请求，每侧共发 150 次。破折号表示未取得完整结果。

| 工程 | 首次跳转 · 冷 | 首次跳转 · 热 | 编辑 P95 | 通过的编辑数 |
| --- | ---: | ---: | ---: | ---: |
| Kubernetes · Go | 711.8 / 25,355.0 | 1,792.9 / 35,442.6 | 12.9 / 18.7 | 150 / 150 |
| VS Code · TypeScript | 145.5 / 32,801.7 | 188.2 / 42,489.8 | 57.7 / 23.3 | 150 / 150 |
| Tokio · Rust | 14,474.5 / 26,391.9 | 11,862.1 / 18,544.5 | 26.5 / 55.5 | 150 / 150 |
| Django · Python | 119.0 / 3,250.0 | 165.8 / 2,934.8 | 89.6 / 66.0 | 150 / 150 |
| ZLS · Zig | 198.9 / 109.5 | 75.0 / 165.5 | 31.2 / 17.0 | 150 / 150 |
| Kong · Lua | 80.0 / 22,961.1 | 47.8 / 18,493.7 | 19.2 / 3,149.7 | 150 / 149 |
| Pub · Dart | 240.8 / 5,204.7 | 54.4 / 968.5 | 57.8 / 1,615.9 | 150 / 150 |
| CodeNarc · Groovy (PR 120) | 44.0 / 13,044.6 | 63.6 / 16,788.1 | 5.4 / 54.8 | 150 / 150 |
| Go + TS + Rust + Python | 12,547.4 / 49,954.2 | 14,034.0 / 98,495.9 | 29.2 / 53.4 | 150 / 150 |
| Zig + Lua + Dart + Groovy | 221.3 / 74,175.0 | 183.8 / 25,847.1 | 56.8 / 1,405.2 | 150 / 148 |

</details>

<details>
<summary>0.28.0 工作区搜索、定义与引用的延迟</summary>

**工作区符号搜索**在 VS Code、Tokio 和 Kong 上[各回放 100 次](bench/results/0.28.0/REPORT.md#workspace-search-at-the-declaration)，目标声明均精确出现一次。三组分别轮询 11、13、13 处不同声明。计入两批 TypeScript 扩展样本及两种加载方式，共 1,000 次请求，涉及 206 处不同声明。允许同时返回其他重载和同名项。

在 VS Code 源码中，每场模拟 50 次编辑，随后查询相同的 11 个名称。搜索按名称和目标文件计分。表中延迟仅统计验证通过的请求，单位为毫秒，包含并发排队时间。

| 启动 | 服务 | 搜索命中 | 搜索 P95 | 搜索 P99 | 定义 P95 | 引用 P95 |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| 冷 | One LSP | 300/300 | 283.8 | 5,459.6 | 3,560.2 | 13,359.2 |
| 冷 | typescript-language-server | 300/300 | 6,332.2 | 7,591.9 | 1,999.2 | 3,034.1 |
| 热 | One LSP | 300/300 | 214.8 | 1,508.9 | 2,668.8 | 10,500.1 |
| 热 | typescript-language-server | 300/300 | 6,257.7 | 8,836.0 | 1,439.4 | 2,369.6 |

冷启动组的搜索 P99 仍超过 5 秒。同一负载下，原生服务的定义和引用 P95 更低。引用检查要求包含已知调用点，完整集合另做[逐位置对照](bench/results/0.28.0/REPORT.md#cross-file-navigation)。

</details>

**跳转怎样才算正确？** [0.28.0 的 480 条固定用例](bench/results/0.28.0/NAVIGATION.md)逐一核对目标集合，包含 90 条应为空和 102 条应有多个目标的情况。按需和预加载两种模式均通过。另有 [17 个上游工程的 246 项检查](bench/results/0.28.0/REPORT.md#real-projects-in-every-language)在两种模式下也全部通过。

根据前两批引用结果的差异选出 VS Code 源码里的 [745 个 TypeScript 位置](bench/results/0.28.0/REPORT.md#checking-uses-found-through-typescript-references)，两种模式返回的工作区目标都符合预期。其中 59 处指向工作区外的标准库。这批样本用于回归。[更大的两轮抽样](bench/results/0.28.0/REPORT.md#cross-file-navigation)衡量与原生服务的一致性，各语言表现不同。各服务的类型分析、诊断和索引范围也不同。Groovy 使用 [PR 构建](bench/results/0.28.0/REPORT.md#groovy-controls)作对照。

[旧版 13 项目补全实测](docs/editing-026.md) · [旧版复现方法](integration/benchmark/editing.md) · [跳转性能](docs/language-performance.md) · [安装](#安装)

## 安装

**VS Code 只需安装一个 [One Code 扩展](https://github.com/polymorphicat/one-code/tree/main/vscode-client)**。三个系统共用一个轻量 VSIX。0.29.0 覆盖 27 种语言，部分语法高亮沿用 VS Code 内置支持。首次在受信任的工作区打开支持的文件时，扩展会优先复用本机程序。未找到时，默认询问是否从 [GitHub Releases](https://github.com/polymorphicat/one-lsp/releases) 下载对应平台的服务端。安装前检查扩展内固定的 SHA-256、版本和程序自测结果。旧的独立 Server 扩展和 One Code 语言包可以卸载。

Windows、macOS 和 Linux 均支持 x64 和 arm64。Windows 默认使用 `%LOCALAPPDATA%\one-lsp\one-lsp.exe`，macOS 和 Linux 使用 `~/.local/share/one-lsp/one-lsp`。可以通过 **One Code: 关联已安装的服务端** 选择其他位置。默认按需启动。可选的用户级注册不会在登录时启动进程。

| macOS 或 Linux 下的源码安装方式 | 在 One Code 运行 |
| --- | --- |
| 安装跨平台扩展，默认启用 27 种语言，保留已有的自定义选择 | `./install.sh` |
| 仅安装或更新共享程序，不安装扩展 | `./install.sh --server-only` |

扩展 ID 是 `polymorphicat.one-code`。要替换默认程序，请执行 **One Code: 更新服务端** 并确认。若要同时取消注册并删除默认程序，先执行 **One Code: 卸载服务端** 再卸载扩展。单独卸载扩展会保留共享程序和缓存。外部程序由原安装渠道管理。

从源码构建扩展需要 Git、Node.js 22+、npm 和 unzip。如果对应的服务端尚未发布，可以使用 Go 1.26+ 和 C 编译器自行安装服务端。

**只需要服务端** 时，在 macOS 或 Linux 上检出所需版本，在本仓库根目录运行以下命令。需要 Go 1.26+ 和 C 编译器。macOS 可安装 Xcode Command Line Tools。首次编译会下载 Go 依赖。

```sh
./install.sh
lsp="$HOME/.local/share/one-lsp/one-lsp"
"$lsp" --version
"$lsp" --self-test
"$lsp" service ensure
"$lsp" service status
```

`./install.sh` 默认只安装服务端，不要求 Node.js 或 VS Code。`service ensure` 启动或复用共享进程，`service status` 查看运行版本与会话。直接使用 `--stdio` 启动普通会话，或按 [快照接入说明](docs/snapshots.md) 使用只读快照。

### Rust 类型检查

构建脚本在本机构建且有 Cargo、rustc 1.98+ 时，默认静态链接 rust-analyzer 的 IDE 库。首次编译需要下载锁定的 Rust 依赖。要确保安装的是内置版，请在本仓库运行以下命令。

```sh
rustup component add rust-src
ONE_LSP_RUST=1 ./install.sh --server-only
```

默认启用 Rust。对自定义工具链，将 `RUST_SRC_PATH` 设为标准库的 `library` 绝对路径并传给服务进程。普通工作区首次请求语义功能时才加载分析库。VS Code 状态栏详情会显示引擎、项目源文件数和进程内 Rust 堆用量。快照、`ONE_LSP_RUST=0` 和直接 `go build` 使用轻量检查。详见[单进程 Rust 分析](docs/diagnostics.md#rust-语义分析)及[早期 13 种语言的原生服务对照](docs/native-benchmark.md)。

0.22 可选接入同一进程中的 rustc 借用检查器，构建方法见[借用检查](docs/diagnostics.md#借用检查)。这个构建依赖固定版本的本机工具链。默认安装继续使用静态链接的 rust-analyzer。

### TypeScript、JavaScript、Java、Kotlin 和 C/C++

通过 LSP 拉取诊断返回类型错误。[0.27 的检查范围和实测方法](docs/diagnostics.md#027-新增检查)覆盖配置继承、泛型、指针和命名参数等场景。TypeScript 和 JavaScript 使用微软的 Go 版 TypeScript 编译器。Java 和 Kotlin 共用 JVM 符号索引，检查基础类型的传参、赋值、条件与返回值。C 和 C++ 能检查部分跨头文件和显式模板调用的字面量参数。这些检查都在服务进程内完成。详见[诊断范围与启用方法](docs/diagnostics.md#typescript-和-javascript)和[七种语言的三轮性能对照](docs/native-benchmark-0.22.md)。

[与各语言原生服务的差距及回归进展](docs/lsp-parity.md)列出未覆盖的工程配置、语义和编辑能力，以及八个真实工程的跳转、类型诊断与双客户端内存验证范围。

## 嵌入客户端

`./scripts/build-server.sh <输出目录>` 生成可执行文件 `one-lsp` 和 `THIRD_PARTY_NOTICES.txt`。客户端可在自己的临时目录调用此入口。构建脚本不访问任何编辑器仓库，交叉编译由调用方设置目标平台和 C 工具链。

在 [One Code](https://github.com/polymorphicat/one-code/tree/dev) 运行 `npm run vsix` 构建单个 VSIX，运行 `npm test` 检查激活和状态栏。选择语言由普通会话的 `initializationOptions.languages` 控制，可用 ID 见[语言列表](docs/navigation.md)。省略该选项时启用全部 27 种语言，空数组不索引任何语言。只读快照按传入文件及其修订解析。

## 补全与格式化

在已启用语言的文件里运行 VS Code 的“触发建议”命令，或在成员访问符后查看候选。选择“使用…格式化文档”并指定 One Code，可以比较不同扩展的输出。Go 使用标准库格式化，其他语言按各自语法规则处理常见的参数、运算符和代码块缩进，支持范围见 [13 个真实工程的正确性、耗时与内存对照](docs/editing-performance.md)。

## 重命名

在受信任工作区把光标放在已启用语言的声明或引用上，按 F2 输入新名称，用 Shift+Enter 预览修改。原有 17 种语言均提供 `textDocument/prepareRename` 和 `textDocument/rename`。0.29.0 新增的十种语言仅支持[能唯一绑定的部分导出声明](docs/language-preview.md)。遇到歧义或无法解析的用法时会拒绝改名。One LSP 返回工作区编辑，由客户端应用。只读快照和 JAR 不可改名。

从导入的原名发起时会修改源声明和可确认的调用，保留显式别名。想跨 Java、Kotlin/KTS 和 Scala 修改时，需要启用涉及的全部语言。Go 使用类型信息，其余语言依赖可静态识别的声明和引用。对重载、继承、别名自身、生成代码或需要移动文件的符号可能拒绝操作。请预览后再应用，尤其要检查动态调用、反射和未启用语言中的使用点。

[0.24 的 13 种语言功能对比](docs/language-features.md)列出原生服务对照、重命名边界和复现方法。性能另见[单语言性能报告](docs/language-performance.md)。

## 选择导航范围

One Code 0.29.0 默认启用 27 种语言。若只需要其中几种，在 VS Code 用户设置中配置 `one-lsp.bundledLanguages` 并执行 **Developer: Reload Window**。在受信任的工作区按 F12 跳转、Shift+F12 查引用，点击状态栏查看索引和内存。详见[文件类型、解析范围和自动化测试](docs/navigation.md)。

```json
{
  "one-lsp.bundledLanguages": ["go", "java", "kotlin", "typescript", "javascript"]
}
```

### Scala 与构建项目

启用 `scala` 后可打开 `.scala` 和 `.sbt`。在混合工程里同时启用涉及的 Java、Kotlin 语言。显式导入的类型优先按文件名定位，再校验包和符号。启用 JVM 语言时可查 Maven POM 和 Gradle Groovy 中的静态链接，启用 C 或 C++ 时可查 CMake。详见[构建项目回归与已知限制](docs/build-navigation.md)。

### TypeScript 和 TSX

启用 `typescript` 后打开受信任工程中的 `.ts`、`.tsx`、`.mts` 或 `.cts` 文件。VS Code 内置的 TypeScript 语法高亮可继续使用。内置语言服务也可能提供结果。想单独验证时，可在当前工作区临时禁用 **TypeScript and JavaScript Language Features** 并保留 **TypeScript Language Basics**。

- 在相对导入路径上按 F12 打开文件。在声明名、导入别名、具名重导出或使用处按 F12 转到定义。Shift+F12 查引用，文件与工作区符号搜索支持顶层声明。
- `onDemand` 下，定义查询沿相对导入链加载，引用查询补齐同根已启用的 TypeScript 和 JavaScript 文件。已保存的扫描结果可以跨窗口共享并写入 SQLite，未保存编辑只在当前会话生效。点击状态栏查看 TypeScript 文件数和索引估算。
- 常规导航按语法和词法作用域解析。TypeScript 额外支持部分成员的类型缩窄，npm 包和 `tsconfig` 路径映射仍有限制。诊断单独使用编译器，支持当前工程内的路径映射。同时启用 `javascript` 后，支持与 JS 和 JSX 文件之间的相对导入。

## 全局服务与更新

安装的文件版本可以运行 `~/.local/share/one-lsp/one-lsp --version` 查看，正在运行的服务版本见 `service status`。同一个共享端点同一时间运行一个服务版本，`ensure` 只保证进程存活。需要同时运行不同版本时可分别用 `--stdio`。同一个仓库并行使用不同分支时，用不同目录的 Git worktree。

Windows、macOS 和 Linux 上，同一用户的受信任 VS Code 窗口和只读快照客户端共用一个 One LSP 进程。关闭 VS Code 后，其他已连接的客户端仍可使用。自 0.27.2 起，最后一个工作区或快照连接断开 30 秒后，服务自动退出并保留磁盘缓存。期间有客户端重连就取消退出。已连接但暂时没有请求的客户端仍占用一个会话。

首次使用和断线重连时，客户端可执行 `service ensure` 再连接。预启动后 30 秒内没有连接也会退出。重复执行 `ensure` 会重新计时，查看 `status` 或 `memory` 不会。Windows 从每次 `service ensure` 的输出读取 `workspacePipe` 或 `snapshotPipe` 连接本机命名管道。安装时不会注册 launchd、systemd、Windows 服务或登录项。如果已有 LaunchAgent，请关闭 `KeepAlive`，避免空闲退出后又被拉起。

更换扩展后在各窗口执行 **Developer: Reload Window**。在本仓库或 One Code 的 `dev` 分支更新兼容的服务端时运行以下命令。

```sh
git pull --ff-only
./install.sh --server-only
"$HOME/.local/share/one-lsp/one-lsp" service status
```

安装器先运行双修订自检，再原子替换程序。运行中的服务会重启，未启动的服务留待首次访问。VS Code 断线后自动连接，重新发送工作区、未保存文档并恢复文件监听。进行中的导航可能需要重新触发。只读客户端可在原超时内重试一次查询。更新扩展本身时，在 One Code 运行 `./install.sh`。

| 命令 | 作用 |
| --- | --- |
| `one-lsp service status` | 不启动服务，显示运行状态、PID、版本、编辑器和快照连接数 |
| `one-lsp service memory` | 单次查询 RSS、Go 堆、GC 和 Rust 分配。服务未运行时返回运行状态 |
| `one-lsp service memory on` / `off` | 记录内存峰值。有请求时每 500 毫秒采样，空闲时每 30 秒一次，默认关闭。详见[使用方法和原生 LSP 实测](docs/memory.md) |
| `one-lsp service ensure` | 用于预启动或确认已有服务 |
| `one-lsp service restart` | 重新启动服务并让活动客户端重连 |
| `one-lsp service stop` | 停止服务。若希望保持停止，先关闭客户端，否则编辑器会再次拉起服务 |

上述命令使用安装路径 `~/.local/share/one-lsp/one-lsp`。私有目录 `~/.local/share/one-lsp/run` 权限为 `0700`。服务在 `workspace.sock` 接受编辑器会话，在 `snapshot.sock` 接受只读修订，两者的协议均为 LSP。控制命令另用 `control.sock`，套接字权限均为 `0600`。工具链和缓存环境以启动服务时为准，Go SDK 和模块路径优先采用当前编辑器传来的配置。修改 Maven 或 Gradle 缓存环境后可在对应终端执行 `service restart`。需要单独的服务环境时，关闭 `one-lsp.shareWorkspaceIndex` 并重载窗口。

多个窗口对同一路径、同一版本的已保存源码只保留一份文件级解析结果。A 打开 X、Y，B 打开 Y、Z 时，关闭 A 会释放 X，Y 和 Z 仍供 B 使用。未保存编辑、Go 类型检查、类路径和 RPC 关系按窗口隔离。点击底栏 **One Code** 可查看服务端版本、共享进程 PID、RSS、驻留文件数、本窗口文件数和内存复用次数。各语言按当前窗口的逻辑数据量估算，多窗口不能直接相加。

## 复用磁盘索引

默认按需加载。底栏显示加载策略和已处理的源码数，点击可查看索引覆盖及当前文件的解析状态。切换到 `"one-lsp.indexMode": "preload"` 并重载窗口可恢复启动时预加载。查引用时会按符号筛选可能的调用方，返回结果后底栏仍可能显示部分加载。查询工作区符号会补齐工作区索引。

普通工作区默认启用 SQLite 缓存。重新加载窗口后，点击底栏 **One Code** 查看源码和 JAR 的命中率、重建数、恢复时间及共享缓存的磁盘占用。切换 Git 分支后会按文件内容复用可用版本。若怀疑编辑器遗漏文件事件，执行 **One Code: 重新扫描工作区** 核对项目。

未保存的编辑只在内存里处理。索引可能包含源码片段、签名和注释。Mac 默认目录为 `~/Library/Caches/one-lsp/index`。可在 VS Code 设置中关闭 `one-lsp.indexCache` 后重新加载窗口。只读快照不使用该缓存。SQLite 在打开时和运行期间每小时分批清理 30 天没有使用的索引，活跃页目标为 256 MiB。

详见 [SQLite 缓存与九个真实项目的性能测试](docs/index-cache.md) 和 [文件版本、跨文件跳转与缓存回收](docs/file-identity.md)。加载策略见 [本地 Git 工作区的按需加载](docs/on-demand-loading.md)。逐个工程的实测见 [13 种语言的性能与引用位置对照](docs/language-performance.md)、[Go 跨包查询](docs/go-references.md) 和 [TypeScript、Java、JavaScript 与 Kotlin 的原生服务对照](docs/navigation-performance.md)。

## 浏览 Gradle Kotlin DSL

打开包含 `settings.gradle.kts` 的项目根目录。在 [示例构建脚本](examples/kotlin/build.gradle.kts) 上可以直接试用以下功能，无需先执行 Gradle。

- 在 `libs.plugins.kotlin.jvm` 或 `libs.kotlin.test` 上按 F12 跳到 [gradle/libs.versions.toml](examples/kotlin/gradle/libs.versions.toml)，悬停查看声明。在目录键上按 Shift+F12 反查脚本引用。输入 `libs.` 逐级补全库、插件、版本和依赖组。
- 在 `include(":app")`、`project(":app")` 或 `includeBuild("tools")` 的路径上按 F12 打开对应的 `build.gradle.kts`。在 `apply(from = "common.gradle.kts")` 上可以跳到引用的脚本。
- 在 `tasks.named("hello")` 或 `dependsOn("hello")` 的任务名上按 F12，定位同一脚本中用 `tasks.register` 或 `tasks.create` 声明的任务。
- 在 `tasks.test { useJUnitPlatform() }` 中对 `useJUnitPlatform` 按 F12，跳到 Gradle 的 `Test` 方法。`tasks.withType<Test>().configureEach`、`tasks.named<Test>` 和 `tasks.register<Test>` 也能识别这个接收者。`useJUnitPlatform { includeTags("smoke") }` 会定位到带配置参数的重载，`includeTags` 则跳到 `JUnitPlatformOptions`。

首次查询测试任务 API 时，One LSP 按最近的 Gradle Wrapper 指定的版本查找本地发行包，优先使用 `GRADLE_USER_HOME`（默认 `~/.gradle`）里带源码的 `-all` 包。也会检查 `GRADLE_HOME` 或服务进程在 `PATH` 里找到的 Gradle。只有二进制包时显示该版本的 JAR 签名。没有匹配的发行包时，常用方法会显示标有 `offline subset, version unspecified` 的离线声明，不能据此确认当前版本支持该方法。跳转不会执行构建脚本或下载 Gradle。

`*.gradle.kts` 与 `gradle.kts` 单独计入 Gradle KTS，普通 `.kts` 计入 Kotlin。默认版本目录的索引占用计入 Gradle KTS，文件数只统计脚本。导航使用已索引的文件、静态字符串和最近一层 `settings.gradle.kts`。动态计算的路径、自定义 `projectDir`、自定义版本目录及插件运行时生成的 DSL 成员可能无法解析。

## 使用 Go

从 0.20 起可在“问题”面板按来源 `one-lsp` 查看错误。支持未保存修改、依赖签名变更和模块语言版本。普通工作区还支持 Rust、TypeScript、JavaScript 的类型诊断和 Java、Kotlin 的部分类型检查。详见[诊断、Go 编辑和快照引用范围](docs/diagnostics.md)。

Go、Kotlin 和 Java 在同一工作区内可同时使用。打开 Go 项目时，建议把 `go.mod` 或包含 `go.work` 和相关模块的目录作为根目录。标准库导航需要扩展宿主上有 Go SDK，可通过 `GOROOT` 或 `PATH` 中的 `go` 定位。已有的第三方模块从 `GOMODCACHE` 或默认的 `GOPATH/pkg/mod` 读取。

- 在导入路径上按 F12 打开目标包声明，优先定位到 `doc.go`。在调用、变量、结构体字段或类型上按 F12 查看定义，Shift+F12 查找引用。在接口、具体类型或方法上执行“转到实现”，双向查找满足方法集的声明。还可查看调用层次、悬停签名和文件符号，按 Ctrl+T 搜索已启用语言的工作区符号。
- 在包名、接收者、表达式后的 `.` 触发补全。支持常见的泛型、嵌入字段、指针方法集、导入别名、局部变量遮蔽及未保存的修改。生产代码、同包测试和外部测试包分开检查。
- 加载源码时用 `go/parser` 建立声明、导入和标识符索引，按宿主的 `go/build` 条件筛选文件。查询时用 `go/types` 按包加载，编辑时使当前包和依赖它的包失效。未打开的标准库和模块缓存源码只保留导航所需的声明信息。反查引用先过滤无关文件，再核对声明位置。
- 在可信工作区按 F2 预览重命名。单独改名会破坏接口契约时，请从接口方法发起。补全未导入的标准库符号时可一并添加明确的导入，也可执行“整理导入”。编辑由客户端应用。
- 使用 `one-lsp.goBuild` 分窗口设置标签、模块模式和工作区选择。离线解析常见的 `go.work use`、本地 `replace`、`vendor` 和模块缓存版本。服务端不启动 `gopls`、运行 `go list`、生成代码或下载模块。完整传递依赖选择、cgo 生成代码、静态分析器及全文件格式化仍有限制。

## 跟踪跨服务调用

分别打开 [纯外部配置版](examples/rpc-external) 或 [源码注释版](examples/rpc) 作为工作区。两个示例演示相同的调用链。Go 调用 Kotlin Spring HTTP 接口，随后 Kotlin 通过 gRPC 调用 Go。无需启动服务或连接 Kubernetes。

```go
// one-lsp:rpc GET /items/{id} via env:CATALOG_URL
return http.Get(endpoint)
```

- 在 `Get` 上按 F12 查看本地函数，执行“转到实现”或点击标注上方的链接跳到远端处理函数。处理函数的引用与调用层次中也会出现跨服务调用方。
- `.one-lsp/rpc.json` 声明服务源码目录和清单文件。可使用 Kubernetes DNS、Service 端口与标签、容器环境变量、ConfigMap 或显式服务 ID。Spring MVC 路由自动复用，其他处理函数使用 `// one-lsp:serve grpc /shop.Pricing/Quote` 或外部规则。
- 外部配置写在 [`.one-lsp/rpc-bindings.json`](examples/rpc-external/.one-lsp/rpc-bindings.json)。`calls` 用服务 ID、函数全名和调用表达式定位客户端，`handlers` 用服务 ID 和函数全名定位处理函数。建议优先用于不能改源码的工程。函数内有多个相同调用时，可以单独用注释区分。
- **One Code: 预览注释中的 RPC 绑定** 生成未保存的 JSON 草稿。两种方式可共存，重复关系会合并，冲突时暂停该处远端跳转。
- **One Code: 显示 RPC 调用关系** 展示解析依据和缺失信息。遇到多个候选或配置不足时不跳转。详见 [RPC 标注和部署配置](docs/rpc.md)，包括如何按服务安全地传入运行时注入的端点。

## 试一下 Java 和 Kotlin 双向跳转

在 Java 或 Kotlin 的 `import api.*` 上按 F12 可查看当前文件实际通过该导入使用的声明，Java 同时支持 `import static util.Tools.*`。显式完整包名的使用不会算作通配符导入。

在同一目录下保存这两个文件。

**Person.kt**

```kotlin
package demo

data class Person(val name: String)

fun say(p: Person) = Greeter().greet(p)
```

**Greeter.java**

```java
package demo;

public class Greeter {
    public String greet(Person p) {
        return "Hello, " + p.getName();
    }
}
```

- 在 Kotlin 的 `greet` 上按 F12，跳到 Java 方法。在该方法上打开调用层次，查看 Kotlin 调用方 `say`。
- 在 Java 的 `getName` 上按 F12，跳到 Kotlin 的 `val name`。在该属性上按 Shift+F12 查找引用。
- 在 `p.` 后触发补全。还可以悬停查看签名，查找接口实现，或搜索文件和工作区符号。

## Maven、Gradle 和 JAR

### 在受信任的项目中导入构建

在命令面板运行 **One Code: 导入 Maven 或 Gradle 构建**。选择当前文件夹、系统里的 `mvn` 或 `gradle`，也可以选择项目自带的 Wrapper。构建在扩展宿主所在的机器运行，需要项目兼容的 JDK 和构建工具。**导入会运行项目脚本和插件，可能访问仓库、读取构建工具配置和凭据、下载依赖并写入构建目录。** 打开项目、编辑文件和普通 LSP 请求均不会执行构建。转到定义时的公开源码下载见下文。

- Maven 用 `maven-dependency-plugin:3.9.0:list` 逐模块导出实际解析的依赖路径和 scope。主源码使用 compile、provided、system，测试源码还可以看到 test 和 runtime。使用实际生效的 profile、父 POM、BOM、分类器、排除和版本仲裁。多模块项目依赖尚未发布的上游构件时，可以在导入参数中加入 `compile`。
- Gradle 通过临时 init script，在各子项目内解析编译配置和测试编译配置。插件、动态版本、替换规则和约束由 Gradle 处理。支持常见 JVM、Kotlin 多平台的 JVM 配置、Java 插件的自定义 source set 和 Android 默认 debug 变体。项目依赖优先导航到工作区源码。
- 在 VS Code 的 `one-lsp.mavenArguments` 和 `one-lsp.gradleArguments` 设置中，每个数组项对应一个构建参数。例如 `["-Pdev", "compile", "-DskipTests"]` 或 `["-Pflavor=dev"]`。修改参数、工具链、外部设置或动态版本后，请再次导入。避免把密钥放进命令行参数。
- 成功后会在 One LSP 缓存的 `.builds` 下保存按工作区根目录区分的类路径快照。服务重启直接读取快照。修改已跟踪的 POM、Gradle 脚本、版本目录等文件会使快照失效，服务暂时回到离线解析。失败或取消的构建不会覆盖上次成功的快照。**One Code: 清除构建类路径** 清除快照并切回离线解析，保留已下载的依赖。
- **One Code: 重新加载类路径** 重新读取本地状态，在输出面板显示构建工具、模块数、JAR 和类数、缺失项与问题。这个命令不会重新执行构建。外部缓存变化后可手动重载。

命令行中，One LSP 的选项写在目录之前，构建工具参数写在目录之后。两种构建文件同时存在时，CLI 默认选择 Maven。

```sh
one-lsp import /path/to/project
one-lsp import --tool maven /path/to/project -Pdev compile -DskipTests
one-lsp import --tool gradle --wrapper /path/to/project -Pflavor=dev
one-lsp classpath /path/to/project
one-lsp sync-sources /path/to/project
one-lsp forget /path/to/project
```

导入的是 JVM 外部依赖归档。常规目录按模块和主源码、测试源码区分，Java 插件声明的源码目录可覆盖默认映射。自定义 Kotlin target、Android 产品风味、复合构建、工作区外模块、仅以目录提供的 class 和动态生成的源码未全面覆盖。工作区源码仍共享索引，模块间源码的可见性不等同于编译器检查。快照大小上限为 4 MiB。

### 离线解析和按需下载

没有有效快照时，服务端静态读取构建文件和本地缓存。查找 `~/.m2/repository`、`$GRADLE_USER_HOME/caches/modules-2/files-2.1`（默认在 `~/.gradle` 下）、One LSP 缓存和项目内 `lib/`、`libs/` 的 JAR、AAR。可用 `MAVEN_REPO_LOCAL` 和 `ONE_LSP_CACHE` 指定离线 Maven 仓库与 One LSP 缓存，后者默认在系统用户缓存目录的 `one-lsp/repository`。

- Maven 静态读取父 POM、属性、`dependencyManagement`、BOM 和常见传递依赖。Gradle 静态读取 Groovy 和 Kotlin DSL 的常见配置、固定版本、简单变量、版本目录、`platform`、Spring Boot BOM 和本地模块元数据中的常见 JVM 变体。离线模式按根目录合并类路径，冲突时按广度优先的首次命中选择。需要实际的 profile 或插件行为时请使用构建导入。
- **One Code: 从 Maven Central 和 Google Maven 同步依赖** 或 `one-lsp sync /path/to/project` 可以补齐静态解析出的公网依赖。该操作将缺失的 AndroidX 坐标发给 Google Maven，其他坐标发给 Maven Central，校验 SHA-1 后写入独立缓存。它不会运行项目脚本或使用私有仓库凭据。含内部包名的项目宜使用自己的构建工具。遇到限流时可查看 `Retry-After`。

### 查看依赖声明

在 Kotlin、KTS 或 Java 的 `import` 行上，按住 ⌘ 单击路径中的包名、声明名或 `as` 别名，也可以按 F12。优先跳到项目源码。库声明优先打开匹配的本地 `-sources.jar`，底栏显示 **JAR 源码**。没有源码或无法准确匹配时显示 **JAR 签名**。重载会列出多个位置，星号导入最多列出当前文件用到的 64 个声明。可在匹配的声明处按 Shift+F12 反查工作区引用。只读依赖文件仅映射所属类或文件门面的已匹配声明，函数体内部没有完整索引。

打开 `examples/kotlin/src/test/kotlin/demo/GreeterTest.kt`，在 `import kotlin.test.Test` 上按 F12。首次下载时底栏会显示 **下载依赖源码**，完成后这一次跳转就会打开 `Annotations.kt`。后续查询可以直接复用磁盘缓存。

- Core 0.13.2 在可信工作区默认按需获取公开源码。只有明确的导入路径触发的 `textDocument/definition` 才会请求下载。VS Code 在按住 ⌘ 或 Ctrl 预览定义时也可能发出该请求。打开文件、普通悬停、补全、查引用和通配符导入不会触发下载。
- 本地 Maven、Gradle、One LSP 缓存和 JAR 同目录的源码包优先。已有 JAR 时按当前模块和源码集选中的版本只下载 `-sources.jar`。若连 JAR 也缺失，离线解析器会用导入包名匹配已声明的缺失依赖。仅当能确定唯一的固定版本候选时才取该 JAR 和源码包。常见包名映射包括 Kotlin 测试库、Spring Web、Okio 和 Gson。不会执行构建脚本、遍历下载传递依赖或修改项目文件。
- `one-lsp.sourceDownloadGroups` 列出允许查询的 Maven group ID，按完整名称匹配。用户列表替换默认列表。仅向 Maven Central 或 Google Maven（AndroidX）发送依赖坐标，下载校验后写入 One LSP 缓存。私有依赖请用自己的工具准备。完全关闭自动下载可在 VS Code 用户设置里将 `one-lsp.autoDownloadSources` 设为 `false`，然后重载窗口。工作区设置不能扩大权限。其他标准输入输出客户端需在 `initializationOptions.sourceDownloadGroups` 显式提供列表，只读快照始终离线。
- 下载在后台执行，同一依赖的请求合并。单次传输最多等待 12 秒，失败后一分钟内避免重试，遇到仓库限流会停止本次会话的自动下载。缺少源码时仍可查看已有的 JAR 签名。坐标不明确时可执行 **One Code: 导入 Maven 或 Gradle 构建** 获取真实类路径。
- 要预先下载整个项目的公开源码，可显式运行 **One Code: 从 Maven Central 和 Google Maven 同步依赖及源码**，或在命令行运行 `one-lsp sync-sources .` 再执行 **One Code: 重新加载类路径**。这两个手动同步入口使用构建快照或静态解析结果，可能发送项目中所有依赖的坐标，包含已下载的二进制依赖，不受自动下载分组限制。

- Java 视图读取 JVM 的 `Signature`、`MethodParameters`、`Exceptions` 和描述符。显示类型形参、交叉上界、嵌套泛型、通配符、数组、变长参数和抛出的异常。缺失参数名时使用 `arg0` 等占位符。简单的类类型参数可以沿调用链传播。
- Kotlin 视图读取 `kotlin.Metadata` 和 `.kotlin_module`。支持常见的泛型与可空类型、属性、主构造函数、顶层声明、扩展接收者、`suspend`、类型别名和 `@JvmName` 映射。默认参数用 `= …` 表示。Java 调用仍展示对应的 JVM 方法。缺少可用元数据时回退到 Java 视图。签名页不包含函数体、原始默认值和注释。
- 建立类路径时记录类名和 ZIP 位置，按需读取字节码。每个工作区根目录的各模块共用最多 64 个类、估算权重约 4 MiB 的签名和依赖源码缓存，另有约 1 MiB 的 Kotlin 导出名称缓存。整个进程还需要源码索引和类目录。源码包上限为 64 MiB，单个源码文件上限为 1 MiB。单个 class 上限为 4 MiB。AAR 只读取不超过 16 MiB 的内嵌 `classes.jar`。跳过匿名内部类、版本专用条目、其他嵌套 JAR 和 Android SDK。
- 其他客户端需为 `one-lsp:` URI 提供只读文档，用 `oneLsp/readClass` 和 `{"uri":"one-lsp:/…"}` 获取文本。`oneLsp/classpath` 查询状态，`oneLsp/reloadClasspath` 重新读取本地依赖。

## 在 Spring 项目中使用

- 按 Ctrl+T（macOS 上按 ⌘T）搜索工作区符号。输入 `/owners` 或 `GET /owners` 可定位控制器方法。类和方法的路径会合并，支持常见的 `@RequestMapping`、`@GetMapping`、`@PostMapping`、`@PutMapping`、`@PatchMapping` 和 `@DeleteMapping`。未指定 HTTP 方法的映射显示为 `ANY`。
- 输入 `Bean ` 和名称查找组件、`@Bean` 工厂方法及直接继承 Spring Data 仓储接口的声明。悬停在声明上可查看解析出的路由或 Bean 名称。
- 在注入变量上执行 **Go to Implementations**（Ctrl+F12），查找构造器注入、直接字段赋值、`@Autowired` 和 `@Bean` 参数对应的候选。支持按 `@Qualifier` 和 `@Primary` 筛选。对于运行时生成的 Spring Data 代理，跳到工作区中的仓储接口。

索引依据源码中的导入、注解和字面量。未执行 Spring 容器初始化，不解析激活的 profile、条件装配、占位符、组合注解或 OpenAPI 生成接口。搜索结果只能表示静态候选。

## 单独构建与测试

在仓库根目录运行 `./scripts/test-languages.sh` 可一次执行 Go 单元测试、双修订自检和真实服务端 JSON-RPC 回归。脚本使用临时目录安装锁定的协议测试依赖、构建服务端并隔离索引缓存。需要 Go、C 编译器、Node.js 22+ 和 npm。它不会替换已经安装的服务，所有请求均直接发送给服务端，全程无需启动编辑器。

可选环境变量包括 `ONE_LSP_TEST_RACE=1`（Go 竞态检测）、`ONE_LSP_TEST_SOURCES=1`（已准备好示例依赖源码）和 `ONE_LSP_TEST_DOWNLOADS=1`（隔离缓存中实际下载公开依赖）。默认跳过需要这些额外条件的用例。

内存压力测试、8 个固定版本工程的跳转验收与真实 VS Code 扩展宿主测试见[复跑自动化测试](docs/navigation.md#复跑自动化测试)。

若只运行单独的构建和测试步骤，可用以下命令。

```sh
go build -buildvcs=false -o one-lsp ./cmd/one-lsp
go test ./...
go vet ./...
cd integration
npm ci
npm test
```

`npm test` 会启动真实的服务端子进程，通过 JSON-RPC 测试混合语言导航、调用层次、编辑器缓冲区和磁盘变更。其他客户端可以把 `one-lsp` 配置为 stdio 命令，同时注册 `go`、`java` 和 `kotlin`，初始化时传入 `workspaceFolders` 或 `rootUri`。使用 UTF-16 位置和全文同步。外部文件变更通过 `workspace/didChangeWatchedFiles` 通知。

## 真实项目回归测试

### 0.6 的外部 RPC 配置回归

`npm test` 覆盖零注释源码、Go 和 JVM 的符号匹配、局部重载、嵌套调用、重命名和未保存的修改、删除和重建配置、混用去重、冲突与迁移预览。

在仓库根目录准备 grpc-go，再从协议测试目录运行真实源码回归。

```sh
go mod download google.golang.org/grpc@v1.71.0
cd integration
npm ci
npm run test:rpc
```

`test/rpc-project.js` 复制 grpc-go v1.71.0 的 830 个 Go 文件，业务源码保持原样。测试用外部配置把 HTTP/2 互操作客户端和测试服务绑定到同一 gRPC 方法，核对第 82、93、104 行的 `tc.UnaryCall` 均定位到 `interop/test_utils.go` 第 727 行。另一个函数内重复调用两次时，断言报告歧义。服务映射由测试提供，未运行上游程序或连接真实服务。

Linux x64 上三轮独立 LSP 会话的中位数为初始化 281 ms，取得 RPC 报告、三次“转到实现”和一次 CodeLens 请求合计 5 ms，进程峰值约 22.1 MiB。该测试只需要声明和调用语法，未触发完整的 Go 类型查询。下文另列按需加载类型后的内存数据。

### 0.5 的 Go 和 RPC 回归

在仓库根目录运行。测试需要本机 Go SDK。下载只用于准备指定版本的真实项目，不执行上游测试或构建脚本。

```sh
go mod download github.com/go-chi/chi/v5@v5.2.1 golang.org/x/sync@v0.11.0 google.golang.org/grpc@v1.71.0
cd integration
npm ci
npm test
npm run test:go
```

`integration/test/go-projects.js` 为每个项目启动一个干净的 LSP 进程，每个调用点验证定义位置、悬停和反向引用。下表是 Linux x64、Go 1.27.5 上三个独立会话的中位数。扫描后和查询后的内存均为该时刻的 `VmHWM`，表示进程启动至该时刻的最高常驻内存，单位 MiB。查询时间包含首次按需解析依赖和全部 9 个请求，不含 VS Code 或模块下载。

| 项目 | 检查 | 扫描 ms | 扫描峰值 | 查询总计 ms | 会话峰值 |
| --- | ---: | ---: | ---: | ---: | ---: |
| chi v5.2.1 | 9 | 19 | 14.1 | 543 | 57.9 |
| x/sync v0.11.0 | 9 | 8 | 11.0 | 453 | 57.1 |
| grpc-go v1.71.0 | 9 | 283 | 21.3 | 1,181 | 112.2 |

扩展宿主中的 RPC、Kotlin 和界面回归由 [One Code](https://github.com/polymorphicat/one-code/tree/dev) 运行。服务端的 `integration/` 仅在本地通过标准输入输出测试协议，测试工具需要 Node.js 22+ 和 npm。

### JVM 和 Spring 真实项目

在 `integration/` 完成 `npm ci` 后可运行以下测试。首次运行需要 Git 和 GitHub 读取权限，缓存目录放在仓库外。

```sh
npm run test:projects -- /path/to/projects
```

脚本 `integration/test/projects.js` 固定了六个上游提交，只下载并读取源码，不执行上游构建脚本。再次运行会复用检出并检查版本和工作区状态。每个项目启动一个独立 LSP 会话，检查选定跳转的文件、行号和标识符，以及部分反向引用、调用方和 Spring 符号。输出包含初始化耗时、Linux 上初始化后的进程常驻内存，以及本次会话的常驻内存峰值。

| 项目 | 源码检查数 | 主要场景 |
| --- | ---: | --- |
| Okio | 13 | 同名扩展函数、多平台源码集、隐式接收者 |
| kotlinx.serialization | 14 | 工厂函数、链式调用和跨文件扩展 |
| Gson | 11 | 嵌套调用、重载和增强 for 循环 |
| Spring PetClinic Kotlin | 15 | 可空查询结果、集合、路由和仓储 |
| Spring PetClinic Java | 11 | 继承、重载、路由和仓储 |
| Spring PetClinic REST | 6 | 服务注入、接口实现和 Bean 搜索 |

JAR 回归测试需要先准备依赖缓存。以下命令在 `integration/` 运行，适用于上面已经检出的六个项目。首次同步可能需要几分钟。在原有 70 项源码检查之外，脚本会核对 14 个外部声明的版本、位置、签名与悬停结果，检查 14 条反向引用和 7 个补全场景。存在缺包或类路径报错时测试会失败。可用 `PROJECT=okio` 等环境变量单独运行某个项目。

```sh
for project in okio kotlinx.serialization gson spring-petclinic-kotlin spring-petclinic spring-petclinic-rest
do
  ./bin/one-lsp sync "/path/to/projects/$project" || break
done
CHECK_JARS=1 node test/projects.js /path/to/projects
```

### 0.4 的原生构建回归

在相同提交的独立测试副本上显式运行构建导入，再用 `CHECK_IMPORT=1` 要求每个项目都有有效快照。脚本会拒绝静态回退。下面的 `root` 是包含六个受信任项目副本的目录，在 `integration/` 执行。

```sh
root=/path/to/copies
for project in okio kotlinx.serialization spring-petclinic-kotlin spring-petclinic spring-petclinic-rest
do
  ./bin/one-lsp import "$root/$project" || exit 1
done
./bin/one-lsp import "$root/gson" compile -DskipTests -Dcheckstyle.skip=true -Dspotless.check.skip=true
CHECK_IMPORT=1 node test/projects.js "$root"
```

本次在 Linux x64 使用 JDK 21、Maven 3.10.2 和 Gradle 9.9.3，额外提供 JDK 8、11 和 17 满足各项目的工具链要求。Gson 先编译上游模块。kotlinx.serialization 的镜像和 R8 存储库在当前网络返回 403，仅在构建测试副本中将镜像换成官方仓库，将混淆规则测试工具 R8 9.1.29 换成 Google Maven 上的 9.1.31。15 个模块都已导入，Java 和 Kotlin 源码未改。该次测试使用 `ALLOW_BUILD_OVERRIDES=1`，允许修改已有 Gradle 构建脚本。离线回归使用未改动的检出。两种模式各通过 105 项检查，未执行上游完整测试套件。

下表是三个独立 LSP 会话的中位数。每轮对每个项目重新启动进程，读取已导出的快照，运行源码和依赖回归。记录初始化耗时、初始化后 RSS 和会话结束前的 VmHWM，单位为 MiB。JAR 数包括 AAR 和测试依赖。数据不包含 VS Code 和构建进程。

| 项目 | 工具 | 模块 | JAR | 检查 | 初始化 ms | 初始 RSS | 峰值 RSS |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Okio | Gradle | 11 | 39 | 21 | 1,368 | 52.6 | 56.3 |
| kotlinx.serialization | Gradle | 15 | 58 | 19 | 1,984 | 64.4 | 67.4 |
| Gson | Maven | 8 | 69 | 18 | 1,218 | 51.8 | 55.1 |
| Spring PetClinic Kotlin | Gradle | 1 | 144 | 20 | 168 | 25.1 | 25.2 |
| Spring PetClinic Java | Maven | 1 | 157 | 16 | 211 | 29.9 | 30.2 |
| Spring PetClinic REST | Maven | 1 | 148 | 11 | 266 | 27.3 | 28.2 |

构建导入另计。在已有依赖缓存的情况下，每约 100 ms 统计一次导入进程及子进程的 RSS 之和。PetClinic Java 的 Maven 导入峰值为 244.2 MiB，Kotlin 版 Gradle 为 623.3 MiB。Okio 的一次 Gradle 导入达到 1,331.7 MiB，预热后重测为 716.6 MiB。把 worker 数调到 1 并设置 384 MiB 堆和 Serial GC 后重测为 692.9 MiB。默认测试配置为两个 worker、640 MiB 堆。RSS 加总可能重复计入共享页面，采样也可能遗漏瞬时峰值。Gradle 使用单次构建进程，正常结束后退出。日常导航不需要保留这些 JVM。

### 复现签名和构建测试

以下命令在仓库根目录运行。`interop.sh` 用 `javac -parameters` 和 `kotlinc` 编译真实的测试库并打成临时 JAR，也可把 `KOTLIN_COMPILER_LIB` 指向带有 Kotlin 编译器的 Gradle 发行版 `lib` 目录。原生构建测试使用临时项目，要求 PATH 中有 `mvn`、`gradle` 和 JDK，并且 Maven 依赖插件 3.9.0 已缓存。

```sh
integration/test/interop.sh
ONE_LSP_TEST_BUILDS=1 go test -count=1 ./internal/deps -run TestNativeBuilds
```

可把 `ONE_LSP_KOTLIN_JARS` 设置为本地的 okio-jvm 3.15.0、kotlinx-serialization-json-jvm 和 core-jvm 1.6.0、kotlin-stdlib 2.4.21 四个 JAR 路径组成的列表（Linux 用冒号分隔），运行 `go test -count=1 ./internal/jvm -run TestPublishedKotlinLibraries`。检查 `Source.buffer()`、`JsonElement.jsonObject`、`buildJsonObject` 和 `listOfNotNull` 的 Kotlin 声明。

在 VS Code 1.108.0 扩展开发宿主中，使用单独的工作区和临时编译库验证了 Gradle 动态文件依赖导入、Kotlin 扩展函数补全、F12 打开 Kotlin 和 Java 泛型声明、Shift+F12 从 Kotlin 的 `transform` 找到 Java 的 `transformValues` 调用。

### 早期版本内存对照

在 Linux x64 上使用 Go 1.27.5 编译的 0.2.0 和 0.3.0，各自为每个项目启动一个新的 LSP 进程。两版使用相同的上游提交和 70 项源码请求，交替运行三轮。表中为初始化完成时 `/proc/<pid>/status` 的 `VmRSS` 和初始化耗时的中位数。0.3.0 已预先同步依赖，计时包含读取 POM 和建立 JAR 类目录，不包含下载、VS Code 和系统文件缓存。数字可用于比较本轮开销，其他机器的结果会浮动。

| 项目 | JAR 数 | 类目录条目 | 0.2 RSS (MiB) | 0.3 RSS (MiB) | 0.2 初始化 (ms) | 0.3 初始化 (ms) |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Okio | 41 | 6,413 | 47.1 | 54.7 | 1,310 | 1,392 |
| kotlinx.serialization | 52 | 12,598 | 55.4 | 61.0 | 1,746 | 1,924 |
| Gson | 57 | 10,630 | 42.8 | 50.3 | 1,101 | 1,172 |
| Spring PetClinic Kotlin | 150 | 37,660 | 12.1 | 27.8 | 52 | 290 |
| Spring PetClinic Java | 158 | 48,191 | 11.0 | 26.2 | 73 | 297 |
| Spring PetClinic REST | 149 | 38,839 | 14.4 | 28.6 | 189 | 402 |

可用 `LSP_BINARY=/path/to/one-lsp node test/projects.js /path/to/projects` 指定不同版本，做同样的对比。另一次启用 `CHECK_JARS=1` 的完整测试通过了 105 项检查。0.3 的数据仅涵盖静态解析。

## JVM 索引范围与限制

- 使用 Tree-sitter 解析 `.java`、`.kt` 和 `.kts`。首次扫描跳过常见构建和缓存目录、符号链接及超过 8 MiB 的文件。修改时只重新索引对应文件。每次提取后释放语法树，仅为打开的文档保留全文。
- 解析包、显式导入、通配符导入、Kotlin 别名、局部变量、显式类型、部分初始化表达式和继承关系。支持常见 JVM 映射，包括 Kotlin 属性访问器、Java getter、伴生对象、`INSTANCE`、`FileNameKt` 和 `@file:JvmName`。
- 尚未自动加载 JDK 声明。缺失 Signature 的字节码只能提供擦除后的类型。Kotlin 元数据目前覆盖常见的 1.x 和 2.x JVM 声明，部分编译器插件、合成成员、复杂类型别名和多文件门面可能无法准确映射。重载按参数数量、可推断的实参类型和源码集筛选，无法区分时保留多个候选。泛型、扩展函数、可见性、动态分派和复杂类型推断可能产生遗漏或误匹配。调用层次展示能静态解析的方法和函数调用。
- JVM 支持源码与依赖签名导航、部分类型诊断、上下文补全、重命名和常用空白格式化。复杂泛型、动态生成的源码与编译器插件仍有覆盖缺口。
