# 直接对比语言服务器

[真实工程的智能补全、格式化、逐字输入和内存复测](editing.md)覆盖 13 种语言，可直接运行 stdio 回归或生成离线 HTML。

这个目录是独立的本机测试客户端。产品服务端不会导入这里的代码。客户端通过 stdio 或 Unix socket 发送 LSP 请求，记录结果和进程树，不需要启动编辑器。

## 逐语言功能对照

[0.24 功能对照](../../docs/language-features.md)和[原始结果](results/semantic-linux-x64)使用相同的两文件工作区，按单语言、单服务逐项运行。先按下方版本说明准备可执行文件和依赖，确保 `native.json` 的命令可运行。整个过程通过标准输入输出发送 LSP 请求，不需要启动编辑器。使用新的输出目录。

```bash
b=integration/benchmark
one="$work/bin/one-lsp"
bash "$b/compare.sh" "$one" "$work/compare"
python3 -B "$b/semantic_memory.py" --one "$one" --rounds 240 --out "$work/extended"
python3 -B "$b/rename_memory.py" --one "$one" --out "$work/previews"
python3 -B "$b/verify_features.py" "$b/results/semantic-linux-x64"
```

`compare.sh` 验证 3 轮编辑、错误与修复、13 项语言专项以及每种语言的 24 轮编辑。扩展内存测试在 3 个文本版本间轮换，每轮发送编辑、跳转、悬停和诊断请求。比较相同文本下的索引估算与已加载文件数，记录进程峰值、最近 GC 的 Go 堆存活量和进程数。长测和改名预览数据单独保存。样本缺项、重复、未命中目标或错误码变化会导致校验失败。原生端是观测值，只校验记录完整性和运行是否出错。

### 旧版样本

[One LSP 0.23 功能报告](../../docs/language-features-0.23.md)与[原始结果](results/features-linux-x64)分为跨语言共用样例和 13 个专项。先按下文[复跑](#复跑)和[软件设置](#本轮软件与构建设置)准备 Python、每种语言对应的服务及带内置 Rust 的 `$work/bin/one-lsp`。全部测试直接走 stdio。只运行单项时，第一条可加 `--languages kotlin`，循环可只保留一个语言。

```bash
b=integration/benchmark
one="$work/bin/one-lsp"
python3 -B "$b/features.py" --one "$one" --out "$work/features" --rounds 3
for lang in go java kotlin scala rust typescript javascript python c cpp csharp shellscript php; do
  python3 -B "$b/language_probe.py" "$lang" --one "$one" --out "$work/detail/$lang" || exit 1
done
python3 -B "$b/rename_memory.py" --one "$one" --out "$work/rename"
```

`features.py` 的 `--sides one` 可单独核对 One LSP。三次连续跳转命中用来避开项目初始化时的短暂重载，不计性能。按语言、服务和轮次整理输出，`hit` 为通过内容断言，`localAlias` 表示只改本地绑定，`unadvertised` 表示没有声明该能力，`miss` 表示没有得到指定结果。异常返回保留错误码。每个独立的 [cases](cases) 脚本保留相同的跨文件就绪信号，另外检查与该语言有关的结果。每次改名的响应只在内存中验证。只使用自己信任的 `--native` 命令配置。

## 13 种语言的逐工程导航对照

[实测与边界](../../docs/language-performance.md)覆盖 14 个上游修订。13 种语言各有一个真实项目，另有 Scala 2 标准库压力样本。每个样本独立启动，计时不含准备源码、生成工程配置和构建服务。两端使用相同的光标位置和 UTF-16 编码，全程无编辑器。

按[大工程复跑](#大工程复跑)准备一次独立的临时目录、二进制、离线工具链、`b` 和 `ref`。在首次运行 `large_setup.py` 时加上 `--additional-archives`。额外目录需含 [additional_cases.json](additional_cases.json) 中每个键对应的 `<键>.tgz`。下面的脚本从本机已有的 Git 克隆按指定修订生成输入。设置 `CLONES` 指向存放这些仓库的目录，各仓库按上游项目名命名。

```bash
export CLONES
mkdir "$work/additional"
python3 -B - "$b" "$work/additional" <<'PY'
import json, os, subprocess, sys
from pathlib import Path
cases = json.loads((Path(sys.argv[1]) / "additional_cases.json").read_text())
for name, case in cases.items():
    repo = Path(os.environ["CLONES"]) / case["repo"].split("/")[-1]
    out = Path(sys.argv[2]).resolve() / (name + ".tgz")
    subprocess.run(["git", "-C", repo, "archive", "--format=tar.gz",
                    "--output=" + str(out), case["revision"]], check=True)
PY
python3 -B "$b/large_setup.py" --fetch --sources "$work/src" --native "$work/native" \
  --lock "$ref/tokio-Cargo.lock" --sync --additional-archives "$work/additional"
(cd "$work/src/sync" && cargo fetch --locked)
export GOMAXPROCS=2 RAYON_NUM_THREADS=2 GOMEMLIMIT=6GiB
export CARGO_NET_OFFLINE=true GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off npm_config_offline=true
export JAVA_TOOL_OPTIONS="-XX:ActiveProcessorCount=2 -Xmx4608m -Duser.home=$HOME"
unset GOWORK
probe() {
  python3 -B "$b/single_memory.py" --one "$one" --sources "$work/src" --native "$work/native" \
    --wait 3 --check-references "$@"
}
probe --out "$work/paired" --edit-pairs 50 --projects go sync ts js c cpp java kt flask monolog Dapper bats-core
probe --out "$work/scala3" --edit-pairs 50 --open-pair --projects parsers
probe --out "$work/scala2" --side one --projects scala
python3 -B "$b/navigation_report.py" "$work"/{paired,scala3,scala2}/results.jsonl
```

- 使用 Bash。Unix socket 路径有限，临时目录应较短。用 `--side native` 或 `--side one` 可以分开测量，输出目录需各自独立。复测单个项目时只传它的键。
- Dotty 需要 `ONE_LSP_BENCH_DOTTY`，见下方的工具链清单。Scala 3 对照两端都先打开声明和调用文件。Dapper 的原生副本只复制 C# 源文件，使用 .NET 10 SDK 的离线工程。准备程序不会运行上游 sbt、MSBuild 或 Gradle 脚本。
- 新建和重启复用两轮都检查声明和调用方。One LSP 的反查还逐次核对[第一组](navigation_cases.json)和[扩展组](additional_spans.json)的全部位置指纹，包含重复项。只有两边首轮和重复查询的指纹相同，报告才标记位置相同。基线来自固定样本，仍可能漏掉未覆盖的语言语义。
- Abseil 的历史样本保留全部 10 处位置。[当前构建配置](large_cases.json)选择其中 8 处，另外 2 处属于未启用的平台分支。`single_memory.py` 先核对生效位置的指纹，再用 `inactiveReferences` 分别记录两处停用分支的检查次数与返回次数。编辑和恢复后均从头文件原型反查，任何停用位置出现在结果中都会使检查失败。
- 未保存编辑与撤销在复用轮的导航采样之后进行。每轮移除一个调用，验证只少这个位置，再恢复并检查加载数不增长。采样峰值是每次撤销后的 RSS 最大值。Go 存活堆反映最近一次 GC 结束时的状态。

要复跑 Kafka 长测及 Rust 的补充测试，可在上述环境中执行下面的命令。Rust 释放测试使用仓库锁定的 Node.js 测试依赖，直接连接本机二进制。未设置轮数时默认循环 4 次。

```bash
probe --out "$work/kafka-long" --side one --edit-pairs 500 --projects java
probe --out "$work/kafka-3000" --side one --edit-pairs 1500 --projects java
python3 -B "$b/bench.py" --one "$one" --languages rust --sides one native \
  --rounds 5 --timeout 60 --out "$work/rust-alternating"
mkdir "$work/rpc"
cp integration/package{,-lock}.json "$work/rpc/"
npm --prefix "$work/rpc" ci --offline=false --ignore-scripts --no-fund --no-audit
LSP_BINARY="$one" NODE_PATH="$work/rpc/node_modules" ONE_LSP_TEST_RUST=1 \
  ONE_LSP_TEST_MEMORY=1 ONE_LSP_RUST_MEMORY_CYCLES=12 \
  node --test --test-name-pattern='Rust database release' --test-timeout=180000 integration/test/semantic.test.js
LSP_BINARY="$one" NODE_PATH="$work/rpc/node_modules" node --test integration/benchmark/rust_idle.cjs
```

## Kubernetes 引用校验

用[大工程复跑](#大工程复跑)中的 Kubernetes v1.32.0 源码和本地二进制。每个命令使用独立的新输出目录。第一轮创建缓存，第二轮重启服务并沿用缓存。输出目录需足够短以容纳 Unix socket 路径。

```bash
export GOMAXPROCS=2 GOMEMLIMIT=6GiB RAYON_NUM_THREADS=2
python3 -B "$b/go_references.py" --one "$one" --root "$work/src/go" --out "$work/go-refs"
python3 -B "$b/go_references.py" --gopls --root "$work/native/go" --out "$work/go-native"
```

默认先跳转再反查。One LSP 支持用 `--entry caller` 或 `--entry declaration` 直接从调用点或声明查询。用 `--rounds 1` 只跑新建缓存的一轮。`results.jsonl` 记录首次和重复查询耗时，One LSP 还记录加载文件和保留包数。采样的导航峰值在额外的编辑和其他函数查询之前结束。

[样本](go_reference_cases.json)固定了 Linux amd64 上 gopls 0.25.0 返回的 8 组结果。脚本对工作区相对路径和从 1 起算的 UTF-16 起止位置排序，保留重复项，校验数量与 SHA-256。用 One LSP 打开调用文件时默认还会验证一次未保存编辑及撤销。加上 `--entry caller --rounds 1 --edit-pairs 500` 可复测 1,000 次变更。脚本逐次核对引用，记录 RSS、最近一次 GC 存活堆、缓存包数与估算字节数，并在缓存计数变化时失败。详见[测量报告](../../docs/go-references.md)。

## 单客户端逐项内存对照

按[大工程复跑](#大工程复跑)准备工具链、源码副本及锁定的依赖。先完成环境配置，使用全新的输出目录。测试脚本一次只启动一个服务，默认依次测 Kubernetes、Kafka、VS Code 源码。可以用 `--projects go` 单独比较 gopls，或用下面的命令运行全部项目。

```bash
export GOMAXPROCS=2 GOMEMLIMIT=6GiB RAYON_NUM_THREADS=2
export JAVA_TOOL_OPTIONS="-XX:ActiveProcessorCount=2 -Xmx4608m -Duser.home=$HOME"
python3 -B "$b/single_memory.py" --one "$one" --sources "$work/src" \
  --native "$work/native" --out "$work/single" --projects go java ts js cpp c rs kt
```

每个项目都在新进程中先跑 One LSP 和原生服务，然后倒序各重启一次，沿用各自上轮的缓存目录。两边使用同一份调用点清单。跳转未命中预期声明、反查遗漏指定调用点或 One LSP 启动了子进程都会导致测试失败。结果追加到 `results.jsonl`，标准错误单独保存在项目目录。

`replyBytes` 是反查响应时的进程树 RSS，`idleBytes` 是保持文件打开、停止发起查询后再等 5 秒的读数，`peakBytes` 覆盖启动至等待结束。通过 `--wait` 可以更改等待秒数。服务器在这段时间仍可能运行后台任务。[单工程实测](../../docs/memory-single.md)列出了各阶段的结果和限制。

对 VS Code、Kafka、webpack 和 Ktor，可以追加[逐位置回归和耗时对照](../../docs/navigation-performance.md)。运行以下命令会验证 One LSP 与[改动前的引用范围](navigation_cases.json)一致，包括相对路径和 UTF-16 起止坐标。服务空闲后再查一次，One LSP 还要从原调用点反查得到相同结果。原生服务检查指定的调用点是否存在，另外记录两次查询的结果指纹，便于查看差异。用 `--side one` 或 `--side native` 可只测一方，输出目录必须是新目录。

```bash
python3 -B "$b/single_memory.py" --one "$one" --sources "$work/src" \
  --native "$work/native" --out "$work/nav" --projects ts java js kt --check-references --edit-pairs 250
```

`--edit-pairs 250` 在 One LSP 复用缓存的导航测量结束后，再发送 500 次未保存改动和反查。每次只更改一个调用点，验证其位置确实消失、撤销后恢复，并检查加载文件数。输出保留每次撤销后的进程 RSS、最近一次 GC 的存活堆和 GC 次数。省略该选项可只测导航。

要在刚才的 Kubernetes 缓存上追加一次 30 秒观测，可以从仓库根目录运行下面的脚本。它复用已有的两个服务目录，另存日志和结果。

```bash
PYTHONPATH="$b" python3 -B - "$work" <<'PY'
import json, sys
from pathlib import Path
from types import SimpleNamespace
from single_memory import run
root = Path(sys.argv[1]).resolve()
args = SimpleNamespace(one=root / "bin/one-lsp", sources=root / "src", native=root / "native",
                       out=root / "single", wait=30)
with (args.out / "go30.jsonl").open("x") as results:
    for side in ("one", "native"):
        print(json.dumps(run(args, "go", side, "reuse30")), file=results, flush=True)
PY
```

Tokio 的类型检查补测使用下节的 `large.py`，两边分别指定 `--projects rs`、`--push-wait 30`、各自的新输出目录和源码副本。原生服务需指定 `--sides native`。这项补测包含编辑和诊断，单独记录。

## 多客户端内存对照

[内存实测](../../docs/memory.md)使用下节相同的固定版本、工具链及 `large_setup.py` 目录。安装好 [native.json](native.json) 中的 JDT LS、typescript-language-server 和 gopls。下节准备好 `work`、`b` 和 `one` 后，在仓库根目录执行下列命令。保留工具链缓存，为原生服务新建 XDG 缓存目录。复用该目录并更改输出目录可测试缓存复用。

```bash
export GOMAXPROCS=2 RAYON_NUM_THREADS=2
export JAVA_TOOL_OPTIONS="-XX:ActiveProcessorCount=2 -Xmx4608m"
XDG_CACHE_HOME="$work/cache-native" python3 -B "$b/large_native_sessions.py" \
  --sources "$work/native" --out "$work/parallel-native"
python3 -B "$b/large_session.py" --one "$one" --sources "$work/src" \
  --overlap --open-ts-declaration --out "$work/observe-off"
python3 -B "$b/large_session.py" --one "$one" --sources "$work/src" \
  --overlap --open-ts-declaration --observe --out "$work/observe-on"
go test -run '^$' -bench '^BenchmarkMemory(Request|Sample|Definition)$' -count=7 -benchtime=450ms -benchmem ./internal/server
```

原生客户端按 A 的 Java、A 的 TypeScript、B 的 TypeScript、B 的 Go 依次启动，并保持此前服务在线。每次采样递归读取所有服务的进程树，同一个 PID 在该次采样中只计一次。原生一侧在双客户端完成编辑隔离检查后结束。One LSP 还检查断连和最后一个引用的释放。运行前确保有足够内存，实测原生组合接近 10 GiB。单次耗时受并行任务及缓存影响。

## 大工程复跑

[大工程报告](../../docs/large-projects-0.22.md)对应 [8 个固定版本](large_cases.json)，覆盖 Go、Java、TypeScript、JavaScript、Kotlin、C、C++、Rust。下方以 Linux 和 Python 3.12 为例。在 One LSP 仓库根目录执行，使用新建的临时目录。需要配好本仓库的 Go、C、Rust 构建环境。准备阶段会下载上游源码及依赖。测试阶段使用独立源码副本，通过协议发送未保存的编辑。

```bash
set -eu
work=$(mktemp -d)
b=integration/benchmark
ref=$b/results/0.22.0-large-linux-x64
python3 -m venv "$work/venv"
. "$work/venv/bin/activate"
python3 -m pip install psutil==7.2.2
rustup component add rust-src
export RUST_SRC_PATH="$(rustc --print sysroot)/lib/rustlib/src/rust/library"
ONE_LSP_RUST=1 ONE_LSP_RUSTC=0 ./scripts/build-server.sh "$work/bin"
one=$work/bin/one-lsp
export CARGO_HOME="$work/cargo" CARGO_TARGET_DIR="$work/target"
python3 -B "$b/large_setup.py" --fetch --sources "$work/src" \
  --lock "$ref/tokio-Cargo.lock" --stats "$work/counts.json" --sync --native "$work/native"
(cd "$work/src/rs" && cargo fetch --locked --target x86_64-unknown-linux-gnu)
export GOMAXPROCS=4 GOMEMLIMIT=6GiB RAYON_NUM_THREADS=3
export CARGO_NET_OFFLINE=true GOPROXY=off GOSUMDB=off GOTOOLCHAIN=local npm_config_offline=true
unset GOWORK
export GRADLE_USER_HOME="$work/gradle" MAVEN_REPO_LOCAL="$work/m2" ONE_LSP_CACHE="$work/repo-cache"
python3 -B "$b/large.py" --one "$one" --sources "$work/src" --out "$work/cold" \
  --projects java kt ts js c cpp go sync rs
python3 -B "$b/large_audit.py" --one "$one" --sources "$work/src" \
  --cache "$work/cold" --out "$work/checks"
python3 -B "$b/large_session.py" --one "$one" --sources "$work/src" --out "$work/clients"
python3 -B "$b/large_session.py" --one "$one" --sources "$work/src" --out "$work/multi" --overlap
python3 -B "$b/large_check.py" --strict --cold "$work/cold/results.jsonl" --audit "$work/checks/audit.jsonl"
```

`--fetch` 也可以换成 `--archives 目录`，读取以项目代号命名的 git 归档，例如 `ts.tgz`、`java.tgz`，要求包含提交号。准备脚本会验证提交和调用位置。用 `--projects go` 可单独复跑 Kubernetes。完整回归检查需要所有项目和两套 Tokio 配置。各输出路径必须尚不存在。Unix socket 路径过长时缩短工作目录路径。

在 curl 和 Abseil 中，两个服务先打开相同的实现文件并等待文档符号请求完成，随后在相同的调用位置查询定义和声明。首次调用耗时包含上述准备。定义必须唯一指向源文件函数体，声明必须唯一指向头文件原型。反向引用从头文件原型发起。输出的 `navigation` 记录编译参数、光标及原始返回位置，使用从 1 开始的 UTF-16 行列。旧版报告沿用当时的测量口径。

`large.py` 和 `large_audit.py` 默认使用 `--profile configured`。两侧共享 [固定参数](large_cases.json)。curl 的可选功能使用 `USE_LIBRTMP`、`HAVE_GSSAPI` 和 `USE_OPENSSL`，同时取消 `CURL_DISABLE_FTP`。改用 `--profile default` 会省略这四项，另有七个调用点应为空。Abseil 使用 Linux 分支，另外两个互斥平台的调用必须为空。审计会打开同一组调用文件，返回位置多余、重复或偏移都会被识别。单独检查 C 和 C++ 时，三个脚本均可传 `--projects c cpp`。原生服务的审计和检查使用 `--side native`，首次调用脚本使用 `--sides native`。

`--strict` 要求 9 组首次跳转、5 次热查、引用、注入错误和清除都成功，逐点核对原有的 220 个调用和 94 个干扰项。在上述 Linux 配置下，两个未启用的调用按反例核对。还要验证两套 Tokio 配置的原文无错误、改动触发 E0308、反查数量正确，并核对 sync 的完整位置集合。去掉此参数只检查相对 0.22.0 已有成功项是否退化。参见[本轮数据和未覆盖项](../../docs/lsp-parity.md)。要单独复查 Rust 的会话释放，在 `large_session.py` 命令中换一个新的输出目录并加上 `--projects rs --rounds 8 --edits 6`。

按下文准备好原生服务后，可继续运行对照组。Kafka 副本生成 Eclipse source path。Kafka 和 Ktor 副本禁用 Gradle wrapper。为 Kotlin 指定独立的用户目录和标准库路径。

```bash
export JAVA_TOOL_OPTIONS="-XX:ActiveProcessorCount=4 -Xmx4608m -Duser.home=$HOME"
python3 -B "$b/large.py" --one "$one" --sources "$work/native" --out "$work/native-run" \
  --sides native --projects ts js java kt cpp c sync rs go
python3 -B "$b/large.py" --one "$one" --sources "$work/native" --out "$work/longer" \
  --sides native --projects kt --push-wait 105
```

`large_check.py` 检查每个已通过的跳转、反查、干扰项和主调用的诊断是否退化，并对 One LSP 采到多个进程的情况报错。检查允许修好已知漏报。位置数组是相对路径、从 1 开始的行、从 1 开始的 UTF-16 列。positive 和 negative 数组依次为样本数、目标出现在定义结果中的次数、调用点出现在目标引用中的次数。反例期望后两项都为零。延迟和 RSS 不设跨机器的固定门槛。双客户端脚本会在版本串扰、错误释放或进程数异常时失败。

## 复跑

使用 macOS 或 Linux、Python 3.10+ 和 psutil。在仓库根目录执行以下命令。仅跑已安装的对照组时，可传入多个 `--languages`。

```sh
work=$(mktemp -d)
python3 -m venv "$work/venv"
. "$work/venv/bin/activate"
python3 -m pip install psutil==7.2.2
python3 -B -m unittest discover -s integration/benchmark
rustup component add rust-src
export RUST_SRC_PATH="$(rustc --print sysroot)/lib/rustlib/src/rust/library"
ONE_LSP_RUST=1 ./scripts/build-server.sh "$work/bin"
python3 -B integration/benchmark/bench.py --one "$work/bin/one-lsp" \
  --out "$work/small" --rounds 3 --languages go rust
python3 -B integration/benchmark/report.py --check-one "$work/small/results.jsonl"
```

`--check-one` 对 One LSP 的功能命中和采样进程数做断言，适用于内置 Rust 构建。查看轻量构建的原始统计时去掉它。去掉 `--languages go rust` 可运行全部 13 种语言。只看 One LSP 可用 `--sides one`。每次指定一个新的结果目录，脚本拒绝覆盖已有 JSONL。每轮使用新文件夹和新进程，构建工具及系统缓存可能复用。原生服务路径来自 [native.json](native.json)，可用 `--native 文件名` 替换。配置中的 argv 是本机执行命令，需自行确认来源。占位符 `{root}` 指样例源码目录，`{state}` 是本次试验的状态目录。标准错误单独写到输出目录，可能包含机器路径，不应直接对外发布。

### 本轮软件与构建设置

| 语言 | 参照实现 | 环境 |
| --- | --- | --- |
| Go | gopls 0.25.0 | Go 1.27.5，样例模块 go 1.24.0 |
| Rust | rust-analyzer 1.100.1 | Rust 1.100.1，双方用同一 rust-src，打开实验诊断，保留原生服务的后台检查 |
| TypeScript、JavaScript | typescript-language-server 6.1.0 | TypeScript 5.9.3，JavaScript 使用 JSDoc 与 @ts-check |
| Python | Pyright 1.1.414 | 函数有类型注解 |
| C、C++ | clangd 19.1.7 | 禁用后台索引，C17 加整数转换报错，C++17 |
| C# | OmniSharp 2.0.0 | .NET SDK 10.0.405，计时前从本地 SDK 恢复无外部包的工程 |
| Java | Eclipse JDT LS 1.64.0 | Temurin 25，Eclipse Java 工程，每轮独立数据目录 |
| Kotlin | fwcd kotlin-language-server 1.3.13 | JDK 21，classpath 脚本返回 kotlin-stdlib-2.1.0.jar 绝对路径 |
| Scala | Scala 3 Language Server 3.3.8 | JDK 21，.dotty-ide.json 指向本地 Scala 运行库 |
| PHP | Intelephense 1.18.5 | strict_types=1 |
| Shell | bash-language-server 5.8.1 | ShellCheck 0.10.0 在 PATH |

以上服务和 SDK 需事先安装到 PATH，测试工具不会代为安装。Kotlin 对照组需设置 `~/.config/kotlin-language-server/classpath` 可执行脚本，建议用单独的测试 HOME。Java 的 jdtls 可通过单独的启动脚本设置 JAVA_HOME。Scala 对照组使用 `{dotty}` 传入服务器类路径，装有 Coursier 时可按下例准备。

```sh
export ONE_LSP_BENCH_DOTTY="$(cs fetch --classpath org.scala-lang:scala3-language-server_3:3.3.8)"
```

本轮使用本地 Maven 副本，另补入 LSP4J 0.6.0、LSP4J JSON-RPC 0.6.0、Gson 和 Jackson Core 2.15.1。Dotty 需要可直接加载的 Scala 库 JAR。缺少某种运行环境会留下失败记录。Kotlin 的 JetBrains 发行包下载受限，Scala Metals 的 BSP 构建导入未跑通。这两个服务未进入对照表。

## 判定和边界

- [样例](fixtures.py)由两个源文件和必要的构建元数据组成。先打开声明和调用者，再从调用点查定义。结果需要命中声明 URI、行和标识符位置。允许覆盖该位置的同行范围。引用从声明反查，要求结果中含调用点。没有检查每一条额外返回值。
- 首次定义从创建进程前开始，包含初始化和异步索引等待。原生服务若未就绪可间隔 100 ms 重试，默认等待 25 秒。One LSP 有序处理已提交的请求，首次未命中即记录。首次成功后连续请求 5 次，全部命中才记重复定义的中位数。引用只请求一次。
- 未保存修改把 `7` 改成字符串。Shell 改用多余的右括号。使用拉取诊断或订阅推送，仅统计预期行的类型错误或相应 Shell 语法错误。匹配包含错误级别、错误码排除和消息关键字，属于针对当前样例的判定。随后撤销修改，等待原错误消失并且无其他错误。推送有版本号时必须匹配，无版本号的推送无法完全排除到达顺序的影响。拉取和推送的结果包含各自的调度策略。
- 额外请求检查悬停中的符号名、非空参数信息、覆盖光标的选区和高亮，以及声明文件的符号名。只请求服务在初始化时声明的能力。Shell 没有同类参数列表。未命中只说明这一协议输入没有通过，不能直接推断服务不支持该功能。
- 每 20 ms 采一次父进程与可见后代的 RSS，关键步骤也采样。相加可能重复计算共享页，会漏掉采样间隔内退出的进程。CPU 时间累计每个 PID 最后采到的用户态与内核态用时。没有计入客户进程、测试夹具准备和关闭开销。脚本先请求 shutdown 和 exit，再回收本次启动的进程组。一次峰值不能用来判断内存泄漏。
- 结果保留各轮的 `failure`、`attempts`、`capabilities`、`analysis`、诊断样例和 `probes`。汇总脚本只计算命中的延迟，标出不完整的轮数。各实现的语义工作量不同，尤其是 Rust 的首次跳转与首次类型诊断。
