# Java 接口实现与重载

## 数值转换与编辑诊断

Java 源码检查区分方法调用和赋值。`byte x = 1` 可以编译，直接把 `1` 传给 `accept(byte x)` 则需要显式转换。`long n = 1` 可以扩宽，`Long n = 1` 不能先扩宽再装箱。检查也覆盖有符号整数字面量、形参或字段重新赋值、空值和后置数组维度，例如 `byte data[]`。

[自动化用例](../../integration/test/java-conversions.test.js) 使用 stdio 验证同一文件在被调用方修改前、修改后和关闭未保存修改后的诊断及签名。已有测试二进制和 Node 依赖时，设置 `ONE_LSP_TEST_JAVAC=1` 再运行该文件，可用系统 JDK 对照 14 种基本数值类型及包装类之间的 588 个调用、初始化和重新赋值组合。日常服务进程不运行 JDK。

跨文件常量表达式仍可能漏报。泛型有歧义、使用可变参数或类路径不完整时，请用项目构建工具确认诊断。

## 0.24 复测

按参数类型区分同参数个数重载。接口实现只命中 int，改名只修改 String 重载。

Java 和 Kotlin 调用共用 JVM 签名。泛型、装箱转换、混合继承、可变参数和共享静态导入仍会产生歧义。

[本轮双端原始结果](../../integration/benchmark/results/semantic-linux-x64/languages.jsonl)

## 0.23 历史基线

在同一个 Eclipse 双文件项目上对照 one-lsp 和 Eclipse JDT LS 1.64.0.202612071418。[用例](../../integration/benchmark/cases/java.py)让 `Renderer` 只声明 `render(int)`，实现类 `Helper` 另有同名重载 `render(String)`。调用方依次执行 `helper.render(3)` 和 `helper.render("x")`。两端均已通过跨文件 `scale` 跳转检查。

| 请求 | one-lsp | Eclipse JDT LS |
|---|---|---|
| 从接口方法查找实现 | 返回两项，误含 `render(String)` | 只有 `render(int)` |
| 从两个调用分别跳到定义 | 各自命中对应重载 | 各自命中对应重载 |
| 查字符串重载的引用，排除声明 | 仅 `render("x")` | 仅 `render("x")` |
| 从字符串调用将方法改名为 `clean` | 未取得编辑 | 只改字符串重载的声明与调用 |

重命名结果在内存中应用后逐文件比对，整数方法和接口必须保持原样。one-lsp 的[实现查找](../../internal/jvm/features.go#L193)按继承关系、方法名和参数个数筛选，[重命名检查](../../internal/jvm/rename.go#L126)对同名成员保守拒绝。建议优先用参数类型排除错误实现，再开放可唯一解析的重载改名。此例只覆盖同包、单参数方法，未测泛型与多模块项目。
