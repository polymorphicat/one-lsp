# Go 泛型调用与自动导入

## 0.24 复测

泛型调用同时显示实例化和泛型签名。补齐标准库与同模块本地包导入。

同模块候选需唯一，包名与目录末段相符。跳过不可见的 internal、存在冲突的导入和仅测试文件。不自动获取第三方包。

[本轮双端原始结果](../../integration/benchmark/results/semantic-linux-x64/languages.jsonl)

## 0.23 历史基线

在 Go 1.27.5 上，用[同一组样例](../../integration/benchmark/cases/go.py)对照 One LSP 和官方 gopls v0.25.0。模块声明 Go 1.24.0。泛型函数 `First[T Labeler](items []T) T` 的约束要求 `Label() string`。`Ticket` 满足约束，`Counter` 的同名方法返回 `int`。

```go
item := First([]Ticket{Ticket(Scale(7))})
return item.Label()
```

| 请求 | One LSP | gopls |
| --- | --- | --- |
| 查找 `Labeler` 的实现 | 仅 `Ticket` | 仅 `Ticket` |
| 悬停 `item` 并跳到类型定义 | 显示 `demo.Ticket`，跳到 `Ticket` 声明 | 显示 `Ticket`，跳到同一声明 |
| 悬停调用处的 `First` | 仅显示泛型签名 | 显示 `First(items []Ticket) Ticket` 和泛型签名 |
| 用 `fmt.Sprint` 包住返回值，整理导入 | 加入 `"fmt"` | 加入 `"fmt"` |
| 改用 `stamp.Tag` 包住返回值，整理导入 | 无操作可用 | 加入 `"example.org/bench/stamp"` |

两次编辑分别从原始代码出发，均未手写导入。对 `source.organizeImports` 返回的编辑在内存中应用后，逐字核对整个调用文件。建议优先支持同模块唯一匹配的包，再补充调用处的实例化签名。本例只覆盖一个本地子包和一个标准库包，未测外部依赖及包名冲突。
