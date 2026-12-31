# One LSP 0.22.0 大工程实测

测试版本为 dev 的 3a580ce。8 份上游源码合计 37,116 个所测语言的文件、8,260,002 个换行符。通过 stdio 和本地 Unix socket 直接测试 LSP，未运行编辑器。VS Code 在这里是一份 TypeScript 源码。

**值得先处理的三个问题**

1. 修复会返回错误位置的引用。Tokio 的函数引用指向同名字段。curl 和 Abseil 也有真实漏跳。详见下方逐点检查。
2. 首次操作的等待时间过长。Kafka 首次跳转用了 25.05 秒，VS Code 首次反查用了 29.16 秒。Kubernetes 即使复用 5,062 个文件版本，第二个客户端首次跳转仍在 10 秒以上。
3. 缩小类型检查差距。Abseil 的语法解析失败导致整份文档退回语法诊断。Tokio 的默认构建配置和目标依赖解析影响了语义覆盖。默认设置下 8 个故意改错的调用中有 6 个报错并在恢复后清除，显式打开 Tokio 的 sync 后为 7 个。

## 工程与调用点

文件数按扩展名统计，包含测试、第三方目录和生成的源码，排除符号链接。行数用换行符估算，包含空行和注释。服务端发现、选中、加载和共享文件的口径各有不同。项目和调用列分别指向固定提交和实际测试行。

| 上游版本 | 语言 | 文件 | 换行符 | 调用 |
|---|---|---:|---:|---|
| [Kubernetes v1.32.0](https://github.com/kubernetes/kubernetes/tree/70d3cc986aa8221cd1dfb1121852688902d3bf53) | go | 15,208 | 4,514,914 | [`IsValidPortNum`](https://github.com/kubernetes/kubernetes/blob/70d3cc986aa8221cd1dfb1121852688902d3bf53/pkg/apis/networking/validation/validation.go#L76) |
| [Kafka 3.9.0](https://github.com/apache/kafka/tree/84caaa6e9da06435411510a81fa321d4f99c351f) | java | 4,969 | 1,132,010 | [`sleep`](https://github.com/apache/kafka/blob/84caaa6e9da06435411510a81fa321d4f99c351f/clients/src/main/java/org/apache/kafka/common/utils/SystemTime.java#L46) |
| [VS Code 1.95.3](https://github.com/microsoft/vscode/tree/f1a4fb101478ce6ec82fe9627c43efbf9e98c813) | typescript | 5,121 | 1,484,362 | [`clamp`](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/editor/common/services/languageFeatureDebounce.ts#L110) |
| [webpack v5.97.1](https://github.com/webpack/webpack/tree/3612d36e44bda5644dc3b353e2cade7fe442ba59) | javascript | 7,325 | 225,213 | [`propertyAccess`](https://github.com/webpack/webpack/blob/3612d36e44bda5644dc3b353e2cade7fe442ba59/lib/library/AssignLibraryPlugin.js#L69) |
| [Ktor 3.1.2](https://github.com/ktorio/ktor/tree/7b5e3138f10d6353ec589fd5fa643bcd23df9c6a) | kotlin | 2,058 | 208,886 | [`parseHeaderValue`](https://github.com/ktorio/ktor/blob/7b5e3138f10d6353ec589fd5fa643bcd23df9c6a/ktor-http/common/src/io/ktor/http/HeaderValueWithParameters.kt#L70) |
| [curl curl-8_11_1](https://github.com/curl/curl/tree/75a2079d5c28debb2eaa848ca9430f1fe0d7844c) | c | 883 | 269,560 | [`curlx_uztosi`](https://github.com/curl/curl/blob/75a2079d5c28debb2eaa848ca9430f1fe0d7844c/lib/escape.c#L196) |
| [Abseil 20250127.1](https://github.com/abseil/abseil-cpp/tree/d9e4955c65cd4367dd6bf46f4ccb8cd3d100540b) | cpp | 819 | 262,450 | [`StrError`](https://github.com/abseil/abseil-cpp/blob/d9e4955c65cd4367dd6bf46f4ccb8cd3d100540b/absl/status/status.cc#L404) |
| [Tokio tokio-1.48.0](https://github.com/tokio-rs/tokio/tree/556820ff84030b37e74e11b86b7733f5795770ea) | rust | 733 | 162,607 | [`start_index`](https://github.com/tokio-rs/tokio/blob/556820ff84030b37e74e11b86b7733f5795770ea/tokio/src/sync/mpsc/list.rs#L98) |

## 新进程对照

每个项目每侧各冷启 **1 次**，新建 One LSP SQLite 目录和原生服务工作目录，保留操作系统文件缓存及已安装的工具链缓存。先测 One LSP，再测原生服务，未随机交替。全表用于定位瓶颈，单次读数不能推断稳定排名。两侧分析范围不同，进程峰值均为实测，不能据此推断功能等价。

| 项目 | 首跳 One 秒 | 原生秒 | 热跳 One 毫秒 | 原生毫秒 | 反查 One 秒 | 原生秒 | 峰值 One MiB | 原生 MiB |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| Kubernetes | 13.57 | 12.35 | 0.28 | 0.3 | 23.09 | 15.49 | 1,076.4 | 4,275.7 |
| Kafka | 25.05 | 6.96 | 0.22 | 58.83 | 1.94 | 43.73 | 725.6 | 1,455.8 |
| VS Code | 0.88 | 12.02 | 0.11 | 1.13 | 29.16 | 0.19 | 380.0 | 2,330.6 |
| webpack | 0.62 | 3.02 | 0.28 | 0.82 | 3.78 | 0.07 | 174.2 | 743.9 |
| Ktor | 0.71 | 9.13 | 0.34 | 9.16 | 5.20 | 4.53 | 140.8 | 2,949.6 |
| curl | 0.33 | 0.54 | 0.63 | 0.23 | 2.72 | 0.03 | 88.9 | 95.1 |
| Abseil | 1.46 | 1.73 | 2.9 | 0.35 | 6.80 | 0.33 | 98.9 | 247.5 |
| Tokio | 未命中 | 7.55 | — | 0.36 | 未命中 | 0.02 | 275.0 | 1,398.2 |
| Tokio + sync | 3.78 | 9.14 | 0.29 | 0.44 | 未命中 | 0.03 | 345.4 | 1,388.3 |

- 首跳从创建服务进程开始，计入初始化、发现项目、打开调用文件以及首次命中定义。只打开调用文件，必须命中目标 URI、行和 UTF-16 列。原生服务异步索引时可重试约 60 秒。One LSP 直接检查首个响应，随后双方各连续查询 5 次，全部命中才列热跳中位数。Tokio 默认配置的 6 次均未命中。
- 反查是在诊断和撤销改动之后打开声明文件，发送一次排除声明的引用请求。响应必须包含原始调用位置。返回数量不能代表准确率。例如 Kafka 两侧分别返回 53 和 21 项，clangd 关闭后台索引后两项工程各只返回 1 项。Tokio 两个配置都返回 2 项，都漏掉目标调用。
- 每 20 毫秒采样服务进程及其可见子进程的 RSS，关键阶段另采样。峰值统计至关闭文档，未计客户端和准备阶段。可能重复计算共享页，短命子进程可能漏采。One LSP 所有试验只采到 1 个进程。原生服务最多采到 9 个进程。
- 主表采用内置 rust-analyzer 的默认构建。Tokio 的第二份副本只将 tokio/Cargo.toml 的默认 feature 从空列表改成 sync，两侧使用相同锁文件。该行单列，不重复计入工程数。首次测 Tokio 时光标选中了同行同名绑定，已修正为函数位置并用新缓存重跑，主表采用重跑值。

## 按需加载与诊断

打开原文，发送一次未保存的错误实参编辑，再恢复原文。原始行必须无错误，修改后同一行要有类型错误，恢复后同一行错误消失。下表耗时从 didChange 到拉取结果或推送到达，单位为毫秒。首次峰值为首跳结束前的累计峰值。加载计数来自 oneLsp/status，独立语义引擎还可能读取其他输入。

| 项目 | 首跳加载 / 发现 | 首跳峰值 MiB | 反查后加载 | One 报错 / 清除 | 原生报错 / 清除 | One 错误码 | One 分析状态或限制 |
|---|---:|---:|---:|---:|---:|---|---|
| Kubernetes | 5,418 / 15,192 | 623.8 | 15,192 | 950.7 / 953.2 | 22.6 / 9.7 | go.type | checked |
| Kafka | 4,682 / 4,976 | 656.0 | 4,976 | 52.9 / 51.5 | 645.1 / 577.1 | jvm.argument | jvmScalarTypes |
| VS Code | 146 / 5,042 | 46.8 | 5,042 | 484.1 / 641.2 | 475.5 / 433.7 | TS2345 | typescriptConfigPartial |
| webpack | 97 / 6,869 | 43.5 | 6,869 | 1676.2 / 1570.4 | 429.7 / 412.3 | TS2345 | typescriptInputIncomplete |
| Ktor | 288 / 2,058 | 43.5 | 2,058 | 7.1 / 6.7 | 无推送 | jvm.argument | jvmScalarTypes |
| curl | 77 / 926 | 35.5 | 883 | 8.7 / 5.6 | 100.2 / 104.2 | native.argument | nativeLiteralArguments |
| Abseil | 110 / 848 | 42.5 | 819 | 未报错 | 698.7 / 530.5 | — | syntaxOnly |
| Tokio | 107 / 733 | 263.0 | 733 | 未报错 | 312.4 / 63.7 | — | detachedRustFile |
| Tokio + sync | 107 / 733 | 332.0 | 733 | 23.6 / 18.9 | 332.3 / 64.2 | E0308 | cargoTargetDependencies |

- Kotlin 对照组在每次 16 秒窗口内没有推送，不能据此判定该服务没有诊断能力。用同样的配置将每阶段等待延长到 105 秒，原文、改错、恢复三次均未收到目标文件的推送。此次补测峰值为 5,114.29 MiB，反查也未命中，主表 16 秒窗口内的反查则命中。该对照组不稳定。
- Java 和 Kotlin 只验证标量实参，C 和 C++ 只验证可确定的字面量。Abseil 的 status.cc 原文第 420 行已有语法问题，One LSP 报 syntax，进入 syntaxOnly，未捕捉第 404 行的字符串实参。clangd 在该行报 init_conversion_failed。
- VS Code 的基线另有两条 TS1206，webpack 另有 TS2305 和 TS2741，Tokio + sync 另有 13 个错误。恢复后这些基线错误仍在。只检查本次编辑对应行。TS 配置或输入有缺失，JVM 未完成真实构建，Rust 未解析完整的目标依赖。
- Tokio 的 list.rs 受 sync 控制，默认配置返回 detachedRustFile。开启后能获得 E0308。另用内置 rustc 的构建复测，借用检查返回 unsupportedInput，类型错误来自内置 rust-analyzer。相同工程的独立 rust-analyzer 在两种配置下均通过三个操作，工作区 feature 选择可能不同。

## 调用点抽查

先从源码按限定名、导入、包名和路径选出 8 个符号的调用样本，再对 One LSP 逐点查定义，逐声明查引用。复用每个项目的磁盘索引。每个定义结果和引用集合均按位置判断是否包含预期项。正例包含重复出现的符号，不能当作 220 个独立 API 的覆盖率。反例只检查特定同名误报，未验证所有额外返回项。未对原生服务进行这项扩展抽查。

| 项目 | 预期调用 | 跳转命中 | 反查命中 | 同名反例 | 跳转 / 反查误命中 |
|---|---:|---:|---:|---:|---:|
| Kubernetes | 11 | 11 | 11 | 0 | 0 / 0 |
| Kafka | 49 | 49 | 49 | 88 | 0 / 0 |
| VS Code | 53 | 53 | 53 | 6 | 0 / 0 |
| webpack | 51 | 51 | 51 | 0 | 0 / 0 |
| Ktor | 33 | 33 | 33 | 0 | 0 / 0 |
| curl | 11 | 7 | 7 | 0 | 0 / 0 |
| Abseil | 10 | 9 | 9 | 0 | 0 / 0 |
| Tokio + sync | 2 | 2 | 0 | 0 | 0 / 0 |
| 合计 | 220 | 215 | 213 | 94 | 0 / 0 |

- curl 漏掉 lib/vtls/openssl.c 第 1004、5269 行和两个测试程序 lib552.c 第 147 行、lib571.c 第 65 行。已排除 warnless.c 里函数实现的声明位置。
- Abseil 漏掉 absl/base/internal/errno_saver_test.cc 第 30 行的调用。
- Tokio 开启 sync 后，list.rs 第 98、306 行能跳到 block.rs 第 72 行。反查却返回 block.rs 第 290 行的两处 header.start_index 字段。此处的数量恰好与预期相同。
- 干扰项为 Kafka 里的 88 个 Thread.sleep 和 VS Code 里的 6 个 EditorFloatOption.clamp。没有混入目标函数的结果。

## 双客户端与内存

用一个隔离的 service run 实例顺序测试 Kafka、VS Code、Kubernetes，重复 3 轮。A 先完成跳转和反查，B 连到同一工程并跳转。A 交替发出 6 次改错和恢复，B 在第一次改错时仍看到自己的版本。第二轮关闭 A 的连接而不发送 shutdown，其他轮正常退出。A 断开 1.7 秒后验证 B 仍能跳转。B 退出 1.7 秒后用空工程观察者查询共享索引。

| 项目 | A 首跳秒，三轮 | A 反查秒，三轮 | B 首跳秒，三轮 | B 复用版本 | 第三轮 B 退出后 MiB |
|---|---|---|---|---:|---:|
| Kafka | 25.64 / 1.68 / 1.55 | 1.46 / 0.18 / 0.22 | 0.52 / 0.45 / 0.84 | 4,681 | 110.61 |
| VS Code | 0.80 / 0.11 / 0.39 | 28.81 / 2.13 / 1.34 | 0.05 / 0.06 / 0.04 | 145 | 110.83 |
| Kubernetes | 14.78 / 12.00 / 12.14 | 25.29 / 23.98 / 22.12 | 10.14 / 11.17 / 10.84 | 5,062 | 111.29 |

9 个周期共 54 次改动全部符合预期。每次两位客户端离开后，residentFiles 都归零。初始 RSS 21.46 MiB，峰值 1,731.31 MiB。各轮结束后分别为 136.95、110.68、111.29 MiB，观察者退出 2 秒后为 110.95 MiB。SQLite 目录在每轮末均为 79.07 MiB。没有观察到逐轮持续增长，仍有约 89 MiB 高于初始值。此结果不能排除慢性泄漏，也未覆盖大量不同修订长期写入时的磁盘淘汰。

### A 打开 Kafka 和 VS Code，B 打开 VS Code 和 Kubernetes

另起一个空服务，A 和 B 指向重叠的本地目录。A 修改 VS Code 的调用后只有 A 看到新错误，随后直接断开。此轮只用于测功能和释放，部分时段并行运行了额外的 Kotlin 对照测试。

| 阶段 | 共享池驻留文件版本 | 进程 RSS MiB |
|---|---:|---:|
| A 打开两工程 | 10,017 | 1,089.63 |
| B 加入，复用 5,041 份 | 24,419 | 2,210.51 |
| A 断开 | 19,443 | 1,386.05 |
| B 再次跳转两个工程 | 19,443 | 1,473.70 |
| B 断开，空观察者仍在 | 0 | 501.71 |
| 观察者也断开 | — | 134.05 |

A 退出释放 4,976 份，剩余数量等于 B 持有的数量。B 两次跳转都命中，SQLite 文件缓存命中和未命中计数均未变化。B 发现的文件里有 1 份解析失败。单独对 VS Code 仓库启用 Go 并预加载，确认是高亮测试片段 [test-13777.go](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/extensions/vscode-colorize-tests/test/colorize-fixtures/test-13777.go)，该片段没有 package 声明。

## 运行条件和材料

Linux x86-64，AMD EPYC 9V74，容器 4 核、32 GiB。Go 1.27.5，Rust 1.100.1，ra_ap_ide 0.0.374，Python 3.12.14，psutil 7.2.2。GOMAXPROCS 为 4，GOMEMLIMIT 为 6 GiB。主表为按需模式，每个仓库仅启用目标语言。单项目附加配置如下。

- gopls 0.25.0 使用仓库的 Go 工作区和本地依赖。typescript-language-server 6.1.0 使用 TypeScript 5.9.3，未安装上游 npm 依赖。
- JDT LS 1.64.0-SNAPSHOT 使用 82 个 Java 源目录的 Eclipse 配置，关闭自动构建和 Maven、Gradle 导入。fwcd Kotlin Language Server 1.3.13 仅提供 kotlin-stdlib 2.1.0。JDK 21，JVM 最高堆 4.5 GiB。未运行这些工程的 Gradle 构建。
- clangd 19.1.7 关闭后台索引，使用备用 include 路径和 C17 或 C++17 参数，未生成完整编译数据库。rust-analyzer 1.100.1 关闭保存检查、构建脚本和过程宏，预取 Cargo 依赖后离线测量。
- 语言服务的缓存和诊断调度不同。无版本号的诊断推送无法完全排除延迟影响。此轮没有在 macOS 上运行。

在 one-lsp 仓库根目录执行，整个准备和测试过程约 22 分钟。主构建 one-lsp 的 SHA-256 为 `9f794b50fb81ee103eef9c7ce3a8bf96ce32f9692d5dbcf6f80e75cbf0ba4dd7`。本轮只在本地新增测试和结果，没有修改服务实现或推送。原始记录目录中，cold 为主表，audit 为逐点抽查，life 为连续开关工程，overlap 为多根目录，fixture 为 Go 片段复验，supplement 为 rustc 构建和延长 Kotlin 等待时间的两项补测。

[复跑说明](../integration/benchmark/README.md#大工程复跑) · [调用点和修订](../integration/benchmark/large_cases.json) · [原始记录](../integration/benchmark/results/0.22.0-large-linux-x64/) · [逐点检查](../integration/benchmark/results/0.22.0-large-linux-x64/audit.jsonl)
