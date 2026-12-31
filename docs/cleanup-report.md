# One LSP 代码整理报告

本轮以 `dev` 上的 `60ea7c4` 加上[第一批语义修复](lsp-parity.md)为起点。先核对工作区与上轮交付包的 299 个文件，再以相同用例检查整理前后的行为。改动集中在 Go 服务端和回归测试，未改客户端协议、SQLite 格式、安装入口及运行期单进程约定。

## 结论

最值得分开的是三个决定。会话决定能读取哪个版本，加载器决定这次查询需要哪些文件，具体语言引擎决定符号和类型的含义。此前部分决定写在同一个请求分发函数里，工作区和快照又各做了一遍。现在可以单独测试 Cargo 依赖图，也可以给两个会话复用同一套加载规则，同时保留不同的数据来源。

## 修改时从哪里入手

| 变更 | 实现入口 | 需要保留的约束 |
|---|---|---|
| 接入已有的语言索引 | [语言选择](../internal/server/languages.go)和[语法入口](../internal/lexical/languages.go) | 文件所属语言、索引类型、客户端启用范围分别判断。新语法格式还要核对[文件缓存版本](../internal/server/indexcache.go) |
| 增加跳转或诊断能力 | [工作区查询](../internal/server/navigation.go)、[按需加载](../internal/server/demand.go)、[类型检查](../internal/server/typecheck.go) | 先决定需要哪些输入，再查询引擎。支持快照时显式加入[快照方法清单](../internal/server/snapshot.go)，保留修订校验 |
| 修改文件更新策略 | [会话通知](../internal/server/session.go)、[工作区索引](../internal/server/workspace.go) | 两种会话共用全文版本判断。打开的缓冲区优先，旧版本事件不得覆盖较新的内容，关闭后回到磁盘或快照版本 |
| 替换持久化后端 | [已有 Store 接口](../internal/indexcache/cache.go)、[工作区打开缓存的位置](../internal/server/indexcache.go) | 适配器实现 Get、Put、Close。工作区单独持有缓存句柄。只读快照不连接宿主缓存 |
| 修改跨客户端复用 | [共享池](../internal/server/shared.go)及[多工作区测试](../internal/server/shared_test.go) | 共享已保存文件的解析结果，保留 URI 与版本。编辑内容、项目语义图和引用计数各有边界 |
| 修改 Cargo 支持 | [成员和 feature](../internal/rust/workspace.go)、[依赖图](../internal/rust/graph.go)、[分析引擎](../internal/rust/project.go) | 先用清单和锁文件确定依赖，再装载选中源码。依赖图测试可在未链接 rust-analyzer 的环境运行 |

### 合并的逻辑

- [会话分发](../internal/server/server.go)负责校验、生命周期和路由。编辑、诊断、RPC 导航及文件事件各有入口。快照继续单独处理权限、根目录句柄和版本缺失。
- 工作区和快照共用诊断所需文件的选择、头文件遍历、JVM 查找失败后的补查、进度收尾。候选文件的读取由会话提供。只有普通工作区会装载外部类路径、读取工具链或下载源码。
- JVM 和通用语法索引共用解析状态判断、磁盘恢复和保存流程。Go 的构建标签与测试变体在原有路径处理。内存共享池、SQLite 持久化和编辑缓冲区仍各自独立。
- [Go 补全](../internal/golang/completion.go)和[JVM 补全](../internal/jvm/completion.go)共用[UTF-16 光标与标识符前缀](../internal/protocol/types.go)处理。候选来源、可见性、继承、扩展方法和自动导入保留在各自引擎内。
- Rust 的工作区成员和实际依赖共用 feature 合并队列。已处理的包只有在新增 feature 时才重新进入队列。构建输入和编译器状态只有在原生数据库创建成功后才交给会话。

## 已复现并修复的错误

| 场景 | 整理前 | 回归断言 |
|---|---|---|
| 未保存的 Cargo.toml 修改本地依赖 | 轻量导航仍跳到旧库 | [预加载和按需加载](../integration/test/semantic.test.js)均跟随新路径，忽略旧版本通知，关闭后跳回原库 |
| 工程路径包含方括号 | 工作区绝对路径被当成通配符的一部分，遗漏成员请求的 feature | [工作区成员测试](../internal/rust/project_test.go)在带方括号的目录中验证默认成员、排除成员与间接依赖 |
| 同名普通依赖和开发依赖 | 普通依赖覆盖测试目标额外需要的 feature，导致漏报 | [目标切换测试](../internal/rust/project_test.go)在库、集成测试、库之间切换，仅集成测试触发 E0308 |
| Rust 装载第 4,097 份源码失败 | 引擎接口报告失败后仍记住前 4,096 个路径，原有服务端调用者另做清理 | [装载失败测试](../internal/rust/project_test.go)检查文件表、字节计数和活动数据库均为空。这是接口状态问题，单凭该现象不能判定进程泄漏 |
| Kotlin 文档关闭后请求补全 | 查询收到空文本，候选消失 | [协议测试](../integration/test/semantic.test.js)验证打开、未保存更改、关闭三个阶段的候选，并通过索引版本校验读取磁盘文本 |
| Go 用户符号名含 OneLspCursor | 真实的 OneLspCursorSize 被当作临时占位符过滤 | [Go 补全测试](../internal/golang/index_test.go)验证按插入位置排除占位符，保留真实声明 |

## 可维护性检查

下表按 Go 语法树统计指定入口从声明到结束的行数及函数体内最大代码块嵌套层数。拆出的函数仍有实现成本，不能把入口缩短的行数当作删除的代码量。

| 入口 | 行数变化 | 嵌套变化 |
|---|---:|---:|
| 工作区 session.dispatch | 428 → 37 | 5 → 2 |
| 快照 snapshot.dispatch | 223 → 59 | 4 → 2 |
| 按需加载 workspace.prepare | 98 → 39 | 3 → 2 |
| Rust Engine.Load | 301 → 30 | 7 → 1 |
| Go Index.Complete | 146 → 64 | 7 → 4 |
| JVM Index.Complete | 152 → 34 | 8 → 3 |

扫描 `cmd` 和 `internal` 下的 Go 文件，排除测试，包含各构建标签的实现。函数及方法由 771 个增至 842 个，至少 100 行的由 25 个降至 20 个，嵌套达到 6 层的由 10 个降至 7 个。生产代码净增 478 行。值得保留这些辅助函数的原因是可以独立测试文件读取、依赖选择和错误清理。

新的完整语义引擎仍需明确接入诊断、导航、内存统计和会话销毁。Gradle 静态解析、Go 导入解析和可选 rustc 元数据处理还有较长的分支，建议随相应功能变动一起整理。

## 回归结果

在 Linux x86-64 上使用 Go 1.27.5、Rust 1.100.1 和 Node.js 24.22.3，从源码包解压到新目录测试。客户端用 JSON-RPC 直连 One LSP，全程没有启动编辑器。下文的 VS Code 指用于测试的源代码仓库。

| 检查 | 结果 |
|---|---|
| Go 和静态检查 | 默认构建的全包测试通过。启用内嵌 Rust 分析和可选 rustc 的全包竞态检查通过。默认构建和 `rust_analyzer` 构建的 `go vet` 均通过 |
| 协议和客户端 | 自检通过，Node 主套件 109 项、语言导航 13 项、构建仓库 9 项，均无失败或跳过。覆盖工作区、只读快照、源码下载、取消、缓存、未保存版本及内存回归 |
| 构建仓库 | Kafka、Spark、Scala、Okio、Gson、两个 Spring Petclinic、fmt 和 GoogleTest，验证 34 个定义及 20 个反向调用点 |
| 真实构建 | 另跑 Maven profile、Gradle 多模块和自定义源码集。两版 Spring Petclinic、Gson 及 Okio 离线导入后，75 项检查全部通过，其中 25 项涉及 JAR。sbt 的 Java 与 Scala 双向调用、CMake 的 C++ 模板及宏、Cargo 的本地过程宏均通过编译和导航检查 |
| JVM 互操作 | 编译 Java 和 Kotlin 样例并打成 JAR，字节码及索引测试通过。提供 Gradle SDK 后重跑 9 个构建仓库，确认 `useJUnitPlatform` 指向 `gradle-testing-jvm-9.9.4.jar` 中的方法签名。未安装对应发行版时使用离线参考 |
| 大工程 | 基准脚本的 12 项单元测试通过。[固定版本](../integration/benchmark/large_cases.json)的 8 个工程用 9 组配置跑严格检查，Tokio 使用两套配置 |

大工程覆盖 Tokio、Kubernetes、VS Code、webpack、Kafka、Ktor、curl 和 Abseil。9 组首次跳转、每组 5 次重复跳转、引用、注入错误和撤销后的诊断恢复均通过。对选定符号逐点检查，220 个真实调用点都能跳到目标并反查回来，94 个干扰项均未被错误关联。测试只评估这些位置和操作。

### 会话释放与内存

大工程使用内嵌 rust-analyzer，关闭可选 rustc 驱动。所有大工程检查采样到的 One LSP 进程数上限均为 1。单独执行的编译器和构建工具用于准备或验证样例。

- **部分共享工程**。A 打开 Kafka 和 VS Code，B 打开 VS Code 和 Kubernetes。两者共用 5,041 条记录，A 的未保存编辑对 B 不可见。A 断连后驻留条目从 24,419 降至 19,443，恰好释放 A 独占的 4,976 条。B 的两个工程仍可跳转，缓存读数未变化。B 退出后驻留条目为 0。RSS 从空闲 21.15 MiB 到峰值 2,276.20 MiB，全部断开后为 156.02 MiB。
- **Tokio 连续开关**。两个客户端运行 4 轮，共 24 次改动，其中 2 轮模拟异常断连。每轮结束共享索引条目都归零。进程峰值 990.36 MiB，每轮释放后分别为 87.12、88.88、92.11、91.20 MiB。全部连接关闭后为 91.01 MiB，初始为 21.16 MiB。
- **Kafka 跨语言反查**。从 Scala 跳到 Java 只加载 2 个文件，反查加载 5,582 个文件，命中 11,784 处。连续 3 轮关闭会话并显式执行 `debug.FreeOSMemory` 后，Go 存活堆为 1.71、1.67、1.68 MiB。此处使用独立 Go 测试进程。
- **混合语言开关与编辑**。[双客户端回归](../internal/server/memory_test.go)预热后再跑 128 轮，检查未保存版本隔离、关闭后的索引引用和回收后的 Go 堆。堆从 1,002,000 字节增至 1,007,608 字节，增量 5,608 字节，低于用例设定的 8 MiB 阈值。

共享条目归零说明会话持有的文件引用已释放。RSS 还包含运行时、分配器和语言引擎保留的内存。短测无法排除缓慢泄漏。建议继续跟踪同一进程数十轮后的空闲 RSS 和存活堆，优先排查多工程同时反查时的峰值。

### 仍能观察到的限制

- 多根工作区报告 1 个文件解析失败。定位到 VS Code 的高亮测试片段 `extensions/vscode-colorize-tests/test/colorize-fixtures/test-13777.go`，以 `var` 开头、缺少包声明。单独用 Go 标准库和 One LSP 的 Go 索引均复现。保留真实失败计数。
- 恢复编辑会恢复到原文的诊断。VS Code 样例原本就有两处 TS1206，webpack 有 TS2305 和 TS2741。Abseil 仍有语法恢复提示。Tokio 仍报告过程宏分析不完整。Java、Kotlin、C 和 C++ 的检查只覆盖部分类型场景，详见[语言能力缺口](lsp-parity.md)。

## 如何复查

在仓库根目录执行。默认测试和第二组竞态检查分别覆盖轻量构建和内嵌 Rust 构建。完整测试需要按[语言样例](navigation.md)、[构建样例](build-navigation.md)和[诊断文档](diagnostics.md)准备工具链、源码、依赖缓存及对应的环境变量。原生导入会执行受信任样例的构建脚本。

```bash
go test -count=1 ./...
go vet ./...
go vet -tags=rust_analyzer ./...
python3 -B -m unittest discover -s integration/benchmark

export ONE_LSP_TEST_PROJECTS="$PWD/../one-lsp-samples"
export ONE_LSP_TEST_BUILD_PROJECTS="$PWD/../build-samples"
ONE_LSP_RUST=1 ONE_LSP_RUSTC=1 ONE_LSP_TEST_RACE=1 \
  ONE_LSP_TEST_MEMORY=1 ONE_LSP_TEST_CARGO_CACHE=1 \
  ONE_LSP_TEST_SOURCES=1 ONE_LSP_TEST_DOWNLOADS=1 ./scripts/test-languages.sh

ONE_LSP_TEST_BUILDS=1 ONE_LSP_TEST_IMPORTS=1 ONE_LSP_TEST_COMPILE=1 \
  ONE_LSP_TEST_GRADLE_SDK=1 ./scripts/test-languages.sh
integration/test/interop.sh
ONE_LSP_TEST_KAFKA="$ONE_LSP_TEST_BUILD_PROJECTS/kafka" ONE_LSP_TEST_MEMORY=1 \
  go test -count=1 -v -timeout=300s -run '^Test(KafkaReferenceLifetime|NavigationMemory)$' ./internal/server
```

大工程按[独立复跑说明](../integration/benchmark/README.md#大工程复跑)执行，保留 `large_check.py --strict`。两次 `large_session.py` 分别传入 `--projects rs --rounds 4 --edits 6` 和 `--overlap`，各用新目录，设置 `GOMAXPROCS=2 RAYON_NUM_THREADS=2`。
