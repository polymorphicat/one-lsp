# Python 导入别名与 dataclass 类型缩窄

## 0.24 复测

dataclass 字段、构造签名、可空缩窄和三个错误位置均命中。

支持静态可识别的字段及简单分支。动态字段改名、元类、动态装饰器和完整数据流仍有限制。

[本轮双端原始结果](../../integration/benchmark/results/semantic-linux-x64/languages.jsonl)

## 0.23 历史基线

[双文件用例](../../integration/benchmark/cases/python.py)在 `helper.py` 中定义带有 `count: int` 字段的 dataclass `Stock`。`caller.py` 用 `from helper import Stock as Item` 导入，函数接收 `item: Item | None`，遇到 `None` 提前返回，否则读取 `item.count`。

| 请求位置 | one-lsp | Pyright 1.1.414 |
| --- | --- | --- |
| 从 `Item(3)` 跳转到类定义 | 命中 `Stock` | 命中 `Stock` |
| 从 `item.count` 跳转到字段定义 | 未命中 | 命中 `Stock.count` |
| 判空处及返回处悬停 `item` | 两处均无内容 | 从 `Stock \| None` 缩窄为 `Stock` |
| 在 `Item(3)` 的实参处请求签名 | 无签名 | `(count: int) -> Stock` |

两边在初始版本均无错误。一次未保存的编辑删掉判空分支，将构造调用改为 `Item("3")`，把另一处 `order.count` 改为 `order.cost`。Pyright 分别在 `count`、`"3"`、`cost` 上报告可能访问空值、实参类型错误、属性不存在。撤销后错误清零。

one-lsp 三个版本的诊断均为 `syntaxOnly`，没有报告这些错误。本例仅覆盖本地模块的直接导入。建议优先让字段跳转和类型诊断使用同一份 dataclass 字段信息，再验证判空分支是否消除了空值风险。
