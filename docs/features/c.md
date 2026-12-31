# C · 头文件原型、同名字段与宏

## 选择 C 和 C++ 的头文件与条件分支

可以在 LSP 的 `initialize` 请求中为当前会话传入 `initializationOptions.fallbackFlags`。例如，项目从 `generated` 和 `include` 中查找头文件，启用了快速路径，明确关闭旧实现。

```json
{
  "initializationOptions": {
    "languages": ["c", "cpp"],
    "indexMode": "onDemand",
    "fallbackFlags": ["-Igenerated", "-Iinclude", "-DUSE_FAST=1", "-ULEGACY"]
  }
}
```

- 双引号引用先匹配当前文件所在目录。尖括号引用直接按 `-I` 的顺序查找。相对路径以当前工作区根目录为基准，目标必须在工作区文件清单内。显式给出 `-I` 后，查找不再回退到其他推测目录。
- `-D` 和 `-U` 按参数顺序生效。`-DUSE_FAST=0` 仍然满足 `#ifdef USE_FAST`，但不满足 `#if USE_FAST`。支持整数常量、`defined`、`!`、`&&`、`||` 和括号。文件内的 `#define`、`#undef` 可以覆盖初始值。
- 两个会话对同一个头文件使用不同宏时，内存和磁盘缓存分别存储解析结果。查询、补全和诊断使用当前会话的未保存内容。关闭未保存的头文件会恢复磁盘版本。
- C 通过声明所在位置和可见的包含关系查找名字。`struct Item` 与普通名字 `Item` 分开处理。两个互不可见的 `static inline` 帮助函数允许分别改名。出现共同包含两份声明的文件时，改名会被拒绝。

### 边界

参数是整个会话的默认配置，当前不读取 `compile_commands.json`，也不启动编译器、执行命令或展开 `@file`。不支持的编译开关会被忽略。未提供的宏可能来自生成文件或系统头，不能一律当作未定义。需要明确禁用的分支应传 `-U宏名`。C 中未决条件下有歧义的候选可能不会返回跳转位置。按编译单元选择不同参数、跨头文件宏展开和完整预处理器表达式仍有缺口。

[跨文件跳转、改名、诊断和补全的 stdio 用例](../../integration/test/c-visibility.test.js) · [会话和缓存隔离测试](../../internal/server/native_flags_test.go)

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
