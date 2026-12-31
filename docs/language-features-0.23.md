# One LSP 0.23 与 13 种语言服务的功能对比

**13 种语言的基础跨文件重命名全部通过。主要差距集中在类型驱动的成员解析、补全和复杂改名。** 对同一个简单函数，从声明和调用分别发起修改，三轮共 78 次，One LSP 都返回了预期的完整文件内容。换成接口、重载、扩展函数或联合类型后，有些请求仍会被拒绝。

在 Linux x64 上直接通过标准输入输出发送 LSP 请求，全程没有启动编辑器。每种语言独立对照一项常用实现。LSP 规定消息格式，具体功能由各服务实现。表中每个结果只针对列出的样例，不能从命中数推断整体语义正确率。

## 相同输入下的基础功能

每格先列 One LSP，再列对应服务。数字表示三轮均通过的语言数。共用双文件项目中，一份文件定义函数，另一份导入并调用。用相同光标、UTF-16 坐标与工作区编辑能力。两端均等待第一次正确跳转，一秒后再次确认连续三次命中，避免把 Cargo 等服务初次加载时的短暂空响应算作不支持。

| 请求 | One LSP | 对照服务 | 判定 |
|---|---:|---:|---|
| 从声明重命名 | 13 | 12 | 逐文件应用编辑，声明、导入和调用都必须正确 |
| 从调用处重命名 | 13 | 10 全局、2 本地 | TypeScript 和 JavaScript 原生服务添加本地别名，保留导出名 |
| 改名前选区 | 13 | 9 | 选中当前标识符或采用客户端默认范围。未声明该能力的服务仍可直接支持改名 |
| 工作区符号 | 13 | 11 | 名字及声明位置同时命中。JDT LS、Kotlin 在本次查询中未命中 |
| 前缀补全 | 5 | 13 | 在未保存的调用文件把函数名缩短为前三个字符，要求候选包含目标 |
| 整篇格式化 | 1 | 10 | 消除调用参数旁的多余空格。原生 Python、Scala 未声明此功能，Shell 未消除本例的空格 |

One LSP 命中补全的是 Go、Rust、Java、Kotlin 和 Scala，整篇格式化命中 Go。PHP 对照用的是未启用 Premium 的 Intelephense，未声明重命名，不能据此推断付费版行为。每一项的具体返回见[三轮逐语言记录](../integration/benchmark/results/features-linux-x64/features.jsonl)。

## 每种语言的专项结果

下表链接到各自的输入、请求和结果。13 个独立专项分别由负责该语言的子任务执行，修复后在同一构建上重新跑过全部样例。对比时检查实际的目标、符号、签名、诊断和编辑。[逐项输出](../integration/benchmark/results/features-linux-x64/languages.jsonl)保留了两端结果。

| 语言 | 对照服务 | 实测差距或共同结果 |
|---|---|---|
| [Go](features/go.md) | gopls | 接口实现与变量类型均命中。One LSP 缺少调用处实例化签名和同模块包的自动导入 |
| [Rust](features/rust.md) | rust-analyzer | trait 实现、类型定义和宏展开命中。One LSP 缺少内联类型提示，拒绝联动改名 trait、实现和调用 |
| [TypeScript](features/typescript.md) | typescript-language-server | 判别联合缩窄后未区分同名属性。原生能区分定义、悬停和候选，改名覆盖两支 |
| [JavaScript](features/javascript.md) | typescript-language-server | CommonJS 别名能跳到导出。缺 JSDoc 参数类型、签名提示和单独修改本地别名 |
| [Java](features/java.md) | Eclipse JDT LS | 普通重载跳转和反查正确。查实现多报同参数个数的另一重载，拒绝重载改名 |
| [Kotlin](features/kotlin.md) | fwcd kotlin-language-server | 按接收者区分扩展函数和安全调用补全。漏报不安全的可空调用，扩展函数改名受限。对照组也出现过漏改 |
| [Scala](features/scala.md) | Dotty 3 | 泛型解构后的模式变量缺少定义、类型、扩展成员候选和作用域内改名。未对照 Metals |
| [Python](features/python.md) | Pyright | 别名可定位类。未解析 dataclass 字段、构造参数和可空类型缩窄，未给出相应类型诊断 |
| [C](features/c.md) | clangd | 头文件原型与定义联动改名已修复，普通反查仍漏原型。宏能改名，结构体字段不能精确区分 |
| [C++](features/cpp.md) | clangd | 只显示模板签名。未按实例类型选择重载，缺宏展开悬停和虚方法实现查询 |
| [C#](features/csharp.md) | OmniSharp | 静态方法命中。实例方法和扩展重载未定位，接口方法改名已改为安全拒绝 |
| [PHP](features/php.md) | Intelephense | 别名能定位类。形参类型和 PHPDoc 尚不能用于解析对象调用、反查和成员补全 |
| [Shell](features/shellscript.md) | bash-language-server | 同名变量改名两端均正确，One LSP 在本例的局部与全局反查更精确。缺 ShellCheck 的 SC2086 提示 |

KTS 与 Gradle Kotlin DSL 归入 Kotlin。额外的[协议回归](../integration/test/rename.test.js)核对了 Java 静态方法、Java 方法引用、Kotlin 和 Scala 导入别名、Gradle KTS 调用的联动修改。TSX 与 JSX 用关闭的声明文件和未保存的调用文件测试。普通语法高亮来自编辑器语法包，不能证明服务提供语义高亮。

## F2 的边界和本轮修复

- 使用标准 `prepareRename` 和 `rename`。客户端支持版本化编辑时，打开的文件携带当前版本，关闭的文件使用空版本。兼容只支持 `changes` 的客户端。服务不直接写入源码，只读快照、外部依赖和未启用语言均无写入入口。
- Go 继续用类型信息和临时索引验证。JVM 使用声明身份检查导入、调用、具名参数、名称遮蔽与冲突。其余语言复用现有绑定，在临时索引内重解析将被修改的文件并核对绑定。预览时会补齐相关索引，内容过期或解析不完整可能拒绝操作。
- [修复前的两组反例](../integration/benchmark/results/features-linux-x64/before-fixes.jsonl)中，C 从声明与调用发起改名会分别漏掉另一文件。现在会检查头文件包含关系和简单函数签名。C# 过去只改接口声明，现会拒绝无法验证的实例、接口和扩展方法。拒绝后不会返回一部分编辑。
- 尚不能保证覆盖动态调用、反射、生成代码、未启用语言或完整构建图。Java 类型涉及文件移动时、部分重载、接口联动、别名自身、转义标识符也可能不支持。使用前启用相关语言，在 VS Code 里用 **F2 → Shift+Enter** 查看修改范围。大型项目上不要假定所有引用均已定位。

## 诊断和大型项目的已有证据

以下两项来自[上一轮性能与导航基线](language-performance.md)，与本轮的编辑试验分开统计。

- [双文件基础样例](../integration/benchmark/results/languages-linux-x64/small.jsonl)中，One LSP 的 13 种语言均能跳到指定定义，反查、悬停、高亮和文件符号均命中。12 个有参数契约的样例中，8 个能报告并清除指定类型错误，对照组为 12 个。缺口是 Python、C#、Scala 和 PHP。Shell 单测语法错误。此前的初始化响应中有 9 个对照服务声明了语义高亮和内联提示，One LSP 还没有这两个标准接口。声明能力只用于列待测项。
- [实际仓库](../integration/benchmark/results/languages-linux-x64/navigation.jsonl)中，8 个项目的引用位置完全一致。Java、JavaScript、Scala、C、C++ 的引用集合有差异。clangd 关闭了后台索引，Scala 两端源码范围有差异，引用数量不能当成准确率。本轮未对这些仓库批量改名。

## 重复预览和内存

TypeScript 和 Kotlin 分别启动一个进程，每个工程有 258 个文件。对同一函数发起 40 次跨文件改名预览，每轮核对全部文件内容，并确认磁盘没有变化。每 5 轮采样一次，另记录第 1 轮。单位为 MiB。

| 语言 | 首次 RSS | 第 40 次 RSS | 采样最大 RSS | 最近 GC 存活堆，首次 → 最后 | 索引估算字节 |
|---|---:|---:|---:|---:|---:|
| TypeScript | 28.2 | 27.9 | 29.9 | 2.19 → 1.81 | 204723 |
| Kotlin | 27.7 | 29.8 | 29.8 | 1.92 → 2.25 | 306873 |

两组的索引估算在全部采样点不变。存活堆有波动，没有观察到按预览次数持续累积的趋势。这是有限时长测试，不能据此排除所有泄漏。[内存原始记录](../integration/benchmark/results/features-linux-x64/rename-memory.jsonl)与[复跑说明](../integration/benchmark/README.md#逐语言功能对照)包含样例生成方式和命令。构建使用 Go 1.27.5 与进程内 rust-analyzer，未开启可选的 rustc 驱动。专项对照版本见[软件与构建设置](../integration/benchmark/README.md#本轮软件与构建设置)。

### Rust 关闭后的异步回收

一次全量回归在关闭 850 毫秒后测得 Rust 存活堆 28.0 MiB，后两轮恢复到约 3.5 MiB。内置库的 `ParseNodeDropper` 会在后台线程释放语法树。现在测试保留原采样并检查数据库句柄已关闭，给后台释放约 3.5 秒的上限，要求存活堆小于 16 MiB。这个上限约束绝对占用，原测试约束相对首轮的增量。

[独立测试 12 轮](../integration/benchmark/results/features-linux-x64/rust-release.json)，每轮修改 30 次。活跃 Rust 堆为 91.91–99.56 MiB，关闭后为 3.34–3.35 MiB。相同采样点的进程 RSS 为 65.89–323.01 MiB。[另测 6 轮空闲](../integration/benchmark/results/features-linux-x64/rust-idle.json)，第 3 和第 5 轮在约 850 毫秒时仍超过 300 MiB，约 1.25 秒时 6 轮均回到 65.5–71.1 MiB。RSS 包含已释放但尚未归还操作系统的页。未发现持续增长，短时峰值仍然存在。

## 建议顺序

1. 先让引用查找和改名对同一个符号使用一致的绑定。优先覆盖 C 的原型、Java 的重载、C# 的接口以及 Rust 的 trait，保留同名无关成员作为反例。
2. 让 TypeScript 和 JavaScript 的导航使用已有类型信息，补齐缩窄、成员、JSDoc 和别名。补全先检查候选是否来自正确的接收者。
3. 为 Python、C#、Scala、PHP 增加类型诊断与修复后清除测试，再扩展 Kotlin 可空性和 C++ 模板实例化。格式化、语义高亮和内联提示单独验收。
