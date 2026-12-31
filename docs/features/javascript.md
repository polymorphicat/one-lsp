# JavaScript 的 CommonJS 解构别名

## 0.24 复测

JSDoc 参数、签名、活动参数和局部别名改名通过，导出名保持不变。

支持显式 CommonJS 解构别名和 ES 模块导入别名。动态 require、属性简写和可能改变绑定的改名仍有限制。

[本轮双端原始结果](../../integration/benchmark/results/semantic-linux-x64/languages.jsonl)

## 0.23 历史基线

在同一个开启 `checkJs` 的[双文件用例](../../integration/benchmark/cases/javascript.py)中，对照 one-lsp 和 typescript-language-server 6.1.0（tsserver 5.9.3）。`helper.js` 用 JSDoc 标注 `exports.quote` 的两个参数和返回类型，`caller.js` 通过解构为它取别名。

```js
const { scale, quote: formatPrice } = require("./helper");
const options = { formatPrice: false };
const result = formatPrice(scale(7), "$");
```

| 请求与位置 | one-lsp | 原生服务 |
|---|---|---|
| 从调用处的 `formatPrice` 跳转 | 命中 `helper.js` 的 `quote` | 命中同一导出 |
| 在调用处悬停 | 未显示别名或两个参数的类型 | 显示 `formatPrice`、`units: number` 和 `currency: string` |
| 在 `"$"` 前请求签名帮助 | 无签名 | 返回 `formatPrice(units: number, currency: string): string`，选中第二个参数 |
| 在调用处准备重命名，再请求改为 `renderPrice` | 未给出别名范围，重命名因选中了别名被拒绝（`-32803`），无编辑 | 准确选中别名，仅修改解构绑定和调用两处，保留导出名及同名对象属性 |

建议优先支持局部别名重命名，用同名属性验证编辑范围，再让悬停和签名帮助显示 JSDoc 类型。结论限于此处的静态相对路径和显式别名，未测动态 `require` 或 JSX。
