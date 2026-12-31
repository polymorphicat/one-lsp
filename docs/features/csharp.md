# C# 的接口重命名与扩展方法

## 0.24 复测

实例、扩展重载和接口实现分别命中。接口和实现联动改名，保留同名无关方法。

支持可确定的声明类型和隐式接口实现。泛型扩展、显式接口实现、动态绑定和完整项目语义仍有限制。

[本轮双端原始结果](../../integration/benchmark/results/semantic-linux-x64/languages.jsonl)

## 0.23 历史基线

[双文件用例](../../integration/benchmark/cases/csharp.py)在同一份 `net10.0` 工程中对照 one-lsp 与 OmniSharp 2.0.0。`Retail` 实现 `IRate.Quote`，`Legacy` 也有 `Quote`，但未实现该接口。`Discount` 有两个扩展重载，分别接收 `IRate` 和 `Legacy`。

| 请求 | one-lsp | OmniSharp |
|---|---|---|
| 跳转到静态方法 `Helper.Scale` | 命中 | 命中 |
| 跳转到唯一的实例方法 `legacy.Fee()` | 空 | 命中 |
| 从三种类型的参数调用 `Quote` 跳转 | 三处均空 | 分别命中接口、实现和无关类的声明 |
| 从两处 `Discount()` 跳转 | 两处均空 | 分别命中对应重载 |
| 从接口方法查实现和引用 | 两项均空 | 仅找到 `Retail.Quote` 实现，引用为接口和实现的两处调用 |
| 从接口将 `Quote` 改为 `Price` | 返回 `-32803`，无编辑 | 同步改接口、实现和两处调用 |

修复前 One LSP 只改接口声明，会导致实现和调用失效。现在对无法追踪的实例方法、接口、构造器和扩展方法保守拒绝。修复后用同一输入重新验证，OmniSharp 修改了正确的四处并保留无关的 `Legacy.Quote`。下一步需要补齐接收类型、接口实现和扩展重载解析。本例只覆盖同一命名空间中的参数调用和隐式接口实现。
