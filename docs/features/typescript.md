# TypeScript 判别联合中的同名属性

## 0.24 复测

判别联合的两支分别定位到数字和字符串属性。悬停、成员候选与跨两支改名匹配。

依赖进程内 TypeScript Go 实现。单次项目视图有文件数、字节数和路径范围限制。大型或不完整图可能拒绝改名。

[本轮双端原始结果](../../integration/benchmark/results/semantic-linux-x64/languages.jsonl)

## 0.23 历史基线

[双文件用例](../../integration/benchmark/cases/typescript.py)在严格模式下对照 one-lsp 与 typescript-language-server 6.1.0（TypeScript 5.9.3）。两端均能从 `scale(7)` 跳到跨文件声明。

`helper.ts` 导出 `Result<T>`，成功分支的 `value` 类型为 `T`，失败分支为 `string`。`caller.ts` 传入 `Result<number>`，按 `kind` 分支读取同名属性。

```ts
if (r.kind === "ok") return r.value.toFixed(2);
return r.value.toUpperCase();
```

| 请求 | 原生服务 | one-lsp |
|---|---|---|
| 悬停在两处 `value` 内 | 依次显示 `number`、`string` | 两处均无内容 |
| 跳到定义 | 各自只命中对应分支的属性声明 | 两处均无目标 |
| 在 `r.value.` 后请求补全 | 两个待查方法中，分别只匹配 `toFixed`、`toUpperCase` | 两处均未匹配这两个方法 |
| 从任一处将 `value` 改为 `payload` | 应用编辑后，两处声明和两处读取全部改名，其余源码不变 | 均返回 `-32803`，未识别出可编辑标识符 |

建议优先让属性解析利用泛型实参和分支条件。重命名需单独核对跨分支范围，本例中原生服务的跳转只选一个声明，改名却覆盖两支。结果仅适用于此例，未测重导出和 TSX。
