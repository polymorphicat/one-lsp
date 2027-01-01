# 诊断、Go 编辑和快照引用范围

从 0.20 开始，普通工作区和只读快照支持 LSP 3.17 的单文档拉取诊断。VS Code 的“问题”面板可以按来源区分结果，TypeScript 和 JavaScript 为 `typescript-go`，Java 和 Kotlin 为 `one-lsp-jvm`，C 和 C++ 为 `one-lsp-cpp`。Go 提供语法、导入和类型检查。普通 Rust 工作区可使用内置 rust-analyzer。0.22 增加 TypeScript、JavaScript、Java 和 Kotlin 的类型诊断以及可选的 rustc 借用检查。索引完成度、引用范围和类型检查状态各自独立。

## 0.27 新增检查

| 语言 | 可以检查的内容 | 仍有的限制 |
| --- | --- | --- |
| TypeScript、JavaScript | 按同一工作区根内的 `tsconfig.*.json` 继承链和数组解析显式 `paths`，考虑 `baseUrl`。配置的未保存版本、删除和重建会影响诊断和补全。 | 自动入口仍是 `tsconfig.json` 和适用的 `jsconfig.json`。不会加载包提供的配置、其他根的配置或任意 JSON。 |
| Kotlin | 显式标量类型实参、一致的多参数推断、命名参数和返回值。改进了整数常量目标类型推断和安全调用后的可空性检查。 | 混合类型、复杂类型约束、可变参数和歧义重载仍可能没有结论。 |
| C | 已知原型中的单层内置类型指针与数值混传、部分指针类型不兼容、取址表达式。 | 跳过不明确的宏、别名、复杂表达式和多级指针。 |
| PHP | 严格调用点的命名与位置参数、可空和标量联合类型、可省略的默认参数。整数可传给浮点参数。 | 跳过弱类型、动态分派、解包和无法确定的签名。 |
| C# | 直接调用中的命名参数和默认值，向父命名空间查找成员。其他声明有语法错误时，仍可使用结构完整的普通方法声明。 | 不执行完整重载选择，不判断扩展调用、具名实参后又跟位置实参的调用或整数常量范围。 |
| Python | 解析声明所在模块的 `int \| None`、`typing.Optional` 和 `typing.Union` 等标量组合。检查函数和 dataclass 的字面量参数、带注解的直接字面量赋值和返回值。 | 遇到自定义类型、被遮蔽的内置类型或无法确定的分支时放弃该类型判断。没有通用的表达式推断。 |

直接通过标准输入输出对比固定项目源文件的未保存编辑。先按[真实项目准备步骤](../integration/benchmark/editing.md#准备)生成 `$work/src` 和 `$work/one-lsp`，再运行以下命令。去掉 `--native` 可只测试 One LSP。

```bash
python3 -B integration/benchmark/project_types.py --sources "$work/src" --one "$work/one-lsp" --native
```

每种语言使用独立临时目录，先冷启动，再重新启动并检查磁盘缓存命中。原生服务只在开发对照时单独启动。每次打开原文、引入错误、修复、再次引入错误、还原。逐个断言目标行的错误数为 0、1、0、1、0，另记录整份文件的错误数。不执行上游构建脚本，Dapper 使用隔离的 SDK 项目。缺少外部依赖可使原生服务在其他位置报告额外错误。测试只验证这些调用点。

| [固定工程](../integration/benchmark/edit_projects.json) | 修改的调用 | One LSP | 原生对照 |
| --- | --- | --- | --- |
| cJSON | `cJSON.c:720` 给 `parse_hex4` 传非零整数 | `native.argument` | clangd |
| Monolog | `UdpSocket.php:86` 给 `Utils::substr` 的 `length` 传字符串 | `php.argument` | Intelephense |
| Dapper | `SqliteTests.cs:258` 给 `GetCachedSQL` 的 `ignoreHitCountAbove` 传字符串 | `CS1503` | OmniSharp |
| Flask | `cli.py:980` 给 `show_server_banner` 的可空字符串参数传整数 | `reportArgumentType` | Pyright |

## 0.26 新增检查

| 语言 | 新增覆盖 | 仍会跳过的情况 |
| --- | --- | --- |
| TypeScript 和 JavaScript | 在类型错误之外收集编译器语法错误，包括非法数字和 Unicode 转义。按文档解释 `@ts-check` 与 `@ts-nocheck`。 | Tree-sitter 已经报告语法问题时保留 `syntaxOnly`，不重复报错。 |
| Java | 同一类型变量由多个一致的标量实参确定，支持部分嵌套调用、显式类型实参、跨文件继承的泛型返回值。 | 实参混合类型、目标类型推断、重载未消歧和隐式变长参数。 |
| C++ | 同一块内声明的内置类型指针或指针形参传给数值形参时报告 `native.argument`。 | 可见重载、宏冲突、成员调用、用户定义转换与作用域不明确的情况。 |

## 0.24 新增检查

以下均为按当前文档拉取的有限规则，无法替代编译器或完整静态检查器。返回 `incomplete` 或 `syntaxOnly` 时，空结果只能说明没有匹配到已支持的规则。

| 语言 | 实测内容与边界 |
| --- | --- |
| Kotlin | `UNSAFE_CALL` 检查部分明确的可空形参和局部空值，识别安全调用与常用判空保护。Gradle KTS 可导航，未启用同等类型检查。 |
| Scala | JVM 索引检查可确定的标量实参和部分解构后的类型，不执行隐式搜索。 |
| Python | 检查部分 dataclass 构造参数、未知字段和可空成员访问，识别简单判空后的类型缩窄。 |
| C# | `CS1503` 报告已解析方法签名与直接字面量之间的部分冲突。 |
| PHP | `php.argument` 检查严格模式下的部分直接位置参数。0.27 扩展到命名参数。 |
| Shell | `SC2086` 提醒部分直接参数展开缺少引号。内置规则参考 ShellCheck，复用语法扫描，不启动外部进程。 |

见[逐语言样例与修复后清除测试](language-features.md)。

## 查询当前文档

客户端检查初始化响应中的 `capabilities.diagnosticProvider`，然后发送 `textDocument/diagnostic`。首次省略 `previousResultId`，后续可带上同一文档上次返回的 `resultId`。请求示意如下。

```json
{
  "textDocument": { "uri": "file:///work/app/main.go" },
  "identifier": "one-lsp"
}
```

下例的第 8 版文档通过了当前构建配置下的检查。

```json
{
  "kind": "full",
  "version": 8,
  "items": [],
  "resultId": "10e9e414050941c4bfad48f1b03a0893",
  "oneLsp": { "state": "checked", "goVersion": "1.24" }
}
```

- `kind: full` 替换该文档的诊断。空数组清除旧结果。`kind: unchanged` 复用上次结果，省略 `items`。结果标识用于比较，不能推断源码版本。标准客户端可以忽略扩展字段 `version` 和 `oneLsp`。
- `version` 为本会话已打开文档的版本，未打开时为 `null`。位置使用从零开始的行号和 UTF-16 列。应用结果前应核对文档版本，关闭后重新查询使用磁盘或快照输入。
- 依赖的未保存更改也会让调用方失效。普通工作区客户端声明 `workspace.diagnostics.refreshSupport` 并拉取过支持类型检查的文档诊断后，服务端合并连续变更并请求 `workspace/diagnostic/refresh`。客户端应重新拉取可见文件，包括版本未变的调用方。当前没有全工作区诊断或旧式推送。
- 只读快照保持输入边界。固定 Git 清单的会话不会应用编辑、查找宿主 SDK 或读取本机模块缓存。因此缺失的标准库也可能产生导入错误。

| `oneLsp.state` | 如何理解结果 |
| --- | --- |
| `checked` | 已按当前输入完成 Go 包检查或 rust-analyzer 原生诊断。错误仍可能出现在 `items` 中。 |
| `incomplete` | 结果只覆盖一部分。检查 `reason`，例如缺少模块版本、工作区成员或依赖，含 cgo、语法恢复，或 Rust 仅做局部检查。 |
| `notChecked` | 文件不在当前构建中、不可读、未提供或不支持检查。 |
| `syntaxOnly` | 仅有 Tree-sitter 的语法检查。空数组不能证明类型正确。 |

Go 的 `go.syntax`、`go.import`、`go.type` 均为错误级别，每份文档最多 100 条。模块 `go` 指令参与语言版本检查，例如整数 range 要求 Go 1.22。未运行 `go vet`、代码生成器或外部语言服务。格式化字符串和参数不匹配等分析器问题仍需独立检查。

其他 12 种语言的 `syntax` 为警告级别，每份文档最多记录 50 条解析问题。语法恢复可能造成误报或遗漏。轻量 Rust 模式还会检查同文件中能唯一解析、显式声明基础参数类型的直接函数调用，明显不兼容的字面量报告 `rust.literalType`。这不覆盖借用检查、泛型推导和完整宏展开。POM、Groovy 等单独提取构建关系的文件不提供编译诊断。

## TypeScript 和 JavaScript

VS Code 通用扩展默认包含这两种语言。自建客户端在 `initializationOptions.languages` 传入所需的 `typescript`、`javascript`。两种语言互相导入时同时启用。使用[固定版本的 TypeScript Go 编译器](../internal/tsbridge)，构建需要 Go 1.26 以上。桥接模块只存在于本仓，使用上游内部接口，更新编译器时需一起验证。

- 来源 `typescript-go`。例如 `TS2345` 表示参数类型不匹配，`TS2322` 表示赋值不兼容。使用 TypeScript 标准声明、JSDoc、泛型、控制流和相对导入。向上找最近的 `tsconfig.json` 或适用于 JS 的 `jsconfig.json`。无配置时 TS 默认开启严格检查，JS 默认开启类型检查，支持 `@ts-check` 和 `@ts-nocheck`。
- 当同一工作区根内可见的 TypeScript 声明文件不超过 32 个时，TS 和 TSX 会自动加入配置同时选中的声明，例如定义全局类型和 JSX 标签的 `.d.ts` 文件。超出此预算或当前文件未被配置选中时，仍会沿显式导入和三斜线引用读取依赖。
- 每次诊断从当前文档和上述声明出发，按需读取同一根下的可见依赖和打开缓冲区。上限为 5 万个可见文件名、256 个实际读取文件、16 MiB 源码。诊断查询结束后释放编译器程序。同一活动编辑会话的补全、TypeScript 悬浮和参数提示可共用一份依赖语法树缓存，工作区依赖最多 64 个文件、1 MiB 源码和 128000 个节点。最近的四个补全结果共享 64 KiB 内容预算，复用前重新检查文档、配置及依赖版本。关闭 JS 或 TS 文档会清空该会话的补全和依赖缓存。不执行插件，不读全局 npm 或未提交的 node_modules。未解析包会标记 `typescriptMissingDependency`。未覆盖项目引用、任意配置继承和全部全局声明，结果为 `incomplete`。
- 大型 TypeScript 工程的成员跳转优先保留当前文件的直接依赖及下一层导入。重载调用按实参选择签名。查找 TypeScript 和 JavaScript 成员引用时，编译器先确定声明，再分批检查同一项目中可能的调用文件，包括其他目录下未打开的文件。每批最多读取 256 个文件、16 MiB 源码。只合并指向同一声明的结果。依赖超出单批上限或接收者类型无法确定时，引用可能不完整。无法检查所有调用方时拒绝重命名。
- 同一次引用查询可复用上一批的依赖语法树，最多保留 128 个工作区文件、3 MiB 源码和 320000 个节点。查询结束后释放这份临时缓存。会话另保留最近一次分批查询的引用位置和输入摘要，合计上限为 2 MiB，复用前重新核对源码和配置。
- 快照只通过修订自身的读取接口访问源文件和配置。固定 Git 清单中的文件必须通过对象 ID 校验，依赖版本变化时返回 `snapshotVersionUnavailable`。

## Java 和 Kotlin

来源 `one-lsp-jvm`。普通工作区使用当前源码和已解析的类路径，快照只使用提交的源码。对能证明冲突的基础类型报告 `jvm.argument`、`jvm.assignment`、`jvm.return`。对部分非布尔条件报告 `jvm.condition`，对当前文件中只有一个可确定签名的调用检查参数个数并报告 `jvm.arity`。会分析跨文件调用、Java 与 Kotlin 互调、局部变量、字面量和部分可空类型。多个重载中保留可接受当前参数的候选。

对源码中的 Kotlin 函数按参数名匹配实参，允许调换顺序和省略带默认值的参数。当前文件中唯一可确定的顶层函数可报告 `jvm.namedArguments`。Java 和 Kotlin 方法的类型参数同时出现在返回值和唯一一个形参上时，例如 `<T> T echo(T value)`，可以用该实参的类型检查返回值的使用。Java 和 Kotlin 还会检查上表所列的泛型调用。复杂的多参数约束、嵌套泛型、扩展接收者、复杂智能转换和动态 Gradle DSL 可能没有诊断。状态为 `incomplete`，原因是 `jvmScalarTypes`。语法恢复时只返回语法警告。

## C 和 C++

来源 `one-lsp-cpp`，状态为 `incomplete`，原因为 `nativeLiteralArguments`。对能唯一解析的函数调用，检查字符串字面量和 `nullptr` 传给数值形参的错误，以及上表的 C 和 C++ 指针实参，诊断码为 `native.argument`。支持当前文件、工作区头文件和单个显式模板类型参数，例如 `scale<int>("text")`。检查会使用未保存的头文件内容。不推断复杂模板、重载选择、用户定义转换或构建参数控制的预处理分支。实际项目的宏跳转测试见[构建导航](build-navigation.md)。

局部语法损坏时保留语法警告，跳过已损坏的调用和签名，继续检查独立、完整的调用。双引号包含先查当前目录。工作区内沿父目录读取 `CMakeLists.txt` 的 `include_directories`，单个目标还使用 `target_include_directories` 中的 PRIVATE 和 PUBLIC 路径。只使用可静态定位的工作区内目录。条件分支、复杂变量、生成器表达式、多目标隔离及编译参数仍需编译单元级支持。

## Rust 语义分析

构建脚本用 `cargo build --release --locked` 编译 [ra_ap_ide 0.0.374 的桥接库](../internal/rust/engine)，通过 cgo 静态链接。设置 `ONE_LSP_RUST=1` 强制要求本机 Rust 1.98+ 和 Cargo，`0` 保留轻量构建，默认 `auto` 在缺少工具链或交叉编译时保留轻量构建并提示。开始编译后若失败会明确报错。命令行和 VSIX 入口共用这一设置。运行时不会为语义请求启动 rust-analyzer、Cargo、rustc、rustup、build.rs 或过程宏服务。

- 冷启动时，定义和引用优先使用已有索引。无匹配的定义、诊断、悬停、类型定义、实现、参数提示和补全可触发分析。分析库就绪后优先使用已解析的定义和完整项目内引用。补全只返回当前文件单处替换，不自动插入导入。宏生成的符号和不完整依赖仍可能查不到。
- 工作区清单限制可读文件。通过 Cargo.toml 选择当前包的库和二进制入口、模块和工作区根下的本地 `path` 依赖。优先采用打开文件的未保存版本。项目最多 4096 份 Rust 源码、合计 32 MiB，单文件上限 8 MiB。使用 `RUST_SRC_PATH` 或 macOS / Linux 常见 rustup stable 工具链下的 `lib/rustlib/src/rust/library` 读取 core、alloc、std，标准库上限 5000 份源码、合计 48 MiB。这些是输入上限，内存还包含类型图等数据。
- `oneLsp.engine` 为 `rust-analyzer` 时，诊断来源为 `one-lsp/rust-analyzer`。可识别跨模块参数与返回值类型、部分泛型和 trait 约束、字段、方法、名称和语法问题。每份文档至多 100 条。修复后重新拉取会清除旧诊断。带 `previousResultId` 时也会先检查依赖更改。
- 首个已知限制显示在 `oneLsp.reason` 或状态的 `rustAnalysis.limitation`。例如缺少标准库为 `rustStdlibUnavailable`，未连接到模块树为 `detachedRustFile`，无法加载依赖为 `rustDependenciesUnavailable`。Rust 的 `checked` 仅说明当前图完成了 IDE 原生诊断。额外的编译器分析请看 `borrowCheck`。
- 每个普通会话最多保留一个 Rust 项目图。切换到图外项目、清单变更、文件监视事件、重扫及断开会话都会释放相应数据库。当前图内的连续编辑只提交变化文件。固定版本快照沿用轻量解析，完全不读宿主 SDK。
- `oneLsp/status.rustAnalysis` 表示会话当前使用的数据库，`files` 和 `sourceBytes` 只计项目源码。顶层 `rustHeapBytes` 是进程内所有 Rust 会话和共享数据结构的实时分配量，包括等待释放的数据库和上游库仍保留的内存。它与进程 RSS、按语言估算的文件索引各自统计，不能相加。

### Cargo 依赖和过程宏

支持工作区继承的 `edition` 和 `version`、`workspace.dependencies`、别名、路径依赖、默认及显式 feature 和常见可选依赖。对 crates.io 依赖，先从当前包的 `Cargo.lock` 边确定版本，再检查本机 Cargo 缓存的压缩包 SHA-256 和解包后源码。只索引内容一致的库。找不到唯一版本、缓存不全或校验失败时不猜版本。不会联网安装依赖。没有完整模拟 Cargo 对 Git 源、私有源、补丁、目标平台、构建脚本和所有测试目标的处理。

若本地 `rust-src` 附带 `vendor` 目录和锁文件，还会读取标准库直接启用的 `rustc-dep-of-std` 依赖。例如 `HashMap` 的底层类型可帮助推断查找时借用的键。包版本、校验值或源码不符时跳过该包。此类依赖与标准库共用输入上限，仅对声明它们的标准库 crate 可见。

对显式工作区成员，参考 `members`、`exclude`、`default-members`，合并所选成员经本地依赖链请求的 feature。平台依赖使用 `cargo-platform` 及构建服务时记录的本机目标和 cfg。IDE 使用同一组目标条件。交叉编译、隐式成员、构建依赖和不同 resolver 的隔离规则仍可能和实际构建不同。

需要查找整个工作区的可选功能、测试和示例时，可以在 LSP 初始化时传入以下选项。三个开关默认关闭，额外 cfg 默认为空。配置彼此独立，作用域限于本次普通工作区会话。只有内嵌 Rust 语义引擎使用这些选项。

```json
{
  "initializationOptions": {
    "cargo": {"allFeatures": true, "allTargets": true, "cfgs": ["debug_assertions"]},
    "cfg": {"setTest": true}
  }
}
```

- `cargo.allFeatures` 为当前包和显式工作区成员选择所有命名功能及隐式可选依赖。第三方依赖继续按依赖边指定的功能解析。
- `cargo.allTargets` 同时加载工作区中的二进制、集成测试、示例和基准入口，遵循目标的 `required-features`。引用搜索会覆盖这些目标，内存和首次语义查询的开销也会增加。
- `cfg.setTest` 让工作区库内的 `#[cfg(test)]` 代码参与语义分析。生产配置和测试配置可能选中不同实现。此开关不会执行测试。
- `cargo.cfgs` 为工作区 crate 添加标记或键值对，例如 `["preview", "backend=\"local\""]`。前缀 `!` 移除完全匹配的标记，例如 `"!preview"`。最多 64 项，每项最多 128 字节。只接受标识符和由字母、数字、下划线、点、加减号构成的带引号值。不允许冲突、平台覆盖、`feature`、`test` 或 `proc_macro`。本选项影响源码的条件编译，不会改变依赖的平台选择。
- 若需要对齐启用了 Miri 条件的 rust-analyzer 视图，可以显式传入 `["debug_assertions", "miri", "rust_analyzer"]`。普通会话默认不启用 `miri`。该标记仅影响 `#[cfg(miri)]` 等条件的选择，不会启动 Miri。

当方法缺失或依赖不完整时，`value.item()` 不会跳到同名字段，也不会计入字段引用。`value.item` 和 `(value.item)()` 仍可定位字段。

当泛型 trait 的实现选择依赖调用结果的类型，且无法推断该类型时，导航会保留已确定的 trait 方法声明。若赋值所需的结构体字段或显式类型已不存在，会返回空结果。查找具体实现的引用会跳过未确定的调用。部分嵌套泛型约束仍可能导致漏报。

关闭单个文件会用磁盘内容替换未保存的版本。同一项目还有其他 Rust 文件打开时可以复用语义图。对每次查询都开关文件的客户端，关闭最后一个与磁盘内容一致的文件后，数据库会暂停使用，最多保留 750 毫秒。在此期间再打开同一项目的文件，会先重新核对工作区源码、清单和锁文件的内容。发现变动、读取失败或等待超时就释放原图。关闭未保存的最后一个文件会立即释放原图。

工作区源码优先占用输入预算，随后加载已验证的普通依赖和开发依赖。为未保存的编辑预留 1 MiB，无法完整装入的第三方包会跳过，诊断覆盖标记为不完整。不会为这些选项执行 Cargo 或下载依赖。

可以静态读取一种简单的构建脚本。整个文件只有 `fn main()`，函数中仅含常量 `println!` 输出已识别的 Cargo 指令。自定义 `rustc-cfg` 作用于 IDE 和可选的借用检查器，`rustc-env` 仅传给当前 crate 的 IDE 分析。脚本有条件分支、动态表达式或未知输出时，放弃整个脚本的推断并标记部分覆盖。不会执行项目脚本、写入进程环境或查找任意 `OUT_DIR`。修改已打开的脚本会让项目图失效。

打开 `src/bin` 二进制入口、`tests` 集成测试、`examples` 示例或 `benches` 基准入口时，按目标选择依赖。支持常规的 `name.rs`、`name/main.rs` 和清单中指定的目标路径。开发依赖只对相应的测试、示例和基准入口可见。测试和基准启用 `cfg(test)`。从辅助模块单独反推所属目标、库内单元测试和自定义测试框架仍可能不完整。

`oneLsp/expandMacro` 使用与定义跳转相同的 `textDocument` 和 `position` 参数，成功返回 `name` 和 `expansion`，无可用展开时可能返回 `null`。在 rust-analyzer 的宏展开接口内解释受限的过程宏源码，包括直接返回输入、固定字符串转 TokenStream、部分 `parse_macro_input!` 与 `quote!` 标识符插值。支持函数式宏、属性宏和派生宏。遇到未知语句跳过整个实现，不能运行任意 Rust 逻辑。使用过程宏的图仍标记为部分覆盖。宏入口源码变动会重建图。

### 借用检查

本机可选编译方式如下。工具链需要保留在构建时的路径，升级或移除后需要重建服务。依赖 rustc_private 接口，版本检查固定为 Rust 1.100.1。构建脚本仅为桥接模块启用该接口。普通构建不链接编译器动态库。

```sh
rustup toolchain install 1.100.1 --profile minimal --component rust-src --component rustc-dev
RUSTUP_TOOLCHAIN=1.100.1 ONE_LSP_RUSTC=1 ./install.sh
```

- 仅普通工作区启用。通过 `rustc_driver` 运行编译器自己的分析，复用本次请求的虚拟源码和未保存修改。依赖只写临时元数据，目录在请求返回前清理。目标 crate 在分析后停止，不链接、运行程序或另起进程。最多处理 32 个项目 crate，同一时间串行处理一次编译器分析。
- 诊断返回 `oneLsp.borrowCheck`。会话状态 `oneLsp/status` 的 `rustAnalysis.borrowCheck` 显示最近一次结果，等待首次检查时为 `pending`。返回 `rustc` 表示执行了编译器分析，`incomplete` 表示有阻止完整分析的错误，`unavailable` 或 `unsupportedInput` 表示未取得有效分析。来源 `one-lsp/rustc` 补充移动、生命周期和借用错误。Cargo 图不完整、代码生成、无法编译的依赖、依赖原生过程宏或编译期环境变量时可能漏报。为避免把宿主进程的环境变量代入源码，含 `env` 或 `option_env` 标识符的输入会停用该次编译器分析，普通同名标识符也会受影响。发布前仍需在可信环境独立构建。
- 用 `ONE_LSP_RUSTC=1 ONE_LSP_TEST_MEMORY=1 ONE_LSP_TEST_CARGO_CACHE=1 ./scripts/test-languages.sh` 运行扩展测试。缓存用例需要构建 rust-analyzer 时使用的 itoa 1.0.19 源码及压缩包。所有测试直接使用库或 LSP 协议。

## Go 构建条件

在 VS Code 设置中配置当前窗口。普通 LSP 客户端把同一个对象放入 `initializationOptions.goBuild`。

```json
{
  "one-lsp.goBuild": {
    "tags": ["pro"],
    "mod": "mod",
    "goWork": "off"
  }
}
```

| 字段 | 含义 |
| --- | --- |
| `tags` | 额外的构建标签。平台和工具链条件沿用宿主 Go 构建环境。 |
| `mod` | `auto` 优先使用已索引的 vendor 提供方。`vendor` 限定外部包来自 vendor。`mod` 和 `readonly` 跳过 vendor。所有模式均离线且不改写模块文件。 |
| `goWork` | `auto` 自动选择包含本模块的工作区，`off` 关闭，绝对路径选择输入范围内已索引的 go.work。 |

普通会话可发送 `oneLsp/setGoBuild`，参数 `{"goBuild":{"tags":["pro"]}}` 替换整组设置，`{"goBuild":{}}` 还原默认值。配置变化会重新筛选已加载文件、清除过时的类型结果并保留未保存内容。不同窗口独立生效。固定快照不开放这项请求。

服务端不解释任意 `GOFLAGS`，也不自动照搬 shell 的 `GOWORK`。使用 SDK、本机模块缓存、已索引的 go.mod 和 go.work 离线解析。主模块中不存在的子包可以落到本地 replace，发现互相冲突的本地提供方时不猜测。工作区按活跃成员直接声明的要求统一选版。缺少成员时不按残余要求猜测外部版本。完整传递依赖选择和构建生成结果仍可能与 Go 工具链有差异。

## Go 接口、影响和预览

1. 在接口或具体类型、方法上使用 `textDocument/implementation` 双向查询。检查值和指针的方法集及嵌入提升，排除空接口。`textDocument/references` 保留直接引用语义。
2. 工作区请求 `oneLsp/impact`，参数与定义查询相同。`direct` 是直接引用，`associatedDeclarations` 是关联的声明，`associatedCalls` 是关联调用。经接口分派的调用只表示可能关联。`scope` 为 `workspace`，`incomplete` 表示已知缺口。即使值为 false，仍需考虑未提供的文件、其他构建条件和仓库外消费者。
3. `textDocument/prepareRename` 选择名称，`textDocument/rename` 生成可预览的 WorkspaceEdit。若单独改具体方法会破坏接口契约，从接口方法发起可同时改声明、实现与调用。服务端用临时索引复查工作区内的 Go 文件和引用绑定。冲突、输入变化、多个接口契约重叠、构建资料不足或已有错误都可能使重命名被拒绝。大型工作区检查成本较高。
4. 在 `fmt.Prin` 等位置请求补全。未导入且 SDK 候选唯一时，补全项附带 `additionalTextEdits`。已导入、存在别名、局部遮蔽或多个候选时避免重复或猜测导入。请求 `textDocument/codeAction` 时指定 `context.only: ["source.organizeImports"]` 整理导入。保留显式别名、匿名导入、附属注释和 cgo 前导注释，只修改导入区域。

编辑操作仅对普通 Go 工作区生效。服务端不会写盘。声明支持 `workspace.workspaceEdit.documentChanges` 时打开的文档带版本，关闭的文档带 `null`。旧客户端收到 `changes`。客户端应用编辑前应核对版本，版本缺失时应复核文件内容。预览后源码已变就重新请求。

## 固定快照的引用范围

为 [只读快照](snapshots.md) 设置 `initializationOptions.snapshotRootUri` 和 `gitBlobs`，同时传入 `referenceCoverageVersion: 1`，可选 `snapshotRevision` 作为修订标签。确认服务端返回 `capabilities.experimental.referenceCoverageVersion: 1` 后，可以用标准引用查询的参数调用 `oneLsp/referencesWithCoverage`。普通 `textDocument/references` 仍只返回位置。

响应包含 `locations` 和随本次请求返回的 `coverage`。调用方应把二者一起保存。后续的索引状态不能替代这次查询的记录。

| 字段 | 解释 |
| --- | --- |
| `requestId`、`manifestId`、`revision` | JSON-RPC 请求 ID、按键排序的相对路径与 Git blob 映射的 JSON 摘要、调用方提供的修订标签。摘要前缀为 `sha256:`。 |
| `scope`、`repository` | 分别为 `suppliedManifest` 与 `unknown`。清单的完整性由宿主判断。 |
| `manifestEntries`、`family`、`files` | 清单条目总数、查询语言组、该组相关源码文件数。go.mod 等元数据也可计入清单条目。 |
| `parsed`、`partial`、`excluded`、`failed`、`pending` | 相关源码中已解析、部分解析、按构建条件排除、失败及待加载的文件数。 |
| `symbolResolved`、`typeCheck`、`reason` | 能否解析查询目标、目标文件 Go 检查状态或 `notRun`、已知限制。 |
| `candidateChecks` | 对已解析到符号的 Go 查询，名称和反向导入筛选后的文件数为 `candidates`。其中 `checked`、`incomplete`、`unavailable` 分别统计完成检查、检查不完整、无法取得绑定的文件。`withErrors` 单独统计有错误的文件。其他查询返回 `null`。 |

只提供库文件、符号已解析且检查完整时，可以显示“所给范围内 0 处”。若未解析、检查不全或版本不匹配，应提示限制。固定清单中的 Git blob 与实际内容不符时请求以 `snapshotVersionUnavailable` 失败。服务端不会为扩大覆盖范围去搜索清单外的文件。

## 本机验证

在仓库根执行 `./scripts/test-languages.sh`。测试直接使用 JSON-RPC，无需启动编辑器。语义样例见 [semantic.test.js](../integration/test/semantic.test.js)，固定清单回归见 [coverage_test.go](../internal/server/coverage_test.go)，大型工程与回收测试见[构建导航](build-navigation.md)。
