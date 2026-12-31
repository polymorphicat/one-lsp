# TypeScript 与 TSX

## 重载、导入别名与 JSX

[真实 stdio 回归测试](../../integration/test/typescript-editing.test.js)使用下列重载和一个 TSX 调用者。签名提示随第一个参数切换，悬浮显示局部变量推断类型。修改未保存的依赖或关闭修改后的文档时，下一次请求使用对应版本。

```ts
// lib.ts
export function convert(x: string, fmt: "hex"): number;
export function convert(x: number, fmt: "string"): string;
export function convert(x: string | number, fmt: "hex" | "string") {
  return fmt === "hex" ? parseInt(String(x), 16) : String(x);
}

// view.tsx
import { convert as render } from "./lib";
const text = render(18, "string");   // string
const value = render("ff", "hex");  // number
const bad = render("ff", "string"); // TS2769
```

对 `render` 执行重命名只修改调用文件中的显式别名和对应引用。类型导入别名也支持这一操作。名字冲突、作用域捕获、公开重导出和需要新增语法的简写会使改名被拒绝。工作区索引不完整时，服务也可能拒绝改名。

对于明确属于 `tsconfig.json` 的文件，诊断、悬浮、参数提示和补全能使用同一项目所选的全局声明，包括 `JSX.IntrinsicElements`。选择遵守 `files`、`include` 和 `exclude`。自动加入声明的上限、依赖版本校验以及其他边界见[类型诊断](../diagnostics.md#typescript-和-javascript)。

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
