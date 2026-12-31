# Shell 同名变量与未加引号的展开

## 当前静态分析范围

`source` 和 `.` 的字面量路径按脚本所在目录解析。计算路径可以用紧邻的 `# shellcheck source=lib/api.bash` 指明目标，字面量路径优先。分析器只查当前工作区中的文件，不执行脚本、命令替换或 `eval`。

- 只跟随使用点之前的可见引用。函数、子 Shell 和分支里的加载不会使其他函数或分支获得同名定义。传递加载只跟随文件顶层的静态路径。
- 同一作用域的重复赋值保留原变量的声明位置。`local x="$x"` 的右侧读取外层变量，之后的写入和读取指向局部声明。命令名与变量名分开查找。
- 多个已加载的文件提供同名声明时，跳转和补全保守地略过冲突目标。遇到未标注的动态加载时，不再将此前引入的符号视为可靠目标。运行时调用顺序、动态作用域、别名和间接赋值仍不能完整推断。

[作用域单测](../../internal/lexical/shell_scope_test.go)和 [LSP 回归](../../integration/test/shell-bindings.test.js)覆盖同名干扰、未保存的删除与还原、缓存重载和变量重命名。[真实仓库用例](../../integration/test/navigation-projects.js)使用固定版本的 [bats-core](https://github.com/bats-core/bats-core/tree/76427d91811320feb57b36edb6107ef6791af692)，验证跨文件定义的位置和反向引用。

## 0.24 复测

未加引号的直接参数展开报 SC2086，加引号后清除。区分同名局部和全局变量。

警告来自内置规则。跳过引号、赋值及算术等上下文。数组、复杂参数展开和动态数据流未完整覆盖。对照端在本例混合了局部和全局引用。

[本轮双端原始结果](../../integration/benchmark/results/semantic-linux-x64/languages.jsonl)

## 0.23 历史基线

[双文件用例](../../integration/benchmark/cases/shellscript.py)用 `source ./helper.sh` 引入全局变量 `target_dir`。函数 `report` 声明同名 `local` 变量并执行 `echo "$target_dir"`，函数返回后执行 `echo $target_dir`。两边均能从路径跳到脚本，也能从 `scale 7` 跳到其中的函数定义。

| 从变量读取处发起请求 | one-lsp | bash-language-server 5.8.1 |
| --- | --- | --- |
| 函数内跳转 | 仅局部声明 | 局部和全局两处 |
| 函数外跳转 | 仅全局声明 | 仅全局声明 |
| 查引用，含声明 | 内外各自只返回对应的两处 | 内外都返回全部四处 |
| 分别改名为 `output_dir` | 每次只改对应的两处 | 每次只改对应的两处 |

在内存中应用两次独立的重命名结果并核对全文后，两边均保留了另一组变量。查引用范围较宽的服务在本例中也能正确改名。

bash-language-server 通过 ShellCheck 0.10.0 在第 9 行报出 `SC2086`，提示分词和通配符展开风险。未保存的编辑加上双引号后提示消失。one-lsp 两次均返回 `syntaxOnly` 和空诊断。建议优先在进程内补齐未引用展开的检查，并保留现有作用域区分。本例只覆盖固定路径和直接读取，未测动态加载或嵌套调用。
