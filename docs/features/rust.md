# Rust 的 trait 方法与宏展开

## 0.24 复测

内联类型提示、trait、实现和调用一起重命名，兼容两种宏展开请求。

需要内置 Rust 引擎。未知依赖、宏生成和不完整的项目图可能导致拒绝编辑。双方在本例都未给出类型层级。任意过程宏和构建脚本仍有缺口。

[本轮双端原始结果](../../integration/benchmark/results/semantic-linux-x64/languages.jsonl)

## 0.23 历史基线

[双文件用例](../../integration/benchmark/cases/rust.py)对照 one-lsp 与 rust-analyzer 1.100.1（20ddd01）。`meter!(7)` 生成 `Meter` 实例，计算 `item.fee() - Coupon.fee()`。只有 `Meter` 实现了 `Charge`，`Coupon` 有独立的同名方法。等待跨文件跳转连续命中三次后发请求。

| 请求 | one-lsp | rust-analyzer |
|---|---|---|
| 从 `Charge::fee` 查实现 | 仅命中 `Meter` 的实现 | 同左 |
| 从 `item` 查类型定义 | 命中 `struct Meter` | 同左 |
| 展开 `meter!` | `oneLsp/expandMacro` 返回 `Meter(7)` | `rust-analyzer/expandMacro` 返回 `Meter(7)` |
| 对 `Charge` 请求 `prepareTypeHierarchy` | 未找到方法 | 未找到方法 |
| `inlayHint` | 未找到方法 | 在 `item` 后提示 `: Meter` |
| 从 trait 声明将 `fee` 改为 `cost` | 返回错误「光标处无可编辑标识符」 | 编辑声明、实现和调用三处，保留 `Coupon` 的方法与调用 |

两端都不识别对方的宏展开扩展，客户端需区分方法名。建议优先支持跨文件 trait 重命名，用同名方法防止误改，再补类型提示。仅核对本例的响应及返回编辑应用后的文本，未覆盖过程宏或外部依赖。
