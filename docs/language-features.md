# One LSP 0.24 与 13 种原生语言服务的功能对照

**13 种语言通过基础双文件跳转、前缀补全、重命名、符号搜索和参数空格样例。** 在每种语言各自的进阶项目中，本次修复的专项检查也通过了。检查只覆盖具体场景。复杂构建、动态绑定、重构和完整类型检查仍有差距。

在 Linux x64 上使用真实 LSP 消息，每次只运行一种语言的一端，没有启动编辑器。One LSP 以 Go 编译，静态链接 rust-analyzer，未启用可选 rustc 驱动。对照端使用实际的原生服务。每轮用新进程，检查响应中的位置、文本编辑和错误码。[0.23 基线](language-features-0.23.md)保留了旧数据。

## 用同一组输入验证基础操作

| 操作 | 0.23 | 0.24 | 对照服务 | 判定 |
| --- | ---: | ---: | ---: | --- |
| 从声明重命名 | 13 | 13 | 12 | 应用修改后，声明、导入和调用的完整文本正确 |
| 从调用重命名 | 13 | 13 | 10 + 2 | TypeScript 和 JavaScript 对照端另有 2 种只修改局部别名 |
| 改名前选区 | 13 | 13 | 9 | 选中标识符或由客户端选取默认范围 |
| 工作区符号搜索 | 13 | 13 | 11 | 名字及声明位置正确。Java 和 Kotlin 对照端本次未命中 |
| 输入前三个字母后补全 | 5 | 13 | 13 | 未保存版本的候选包含目标 |
| 调用参数周围的空格 | 1 | 13 | 10 | 应用格式化编辑后消除样例的多余空格 |

数字是连续 3 轮均通过的语言数。One LSP 从声明和调用处发起的 78 次改名均命中。Go 使用标准格式化器，其他语言只检查有限的空白调整。语义高亮目前以文档内声明为主。

[78 条双端编辑记录](../integration/benchmark/results/semantic-linux-x64/features.jsonl) · [26 条报错和清除记录](../integration/benchmark/results/semantic-linux-x64/diagnostics.jsonl)

每种语言另做一轮诊断。12 种语言在错误参数样例中报告了预期类型错误，Shell 报告语法错误，修复后均可清除。Python、C#、Scala、PHP 等检查仍会标记覆盖不完整。Shell 的 SC2086 提示在专项用例中单独验证。

## 按语言查看结果和范围

下表内存来自 240 轮编辑的双文件样例，单位为 MiB。对照端只参与功能验证。大型工程内存应另看[按项目对照](language-performance.md)。

| 语言 | 对照实现 | 本轮验证的行为 | 单进程峰值 RSS |
| --- | --- | --- | ---: |
| [Go](features/go.md) | gopls | 泛型调用同时显示实例化和泛型签名。补齐标准库与同模块本地包导入 | 27.23 |
| [Rust](features/rust.md) | rust-analyzer | 内联类型提示、trait、实现和调用一起重命名，兼容两种宏展开请求 | 297.67 |
| [TypeScript](features/typescript.md) | typescript-language-server | 判别联合的两支分别定位到数字和字符串属性。悬停、成员候选与跨两支改名匹配 | 75.02 |
| [JavaScript](features/javascript.md) | typescript-language-server | JSDoc 参数、签名、活动参数和局部别名改名通过，导出名保持不变 | 73.76 |
| [Java](features/java.md) | Eclipse JDT LS | 按参数类型区分同参数个数重载。接口实现只命中 int，改名只修改 String 重载 | 27.47 |
| [Kotlin](features/kotlin.md) | fwcd Kotlin Language Server | 按接收者区分同名扩展函数。改名只修改 User 的两处，能报出并清除 UNSAFE_CALL | 28.45 |
| [Scala](features/scala.md) | Scala 3 / Dotty | 泛型解构后能定位模式变量，按实际类型补全扩展方法，局部改名只修改两处 | 30.05 |
| [Python](features/python.md) | Pyright | dataclass 字段、构造签名、可空缩窄和三个错误位置均命中 | 27.96 |
| [C](features/c.md) | clangd | 区分头文件声明与实现，反查包括原型、定义和调用。按接收者区分同名字段，可改宏名 | 29.82 |
| [C++](features/cpp.md) | clangd | 模板实例悬停、整型和浮点重载、宏转发、虚函数实现和仅重命名浮点重载通过 | 30.20 |
| [C#](features/csharp.md) | OmniSharp | 实例、扩展重载和接口实现分别命中。接口和实现联动改名，保留同名无关方法 | 30.22 |
| [PHP](features/php.md) | Intelephense | 原生参数和 PHPDoc 均可定位方法，反查精确返回两处，只补全可见实例成员 | 28.31 |
| [Shell](features/shellscript.md) | bash-language-server + ShellCheck | 未加引号的直接参数展开报 SC2086，加引号后清除。区分同名局部和全局变量 | 28.25 |

[专项结果](../integration/benchmark/results/semantic-linux-x64/languages.jsonl) · [Kotlin 额外复测](../integration/benchmark/results/semantic-linux-x64/kotlin-repeat.jsonl) · [诊断范围](diagnostics.md)

Kotlin 主对照两端都改了两处。独立复测中 fwcd 漏掉了调用文件的引用和改名，One LSP 仍返回两处。C 的宏改名在当前样例由 One LSP 完成，clangd 拒绝了请求。PHP 的类定位返回范围也不同。这些差异单独记录，不作为服务整体优劣的排名。

## 连续修改与内存

每种语言使用独立进程，在三个未保存文本之间循环。每轮依次发送编辑、跳转、悬停和拉取诊断请求。每 4 轮采样，记录 RSS、最近一次 Go GC 后的存活堆、GC 次数、文件数和索引估算。

- 先执行 24 轮，再用新进程执行每种语言 240 轮，共 3,120 次长测编辑。各语言始终加载两个文件。回到相同文本时，索引估算保持一致。Rust 峰值最高，包含进程内分析引擎。
- 另用 TypeScript 和 Kotlin 各 258 个文件，分别连续 40 次预览改名，不落盘。索引估算保持稳定。
- 本次没有观察到同一文本不断累积索引。RSS 包含运行时保留页、原生分配和文件映射。最近一次 Go GC 的存活堆不覆盖 Rust 堆。短期稳定不能排除所有泄漏，也无法推算长期多窗口的上限。

[24 轮原始采样](../integration/benchmark/results/semantic-linux-x64/semantic-memory.jsonl) · [240 轮原始采样](../integration/benchmark/results/semantic-linux-x64/semantic-memory-240.jsonl) · [改名预览](../integration/benchmark/results/semantic-linux-x64/rename-memory.jsonl) · [复现和校验](../integration/benchmark/README.md#逐语言功能对照) · [上游项目致谢](../THIRD_PARTY.md)
