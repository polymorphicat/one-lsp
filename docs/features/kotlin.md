# Kotlin · 可空接收者和同名扩展函数

## 0.24 复测

按接收者区分同名扩展函数。改名只修改 User 的两处，能报出并清除 UNSAFE_CALL。

Kotlin 和普通 KTS 会检查显式可空参数和初始化为 `null` 的局部 `val`。除接收者调用外，检查还覆盖标量值用于非空形参、变量初始化、返回值和布尔条件的情况。常见的提前返回、`requireNotNull` 和安全调用可用于判空。复杂控制流、可变值和自定义契约的分析仍有限。

Gradle KTS 可参与部分导航和改名，未提供同等类型检查。原生服务一次复测仅改声明，详见下方记录。

[原生 Kotlin 复测](../../integration/benchmark/results/semantic-linux-x64/kotlin-repeat.jsonl)保留了只改声明的一次结果。

[本轮双端原始结果](../../integration/benchmark/results/semantic-linux-x64/languages.jsonl)

## 0.23 历史基线

[双文件用例](../../integration/benchmark/cases/kotlin.py)在同一包中声明 `User.cardLabel(): String` 和 `Team.cardLabel(): Int`。调用文件使用 `user?.cardLabel()` 和 `team.cardLabel()`，其中 `user` 的类型是 `User?`。用 [language_probe.py](../../integration/benchmark/language_probe.py) 分别启动两个服务，等跨文件跳转到 `scale` 后执行请求。

| 操作 | One LSP | fwcd kotlin-language-server 1.3.13 |
|---|---|---|
| 跳转及悬停 | 两处均命中对应声明，签名含正确接收者和返回类型 | 相同 |
| 从声明反查调用 | 两个扩展分别命中各自调用 | 本轮相同 |
| 补全 `user?.card` | 包含 `cardName` 和 `cardLabel`，未混入 `Team` 专有的 `cardSize` 或 `cardCount` | 相同 |
| 从安全调用处改名为 `displayName` | 未返回编辑 | 本轮只改动 `User` 的声明和调用，共两处 |
| 去掉 `?`，改为 `user.cardLabel()` | 该行无诊断 | 该行报告 `UNSAFE_CALL` |

另一次本地验证中，原生服务漏掉两处反查，重命名也只修改了声明。仅凭启动后的首次跳转成功，无法保证反查和改名结果稳定。建议优先补齐可空接收者的误用诊断，再验证跨文件改名能同时更新声明和调用，并保留另一接收者的同名函数。结论仅覆盖这个同包示例。
