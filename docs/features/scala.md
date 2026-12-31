# Scala 3 泛型解构与扩展方法

## 调用目标和编辑回归

同名类与伴生对象分别查找实例成员和工厂方法。命名实参按形参名配对，允许调换顺序和省略有默认值的参数。参数类型不兼容时，诊断指向实参值。重载无法区分时跳转返回空结果。

```scala
class Board { def item(code: Int): String = "title" }
object Board { def item(text: String): String = text }
val board = new Board
board.item(1)    // 实例方法
Board.item("x")  // 伴生对象方法
Board.item(1)    // 类型不符，不跳到实例方法
```

[单元测试](../../internal/jvm/scala_dispatch_test.go)覆盖稳定路径导入、嵌套类型、枚举、回调、模式变量、插值、中缀调用和 SQLite 恢复。[stdio 测试](../../integration/test/scala-dispatch.test.js)在按需和预加载两种模式下验证补全、悬停、引用、重命名、错误诊断，以及未保存编辑删除、还原声明后的跳转。

[泛型与回调测试](../../internal/jvm/scala_generic_test.go)验证简单类型上界、直接父类的泛型参数顺序、调用 `apply` 后的模式匹配，以及 `rows.map(_.value)` 这样的占位符函数。[元组测试](../../internal/jvm/scala_tuple_test.go)验证 `match` 各分支的返回类型。遇到 `unapply` 返回 `Some((a, b))`，只有每个成功分支的对应字段类型都一致时才沿用该类型。

目前只检查首个参数列表。隐式搜索、任意自定义提取器、复杂泛型和右结合中缀运算符仍可能缺少结果。

## 0.24 复测

泛型解构后能定位模式变量，按实际类型补全扩展方法，局部改名只修改两处。

覆盖可识别的 case class 和扩展方法。泛型约束、复杂模式、隐式搜索及构建目标仍有限制。本轮没有对比 Metals。

[本轮双端原始结果](../../integration/benchmark/results/semantic-linux-x64/languages.jsonl)

## 0.23 历史基线

对照服务为 Dotty 3.3.8 Language Server（`dotty.tools.languageserver.Main`）。本次未测 Metals。[双文件用例](../../integration/benchmark/cases/scala.py)中，两边均能从 `Helper.scale(7)` 跳到声明。调用文件导入 `Labels.*`，在两个函数内分别解构 `Box[Product]` 和 `Box[Batch]`。

```scala
case Box(item) => item.labelUpper  // Product
case Box(item) => item.labelTotal  // Batch
```

| 请求 | Dotty | one-lsp |
|---|---|---|
| 悬停右侧 `item` | 分别显示 `demo.Product`、`demo.Batch` | 两处均无内容 |
| 跳转到定义 | 两处 `item` 各自指向本行的模式变量，两个方法分别指向对应扩展声明 | 四处均未命中目标 |
| 把方法名截为 `label` 后补全 | Product 返回 `labelText`、`labelUpper`，Batch 返回 `labelCount`、`labelTotal`，未混入另一类型的成员 | 两处均无含 `label` 的候选 |
| 从第一处右侧 `item` 重命名为 `product` | 应用两处编辑后仅第一组绑定与使用改变 | 返回零处编辑 |

建议先让模式变量保留泛型实参和局部作用域，再按接收者类型查找字段与已导入的扩展方法。本例同时涉及解构和扩展调用，无法据此判断直接在显式类型变量上调用扩展的表现。
