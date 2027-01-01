# C · 头文件原型、同名字段与宏

## 声明、定义、实现、类型与引用

假设头文件声明了 `typedef struct Row { int length; } Row;` 和 `int width(Row);`。调用者和实现文件都在使用或定义 `width` 前包含该头文件。

| 查询位置 | 请求 | 目标 |
|---|---|---|
| `width(value)` 的函数名 | `definition` | 唯一可验证的函数体，无法确认时保留可见原型 |
| 调用处或函数体的函数名 | `declaration` | 头文件原型 |
| 原型或调用处的函数名 | `implementation` | 匹配的函数体，没有唯一匹配时为空 |
| 参数 `Row value` 的使用处 | `typeDefinition` | `typedef` 的别名 `Row` |
| 参数 `struct Row *ptr` 的使用处 | `typeDefinition` | `struct` 后的标签 `Row` |
| 原型、函数体或调用处 | `references` | 绑定到这组声明的使用位置，按请求决定是否包含声明 |

跨文件配对要求同一根目录、确定的包含路径、外部链接和一致的返回及参数类型。后置包含、另一份同名头文件、`static` 函数和不匹配的签名不能提供函数体。复杂函数指针、可变参数和旧式声明不参与跨文件配对。类型查询按声明位置解析显式类型，基本类型没有源码目标。

### 导航验证记录

Linux x86_64、Go 1.27.5、Node.js 24.22.3。新增 [C stdio 用例](../../integration/test/c-navigation.test.js) 的四个组合均通过，覆盖 `onDemand` 与 `preload` 的工作区和只读快照。工作区验证五种请求，快照验证其支持的声明和定义。用例切换编译数据库、取消宏配置、临时改错调用名，再关闭文件或恢复原文，逐一核对目标位置。[Go 回归测试](../../internal/lexical/native_navigation_test.go) 另覆盖跨根隔离、重复函数体、类型遮蔽和取消请求。

## 选择 C 和 C++ 的头文件与条件分支

启用 `c` 或 `cpp` 后，One LSP 优先读取工作区根目录的 `compile_commands.json`，其次是 `build/compile_commands.json`。CMake 的 Ninja 和 Makefile 生成器可通过 `cmake -S . -B build -DCMAKE_EXPORT_COMPILE_COMMANDS=ON` 导出。仅在你信任工程时自行运行 CMake。One LSP 不执行这些命令。

下面的两个源文件分别使用不同的头文件目录。`file` 和 `-I` 相对于各自的 `directory`，相对的 `directory` 以数据库所在目录为基准。

```json
[
  {"directory": ".", "file": "src/a.c", "arguments": ["cc", "-Iinclude", "-DFEATURE", "-c", "src/a.c"]},
  {"directory": ".", "file": "src/b.cpp", "command": "c++ -I'other headers' -UFEATURE -c src/b.cpp"}
]
```

`arguments` 优先于 `command`。文件改动通知、未保存的配置编辑和关闭文件都会更新当前会话。修改头文件搜索路径会重建相关的包含关系，宏配置改变时才需要重新解析受影响的源文件。只读快照仅读取版本清单内的根配置。不会根据编译参数读取工作区外文件。

对编译数据库中没有记录的源文件，可以在 LSP 的 `initialize` 请求中为当前会话传入 `initializationOptions.fallbackFlags`。例如，项目从 `generated` 和 `include` 中查找头文件，启用了快速路径，明确关闭旧实现。

```json
{
  "initializationOptions": {
    "languages": ["c", "cpp"],
    "indexMode": "onDemand",
    "fallbackFlags": ["-Igenerated", "-Iinclude", "-DUSE_FAST=1", "-ULEGACY"]
  }
}
```

- 双引号引用先匹配当前文件所在目录。尖括号引用直接按 `-I` 的顺序查找。默认参数里的相对路径以当前工作区根目录为基准，目标必须在工作区文件清单内。显式给出 `-I` 后，查找不再回退到其他推测目录。更靠前的目录如果在工作区外，后续同名候选也会被拒绝。
- `-D` 和 `-U` 按参数顺序生效。`-DUSE_FAST=0` 仍然满足 `#ifdef USE_FAST`，但不满足 `#if USE_FAST`。支持非负整数的 `==`、`!=`、`<`、`<=`、`>`、`>=` 比较、`defined`、`!`、`&&`、`||` 和括号。文件内的 `#define`、`#undef` 可以覆盖初始值。
- `-std=c++17` 和 `-std=gnu++17` 都使 `__cplusplus >= 201703L` 成立。C 模式根据标准设置 `__STDC_VERSION__`。`-D` 或 `-U` 可覆盖标准宏。未指定标准时不推测编译器默认值。C++23 等在不同编译器版本间取值不一致的模式仅确认宏已定义。复杂宏替换、符号转换和整数运算仍会保留未决分支。
- 整数宏可以经简单别名引用标准宏。单参数的功能检测宏支持转发标识符和固定前缀拼接。例如，`-DHAS(x)=FEATURE_##x` 和 `-DFEATURE_fast=1` 可选中 `#if HAS(fast)`。若只给出 `FEATURE_other`，则 `HAS(fast)` 仍未决。不会根据编译器名字、服务器所在平台或已安装的程序猜测这些值。写入 `command` 字段时须将含括号或 `#` 的参数放入引号内，也可直接使用 `arguments` 数组。
- 两个会话对同一个头文件使用不同宏时，内存和磁盘缓存分别存储解析结果。查询、补全和诊断使用当前会话的未保存内容。关闭未保存的头文件会恢复磁盘版本。
- C 通过声明所在位置和可见的包含关系查找名字。`struct Item` 与普通名字 `Item` 分开处理。两个互不可见的 `static inline` 帮助函数允许分别改名。出现共同包含两份声明的文件时，改名会被拒绝。

### 边界

同一源文件有冲突的编译命令时，服务不会任意挑选一种。没有单独命令的共享头文件只继承各配置一致的宏和搜索目录。不同的包含路径、跨文件宏传播和上下文相关的头文件实例可能导致漏跳。

支持 GCC/Clang 风格的 `-I`、`-D` 和 `-U`。其他普通开关不参与分析。`command` 仅识别简单的引号和转义。遇到 `@file`、强制包含、`-isystem`、`-iquote`、命令替换等无法可靠解释的输入时，该条配置不可用。整个数据库格式错误时，不会继续使用先前配置或低优先级文件。上限为 8 MiB 输入、32,768 条命令和 4,096 组参数。不会跟随编译数据库符号链接。

未提供的宏可能来自生成文件或系统头，不能一律当作未定义。需要明确禁用的分支应传 `-U宏名`。C 中未决条件下的调用、声明和仅通过未决分支可见的头文件会拒绝跳转。缺少构建参数时，这会降低召回率。遇到潜在的未决引用也会拒绝改名。完整预处理器表达式仍有缺口。

[编译数据库的编辑与快照用例](../../integration/test/compile-commands.test.js) · [跨文件跳转、改名、诊断和补全的 stdio 用例](../../integration/test/c-visibility.test.js) · [会话和缓存隔离测试](../../internal/server/native_flags_test.go)

## 0.24 复测

区分头文件声明与实现，反查包括原型、定义和调用。按接收者区分同名字段，可改宏名。

本例的 clangd 拒绝宏改名。One LSP 可处理直接命名的结构体、联合体和部分 typedef。复杂函数指针、嵌套表达式和按编译单元的条件编译尚不完整。

[本轮双端原始结果](../../integration/benchmark/results/semantic-linux-x64/languages.jsonl)

## 0.23 历史基线

[双文件用例](../../integration/benchmark/cases/c.py)在 C17 下对照 one-lsp 按需索引与 clangd 19.1.7（关闭后台索引）。同时打开 `helper.h` 和 `caller.c`。头文件声明 `int convert(int n);`，源文件定义并调用 `convert(in.value)`。每次改名都从原文出发，在内存中应用编辑后核对两份全文。

| 请求 | one-lsp | clangd |
|---|---|---|
| 从调用处跳转 | 定位定义，跳声明返回 -32601，方法不存在 | 分别定位源文件定义和头文件原型 |
| 查引用，含声明 | 找到定义和调用，漏原型 | 三处均命中 |
| 从调用处改为 `transform` | 三处全改 | 三处全改 |
| 从原型改为 `transform` | 三处全改 | 三处全改 |
| 对 `in.value` 跳转并改为 `amount` | 未命中字段，改名返回 -32803 | 跳到 `Input.value` 并改声明和访问，保留 `Output.value` 与 `out.value` |
| 对 `DOUBLE(n)` 跳转并改为 `TWICE` | 跳到宏定义，定义和使用均改 | 跳到宏定义，拒绝改名（-32001） |

修复前从调用处改名漏掉原型，从原型发起只修改头文件。修复后，改名时会在同一工作区根内核对包含关系与简单函数签名，只有头文件原型和唯一定义能配对时才合并两组引用。普通查引用仍按原有索引身份返回结果。后续宜统一声明、定义和引用查询的口径，增加结构体字段的类型解析。宏的结论仅限本例，未测条件编译或嵌套展开。
