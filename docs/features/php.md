# PHP 对象方法与 PHPDoc

## 0.24 复测

原生参数和 PHPDoc 均可定位方法，反查精确返回两处，只补全可见实例成员。

别名跳转选中类名，原生返回整个类。支持简单实例、直接类型和部分局部赋值。标量参数检查要求严格模式。继承和动态分派尚不完整。

[本轮双端原始结果](../../integration/benchmark/results/semantic-linux-x64/languages.jsonl)

## 0.23 历史基线

[双文件用例](../../integration/benchmark/cases/php.py)在 `Demo` 中用 `use Catalog\Book as Volume` 导入类。`$book` 有形参类型 `Volume`，`$copy` 只标注 PHPDoc `@param Volume $copy`。两者都调用 `title`，另有 `Series` 的同名方法作对照。两端都能从 `Helper::scale(7)` 跳到另一文件的声明。

| 实际请求 | one-lsp | Intelephense 1.18.5 |
|---|---|---|
| 从形参类型 `Volume` 跳转 | 选中 `Book` 类名 | 选中整个 `Book` 类 |
| 从三处 `->title` 跳转 | 三处均无目标 | 两处到 `Book` 的方法，一处到 `Series` 的方法 |
| 从 `Book::title` 查引用，排除声明 | 0 处 | 仅 `$book` 和 `$copy` 两处 |
| 悬停 `$copy` | 无内容 | 显示 `\Catalog\Book $copy` |
| 编辑为 `$copy->tit(2)`，在 `tit` 后补全 | 无候选 | 仅 `title` 和 `titlePage` |

本例中，显式类型和 PHPDoc 两条路径都缺少实例方法跳转。建议优先按对象类型解析成员，再检查补全能否排除私有的 `titleKey` 和另一类的 `titleCount`。本次未传授权密钥，Intelephense 随包 `LICENSE.txt` 将重命名等列为 Premium 功能，此处未测。
