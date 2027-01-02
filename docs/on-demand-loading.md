# 按需加载与索引状态

Core 0.16默认使用 `onDemand`。在 VS Code 里把 `one-lsp.indexMode` 改为 `preload` 后重新加载窗口，可在启动时预加载。直接使用 LSP 时，省略策略会保留 0.15 的预加载行为。

## 一个文件的跳转过程

假设 MR 只改了 `Main.kt`，目标是沿 `Greeter().greet(person)` 进入未改动的 `Greeter.java`，再点 `Person` 进入 `Person.kt`。

1. 编辑器提供工程根目录，只读客户端为比较的每一侧选择独立的只读目录。服务端发现文件名、读取必要的配置，保留尚未加载的候选文件。启动时无需对所有源码计算 SQLite 缓存键。
2. 打开文档时先处理客户端提供的文本。未保存的内容仅对本会话生效。查询未打开文件时，服务端也能按路径加载。
3. 定义查询先读相关源码。JVM 显式导入的类型和 Java 同包类型先查同名文件，校验声明的包名和符号，唯一命中时结束本次查询。未命中时按目录、包名和导入扩展。Kotlin 顶层函数可以写在任意文件里。例如 `pick(1)` 只有已加载的 String 重载时，会排除不兼容的候选，再按名称补查输入内的其他 JVM 源码。筛选仍可能读取其他文件的内容，只有符合条件的文件才继续解析。工作区首次 JVM 查询仍会按工程根解析依赖并建立 JAR 类目录，具体签名继续按需读取。
4. 从定义结果的 URI 和 UTF-16 范围打开目标原文。客户端仅有评审文件时只能在这些文件中导航。绑定本地 Git 修订后，客户端还可打开授权清单里未改动的目标，并逐级返回差异行。详见[快照协议](snapshots.md)。
5. 查引用时优先加载候选调用方。Java、Kotlin 和 Scala 共用 JVM 范围。Java final 类的静态方法、部分 Kotlin 顶层函数和 Scala 顶层类型先按名称筛选文件，再按解析需要补载类型声明。无法确定筛选条件、查询实现或入向调用时会扩大索引范围。有跨语言 RPC 配置时可扩大到整个工作区。显式重扫会补齐工作区，保留后续加载策略。
6. 工作区符号搜索（`workspace/symbol`）在至少 32 个文件尚未解析时，可用 4 到 128 字节的普通 ASCII 名称筛选 Go、TypeScript、JavaScript 和 Python 文件。首次搜索仍会读取候选源码。后续搜索可借助每个文件的四字节片段过滤器排除不匹配的文件，匹配仍由解析器确认。会话最多保留 4 MiB 过滤器数据，计入 `indexMemory.symbolHintBytes`，另有映射开销。文件变动通知、加载、移除或重扫时会失效。打开的文件始终按编辑器版本查询。短名称、限定名及可能合成名称的其他语言继续完整解析。

Go 会加载当前包和本地导入链，沿用 `go.work`、模块、`vendor` 和 `replace` 的解析规则，遵守构建约束和测试变体。SDK 和外部模块缓存只对普通工作区开放。至少 512 个文件的工作区可先加载候选包，用 `go/types` 验证包级导出函数。反查筛选包含该名称的文件，优先识别已验证的选择器，遮蔽、点导入或歧义仍需加载调用包。方法、接口、跨语言 RPC、只读快照和完整覆盖查询保留各自原有的加载范围。

TypeScript、JavaScript、Python 和 Rust 沿光标所在绑定逐级加载导入和转导出。TypeScript 和 JavaScript 优先使用内置的 TypeScript 解析器提取绑定，语法不完整时退回 Tree-sitter。Python 和 Rust 还跟踪公开别名，别名过多时回退到完整解析。反查会先读取当前查询范围内尚未解析的候选文件，估算依赖关系，再解析可能命中的调用方。状态栏的加载数不包含只读过候选提示的文件。最近一次查询的候选提示可以在本会话内复用，文件清单或未加载文件发生变化时失效。固定快照的 `oneLsp/referencesWithCoverage` 仍会处理指定范围内的全部相关文件。详见[按工程的测量和边界](language-performance.md)。

同一个客户端通过 `workspaceFolders` 同时加入多个目录时，TypeScript 和 JavaScript 的定义跳转、查引用可以沿明确的相对导入和转导出跨目录。例如 B 中的 `import {format} from "../A/api"` 可以找到 A 的声明，从 A 反查也能找到 B 的调用。只加入 A 时不会扫描相邻的 B。同名符号、其他客户端的工作区、磁盘上未加入的目录都不会建立关联。各目录仍分别选择编译配置，这项支持只覆盖读操作，不扩展重命名或固定快照的范围。

C/C++ 会按声明名和可能的包含关系筛选头文件。遇到命名空间宏时按需加载完整的包含链。CMake、Shell 和 PHP 跟踪字面量引用的文件。C# 和 PHP 先按名字筛选，仍由实际声明、导入和作用域决定目标。所有路径都遵守当前会话的文件范围及未保存文本。

同一会话按序处理请求。取消会在文件之间停止扩展，保留已完成的索引。正在进行的单文件解析、类路径解析和类型检查可能需要一些时间才能返回。文件事件只更新尚未读入的文件名，已加载文件变更后会重新校验。关闭编辑器文档时恢复磁盘版本。源文件共享与回收见[文件版本约定](file-identity.md)。

0.20 起可单独查询[文档诊断和固定快照的引用范围](diagnostics.md)。索引进度只描述已经处理的文件，不能说明某次查询的候选是否全部通过了类型检查。

### TypeScript 大工程的临时编译结果

普通查询按文件和批次加载。只打开、输入、补全、轮询状态或查文档符号不会触发整个工程的构建。仅在实时工作区有配置文件、已建立交互式脚本缓存，而且同一配置下有大量候选调用方或短时间内多次高成本定义查询时，服务才尝试复用更大的 TypeScript 编译结果。持续的定义请求在构建期间仍走普通路径。依赖该结果的引用请求可等待构建，但取消等待不会把未完成的结果交付给客户端。

- 每个进程只有一个大工程名额。编译数据归触发请求的会话所有。其他会话继续按批查询，不借用这份数据。固定快照、重命名和其他语言不会使用它。
- 候选量门槛是 512 个包含目标拼写的输入，或在 15 秒内多次高成本的定义查询累计读取至少 512 个输入。实际构建还要满足 5,120 个输入文件、64 MiB 源码、900 万个非内置库语法节点的上限和可用内存估算。配置不完整、读取失败或没有名额时退回普通路径。
- 单次读取或解析分配至多四个并行任务。进程按 2 GiB 软目标为 Go 分配预算，扣除估计的非 Go 占用，尊重更小的 `GOMEMLIMIT`。这是回收和准入策略，RSS 仍可能暂时超过目标。普通路径及其他组件也消耗内存。
- 复用前逐文件核对编辑缓冲区或磁盘字节。单个打开的源文件变动时尝试增量替换，编译器拒绝、配置改变、多个文件同时变化或磁盘版本不符时放弃旧结果。只读客户端短暂打开后原样关闭，可以继续复用。跨请求缓存只保存版本标记和位置，不持有这份编译器实例。
- 约 15 秒无相关使用后，在会话循环的下一个处理机会释放。断开会话或使输入失效也会撤销相应构建。对较大的工程在空闲时请求归还内存页。运行时和操作系统的实际归还时间可能更晚，常规索引及打开的文档可以继续驻留。

`oneLsp/status` 中可选的 `typescriptReferenceProject` 说明当前会话是否持有名额。`trigger` 是 `references` 或 `definitions`，`building` 在异步构建尚未完成时为真，`inputs`、`sourceBytes` 为输入规模，`hits` 为通过版本检查的使用次数，`updates` 为增量替换次数。`goSoftLimitBytes` 是准入时的 Go 内存软限制，`idleSeconds` 是空闲时限。该字段缺省时，请用工作区状态判断常规索引进度。

文档符号会列出当前脚本的局部声明，包括 `for…of`、`for…in` 的声明与解构，以及 TypeScript 构造函数的参数属性。分层结果区分声明范围和名称选区，扁平结果保留名称位置。局部变量不会因此进入跨文件的工作区搜索。

## 编辑器和只读客户端的状态协议

状态描述当前连接可以访问的输入。每次查询都应使用对应修订的[文件清单和版本](snapshots.md)。

```json
{
  "initializationOptions": {
    "indexMode": "onDemand",
    "status": true,
    "indexStatusVersion": 1
  }
}
```

非空策略只接受 `onDemand` 与 `preload`。客户端在 `capabilities.experimental` 检查 `oneLspIndexStatus: true`、`indexStatusVersion: 1` 和实际采用的 `indexMode`。注册 `oneLsp/indexProgress` 后发送 `initialized`。可以用 `oneLsp/status` 补读持久字段。旧 Core 只发 `status: true` 时，工作区仍发送原阶段和完整统计，新增的两个加载阶段映射为 `sources`。只读快照未协商成功时保留原导航行为，不发状态通知，状态请求返回 `-32601`。

通知与补读共用每个连接上的递增序号。只应用高于已知序号的状态，重连时丢弃旧连接的消息并重新计数。序号允许跳跃。能否读取未打开的快照文件由 `oneLspSnapshotFiles` 确认，固定 Git 清单还需要 `oneLspGitBlobs`。三项能力独立判断。示例通知如下。

```json
{
  "jsonrpc": "2.0",
  "method": "oneLsp/indexProgress",
  "params": {
    "seq": 12,
    "indexMode": "onDemand",
    "phase": "expanding",
    "done": 3,
    "total": 8,
    "loaded": 5,
    "discovered": 10,
    "failed": 0,
    "coverage": "partial"
  }
}
```

| 字段 | 含义 |
| --- | --- |
| `seq` | 本连接的状态序号，只用于比较先后 |
| `indexMode` | 本会话使用的策略。即使已经处理完全部文件，策略仍可为 `onDemand` |
| `phase` | 本轮发现文件 `discover`、预加载 `sources`、按需加载 `loading`、补齐索引 `expanding`、本轮结束 `ready`。工作区还有 `dependencies`、`jars` 和 `download` |
| `done / total` | 当前阶段进度。总数为 0 时不计算百分比。通知可合并 |
| `loaded / discovered` | 已处理源码数与当前输入源码总数。已处理数包含按 Go 构建条件跳过的文件，`files` 只统计实际建立索引的文件 |
| `coverage` | `partial` 表示发现尚未结束或有待加载文件，`complete` 表示输入已全部处理，`incomplete` 表示存在处理失败。失败计入 `failed` |
| `state / version` | 工作区当前编辑器版本的解析确认，独立于全局覆盖 |

状态描述连接内的索引。一次查询在 3/4 时返回空，之后另一请求补齐到 4/4，前一次查询的覆盖仍未知。客户端不能据此断言没有引用。即使输入已经全部处理，也可能只有一份 MR 文件。这些字段不能证明原仓库的每份源码都在输入中，也不保证每处语法都能解析。客户端负责标明输入范围。只读连接不借用编辑器的索引、未保存内容、JAR、SDK 或 SQLite。

[LSP 标准工作进度](https://microsoft.github.io/language-server-protocol/specifications/lsp/3.17/specification/#workDoneProgress) 适用于单次操作。客户端提供 `workDoneToken` 时，按需查询实际扫描或加载文件时发送 `$/progress` 的 `begin`、可选的 `report` 和 `end`。定义与引用继续返回标准位置，取消使用 `$/cancelRequest`。模式和持久覆盖通过以上扩展查询。

## 本地实测

Linux x64、Go 1.27.5、`GOMAXPROCS=4`。在本次 0.16 工作树的独立副本中，监视 99 份 Go、6 份 KT、6 份 KTS 和 2 份 Java 源码。使用 Linux inotify `IN_ACCESS` 按不同文件计数，客户端事先把样例文本读入内存。每个条件启动一个独立进程，读取首次 `oneLsp/status` 后记录墙钟时间和 `/proc` 的 VmRSS。冷启动使用空 SQLite 目录，重启使用同模式前一轮留下的缓存。单次样例受系统负载影响。

| 会话 | 初始化读取源码 | 初始化时间 | 初始化 RSS |
| --- | ---: | ---: | ---: |
| Go 工作区，预加载 | 99 | 57 ms | 19.1 MiB |
| Go 工作区，按需加载 | 0 | 46 ms | 13.4 MiB |
| 混合工作区，预加载 | 113 | 91 ms | 21.6 MiB |
| 混合工作区，按需加载 | 0 | 31 ms | 13.3 MiB |
| 混合工作区重启，预加载 | 113 | 41 ms | 16.7 MiB |
| 混合工作区重启，按需加载 | 0 | 25 ms | 13.2 MiB |
| 只读快照，预加载 | 113 | 72 ms | 20.3 MiB |
| 只读快照，按需加载 | 0 | 23 ms | 11.8 MiB |

混合工作区按需模式下，打开 `internal/server/server.go` 后处理了 1 份源码，额外从磁盘读取 0 份，耗时约 17 ms，RSS 13.9 MiB。首次查 `fileURI` 涉及较大的 Go 导入链，读了另外 61 份源码，耗时约 1.07 秒，RSS 76.8 MiB。再次启动同一路径命中 SQLite 59 次。类型检查仍占用内存。两次跳转均正确到达 `workspace.go` 和 `internal/protocol/types.go`，未读取无关的 `examples/rpc/checkout/client.go`。混合工作区和只读快照也通过了 Kotlin → Java → Kotlin 连续跳转。

[协议回归](../integration/test/demand.test.js) 在 250 个无关包存在时验证按包读取、未打开的调用方、编辑覆盖、移动定义、重扫、导入和工作进度。以下命令使用已准备好的本地样本复验 3 个 Go 项目和 6 个 JVM 项目。本轮 27 项 Go 与 70 项 JVM 源码检查通过，含三个 Spring 项目。

```sh
export ONE_LSP_TEST_INDEX_MODE=onDemand
node integration/test/go-projects.js
node integration/test/projects.js /path/to/local/checkouts
```
