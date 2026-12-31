# 可选语言导航与回归测试

Core 和服务端 0.24 支持 13 种语言，全部可在 One Code 独立安装，KTS 归入 Kotlin。所有启用的语言共用一个 One LSP 服务。

## 在 VS Code 中启用

在 [One Code](https://github.com/polymorphicat/one-code/tree/dev) 运行 `./install.sh --with-server` 安装 Client 和 Server。已有服务时运行 `./install.sh --client-only`。13 种语言默认启用，可通过用户设置 `one-lsp.bundledLanguages` 调整。修改后在受信任工作区重载窗口。

以下是模块化客户端的兼容选项。已有服务时可运行 `./install.sh --all` 安装独立语言包，或指定语言，如 `./install.sh kotlin java scala`。

没有安装相应的可选语言包时，仍可在 One LSP 仓库运行 `./install.sh --vscode`。在 VS Code 的用户设置 JSON 中保留需要的语言，执行 **Developer: Reload Window**，在受信任的工作区打开相应文件。

```json
{
  "one-lsp.typescriptNavigation": true,
  "one-lsp.navigationLanguages": [
    "javascript", "python", "c", "cpp", "rust", "csharp", "php", "shellscript", "scala"
  ],
  "one-lsp.indexMode": "onDemand"
}
```

两个导航选项默认关闭，项目内的设置不能代替用户授权。Core 沿用 VS Code 的语言模式。按 F12 转到定义，Shift+F12 查引用，使用文档符号或工作区符号查找声明。点击 One LSP 状态栏查看服务版本、当前文件解析状态、已加载文件数、分语言索引估算和进程 RSS。其他扩展也可能返回结果，单独验收时可临时停用相应的导航提供者并保留语法支持。

普通 LSP 客户端可在 `initialize` 的 `initializationOptions.languages` 数组里直接传下表的 ID 和 `go`、`java`、`kotlin`。省略数组时使用原有的 Go、Java、Kotlin 范围。空数组关闭所有语言。只读快照由服务端按文件扩展名识别，调用方需提供对应修订的源文件。界面和文件导入范围由宿主决定。

## 编辑器操作

普通工作区的 13 种语言均支持 `textDocument/documentHighlight`、`textDocument/foldingRange` 和 `textDocument/selectionRange`。当前文件高亮沿用各语言的符号绑定，范围仅限所在文档。折叠和选区使用当前缓冲区，按请求建立并释放语法树，位置按 UTF-16 计算。每次至多 512 个选区起点、每个选区 96 层父节点，折叠至多 5000 段。

13 种语言都能返回 `textDocument/formatting` 文本编辑。Go 使用标准库格式化器，其余语言只整理部分参数和调用中的空白。语法恢复时可返回空编辑。服务通过 `textDocument/semanticTokens/full` 标记可识别的声明，按 UTF-16 计算位置。内置 Rust 提供部分内联类型提示。C 支持 `textDocument/declaration` 区分原型和实现。

前缀补全和高级导航的实测范围见[逐语言对照](language-features.md)。Go 可以为无歧义的同模块包加入导入。TypeScript 使用内置编译器按需解析部分收窄后的成员。JavaScript 可以单独修改显式的局部别名。

Go 和内置 Rust 根据语义分析提供参数提示。JVM 和其他有参数列表的源码语言可以对唯一解析的本地函数声明给出参数提示，按语法树中直接分隔的参数定位光标。悬停可显示可定位的函数声明。没有唯一声明、只提供二进制或调用形式无法识别时，结果可能为空。Go、JVM 源码和内置 Rust 支持类型定义跳转。类型解析不完整时可能返回空结果。语言能力按请求和语言区分，初始化响应是服务级能力集。快照仍使用只读协议。

## 支持范围

| ID | 文件 | 可解析的常见情况 |
| --- | --- | --- |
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

Scala 使用 JVM 索引。普通工作区要同时启用相关语言。构建文件导航、真实编译检查和内存测试见[多语言构建项目](build-navigation.md)。

Rust 区分同名函数和宏，例如 `same()` 与 `same!()`。支持常见的 `macro_rules!`、`#[macro_use]`、显式导入、Cargo 本地 path 依赖中的过程宏声明及其属性、派生用法。单个标识符生成声明的简单规则可以定位到调用参数。直接解析固定字符串生成 impl 的简单派生宏，可定位到生成方法的源码。内置 Rust 模式还可[展开一部分过程宏](diagnostics.md#cargo-依赖和过程宏)，服务端不执行构建脚本或加载第三方宏动态库。

Rust 的本地 Cargo 工程还可以按需加载[静态链接的 rust-analyzer 库](diagnostics.md#rust-语义分析)。

除 Scala 和 Rust 外，其余八种可选语言使用 Tree-sitter 提取声明、作用域和静态依赖。解析结束即关闭原生语法树，只保留导航记录和[语法警告等诊断](diagnostics.md)。TypeScript 和 JavaScript 可通过[内置编译器](diagnostics.md#typescript-和-javascript)检查当前文档和导入依赖。导航索引不提供完整的重载匹配或依赖包安装。动态路径、运行时注入、宏展开和复杂成员推导可能没有结果。C/C++ 的 F12 可以落在头文件声明上。头文件查找覆盖当前目录、工作区根和根下的 `include`，不读取系统头或编译数据库。`.h` 在启用 C 或 C++ 时均可使用，统计统一计入 C。Shell 不执行脚本或展开环境变量。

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
| bats-core | 同脚本内的 bats_load_safe，固定 source 路径另有跨文件测试 |

### 真实 VS Code 扩展宿主

测试脚本创建临时用户目录和扩展目录，分别用默认关闭与显式开启的设置运行。它会构建本仓服务端，禁用内置 TypeScript 和 PHP 功能提供者，验证 10 处跳转、引用和索引统计。需要本机已安装 VS Code。没有桌面的 Linux 可在命令前加 `xvfb-run -a`。

```sh
./scripts/test-vscode-navigation.sh
# macOS 可直接指定应用内的可执行文件
ONE_LSP_VSCODE="/Applications/Visual Studio Code.app/Contents/MacOS/Electron" ./scripts/test-vscode-navigation.sh
```
