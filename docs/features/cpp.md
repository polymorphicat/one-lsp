# C++ 模板实例化与重载选择

## 通过编译配置选择定义

C++ 使用[与 C 相同的编译数据库和会话参数](c.md)。当头文件从另一个配置头引入功能宏时，定义查询可根据当前包含关系重新检查宏和类型别名。此结果只用于当前请求。修改配置头的未保存内容也会改变跳转结果。

两个源文件可以用不同的编译选项包含同一个头文件。查询时会采用当前源文件的选项，并检查首个包含指令前的本地宏，以及在目标头之前已完整包含的配置头。若在两次包含之间改写一个相关宏，查询可能无法证明哪一份定义生效。直接打开共享头文件时仍只采用各配置一致的选项。

例如，`config.hpp` 定义 `#define HAS(x) CHECK(x)`，`api.hpp` 先包含它，再用 `#if HAS(fast)` 选择两个 `using Word` 声明。传入 `-DCHECK(x)=CHOICE_##x` 和 `-DCHOICE_fast=1` 时，跳到第一份声明。把值改成 `0` 后，跳到另一份。缺少该选项、只有条件包含路径或存在多个可能的宏定义时，查询可能返回空结果。

成员跳转也会检查构造函数初始化参数、左值限定符、显式指针转换和部分函数指针模板特化。对包装类型，仅当可见的别名保留底层类型时才沿用接收者。此类跳转不保证可以安全重命名。

[编译配置、未保存编辑和快照的 stdio 测试](../../integration/test/cpp-feature-profile.test.js)

## 0.24 复测

模板实例悬停、整型和浮点重载、宏转发、虚函数实现和仅重命名浮点重载通过。

静态分析有文件、字节和节点预算。支持部分命名基类、简单模板与转发。多重继承、复杂特化及完整预处理仍有缺口。

[本轮双端原始结果](../../integration/benchmark/results/semantic-linux-x64/languages.jsonl)

## 0.23 历史基线

用同一份 [C++17 双文件样例](../../integration/benchmark/cases/cpp.py)对照 one-lsp 和 clangd 19.1.7（关闭后台索引）。模板 `unpack(Box<T>)` 返回 `T`，两个 `auto` 变量分别传给 `pixels(int)` 和 `pixels(double)`。宏 `WIDTH(x)` 展开为 `pixels(x)`。

```cpp
auto units = unpack(Box<int>{scale(7)});
auto inches = unpack(Box<double>{1.5});
return pixels(units) + pixels(inches) + WIDTH(2) + shape.width();
```

| 请求 | one-lsp | clangd |
|---|---|---|
| 悬停两处 `unpack` | 均显示 `T unpack(Box<T> box)` | 分别显示 `int unpack<int>` 和 `double unpack<double>` 的实例化签名 |
| 从两处直接调用跳到 `pixels` 定义 | 均无目标 | 分别命中整数和浮点重载 |
| 分别查找重载引用，排除声明 | 均为空 | 整数命中 `pixels(units)` 和 `WIDTH(2)`，浮点只命中 `pixels(inches)` |
| 从 `pixels(inches)` 改名为 `fromInches` | 返回 −32803，无法确定唯一声明 | 只改浮点重载的定义和调用 |
| 在 `WIDTH(2)` 跳转并悬停 | 跳到宏定义，悬停为空 | 跳到宏定义，显示展开结果 `pixels(2)` |
| 从 `shape.width()` 跳到定义，再从基类查实现 | 两项均无目标 | 定义在 `Shape`，实现仅有 `Icon`，排除无关的 `Label` |

重命名编辑已在内存中应用并逐字核对两个文件。建议优先把模板推导出的返回类型用于 `auto` 变量和重载选择，再用同一结果限定引用和改名范围。本例只测单参数模板与单继承，未测偏特化和多重继承。
