# 语言导航与回归测试

One LSP 0.29.0 默认启用 27 种语言，KTS 归入 Kotlin。所有语言共用一个服务进程。[新增语言的能力与限制](language-preview.md) · [实测覆盖和原始数据](../bench/results/0.29.0/coverage/REPORT.md)

## 在 VS Code 中启用

在 [One Code](https://github.com/polymorphicat/one-code/tree/dev) 运行 `./install.sh` 即可安装一个跨平台轻量扩展。首次使用时优先复用本机服务端，缺少时默认询问是否下载。也可以运行 `./install.sh kotlin java scala`，将这三种语言作为初始选择。修改 VS Code 用户设置 `one-lsp.bundledLanguages` 可调整选择，重载窗口后生效。升级到 One Code 和 One LSP 0.29.0 后，若曾限定语言范围，可重置该设置恢复全部 27 种语言。

```json
{
  "one-lsp.bundledLanguages": ["go", "java", "kotlin", "typescript", "javascript"],
  "one-lsp.indexMode": "onDemand"
}
```

按 F12 转到定义，Shift+F12 查引用，使用文档符号或工作区符号查找声明。点击 One Code 状态栏项查看服务版本、当前文件解析状态、已加载文件数、分语言索引估算和进程 RSS。其他扩展也可能返回结果，单独验收时可临时停用相应的导航提供者并保留语法支持。

普通 LSP 客户端可在 `initialize` 的 `initializationOptions.languages` 数组里直接传[下表](#支持范围)的语言 ID。省略数组时启用全部 27 种语言。空数组关闭所有语言。只读快照由服务端按文件扩展名识别，调用方需提供对应修订的源文件。界面和文件导入范围由宿主决定。

## 编辑器操作

普通工作区提供 `textDocument/documentHighlight`、`textDocument/foldingRange` 和 `textDocument/selectionRange`。当前文件高亮沿用各语言的符号绑定，范围仅限所在文档。折叠和选区使用当前缓冲区，按请求建立并释放语法树，位置按 UTF-16 计算。每次至多 512 个选区起点、每个选区 96 层父节点，折叠至多 5000 段。

27 种语言均有 `textDocument/formatting` 测试。Go 使用标准库格式化器，其余语言只整理部分参数和调用中的空白。语法恢复时可返回空编辑。服务通过 `textDocument/semanticTokens/full` 标记可识别的声明，按 UTF-16 计算位置。内置 Rust 提供部分内联类型提示。C 和 C++ 的 `textDocument/declaration` 可定位头文件中的原型，定义可定位到函数体。

前缀补全和高级导航的实测范围见[0.24 的 13 种语言对照](language-features.md)和[0.29.0 新增的十种语言](language-preview.md)。Go 可以为无歧义的同模块包加入导入。TypeScript 使用内置编译器按需解析部分收窄后的成员。TypeScript 和 JavaScript 可以单独修改显式的导入别名。

Go 和内置 Rust 根据语义分析提供参数提示。TypeScript 支持[重载选择与局部类型推断](features/typescript.md)，简单的显式函数声明可直接给出签名。JavaScript 使用同一编译器读取 JSDoc 签名。JVM 和部分其他语言可以对唯一解析的本地函数声明给出参数提示，按语法树中直接分隔的参数定位光标。新增的十种语言中，Ruby、R、Swift、Elixir 和 Julia 支持简单位置实参调用的参数提示。悬停可显示可定位的函数声明。没有唯一声明、只提供二进制或调用形式无法识别时，结果可能为空。各语言的类型定义跳转范围不同，类型解析不完整时可能返回空结果。语言能力按请求和语言区分，初始化响应是服务级能力集。快照仍使用只读协议。

## 一处代码应该跳到几处

先确定用的是哪个命令，再确定光标、文件版本、作用域和构建参数。

| 命令 | 唯一目标 | 多个目标 | 应当为空的例子 |
| --- | --- | --- | --- |
| 转到定义 | 局部变量、已选定的重载、接口调用中声明的方法 | 同一接口的合并声明、联合类型的不同成员 | 只在无关类型上有同名成员 |
| 转到声明 | C/C++ 头文件中的函数原型 | 合法合并的声明 | 没有可见声明 |
| 转到类型定义 | 参数的静态类型或收窄后的类 | 仍有多种可能的具名类型 | 没有可导航类型的值 |
| 转到实现 | 唯一有效的函数体 | 实现整个接口的各个候选 | 签名不匹配或没有实现 |
| 查找引用 | 只有一次使用 | 不同文件内的所有绑定使用点 | 排除声明后没有使用点 |

例如在 [Go 的接口调用](../bench/navigation/testdata/go/caller.go) 上，转到定义查的是接口方法，转到实现会列出具体方法。只要候选集合里少一处、多一处或有重复，测试均不通过。协议错误和未支持的命令也不能当作正确的空结果。见[可运行的用例和判定规则](../bench/navigation/README.md)、[0.29.0 实测报告](../bench/results/0.29.0/coverage/REPORT.md)和[0.28.0 逐条报告](../bench/results/0.28.0/NAVIGATION.md)。

## 支持范围

| ID | 文件 | 可解析的常见情况 |
| --- | --- | --- |
| `go` | go | 同包声明、[跨包引用](go-references.md)和接口实现 |
| `java` | java | 类、方法和 JVM 跨语言调用 |
| `kotlin` | kt、kts | 类、函数和 [Gradle Kotlin 脚本](build-navigation.md) |
| `typescript` | ts、tsx、mts、cts | 相对导入、别名、具名重导出、顶层声明 |
| `javascript` | js、jsx、mjs、cjs | ES 模块、相对路径的字面量 require、常见 CommonJS 导出 |
| `python` | py、pyi | import、from、别名、包的 __init__.py、相对模块和根目录下的 src 布局 |
| `c` | c、h | 本地头文件、函数声明和定义、宏名、局部变量 |
| `cpp` | cpp、cc、cxx、C、h、hpp、hh、hxx、H | 引号或尖括号引用的项目头文件、命名空间限定的函数、模板函数和模板基类、宏名 |
| `rust` | rs | 文件模块、mod.rs、crate / self / super、分组 use、别名、显式重导出和部分宏导航 |
| `csharp` | cs | namespace、using、类型、静态和实例方法、部分接口与扩展调用 |
| `php` | php | namespace、use、函数别名、静态调用、声明类型或 PHPDoc 确定的对象调用、字面量 include 和 require |
| `shellscript` | sh、bash | 函数、变量以及字面量 source 和点命令 |
| `scala` | scala、sbt | 类、特质、伴生对象、方法、分组与别名导入，和 Java、Kotlin 互查 |
| `groovy` | groovy、gvy、gy、gsh、Jenkinsfile、gradle | [导入、别名、属性、方法和 Gradle 任务](groovy.md) |
| `dart` | dart | [可解析的导入、接收者类型、成员和子类实现](features/dart.md) |
| `lua` | lua | 字面量 require、局部变量、模块导出和能确定接收者的表方法 |
| `zig` | zig | 相对路径 @import、文件声明、容器成员和直接绑定的函数 |

以下十种语言从 0.29.0 起默认启用。通用补全和格式化的覆盖范围随语言不同。语法诊断暂不覆盖完整类型检查。只有唯一绑定的部分导出声明支持重命名，存在重名、未解析的用法或文件内容不完整时会拒绝操作。[各语言的具体范围](language-preview.md)

| ID | 文件 | 已测的导航示例 |
| --- | --- | --- |
| `ruby` | rb | 类、常量、局部变量和字面量 `require_relative` |
| `swift` | swift | SwiftPM 常规目录的同一目标、导入模块中的可见声明、显式类型及 `self` |
| `r` | R、r | 赋值、形参、闭包、顺序重绑定和顶层字面量 `source()` |
| `sql` | sql | 表、别名、列、非递归 CTE 和限定模式名的唯一 DDL |
| `powershell` | ps1、psm1 | 不区分大小写的函数、变量、字面量点引用和部分 Pester 场景 |
| `perl` | pl、pm、`t/` 或 `xt/` 目录树内的 `.t` | 带前缀的词法变量、包内子程序、明确的模块导入 |
| `elixir` | ex、exs | 模块别名、按参数数量匹配的函数、管道和多子句 |
| `haskell` | hs | 签名和函数体、限定导入、显式导出列表和 `hiding` |
| `julia` | jl | 函数局部变量、模块、字面量 `include` 和相对导入 |
| `clojure` | clj、cljc | 局部绑定、`ns` 中的 `:as` 和 `:refer` |

Scala 使用 JVM 索引。普通工作区要同时启用相关语言。构建文件导航、真实编译检查和内存测试见[多语言构建项目](build-navigation.md)。

Rust 区分同名函数和宏，例如 `same()` 与 `same!()`。支持常见的 `macro_rules!`、`#[macro_use]`、显式导入、Cargo 本地 path 依赖中的过程宏声明及其属性、派生用法。单个标识符生成声明的简单规则可以定位到调用参数。直接解析固定字符串生成 impl 的简单派生宏，可定位到生成方法的源码。内置 Rust 模式还可[展开一部分过程宏](diagnostics.md#cargo-依赖和过程宏)，服务端不执行构建脚本或加载第三方宏动态库。

Rust 的本地 Cargo 工程还可以按需加载[静态链接的 rust-analyzer 库](diagnostics.md#rust-语义分析)。

Java、Kotlin、Scala 和 Groovy 使用 JVM 索引。除这四种语言和 Go 外，另外 22 种语言的基础导航使用 Tree-sitter 提取声明、作用域和静态依赖。这一层解析结束即关闭原生语法树，保留导航记录和[语法警告等诊断](diagnostics.md)。TypeScript 和 JavaScript 可通过[内置编译器](diagnostics.md#typescript-和-javascript)检查当前文档和导入依赖。导航索引不提供完整的重载匹配或依赖包安装。动态路径、运行时注入、宏展开和复杂成员推导可能没有结果。Shell 不执行脚本或展开环境变量。

C/C++ 的 F12 可以落在头文件声明上。若光标已在唯一的文件内自由函数定义上，即便未保存的头文件刚刚删去了它的声明，F12 也可返回这个定义本身。这个规则不适用于缺少类内声明的成员定义。普通工作区优先读取根目录的 `compile_commands.json`，缺少时再检查 `build/compile_commands.json`。快照只使用指定版本根目录中的配置。可通过 `initializationOptions.fallbackFlags` 提供备用参数。服务读取部分 `-I`、`-D`、`-U` 和语言标准参数，只在工作区清单内匹配头文件，不执行编译命令。多个编译单元的配置不一致时，共用头文件只采用一致的参数。模板和静态分析范围见 [C++ 导航](features/cpp.md) 和[配置测试](../internal/server/compilation_database_test.go)。

- 按需模式先发现文件。局部定义通常只读当前文件，文件导入沿静态依赖加载。C# 和 PHP 的命名空间可能分散在任意文件中，必要时加载同一工作区根下的同语言源码。
- 引用查询补齐同根、可能引用该符号的语言。JS 与 TS、C 与 C++ 分别可互相引用。工作区符号搜索会加载所有已启用语言。不同工作区根之间不推断依赖。
- 已保存的文件记录可以跨窗口共享。SQLite 保存文件内的范围、名称、相对导入和解析器诊断。加载后重新按当前会话解析路径。未保存的编辑保持会话私有。快照会话不访问工作区缓存。

## 复跑自动化测试

普通回归使用临时工作区和缓存，检查定义、引用、UTF-16 范围、别名、误跳、文件变更、缓存迁移和连接释放。Linux 和 macOS 还会让同一常驻进程反复处理正常退出和异常断线。

```sh
./scripts/test-languages.sh
ONE_LSP_TEST_MEMORY=1 ONE_LSP_TEST_RACE=1 ./scripts/test-languages.sh
ONE_LSP_TEST_MEMORY=1 go test -count=1 -v -run '^TestNavigationMemory$' ./internal/server
```

内存测试预热后对比两次 GC 后的 Go 堆，并检查每轮关闭后的文件引用计数。加长模式运行 128 轮双会话和 100 轮常驻进程连接。Go 堆净增超过 8 MiB 或进程常驻内存净增达到 64 MiB 时失败。这两个阈值用于发现明显回归。分配器、页缓存、原生语法库和运行环境都会影响 RSS，单次通过无法排除慢速泄漏。

### 真实项目

以下第一条命令从 GitHub 拉取固定提交到一个新目录，后续可复用同一目录。测试复制源文件到临时工作区，检查指定调用的目标 URI、起止位置和反向引用。不会执行样例工程的构建脚本。

```sh
./scripts/fetch-navigation-samples.sh ../one-lsp-samples
ONE_LSP_TEST_PROJECTS="$PWD/../one-lsp-samples" ./scripts/test-languages.sh
```

| 样例 | 跳转点 |
| --- | --- |
| Preact | render.js 中的 createVNode |
| Flask | app.py 中的 get_debug_flag |
| cJSON | test.c 调用 cJSON_Print，定位宏包装的头文件声明 |
| fmt | format-test.cc 经多层头文件定位 FMT_BEGIN_NAMESPACE |
| ripgrep | Haystack 类型和经过分组重导出的 flags::parse |
| Dapper | DbString 调用 SqlMapper.SanitizeParameterValue |
| Monolog | Logger 参数类型 HandlerInterface |
| bats-core | 同脚本内的 `bats_load_safe`，以及经直接和传递 `source` 定位 `bats_format_file_line_reference`、`bats_version_lt` |

### VS Code 客户端测试

VS Code 扩展和宿主测试由 [One Code](https://github.com/polymorphicat/one-code/tree/dev) 维护。在该仓库运行 `npm test` 测试客户端，运行 `./scripts/verify-package.sh` 直接验证打包后的扩展和服务端。两者均无需启动编辑器。
