# 真实项目的补全与格式化回归

采用标准 LSP 消息，直接连接 stdio，不启动编辑器。测试输入来自 [固定项目修订](edit_projects.json) 和 [定位到源码行的修改](edit_cases/)。每个用例都在完整文件的未保存副本上运行。目录含代码和构建元数据，建议在隔离的本地环境中测试已核对的修订。不要向脚本传入生产工作区。

## 准备

使用 Python 3.12+、psutil 和 [原生服务与 SDK](README.md#本轮软件与构建设置)。命令路径见 [native.json](native.json)。Go 和 Rust 请提前准备标准库与 Tokio 依赖，设置好离线 Cargo 缓存及 RUST_SRC_PATH。使用内置 Rust 的 One LSP 构建。Ruff 0.17.8 和 Metals 1.6.9 只做补充格式化测试，后者需能读取 Scalafmt 3.9.10 缓存。Shell 参照端需在 PATH 提供 shfmt 3.11.0。原生服务全都作为独立测试对象启动，用户安装 One LSP 无需安装这些服务。

在 One LSP 仓库根目录执行以下命令。脚本拒绝覆盖已有结果。可将 all 换成用空格分隔的语言 ID，例如 java kotlin scala。

0.25.0 的数据采集于 Linux x86-64 环境，容器限额为 4 核 CPU 和 32 GiB 内存。工具链包括 Go 1.27.5、Rust 1.100.1、Python 3.12.14 和 Node 24.22.3。两端继承相同的环境变量，设置 `GOMAXPROCS=2`、`RAYON_NUM_THREADS=2`，并在 `JAVA_TOOL_OPTIONS` 中指定 `-XX:ActiveProcessorCount=2 -Xmx1800m`。各工具仍可能使用自己的运行时选项。

```bash
work=$(mktemp -d)
python3 -B integration/benchmark/prepare_edits.py "$work/src"
export ONE_LSP_RUST=1 ONE_LSP_RUSTC=0
source scripts/rust-env.sh
go build "${rust_flags[@]}" -trimpath -buildvcs=false -o "$work/one-lsp" ./cmd/one-lsp
python3 -B -m unittest discover -s integration/benchmark
ONE_LSP_FORMAT_SAMPLES="$work/src" go test ./internal/server -run TestFormattingProjectSample -count=1 -v
```

也可以给 prepare_edits.py 增加 --archives DIR，从本机的 go.tgz、cpp.tgz 等文件读取含固定修订注释和顶层目录的 Git 归档。Tokio 使用仓库记录的 [锁文件](results/0.22.0-large-linux-x64/tokio-Cargo.lock)。工具不会执行上游 Gradle 或 Maven 脚本。JDT 使用 main 和 test 两个源码根，OmniSharp 使用仅含 C# 源码的本地 SDK 工程，Kotlin 配置标准库。Dotty 指向共享源码，Metals 仅接收 shared 子目录和格式化配置。clangd 使用 C17 或 C++17，并加入仓库和 vendored gtest 头文件路径。

## 运行

```bash
common=(--sources "$work/src" --one "$work/one-lsp")
python3 -B integration/benchmark/project_edits.py all "${common[@]}" \
  --out "$work/current" --rounds 3 --repeat 5 --supplement --check-one
python3 -B integration/benchmark/project_edits.py all "${common[@]}" \
  --out "$work/memory" --sides one --repeat 1 --cycles 24 --check-one
python3 -B integration/benchmark/project_edits.py javascript cpp "${common[@]}" \
  --out "$work/extended" --sides one --repeat 1 --cycles 96 --check-one
```

只跑日常回归可使用 --sides one --check-one，不需要安装其他语言服务。每轮每种语言依次启动各端，偶数轮交换先后顺序。启动时间从创建进程开始，包含初始化和传入编辑内容。提前解包工程、恢复离线 SDK 的时间不计入。系统文件缓存和工具链缓存可以复用。RSS 每 20 毫秒采样整个进程树，可能漏过短时峰值或重复统计共享内存。输出目录中的 stderr 日志可能包含机器路径，仅供本地排查。

- 首次补全要求目标以及 also 中的符号全部出现，且 absent 中的名字没有出现。原生服务索引未完成时可重试，首轮结果、重试次数和总等待都保留。候选位置使用 LSP sortText 或 label，未模拟编辑器的模糊过滤、预选和最近使用记录。
- 变更耗时从发送新文档内容到返回正确结果，重复耗时只统计同一版本的请求。只有两端全部轮次都通过的同一组用例参与性能对比。空结果和错误候选不能贡献更短的延迟。
- TypeScript 的三个 typing 用例逐字发送未保存的新版本，在原文中补全方法名和属性名。保留所有按键的原始结果，单列第二个字母开始的耗时。
- 对同一文件同时扰动多处空白。分别格式化扰动版和原始版，再检查二次执行。整文件有差异时按非空白字符偏移对齐被修改的空隙，报告每处是否恢复。统一去掉磁盘 UTF-8 BOM 再发送文本，测试后校验原始字节摘要。整文件性能比较另要求完全收敛、重复稳定、幂等，且去除空白后的字符序列与原文相同。Go 使用 Go 标准库格式化，其余语言的实现范围因语法不同。
- 单处缩进忽略 CRLF 与 LF 的差别，仍检查空行数、制表符和空格。判断整份文件是否收敛时保留换行符差别。只有 Dapper 的格式化输入使用 CRLF，发现此差异后对它重新执行旧版、当前版和参照服务的全部用例。
- --cycles 单独交替发送补全和格式化变更，恢复到相同版本后采集文件数、索引估算、RSS 和 Go GC 活跃堆。索引增长、文件数改变、错误结果或多进程会让检查失败。短期内的索引稳定不能证明所有生命周期都无泄漏。
- TestFormattingProjectSample 从每个仓库均匀抽取最多 48 个 400 字节至 96 KiB 的源文件，检查 UTF-16 范围、重复执行、非 Go 文件仅改动水平空白及 Tree-sitter 语法结构一致性。未产生编辑的文件只计入样本量。

## 分开测量 JS 和 TS 的连续编辑与进程冷启动

将 `BASELINE` 指向同一构建方式生成的对照版。以下命令沿用前面的 `common` 参数。省略 `--native` 可只比较两个 One LSP 版本，省略 `--baseline` 可以只做候选命中检查。

```bash
python3 -B integration/benchmark/edit_stream.py "${common[@]}" --baseline "$BASELINE" --native --out "$work/stream"
python3 -B integration/benchmark/edit_stream.py "${common[@]}" --baseline "$BASELINE" --cold --out "$work/cold"
```

- 连续编辑使用 webpack 的 `ChunkGroup.js` 和 VS Code 的 `paging.ts`。每端每种语言启动一次，等首次语义补全成功后再计时。脚本在原有调用位置提取局部变量，逐字输入不同的成员名。每种语言共有 100 个互不相同的文档版本，包含更换变量或调用位置时的首字母。每步发送一次完整的未保存内容，再发一次补全请求，收到响应才发送下一版。计时从发送更改到收到回复。每一步都要求目标出现，两个 One LSP 版本还要比较输入和完整响应的摘要，包括候选顺序、类型与编辑范围。
- `--cold` 使用每种语言的五个既有补全用例，每个用例、每端都重新复制项目并创建新进程。计时从启动进程到首次正确命中，包括初始化、打开、修改和补全，排除预先复制目录的时间。对照检查覆盖命中、排序位置和候选数。五个用例与连续编辑使用的输入不同，各组数据单独比较。
- 这些模式都给 One LSP 设置 `disableIndexCache`，每个进程使用独立的缓存目录。连续编辑允许进程内复用。保留操作系统文件缓存和工具链缓存。测试直接执行 LSP 协议，未计入编辑器界面、自动触发等待、用户停顿、并发请求或取消的耗时。
- `edits.jsonl` 每行记录一个进程。连续编辑的 `steps` 包含输入和结果摘要及每步延迟，`firstHitMs` 单独记录预热或冷启动首个正确结果的等待时间。RSS 取进程树采样峰值。

如需单独复测延迟，可以加 `--no-sampling` 关闭测试端的进程树采样。此时没有峰值内存和进程数记录，仍检查补全内容。默认模式继续采样并校验 One LSP 单进程。

### 重访 TypeScript 补全位置

```bash
python3 -B integration/benchmark/edit_stream.py "${common[@]}" \
  --baseline "$BASELINE" --native --revisit 60 --out "$work/revisit"
```

`BASELINE` 是用于对照的 One LSP 二进制。也可以省略 `--baseline` 或 `--native`。每端用一个新进程和单独的 VS Code 源码副本，禁用 One LSP 磁盘索引缓存。每轮在 `paging.ts` 按顺序修改三处，每处首次请求后原样重复五次，再恢复原文。关注第三处 `cancel` 的 `readyMs`，单独统计首轮与后续轮次。五次重复的 `warmMs` 不计入修改后延迟。若原生服务重试，`readyMs` 包含等待，`attempts` 标明次数。这里会回到相同内容，连续输入不同版本的性能应使用默认模式测量。

## 生成对照报告

旧版使用 deae434 对应的内置 Rust 二进制。将路径写入 BASELINE，使用同一个测试脚本重新测量。

```bash
python3 -B integration/benchmark/project_edits.py all "${common[@]}" \
  --out "$work/old" --sides baseline --baseline "$BASELINE"
cat "$work/old/project-edits.jsonl" "$work/current/project-edits.jsonl" > "$work/paired.jsonl"
python3 -B integration/benchmark/edit_report.py "$work/paired.jsonl" "$work/edits.html" \
  --stress "$work/memory/project-edits.jsonl" --extended "$work/extended/project-edits.jsonl"
```

报告从 LSP 初始化响应读取两版 One LSP 的版本号。同一组受测服务若出现多个版本，或压力测试与对照组的版本不同，报告会停止生成。早期数据没有版本号，重新生成时会留空。

可用 --previous 传入先前的 0.24 功能对照 HTML，生成一份同时保留历史样例、导航数据和内存记录的离线文件。生成器拒绝缺失轮次、重复样本、服务错误及输入摘要不一致的结果。
