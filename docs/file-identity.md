# 文件版本、跨文件跳转与缓存回收

**客户端决定一次查询能看到哪些文件、各用哪个版本。One LSP 在这组输入里解析符号并返回位置。** 评审客户端负责确定评审修订，编辑器负责提交工作区和文档变更。语言服务器无需跟踪分支历史，也不能用另一个客户端的文件填补评审缺口。

本文记录 One LSP 0.15.0 的行为和实测结果。0.16 的加载行为见[本地 Git 工作区的按需加载](on-demand-loading.md)。

## 为什么 VS Code 能跳到从未打开过的文件

在 [Kotlin 和 Java 混合项目](../examples/kotlin) 中启用这两种语言。即使只打开 `Main.kt`，在 `Greeter().greet(person)` 的 `greet` 上按 F12，也能打开 `Greeter.java`。

1. **建立工作区**时，[One LSP 扩展](https://github.com/polymorphicat/one-code/blob/dev/vscode-client/extension.js) 发送工作区根目录和语言配置，监听文件变化。服务端[扫描根目录](../internal/server/workspace.go)，读取支持的源码和工程信息。打开的文档另行同步，未保存内容只覆盖本会话里的对应文件。
2. **点击符号**时，VS Code [调用匹配的定义提供器](https://github.com/microsoft/vscode/blob/efda38e70c05a91a89e6d8261990aa2463b935bd/src/vs/editor/contrib/gotoSymbol/browser/goToSymbol.ts#L32-L57)。扩展可以直接实现它，也可像 One LSP 一样通过 [语言客户端](https://github.com/microsoft/vscode-docs/blob/21b07591b1100a7a86ba60b3b62d1abebe1c5c8e/api/language-extensions/programmatic-language-features.md#L316-L360) 发出 `textDocument/definition`。请求只要当前文档 URI 和光标位置，无需提前知道目标文件。
3. **解析并显示**时，[服务端](../internal/server/server.go) 根据声明、作用域、导入和接收者类型查找方法，返回目标 URI 和范围。编辑器打开对应文档、选中目标并记录返回位置。标准定义结果没有独立的 Git 修订字段，客户端要保证显示的文本与查询时的版本一致。

把示例的三个主源码文件交给同一进程的编辑器会话和只读快照，分别查询 `Main.kt → Greeter.java → Person.kt` 的两次定义和两次反向引用。两端返回的相对路径及 UTF-16 范围一致。测试使用工作区协议和快照适配器，未模拟界面按键。

## 在 MR 里点一个 import

假设 `app/A.kt` 中有以下代码，`value` 定义在 `lib/B.kt`。

```kotlin
package app
import lib.value
fun call() = value()
```

关键在于 **选中的修订是否提供了定义文件**。差异列表只回答哪些行变了。没有改过的文件同样可以参与解析。

1. 客户端先确定差异的哪一侧收到点击，再用该侧的修订、授权范围和文件清单初始化只读会话。
2. 服务端在[当前快照](../internal/server/snapshot.go)中查找 `lib.value` 的声明，返回 URI 和 UTF-16 范围。
3. 客户端核对返回位置属于本次清单，在同一修订打开目标文件。缺少对应文件时显示未找到。

以下示例列出导入名和调用处的预期结果。行号从 1 开始。

| 修订 | 提交给评审的内容 | 两处跳转结果 |
| --- | --- | --- |
| V1 | A 和 B | B 第 2 行 |
| V2 | 只修改 A，仍包含原 B | B 第 2 行 |
| V3 | A 不变，移动 B 中的声明 | B 第 8 行 |
| V4 | 只包含 A | 无结果 |
| V5 | A 和另一个包中的同名函数 | 无结果 |

并行查询 V1 和 V3 应分别返回第 2、8 行。即使编辑器里还有同路径的磁盘版本和未保存版本，快照也只使用客户端提供的修订。快照不读取编辑器索引、其他修订、SQLite 缓存、外部 SDK 或 JAR。详见[快照协议](snapshots.md)。

## 文件内容相同，声明仍可不同

考虑同一个 Go 模块下的 `a/util.go` 和 `b/util.go`。两份文件逐字相同，都声明了 `package copied` 和函数 `Value`。调用方按导入路径分别取别名 `a`、`b`，那么 `a.Value()` 和 `b.Value()` 应跳到不同文件。在同一作用域内重复声明还可能是编译错误，按内容合并会掩盖冲突。

从编译的角度，文件是输入单位。声明的位置和作用域、Go 的包及构建条件、JVM 的模块、源码集与类路径都会影响名字绑定。即使 A 的字节没变，B 的更新也可能改变 A 的跳转目标，正如 V2 到 V3。

| 当前复用范围 | 可以复用什么 | 如何保留文件身份 |
| --- | --- | --- |
| [编辑器内存池](../internal/server/shared.go) | 同一 URI、内容和解析格式的已保存文件扫描结果 | 两个窗口可以同时持有新旧版本。未保存文本、类型检查和跨文件绑定属于各自会话 |
| [工作区 SQLite](../internal/server/indexcache.go) | 内容摘要、文件名和解析格式匹配的文件内信息，例如声明位置和导入名 | 恢复时重新绑定当前 URI 和项目环境。[Go](../internal/golang/cache.go) 和 [JVM](../internal/jvm/cache.go) 都不直接沿用另一个项目的跳转目标 |
| 只读会话 | 同一评审服务中，MR、修订、输入和命令一致时复用连接 | 不同修订独立。即使 VS Code 正看同一个 MR，目前两者也只共用服务进程 |

## 回收与容量实测

在 Linux x64、Go 1.27.5、Node.js 24.22.3 上，使用 One LSP cd1b489 和独立临时目录验证。以下为合成样例，容量数据只代表本次负载。

| 验证场景 | 观察结果 |
| --- | --- |
| 同名同内容 | 上述 Go 示例连同调用方有 3 个源文件，SQLite 只需 2 条记录。冷启动和重启后，两次调用的定义、引用都能区分。两个 Kotlin 文件中同名的顶层私有函数也只关联各自文件的调用 |
| 编辑与退出 | 一个窗口连续做 1,000 次未保存修改，另一窗口仍看到磁盘版本，数据库仍为 2 条。保存 100 个新版本后增至 102 条，在两个已有版本间切换 200 次仍为 102 条。关闭第一个窗口后共享池仍驻留 3 个文件，关闭最后一个窗口后归零。进程 RSS 可能稍后才下降 |
| 索引容量 | 通过存储接口累计写入 1,536 条各 512 KiB 的记录，共 768 MiB。活跃页采样峰值 255.65 MiB，数据库、WAL 和共享内存文件合计峰值 260.67 MiB |
| 过期清理 | 把除最新记录外的时间戳调早 31 天，手动运行维护。第一轮只剩 1 条记录，文件仍占 252.18 MiB。第 66 轮降到 0.55 MiB |
| 快照目录 | 宿主负责在会话结束后清理目录，并在异常退出后回收遗留副本。服务端只释放会话和索引。 |

[SQLite 索引缓存](index-cache.md) 可能包含源码片段，数据库未加密。打开库时和使用期间每小时分批清理超过 30 天没使用的记录。每个库的活跃页目标为 256 MiB，空闲页和日志会占额外空间，实际归还速度取决于活跃读者和维护次数。客户端临时副本、MR 历史和构建依赖均不受该预算约束。

## 只读评审中的跨文件导航

**验收场景**是 MR 只改了 A，评审者可从 A 的导入或调用跳到未改的 B，再从 B 跳到 C、查引用，逐级返回原来的差异行和符号。切换修订或权限变化后，旧结果不能覆盖当前页面。差异列表可以只展示改动，导航需要能访问该侧有权限读的完整工程。这里的完整指可以获取需要的内容，不要求每次复制整个仓库。

| 可参考的实现 | 可以借鉴的部分 |
| --- | --- |
| VS Code 的 [GitHub Pull Requests 扩展](https://github.com/microsoft/vscode-pull-request-github/blob/0f80c742e1d1947f3a5b60776a170393e795eaf5/src/view/githubFileContentProvider.ts#L25-L49) | 用仓库、提交和路径读取指定版本的文件。[差异视图](https://github.com/microsoft/vscode-pull-request-github/blob/0f80c742e1d1947f3a5b60776a170393e795eaf5/src/view/inMemPRContentProvider.ts#L157-L186) 还要处理所选侧、删除和旧文件名。这解决了如何打开原文，语言服务仍需相应的工程输入 |
| [gopls](https://github.com/golang/tools/blob/49f6af56531cc1b998a34ad147e334e91d612ca2/gopls/doc/design/implementation.md#L48-L83) | 会话、带构建配置的工作区、某一刻的文件快照和未保存覆盖分开建模。同一个文件的身份包含 URI 和内容摘要 |
| [rust-analyzer](https://github.com/rust-lang/rust-analyzer/blob/642572e08c39b7108e9dba45edfad95cb8966a0c/docs/book/src/contributing/architecture.md#L22-L36) | 外层提供文件和依赖关系，分析核心从输入推导语义，按需计算。一次查询可以使用[不可变的分析快照](https://github.com/rust-lang/rust-analyzer/blob/642572e08c39b7108e9dba45edfad95cb8966a0c/docs/book/src/contributing/architecture.md#L215-L217) |

**只提交了差异，如何查看没改过的依赖？** 客户端可提供对应修订的本地稳定目录，由 One LSP 按需读取授权清单中的源码。未修改文件可以只读打开。缺少指定版本时明确提示，禁止改用最新分支。

**两个客户端看同一个 MR，何时能共享更多？** 可以先核对授权范围、仓库、修订侧、逻辑路径、文件版本和解析条件，再考虑共享文件内信息。要复用跨文件结果，还要确认相关依赖和构建条件一致，并把位置映射回各自的 URI。一个客户端修改了 B，另一个客户端应继续使用原 B。如何证明依赖输入一致、如何确定要重新绑定的调用方，仍待验证。
