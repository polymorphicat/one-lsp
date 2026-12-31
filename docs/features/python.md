# Python 跨文件导航与类型检查

## 当前能力

- 跟踪工作区内的绝对导入、相对导入、别名及包的再导出。`import *` 按 `__all__` 筛选名称，缺省时跳过以下划线开头的名称。支持列表、元组、从其他模块导入的 `__all__`，以及用 `+` 和 `+=` 拼接这些列表。`__all__` 中的字符串名称也能跳转和反查。
- 方法跳转和补全会沿实例、基类、`super()` 和简单的属性返回路径查找。可识别模块导出的实例、函数体中调用的后置类声明，以及 `unittest.TestCase` 子类在 `setUp` 中直接赋值的实例字段。多继承使用 C3 顺序。
- 对 `super(当前类, 对象)`，只有能确认对象属于当前类时才沿基类查找。简单条件分支中的接收者可以有多个候选类型，只有所有路径指向同一成员声明时才跳转。循环变量、解包目标和推导式的局部名称会遮蔽同名导入。
- 对有参数注解的普通构造函数、实例方法、类方法和静态方法，签名提示会区分绑定调用与显式传入接收者的调用。参数检查可识别常见标量字面量和关键字参数。
- 索引缓存保存符号路径。解析目标时使用当前工作区和未保存的文档，缓存可在不同检出目录复用。

### 边界

分析过程不执行项目代码。无法确定的动态加载本身没有定义。如果不同分支通过 `isinstance` 指向同一个已知类，另一个分支返回动态导入的未知实例，跳转可显示该已知类的成员。此结果不用于推断参数类型错误。不同已知类发生冲突时，分析会放弃这条推断路径。

自定义装饰器、元类、动态属性以及复杂的数据流仍有限制。普通类的属性集合保持开放。为避免部分修改，重命名会拒绝无法核实所有引用的类成员和 `__all__` 公开的声明。

### 自动化验证

[stdio 回归](../../integration/test/python-methods.test.js)覆盖按需加载与预加载、跨文件编辑和撤销、补全、签名、类型诊断及格式化幂等性。可选的 Pyright 1.1.414 对照用例会用 7 种注解、7 种参数和 5 种调用形式组合出 245 次调用，逐个核对错误位置和代码。安装该版本并让 `pyright` 在 `PATH` 中可用后，在仓库根目录运行以下命令。

```sh
ONE_LSP_TEST_PYRIGHT=1 ONE_LSP_RUST=0 ./scripts/test-languages.sh
```

[继承与动态分支测试](../../internal/lexical/python_inference_test.go)和[缓存与作用域测试](../../internal/lexical/python_members_test.go)同时验证应命中和应返回空的场景。[包导出测试](../../internal/lexical/python_exports_test.go)和[分支成员测试](../../internal/lexical/python_choices_test.go)还会从 SQLite 恢复索引，修改依赖后检查跳转与反查，再撤销修改。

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
