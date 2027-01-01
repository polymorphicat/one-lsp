# 只读修订快照

本文介绍已支持的只读目录快照。0.16 的加载行为和状态消息见[本地 Git 工作区的按需加载](on-demand-loading.md)。

在 One LSP 仓库运行 `./install.sh` 安装服务端，需要 Go 1.26+ 和 C 编译器。脚本会在临时目录中启动两份独立的语言服务验证双修订导航，然后将程序安装到当前用户目录。成功时会输出以下自检结果。

```text
PASS  Snapshot V1 a.ts (0,16)  V2 a.ts (1,16)  UTF-16  references
```

同时使用 VS Code 时，可从 [One Code](https://github.com/polymorphicat/one-code/tree/dev) 运行 `./install.sh` 安装单个扩展。后续执行 `./install.sh --server-only` 仅更新全局服务。

0.20 起，固定 Git 清单的宿主可协商 `referenceCoverageVersion: 1`，通过 `oneLsp/referencesWithCoverage` 取得与同次查询绑定的覆盖信息。单文档诊断使用标准 `textDocument/diagnostic`。详见[结果解释和只读边界](diagnostics.md)。界面展示需宿主接入。

## 使用共享服务

支持共享服务的本机客户端可以连接只读快照套接字。用以下命令检查安装和服务状态。

```sh
server="$HOME/.local/share/one-lsp/one-lsp"
"$server" --self-test
"$server" service status
```

首次查询前 `running` 可以为 `false`。同时打开编辑器和评审中的代码，执行一次跳转。此时 `pid` 应与 VS Code 底栏详情中的进程一致，`workspaceSessions` 与 `snapshotSessions` 分开计数。

- 服务使用私有 Unix 套接字。客户端仅连接 `~/.local/share/one-lsp/run/snapshot.sock`。未运行时，通过默认可执行文件的 `service ensure` 启动服务，等待成功后连接。不要把评审目录用作发现入口、服务工作目录或可执行文件来源。
- 服务端按入口固定会话模式。快照每条连接只接受一个根，不接入编辑器索引池、磁盘缓存、构建导入或 RPC。服务不解释评审授权，客户端每次查询都应检查授权和修订。进程内隔离依赖适配器和服务端遵守协议。同一系统用户的本机程序可访问该用户的套接字，需要进程级隔离时使用独立 stdio 或单独的系统用户。
- 不同修订可同时使用独立连接。客户端应限制空闲连接数量和时间，断线后重新初始化并核对修订，再决定是否重试。

## 获取独立进程的启动参数

| 安装途径 | 默认发现入口 |
|---|---|
| One LSP 的 `./install.sh` 或两个仓库的 `./install.sh --server-only` | 有 |
| One LSP 扩展 | 首次在可信工作区打开支持的文件时复用本机服务端，缺少时默认询问是否下载到共享目录。其他应用需要自行配置非默认路径 |
| `go build` 或自选目录 | 使用自定义可执行文件的绝对路径调用 `--snapshot-command`，显式配置结果 |

执行以下命令可取得独立快照服务的启动参数。

```sh
"$HOME/.local/share/one-lsp/one-lsp" --snapshot-command
```

`--snapshot-command` 成功时退出码为 0，stdout 只含一行 UTF-8 JSON 字符串数组，失败时退出码非零且原因写入 stderr。示例输出如下。

```json
["/Users/yourname/.local/share/one-lsp/one-lsp","--stdio","--snapshot"]
```

客户端应将结果直接作为参数数组启动进程，保留路径中的空格和非 ASCII 字符。不要把 JSON 作为 shell 命令执行。

## 客户端接入约定

- 一个会话只接受一次成功的 `initialize`，只绑定一个只读根。收到 `initialized` 后可连续查询定义、声明、类型定义、实现和引用。客户端只在授权范围、仓库、不可变修订、快照内容和服务配置全部一致时复用。不同版本可以并行使用独立连接，显示结果时请再次核对请求 ID、修订和 URI。
- 同一连接可有多个在途请求，每个请求 ID 必须唯一。修改和查询由单个工作线程按顺序执行，队列容量为 64。取消或超时可能先于旧请求返回。客户端宜限制并发，避免队列满后新消息和取消通知排队。
- 查询取消或超时只结束该请求，会话仍可复用。初始化失败、管道断开、进程退出、版本或授权变更时应放弃会话。闲置和撤权时由客户端主动关闭，并在本次连接关闭后清理临时目录。请传本机实际的 `processId`，即使管道被其他进程继承，服务端也能检测客户端退出。省略或传 `null` 时依赖标准输入关闭或正常退出协议。
- 在套接字与 stdio 上使用相同的 LSP 3.17 消息格式。每条消息是 `Content-Length: <UTF-8 字节数>\r\n\r\n` 后接 JSON-RPC 2.0 内容。stdout 仅输出协议帧，日志到 stderr。位置是从零开始的行号和 UTF-16 码元列号。
- 请求 `initialize` 时提供绝对本地 `file:///…` 根 URI。目录可以只读，无需 Git。初次扫描完成后返回能力，客户端再发送 `initialized` 通知。`textDocument/didOpen` 提供全文，包括仅在内存中存在的源文件。`didChange` 采用全文同步并递增 version。`didClose` 丢弃覆盖，恢复原快照文件。目录在会话期间应保持不变。
- 使用 `textDocument/definition`、`textDocument/declaration`、`textDocument/typeDefinition`、`textDocument/implementation` 和 `textDocument/references`。这些查询可能返回多个位置。查引用时显式给 `context.includeDeclaration`。用 `$/cancelRequest` 传原请求 id 取消。收到 `shutdown` 的空结果后再发 `exit`。
- 每个请求默认限时 30 秒，含队列等待和初始化扫描。使用独立 stdio 时可在 argv 末尾加 `"--request-timeout=90s"`。取消或超时会结束该请求的回复，正在解析的单个文件或类型检查可能仍需运行一段时间。初始化超时建议用更长时限重新初始化该修订的会话。

| 情况 | 结果或 JSON-RPC error.code |
| --- | --- |
| 已查询，无匹配 | `[]` 或 `null` |
| 不支持的源码扩展名 | `-32004 unsupportedLanguage` |
| 尚未初始化、未发 initialized 或初始扫描失败 | `-32002 indexNotReady` |
| 取消 | `-32800 requestCancelled` |
| 超时 | `-32001 requestTimeout` |
| 无效根、根外文档或排除路径 | `-32602` |
| 未实现的方法 | `-32601` |

通知无响应。无效的打开或更新通知会记录到 stderr。文件类型由 URI 的扩展名决定。

### 按需加载和本地 Git

在 `initializationOptions` 中设置 `{"indexMode":"onDemand","status":true,"indexStatusVersion":1}`。订阅、补读和覆盖的含义见[状态协议](on-demand-loading.md)。仅当服务确认 `experimental.oneLspSnapshotFiles`，且快照中的原文与本次修订一致，才可省略逐个发送的 `didOpen`。索引进度与文件读取能力独立协商。

可选的 Native 适配器支持同时提供 `snapshotRootUri` 和 `gitBlobs`，其中 `gitBlobs` 是从相对路径到提交内 Git blob ID 的映射。只传入授权的普通源码和需要的配置。可包含 `go.mod`、`go.work`、`Cargo.toml`、TypeScript 或 Dart 工程配置和根目录的 `compile_commands.json`。使用 `rootUri: null` 且不发送工作区目录，防止旧服务忽略约束。检查 `capabilities.experimental.oneLspGitBlobs`。服务端通过原目录句柄读取文件，核对 Git SHA-1 或 SHA-256 对象 ID。仅在匹配后解析。固定清单拒绝文档覆盖和清单外的查询。文件缺失或版本不匹配时返回 `-32003 snapshotVersionUnavailable`。不执行 Git、构建脚本或网络请求。

本地适配器必须自行核对目录、提交、MR 修订和授权，限制可见路径，提供正确版本的原文，在授权到期时关闭连接。不可将宿主路径传给远程浏览器。该路径用于明确授权的本机 Git 工程，授权策略由宿主负责。

### 跳转目标和版本

接口调用处，转到定义通常指向接口方法，转到实现可返回多个具体方法。C/C++ 的声明和实现也可能分属头文件和源文件。不要将第一个命中当成完整结果。客户端应保留全部目标和对应的修订信息。固定清单不接受编辑。切换版本时应建立新会话，不能把新文本发给旧会话。若取得 `-32003`，应恢复清单指定的字节后重试，或用新的文件清单建立另一条连接。

内置 Rust 分析启用时，快照只用本次提供的源码与 Cargo 清单构建会话内的分析数据。它不读取用户的 Rust SDK、Cargo 注册表缓存或其他工作区。引用清单外部依赖的类型可能没有可用目标。快照不自动取回外部 JAR 或源码，工作区中的 RPC 规则也不参与解析。

[跳转用例](../bench/navigation/README.md)在普通工作区、允许内存覆盖的目录快照、固定 Git 清单的快照中分别验证按需加载和预加载。[版本校验测试](../internal/server/snapshot_navigation_test.go)覆盖未列入清单的实现、恢复不匹配的依赖、重试同一请求以及会话关闭。

### 可运行的双修订用例

`--self-test` 会创建并清理两个不含 .git 的临时目录。也可以在自己的适配层按以下步骤复现。

1. 两个目录均有 `a.ts` 和 `b.ts`。V1 的 `a.ts` 内容如下。V2 在其最前面插入 `// V2` 和一个换行。

   ```ts
   export function greet(name: string) { return name }
   ```

2. 两个目录的 `b.ts` 在磁盘上只有 `// base`。分别用自己的 URI 发送 `didOpen` 覆盖全文。

   ```ts
   import { greet } from "./a";
   const icon = "😀"; greet("demo");
   ```

3. 对两个 `b.ts` 发送 `definition`，`position` 取 `{"line":1,"character":19}`。预期 V1 跳到本修订 `a.ts` 的 `(0,16)`，V2 跳到本修订 `a.ts` 的 `(1,16)`。查询 `references` 时，两次都应包含 emoji 后的调用。只有 `includeDeclaration: true` 时才包含 `a.ts` 中的声明。

### 语言和范围

- 0.18 起，快照服务还支持 JavaScript（含 JSX）、Python、C、C++、Rust、C#、PHP、Shell 的定义和引用。见[文件扩展名、依赖和限制](navigation.md)。宿主应提供对应修订的文件并选择支持的文件类型。此处说明服务端能力，界面由宿主独立接入。

- TypeScript、TSX、MTS、CTS 支持基础作用域、声明、相对路径导入、别名和部分重导出。复杂成员或包导入可能没有跳转结果。类型诊断范围见[配置与限制](diagnostics.md#typescript-和-javascript)。
- Go 使用标准库解析及类型检查，支持同一快照内的 Go 模块。Java、Kotlin 支持同一快照的源码跳转。只读模式不加载外部 SDK、Go 模块缓存、JAR、构建工具或 RPC 部署配置。
- 扫描限定在提供的根目录内，跳过符号链接及 `.git`、`build`、`target`、`node_modules` 等目录。单文件上限 8 MiB。不写回项目。当前需要真实的本地根目录，支持通过打开文档补充内存内容，尚无远程虚拟文件系统协议。

## 从源码构建

在完整源码包的 `one-lsp` 根目录使用 Go 1.26+ 和 Xcode Command Line Tools。

```sh
./install.sh --server-only
"$HOME/.local/share/one-lsp/one-lsp" service status
```
