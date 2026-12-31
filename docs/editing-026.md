# 0.26.0 编辑性能与内存复测

在 Linux x86-64 的 4 核、32 GiB 环境逐个运行，直接连接 LSP。Go 1.27.5、Rust 1.100.1、Python 3.12 和 Node 24。One LSP 使用内置 Rust 引擎，未启用额外 rustc 驱动。测试只覆盖所列样例。原生服务可能读取更多文件、执行更完整的检查并提供更多候选。

## 连续输入

从 webpack 和 VS Code 的原文件提取局部变量，保留原有实参，逐字符输入成员名。每种语言各 100 个不同的未保存版本。每端各一个新进程，首次语义结果用于预热。One LSP 禁用磁盘索引缓存，允许会话内复用。目标候选全部命中。0.25 与 0.26 的每步响应摘要完全一致，包含候选顺序和编辑字段。原生对照使用 typescript-language-server 6.1.0 和 TypeScript 5.9.3。

以下时间从发送修改到收到对应补全计算，单位为毫秒。进程树采样开启。

| 语言 | 服务 | P50 | P95 | P99 | 最大 | 至少 100 ms |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| JS | One LSP 0.25 | 359.82 | 677.12 | 873.12 | 931.99 | 100 |
| JS | One LSP 0.26 | 7.92 | 19.60 | 26.10 | 30.53 | 0 |
| JS | 原生 | 20.56 | 55.98 | 80.10 | 90.99 | 0 |
| TS | One LSP 0.25 | 2.08 | 183.00 | 672.96 | 977.50 | 20 |
| TS | One LSP 0.26 | 3.86 | 35.87 | 166.34 | 358.50 | 3 |
| TS | 原生 | 42.98 | 71.07 | 77.06 | 90.33 | 0 |

JS 与 TS 的 P95 降低。TS 的中位数在本轮升高，0.26 仍有三次超过 100 ms。最长的一次在输入 `dispose` 第二个字符时出现。不能用本次测量断定具体原因。

每个位置都重新启动服务、使用独立源码副本和缓存目录的五项首个有效结果中位数，JS 从 435.19 降到 322.10 ms，TS 从 360.82 降到 218.01 ms。原生端分别为 3572.96 和 17988.75 ms。进程冷启动保留了操作系统文件缓存和工具链缓存，不含复制目录时间。

## 重访 `paging.ts`

在同一进程中依次修改、恢复三处代码，循环 60 次。只计第三处 `page.cts.can()` 补全 `cancel` 的首次请求，排除每次修改后五次无变更查询。0f48b43 已含首轮优化。与该提交相比，0.26 的 P50 从 7.41 降至 2.15 ms，P95 从 26.53 降至 11.31 ms，最大值由 41.97 升至 78.10 ms。原生端 P50 和 P95 为 38.50 与 53.37 ms。

相同内容和位置可以复用有限的近期结果，输入、配置及依赖版本仍要通过核验。每会话只保留一个活动编辑器的依赖树集合，关闭 JS 或 TS 文档、增删候选文件时清空。此测试和逐字输入不同版本的测试分开统计。

## 逐语言实测

每格按 One LSP / 参照排列。每个项目每端一轮，补全与格式化按命中用例数统计。修改后的延迟仅计两端都稳定命中的位置，排除每端首个用例和无修改重复请求。内存为运行期间整个进程树的采样峰值，可能重复计算共享页。Python 另用 Ruff、Scala 另用 Metals 与 Scalafmt 对照格式化，额外进程不计入主服务峰值。

| 语言 | 固定源码 | 参照 | 补全 | 格式化 | 修改后 P50（ms） | 峰值 RSS（MiB） |
| --- | --- | --- | ---: | ---: | ---: | ---: |
| Go | [go-chi/chi](https://github.com/go-chi/chi/tree/71307f9b7e4e9527638bc951c42b782cd1560331) | gopls | 8 / 8 | 3 / 3 | 6.24 / 26.65 | 73.4 / 428.4 |
| Rust | [tokio-rs/tokio](https://github.com/tokio-rs/tokio/tree/556820ff84030b37e74e11b86b7733f5795770ea) | rust-analyzer | 7 / 7 | 6 / 6 | 65.99 / 77.28 | 537.3 / 1433.4 |
| TypeScript | [microsoft/vscode](https://github.com/microsoft/vscode/tree/f1a4fb101478ce6ec82fe9627c43efbf9e98c813) | typescript-language-server | 5 / 5 | 4 / 4 | 20.59 / 61.72 | 84.5 / 2199.0 |
| JavaScript | [webpack/webpack](https://github.com/webpack/webpack/tree/3612d36e44bda5644dc3b353e2cade7fe442ba59) | typescript-language-server | 5 / 5 | 4 / 4 | 26.14 / 41.03 | 91.0 / 559.3 |
| Python | [pallets/flask](https://github.com/pallets/flask/tree/49943b5a94413a530761350f04e896f76e8d620e) | Pyright + Ruff | 6 / 6 | 4 / 4 | 22.16 / 89.85 | 39.5 / 285.2 |
| C | [DaveGamble/cJSON](https://github.com/DaveGamble/cJSON/tree/6d9f2443ab071f86e5d9b43025a40929ec41c46c) | clangd | 5 / 5 | 4 / 4 | 81.50 / 138.36 | 44.1 / 173.5 |
| C++ | [fmtlib/fmt](https://github.com/fmtlib/fmt/tree/9c5558403cd34cd812b3add6416bd9faec6f6fb6) | clangd | 5 / 5 | 4 / 4 | 67.28 / 1162.54 | 59.3 / 505.3 |
| C# | [DapperLib/Dapper](https://github.com/DapperLib/Dapper/tree/a0407f36ec3feaeee5619b8aab4db7407646618e) | OmniSharp | 6 / 6 | 4 / 4 | 108.62 / 205.86 | 65.8 / 467.8 |
| Java | [google/gson](https://github.com/google/gson/tree/e44a74aa314719656369f5f6773fe0d358f8a8cd) | Eclipse JDT LS | 8 / 8 | 4 / 4 | 17.21 / 54.06 | 67.8 / 1087.2 |
| Kotlin | [spring-petclinic/spring-petclinic-kotlin](https://github.com/spring-petclinic/spring-petclinic-kotlin/tree/c8a715b8d1f4cf03b4fee687ea61eed0f3dd26ae) | fwcd Kotlin LS | 7 / 6 | 6 / 6 | 4.19 / 596.92 | 31.2 / 1144.0 |
| Scala | [scala/scala-parser-combinators](https://github.com/scala/scala-parser-combinators/tree/1a1b2c0e79cb20039c03d08da07c851bc65f81de) | Dotty + Metals | 6 / 6 | 4 / 4 | 15.28 / 935.24 | 38.1 / 392.9 |
| PHP | [Seldaek/monolog](https://github.com/Seldaek/monolog/tree/b68d165f6e9fe355967ea5d59da48cb0985b25bd) | Intelephense | 6 / 6 | 6 / 4 | 7.90 / 3.53 | 29.7 / 298.1 |
| Shell | [bats-core/bats-core](https://github.com/bats-core/bats-core/tree/76427d91811320feb57b36edb6107ef6791af692) | bash-language-server + shfmt | 7 / 6 | 5 / 5 | 16.54 / 25.86 | 29.8 / 578.5 |

13 个工程的 81 项补全与 58 项格式化检查全部通过。本轮 12 种语言的配对修改后 P50 更低。PHP 的修改后延迟仍高于 Intelephense。这些数据来自一次配对运行，无法据此判定长期的性能领先。

每个项目另跑 24 轮补全、格式化和还原。所有 One LSP 进程树采样均为单进程，各项目的已加载文件数和索引大小在还原点保持一致。共享测试中 A 使用 X、Y，B 使用 Y、Z，A 关闭后只释放 X。100 轮连接与释放，预热后 RSS 从 62.6 到 63.5 MiB。有限样本无法排除长期内存增长。

查看[复现命令与采样选项](../integration/benchmark/editing.md)、[类型检查边界](diagnostics.md)和[0.25 三轮对照](editing-performance.md)。
