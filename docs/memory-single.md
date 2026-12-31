# One LSP 与原生服务的单工程内存对照

> 下表保留了优化前的历史取样。最新结果见 [Go 跨包引用查询](go-references.md)和 [TypeScript、Java、JavaScript、Kotlin 的单工程导航对照](navigation-performance.md)。

一次只运行一个服务、一个客户端、一个工程。每个服务都执行一次跨文件跳转和一次反查，文件一直打开。先使用新缓存，再重启进程复用本服务的缓存。所有数据来自 Linux x86-64 本地运行，直接通过 LSP 通信。

之前的 [2.27 GiB 峰值](memory.md#双客户端实测)来自两个客户端同时打开 Kafka、VS Code 源码和 Kubernetes 的场景。这里单独运行时，One LSP 内存最高的项目为 Kubernetes。各次峰值发生在不同时间，不能把它们相加来推算共享服务的峰值。

## 单工程峰值 RSS

表中内存单位为 MiB。Rust 启用语义引擎后的结果见[类型检查补测](#单独触发-rust-类型检查)。差异按 One LSP 除以对应原生服务再减 1 计算，负值表示 One LSP 较低。每种条件一次，未取多轮中位数。

| 语言 · 工程 | 对照服务 | 新建 One | 新建原生 | 差异 | 复用 One | 复用原生 | 差异 |
|---|---|---:|---:|---:|---:|---:|---:|
| Go · Kubernetes | gopls | 1,177.4 | 2,368.1 | -50.3% | 1,126.9 | 1,282.3 | -12.1% |
| Java · Kafka | JDT LS | 711.3 | 2,324.7 | -69.4% | 644.8 | 1,069.0 | -39.7% |
| TypeScript · VS Code | TS Server | 398.5 | 2,308.8 | -82.7% | 268.6 | 2,306.1 | -88.4% |
| JavaScript · webpack | TS Server | 98.3 | 713.8 | -86.2% | 64.8 | 694.1 | -90.7% |
| Kotlin · Ktor | fwcd KLS | 140.9 | 1,474.5 | -90.4% | 118.9 | 1,481.7 | -92.0% |
| Rust · Tokio | rust-analyzer | 58.4 | 1,386.2 | -95.8% | 46.2 | 1,390.1 | -96.7% |
| C · curl | clangd | 86.3 | 98.0 | -12.0% | 62.4 | 99.5 | -37.3% |
| C++ · Abseil | clangd | 109.5 | 308.0 | -64.4% | 64.4 | 317.3 | -79.7% |

## 反查后仍然占用的内存

以下每组按 **One LSP / 原生服务** 排列，单位为 MiB。两个时点之间客户端保持连接并继续应答服务端请求。索引和诊断可能在后台继续运行，5 秒的读数不能当作稳定值或泄漏证据。

| 语言 · 工程 | 新建，反查返回 | 新建，5 秒后 | 复用，反查返回 | 复用，5 秒后 |
|---|---:|---:|---:|---:|
| Go · Kubernetes | 1,175.4 / 1,890.1 | 1,177.4 / 2,368.1 | 1,124.9 / 643.7 | 1,126.9 / 1,282.3 |
| Java · Kafka | 711.3 / 1,386.0 | 711.3 / 1,386.0 | 644.8 / 1,068.8 | 644.8 / 1,069.0 |
| TypeScript · VS Code | 335.2 / 2,308.6 | 335.2 / 2,308.8 | 268.4 / 2,306.0 | 268.6 / 2,306.1 |
| JavaScript · webpack | 98.3 / 713.5 | 98.3 / 713.8 | 64.8 / 693.8 | 64.8 / 694.1 |
| Kotlin · Ktor | 140.9 / 1,142.0 | 140.9 / 1,474.5 | 118.9 / 1,264.1 | 118.9 / 1,481.7 |
| Rust · Tokio | 58.4 / 1,386.2 | 58.4 / 1,386.2 | 46.2 / 1,390.1 | 46.2 / 1,390.1 |
| C · curl | 86.3 / 97.8 | 86.3 / 98.0 | 62.4 / 98.4 | 62.4 / 99.5 |
| C++ · Abseil | 109.5 / 220.6 | 109.5 / 307.9 | 64.4 / 224.1 | 64.4 / 317.3 |

缓存复用时，Kubernetes 反查刚返回，One LSP 占 1,124.9 MiB，gopls 占 643.7 MiB。再等 5 秒，gopls 已升到 1,282.3 MiB。只看全程峰值会错过这个变化。

再次重启两个服务并各自复用缓存，[单独多等 30 秒](../integration/benchmark/results/single-go-30s-linux-x64.jsonl)复核 Kubernetes。反查返回时 RSS 为 1,097.1 / 619.4 MiB，30 秒后为 1,099.1 / 3,738.2 MiB，全程峰值为 1,099.1 / 3,738.2 MiB，两边均返回 17 处引用。这是额外运行，与上表的 5 秒测量分开。 首轮完成两次测量并写出上述记录后，外层脚本返回非零状态。交换两端启动顺序复测，脚本正常退出。复测反查返回时为 1,064.3 / 565.3 MiB，30 秒后为 1,066.3 / 1,047.1 MiB，峰值为 1,066.3 / 1,060.7 MiB。 两轮使用同一缓存目录，第二轮还复用了第一轮写入的数据。gopls 缓存文件在两轮之间继续增加，后台任务的实际进度没有逐项跟踪，不能单独归因于先后顺序或缓存。Go 的内存优势会随采样时点变化。

## 时间花在了哪里

左侧两个数值列是启动至首次跳转完成的采样峰值。右侧四列分别是从启动到首次命中的秒数，以及从发起反查到收到响应的秒数，均按 **One LSP / 原生服务** 排列。原生服务尚未就绪时，首跳会在相同位置重试。

| 语言 · 工程 | 新建首跳峰值 MiB | 复用首跳峰值 MiB | 新建首跳秒 | 新建反查秒 | 复用首跳秒 | 复用反查秒 |
|---|---:|---:|---:|---:|---:|---:|
| Go · Kubernetes | 659.6 / 997.6 | 636.5 / 538.2 | 13.47 / 20.93 | 28.86 / 9.00 | 14.80 / 15.20 | 27.47 / 2.60 |
| Java · Kafka | 682.8 / 670.0 | 595.2 / 432.4 | 28.61 / 6.17 | 1.46 / 59.40 | 2.88 / 6.88 | 0.23 / 7.30 |
| TypeScript · VS Code | 44.1 / 2,305.1 | 29.3 / 2,301.7 | 2.34 / 15.98 | 38.83 / 0.19 | 0.10 / 14.43 | 1.12 / 0.18 |
| JavaScript · webpack | 40.6 / 711.6 | 28.0 / 691.1 | 0.60 / 5.93 | 4.09 / 0.08 | 0.18 / 5.41 | 1.29 / 0.11 |
| Kotlin · Ktor | 45.2 / 523.9 | 33.3 / 513.3 | 1.59 / 14.43 | 6.61 / 10.48 | 0.22 / 13.67 | 0.36 / 14.56 |
| Rust · Tokio | 32.0 / 1,381.8 | 27.0 / 1,385.3 | 0.46 / 10.60 | 2.40 / 0.06 | 0.07 / 8.38 | 0.16 / 0.05 |
| C · curl | 40.4 / 91.1 | 26.7 / 84.8 | 0.81 / 0.20 | 3.40 / 0.19 | 0.11 / 0.18 | 0.23 / 0.05 |
| C++ · Abseil | 42.0 / 161.8 | 29.6 / 166.4 | 2.16 / 2.31 | 7.74 / 0.29 | 0.07 / 1.23 | 0.16 / 0.24 |

- **Go** 的反查耗时受类型检查影响。复用缓存时，14,401 次文件扫描读取全命中。One LSP 反查仍需约 27.5 秒，gopls 约 2.6 秒。[SQLite 恢复逻辑](../internal/golang/cache.go)只保存扫描产物。反查会[加载该语言的文件](../internal/server/demand.go)，再[按名字和依赖筛选并检查候选文件](../internal/golang/features.go)。类型绑定及 go/types 包图仍在新进程里构建。
- **TypeScript** 在首次跳转时的差异尤其明显。新缓存下 One LSP 首跳峰值 44.1 MiB，原生服务约 2,305 MiB。随后 One LSP [扩展到相关文件](../internal/server/demand.go)，反查耗时约 38.8 秒，原生约 0.2 秒。重启并复用缓存后，One LSP 反查降到约 1.1 秒。
- **Java** 新缓存下 One LSP 首跳耗时约 28.6 秒，JDT LS 约 6.2 秒。两边反查命中指定调用，但结果数量不同。没有逐一裁定所有额外引用。

### 单独触发 Rust 类型检查

Tokio 表中的导航走[已加载语义图优先、否则尝试轻量索引](../internal/server/navigation.go)的路径。两次 One LSP 都命中声明与调用，读取状态时 `rustHeapBytes` 均为零。独立 rust-analyzer 已在初始化时加载项目。这一行只能反映该操作下的内存需求。

[额外的类型检查对照](../integration/benchmark/results/single-rust-diagnostics-linux-x64.jsonl)使用同一修订和当前二进制，各自用独立的新进程、空索引和 stdio 连接，执行首次跳转、5 次重复跳转、原文诊断、把 `slot_index` 替换为字符串、还原和反查。两边都报告并清除了 E0308，也都返回两处引用。加入类型检查后，One LSP 和独立 rust-analyzer 的峰值分别为 545.9 和 1,399.7 MiB。One LSP 语义引擎已加载 1,200 个文件，仍报告 `rustProcMacroPartial`。该轮按 [large.py](../integration/benchmark/large.py) 的诊断流程统计到关闭文档，没有额外的 5 秒等待，未计入上方导航表。

## 执行了哪些查询

所有测试都校验声明和调用点的文件与 UTF-16 位置。引用数量一致也不证明每处位置都一致。用表中上游版本链接可查看固定输入。

| 上游版本及调用位置 | 符号 | 引用数量（One / 原生） | 原生最多进程数（新建 / 复用） |
|---|---|---:|---:|
| [Kubernetes v1.32.0](https://github.com/kubernetes/kubernetes/blob/70d3cc986aa8221cd1dfb1121852688902d3bf53/pkg/apis/networking/validation/validation.go#L76) | `IsValidPortNum` | 17 / 17 | 8 / 4 |
| [Kafka 3.9.0](https://github.com/apache/kafka/blob/84caaa6e9da06435411510a81fa321d4f99c351f/clients/src/main/java/org/apache/kafka/common/utils/SystemTime.java#L46) | `sleep` | 53 / 21 | 2 / 2 |
| [VS Code 1.95.3](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/editor/common/services/languageFeatureDebounce.ts#L110) | `clamp` | 79 / 79 | 4 / 4 |
| [webpack v5.97.1](https://github.com/webpack/webpack/blob/3612d36e44bda5644dc3b353e2cade7fe442ba59/lib/library/AssignLibraryPlugin.js#L69) | `propertyAccess` | 69 / 59 | 4 / 4 |
| [Ktor 3.1.2](https://github.com/ktorio/ktor/blob/7b5e3138f10d6353ec589fd5fa643bcd23df9c6a/ktor-http/common/src/io/ktor/http/HeaderValueWithParameters.kt#L70) | `parseHeaderValue` | 37 / 37 | 1 / 1 |
| [Tokio tokio-1.48.0](https://github.com/tokio-rs/tokio/blob/556820ff84030b37e74e11b86b7733f5795770ea/tokio/src/sync/mpsc/list.rs#L98) | `start_index` | 2 / 2 | 9 / 9 |
| [curl curl-8_11_1](https://github.com/curl/curl/blob/75a2079d5c28debb2eaa848ca9430f1fe0d7844c/lib/escape.c#L196) | `curlx_uztosi` | 12 / 1 | 1 / 1 |
| [Abseil 20250127.1](https://github.com/abseil/abseil-cpp/blob/d9e4955c65cd4367dd6bf46f4ccb8cd3d100540b/absl/status/status.cc#L404) | `StrError` | 10 / 1 | 1 / 1 |

## One LSP 内部占用

下表只看重启后复用缓存的一轮。反查返回 5 秒后，外部完成采样，再用一次 `oneLsp/status` 读取进程内部计数。没有开启持续观测，也未强制 GC。内存单位为 MiB。

| 语言 · 工程 | 加载文件 | 缓存命中 / 未命中 | Go 堆对象 | 上次 GC 存活 | 空余堆空间 | 内嵌 Rust | RSS |
|---|---:|---:|---:|---:|---:|---:|---:|
| Go · Kubernetes | 15,192 | 14,401 / 0 | 677.9 | 650.7 | 405.3 | 0.0 | 1,126.9 |
| Java · Kafka | 4,976 | 4,975 / 0 | 605.6 | 442.9 | 8.8 | 0.0 | 644.8 |
| TypeScript · VS Code | 5,042 | 5,041 / 0 | 128.4 | 128.4 | 112.2 | 0.0 | 268.6 |
| JavaScript · webpack | 6,869 | 6,868 / 0 | 26.0 | 20.7 | 14.7 | 0.0 | 64.8 |
| Kotlin · Ktor | 2,058 | 2,057 / 0 | 87.5 | 66.1 | 4.3 | 0.0 | 119.0 |
| Rust · Tokio | 733 | 732 / 0 | 17.5 | 11.4 | 4.4 | 0.0 | 46.3 |
| C · curl | 894 | 893 / 0 | 34.2 | 22.9 | 2.7 | 0.0 | 62.4 |
| C++ · Abseil | 843 | 842 / 0 | 34.6 | 27.1 | 3.0 | 0.0 | 64.4 |

Go 堆对象包括尚未回收的对象。上次 GC 存活量反映更早的时间点。空余堆空间是部分使用的内存块内空位与整页空闲空间之和，后者尚未归还系统。Rust 只计内嵌引擎可追踪部分。各列存在包含关系，详见[字段含义](memory.md#字段含义)。

## 复跑与限制

- [原始记录](../integration/benchmark/results/single-memory-linux-x64.jsonl)包含每轮的工程版本、缓存状态、跳转时间、引用数量、进程数和内存字节数。[复跑步骤](../integration/benchmark/README.md#单客户端逐项内存对照)使用同一份[固定调用点清单](../integration/benchmark/large_cases.json)。标准分组先测 Go、Java、TypeScript，另按 JavaScript、C++、C、Rust、Kotlin 顺序单独执行。各服务串行执行。
- 每约 20 毫秒采样一次服务进程树，RSS 包括原生服务启动的子进程，排除 Python 客户端与准备工程的进程。跨进程共享的物理页可能重复计算。启动至反查结束后 5 秒间取最高值，另包含反查返回和等待结束两次读数。短峰可能漏采。One LSP 守护进程始终只有一个进程，测试通过独立 Unix socket 连接。
- One LSP 使用按需加载、SQLite 和内嵌 rust-analyzer，未启用可选 rustc 驱动。Go 1.27.5，`GOMAXPROCS=2`，`GOMEMLIMIT=6GiB`，`RAYON_NUM_THREADS=2`。服务二进制 SHA-256 为 `edc5fa837f2beb9d4a639345651447ab119cdbcd076a14304addffde777785ec`。
- 首轮为每个项目及每端新建索引和 XDG 缓存目录。JDT LS 另有自己的工作目录。第二轮交换两端顺序，沿用各自的目录。操作系统、编译工具链及依赖缓存仍可复用。目录复用不代表所有原生服务都支持持久化索引。
- gopls 0.25.0 使用 Kubernetes 的 Go 工作区。TypeScript 与 JavaScript 分别启动一套 typescript-language-server 6.1.0 和 TypeScript 5.9.3，包含 tsserver 进程。未安装被测工程的 npm 依赖。
- JDT LS 1.64.0-SNAPSHOT 使用 82 个 Java 源码目录的 Eclipse 配置，关闭自动构建与 Maven、Gradle 自动导入。Kotlin 使用 fwcd Kotlin Language Server 1.3.13，提供 Kotlin 标准库 2.1.0。JDK 21，JVM 最高堆 4.5 GiB。
- clangd 19.1.7 关闭后台索引并使用备用编译选项，没有工程的完整编译数据库。rust-analyzer 1.100.1 关闭保存检查、构建脚本和过程宏。Tokio 使用默认 feature 和锁定的 Cargo 依赖。这些限制会影响双方覆盖的代码量与内存。
- 主表只比较指定调用的跳转和反查，只有单独的 Rust 补测注入了错误。[多客户端测试](memory.md#双客户端实测)和[包含诊断的大工程回归](large-projects-0.22.md)有额外操作，数字不可直接互换。
