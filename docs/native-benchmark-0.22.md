# One LSP 0.22 的诊断、跳转与内存

在 Linux x86-64 上用本机 JSON-RPC 客户端运行，未启动编辑器。处理器为 AMD EPYC 9V74，容器限额 4 核、32 GiB。Go 1.27.5、Rust 1.100.1、ra_ap_ide 0.0.374。两种 One LSP 构建都内置 rust-analyzer，其中一种额外加载本机 rustc 编译器库。

## 结论

- 两种构建各跑 7 种语言、每种 3 轮。One LSP 的 42 次运行都命中首次定义、连续五次重复定义、返回调用点的引用、参数错误及修复后的清除。全部只采到一个服务进程。
- 这批用例每个工程只有两个源文件。Java、Kotlin 检查基础类型，C 和 C++ 检查能确定的字面量实参。四者的工作量显著小于完整的编译器分析。TS 和 JS 使用固定版本的微软 Go 版编译器，只把当前文档设为入口。详见[诊断范围](diagnostics.md)。
- Rust 第一次跳转命中轻量索引，首次诊断才装载语义图。报错和清除的中位耗时分别是默认内置版 3271.90 / 15.33 ms、启用 rustc 版 2935.82 / 15.10 ms、独立 rust-analyzer 3080.75 / 4.38 ms。此处注入的是参数类型错误。借用和生命周期错误另有[编译器回归测试](../internal/rust/borrow_test.go)。
- 进程树每 20 ms 采样，可能漏掉短命进程。RSS 会重复计算不同进程的共享页。结果受系统和构建工具缓存、后台索引和诊断调度影响。不宜外推到大型项目或据此断言语义能力相当。

## 加载编译器库的开销

每项都是 3 次独立启动的中位数。默认内置版先决条件为构建机具备 Cargo 和 rustc 1.98+。本次 Java 和 Kotlin 样例在启用 rustc 的构建上都多占用了约 22 MiB 峰值 RSS。没有 Rust 借用检查需求时建议使用默认构建。原始记录见[默认内置版 21 次](../integration/benchmark/results/0.22.0-linux-x64-default.jsonl)和[启用 rustc 与原生对照 42 次](../integration/benchmark/results/0.22.0-linux-x64.jsonl)。

| 语言 | 默认版峰值 MiB | 启用 rustc 峰值 MiB | 默认版报错 ms | 启用 rustc 报错 ms |
| --- | ---: | ---: | ---: | ---: |
| TypeScript | 52.1 | 83.5 | 50.40 | 54.45 |
| JavaScript | 61.6 | 77.1 | 56.12 | 54.75 |
| Java | 22.5 | 44.2 | 4.08 | 0.61 |
| Kotlin | 23.3 | 44.9 | 0.70 | 0.86 |
| Rust | 289.7 | 354.7 | 3271.90 | 2935.82 |
| C | 23.9 | 45.6 | 0.54 | 0.66 |
| C++ | 23.6 | 45.2 | 0.59 | 0.89 |

## 启用 rustc 版与原生服务

每格按 One LSP / 原生服务排列。共 3 轮。耗时和内存取中位数，进程数取最大值。破折号表示没有命中。只有部分轮次命中时，在数值后列出命中轮数。

### 导航与内存

| 语言 | 首次定义 ms | 重复定义 ms | 引用 ms | 导航峰值 MiB | 全程峰值 MiB | 进程数 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Rust | 75.09 / 637.61 | 0.17 / 0.40 | 0.17 / 0.48 | 44.4 / 225.8 | 354.7 / 640.5 | 1 / 8 |
| TypeScript | 30.67 / 1163.76 | 0.11 / 2.52 | 0.23 / 29.38 | 44.4 / 476.5 | 83.5 / 488.6 | 1 / 4 |
| JavaScript | 41.85 / 1062.00 | 0.17 / 3.20 | 0.18 / 42.97 | 43.8 / 443.2 | 77.1 / 541.2 | 1 / 6 |
| C | 37.07 / 77.57 | 0.16 / 0.23 | 0.17 / 0.22 | 45.4 / 80.6 | 45.6 / 85.6 | 1 / 1 |
| C++ | 15.98 / 61.31 | 0.13 / 0.22 | 0.17 / 0.32 | 44.9 / 80.6 | 45.2 / 95.8 | 1 / 1 |
| Java | 50.03 / 4928.81 | 0.16 / 14.55 | 0.27 / 4786.52 | 43.9 / 1205.8 | 44.2 / 1211.0 | 1 / 2 |
| Kotlin | 57.05 / 3894.12 | 0.15 / 2.07 | 0.13 / 740.30 | 44.6 / 336.2 | 44.9 / 518.6 | 1 / 1 |

### 诊断与交互

前两列是产生和清除预期错误的时间。每种语言都把整数实参换成字符串，再恢复原值。其余列是实际请求返回有效内容的轮数。

| 语言 | 报错 ms | 清除 ms | 悬停 | 参数提示 | 高亮 | 选区 | 文档符号 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Rust | 2935.82 / 3080.75 | 15.10 / 4.38 | 3 / 3 | 3 / 3 | 3 / 3 | 3 / 0 | 3 / 3 |
| TypeScript | 54.45 / 381.88 | 52.08 / 362.72 | 3 / 3 | 3 / 3 | 3 / 3 | 3 / 3 | 3 / 3 |
| JavaScript | 54.75 / 393.13 | 46.70 / 371.74 | 3 / 3 | 3 / 3 | 3 / 3 | 3 / 3 | 3 / 3 |
| C | 0.66 / 54.55 | 0.39 / 55.03 | 3 / 3 | 3 / 3 | 3 / 3 | 3 / 3 | 3 / 3 |
| C++ | 0.89 / 55.11 | 0.33 / 56.99 | 3 / 3 | 3 / 3 | 3 / 3 | 3 / 3 | 3 / 3 |
| Java | 0.61 / 562.66 | 0.47 / 524.60 | 3 / 3 | 3 / 0 | 3 / 3 | 3 / 3 | 3 / 3 |
| Kotlin | 0.86 / 396.82 | 0.35 / 314.44 | 3 / 2 | 3 / 2 | 3 / 3 | 3 / 0 | 3 / 3 |

## 连续编辑和释放

[协议测试](../integration/test/semantic.test.js)在启用 rustc 的构建上运行。Rust 共四轮，每轮在同一进程中打开一个库，交替引入和修复错误 30 次，关闭后等待 850 ms。每次确认会话已不再持有 Rust 数据库。另一个进程依次打开 TypeScript、JavaScript、Java 和 Kotlin 文件，每种语言每轮编辑 10 次并关闭，共 160 次。下表单位均为 MiB。

| 轮次 | Rust 关闭前存活分配 | Rust 关闭后存活分配 | Rust 关闭后进程 RSS | 四语言编辑后进程 RSS |
| ---: | ---: | ---: | ---: | ---: |
| 1 | 97.71 | 3.39 | 134.21 | 76.64 |
| 2 | 93.76 | 3.43 | 134.49 | 89.95 |
| 3 | 94.97 | 3.49 | 137.69 | 77.48 |
| 4 | 91.13 | 3.54 | 137.45 | 84.21 |

存活分配统计的是内置 Rust 分析库的分配器，未覆盖 Go、动态库的全部分配或操作系统缓存。RSS 包括代码页和分配器保留的内存。本轮没有触发持续增长的回归阈值，不能排除小幅或长时间运行后的泄漏。

## 复跑

先按[测试环境和版本](../integration/benchmark/README.md)准备对照服务、Python 和 psutil。使用[借用检查](diagnostics.md#借用检查)要求的 Rust 工具链和组件，在仓库根运行以下命令。每次使用新目录，避免覆盖原始记录。

```bash
work=$(mktemp -d)
export RUSTUP_TOOLCHAIN=1.100.1
export RUST_SRC_PATH="$(rustc --print sysroot)/lib/rustlib/src/rust/library"
langs=(typescript javascript java kotlin rust c cpp)
ONE_LSP_RUST=1 ONE_LSP_RUSTC=0 ./scripts/build-server.sh "$work/default"
ONE_LSP_RUSTC=1 ./scripts/build-server.sh "$work/driver"
python3 -B integration/benchmark/bench.py --one "$work/driver/one-lsp" --out "$work/pair" --rounds 3 --languages "${langs[@]}"
python3 -B integration/benchmark/bench.py --one "$work/default/one-lsp" --out "$work/single" --rounds 3 --sides one --languages "${langs[@]}"
python3 -B integration/benchmark/report.py --check-one "$work/pair/results.jsonl"
python3 -B integration/benchmark/report.py --check-one "$work/single/results.jsonl"
ONE_LSP_RUSTC=1 ONE_LSP_TEST_MEMORY=1 ONE_LSP_TEST_RACE=1 ./scripts/test-languages.sh
```

另有[0.21 的 13 种语言基线](native-benchmark.md)和[真实项目与构建配置跳转](build-navigation.md)。
