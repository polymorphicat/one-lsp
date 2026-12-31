# 跨服务调用导航

One LSP 0.6 用三类信息建立一条可解释的调用关系。

- 源码注释或外部配置回答“哪个调用发出了什么请求”。HTTP 用方法和路径定位操作，gRPC 用完整方法名。
- 部署配置回答“这个调用方在哪个环境里访问哪个服务”。同名环境变量可以在不同服务中有不同值。
- 源码索引回答“这个服务里谁处理该操作”。Spring MVC 复用路由索引，其他服务可以在处理函数上标注。

三项都能唯一确定时，编辑器才提供远端跳转。调用图表示当前配置下的静态关系，无法证明某次请求真实到达了该实例。

## 选源码注释还是外部配置

建议先在 `.one-lsp/rpc.json` 定义服务目录和部署环境，再按调用点选择一种方式。已有项目可以先试外部配置。对频繁重构、同一个函数里反复使用相同客户端的代码，优先用紧邻调用的注释。Spring MVC 能自动发现的路由无需手写服务端标注。

| 关注点 | 源码注释 | 外部文件 |
| --- | --- | --- |
| 适用场景 | 自有业务代码、多个相同调用需要分别标注 | 第三方库、生成代码、只读源码、集中维护 |
| 定位依据 | 下一非空行的真实调用或声明 | 服务边界、函数全名、调用表达式 |
| 移动代码 | 让注释跟着调用一起移动 | 插入行、移动文件仍有效，前提是所在服务和符号名不变且没有绑定 `file` |
| 重命名 | 客户端变量改名通常无影响，`at` 需同步检查 | 函数、类、包或显式接收者改名后需更新规则 |
| 重复调用 | 可逐行标注，同行可用 `at catalog.get` | 单个函数内必须唯一，重复时提示歧义 |
| 团队审查 | 与代码一起评审 | 独立评审，建议和对应服务的源码版本一起维护 |

两种方式复用同一套地址解析、反向引用和调用层次。**通常每个调用点只写一次**。调用和处理函数可以用不同方式标注。部署的 DNS 名、端口或环境变量值尽量留在清单和环境设置里，代码或绑定只引用 `env:变量名`。

## 纯外部配置

打开 [examples/rpc-external](../examples/rpc-external) 可验证全程不含 RPC 注释的业务代码。沿用下文的 `.one-lsp/rpc.json` 和 `deployment.yaml`，在同级的 `.one-lsp/rpc-bindings.json` 写入以下规则。文件存在时自动加载，无需在主配置中登记。

```json
{
  "version": 1,
  "calls": [
    {
      "service": "shop/checkout",
      "caller": "checkout.Lookup",
      "call": "http.Get",
      "operation": "GET /items/{id}",
      "via": "env:CATALOG_URL"
    },
    {
      "service": "shop/catalog",
      "caller": "shop.Catalog.item",
      "call": "pricing.quote",
      "operation": "grpc /shop.Pricing/Quote",
      "via": "env:PRICING_ADDR"
    }
  ],
  "handlers": [
    {
      "service": "billing/pricing",
      "handler": "pricing.Server.Quote",
      "operation": "grpc /shop.Pricing/Quote"
    }
  ]
}
```

第一条规则从 `shop/checkout` 中的 `checkout.Lookup` 找出唯一的 `http.Get`，读取调用方的 `CATALOG_URL` 并定位 Spring 路由。第二条从 `shop.Catalog.item` 的 `pricing.quote` 到达 Go 的 `pricing.Server.Quote`。这套配置不会修改业务代码。

| 字段 | 含义 |
| --- | --- |
| `service` | 声明所在服务的 `namespace/name`，例如 `shop/checkout`。省略命名空间的服务写 `default/服务名`。 |
| `caller` 或 `handler` | 精确区分大小写。Go 用 `包名.函数` 或 `包名.接收者类型.方法`，忽略指针和类型参数。Java、Kotlin 用 `包名.类名.方法`，Kotlin 顶层函数用 `包名.函数`。 |
| `call` | 调用在源码中的写法，去掉括号。优先写 `catalog.get` 等简单的点分表达式，导入别名使用源码拼写。裸名 `get` 会匹配该函数内所有同名调用。 |
| `operation` | HTTP 方法和路径，或 gRPC 完整方法名。客户端和处理端的规则与注释相同。 |
| `via` | 仅在 `calls` 中必填。可以引用环境变量、固定端点或明确的目标服务。 |
| `arity` | 可选。限定 `caller` 或 `handler` 声明的形参数，不含接收者。对 `fun load(id: Long)` 填 `1`，与里面调用的参数个数无关。 |
| `file` | 可选。相对该服务的 `root`，例如 `src/main/java/shop/Client.java`。使用正斜杠。只过滤已索引的源码，不加载其他路径。 |

先唯一定位声明，再在声明内部唯一定位调用。不会用行号、出现次序、正则文本搜索或运行时猜测。调用接收者按语法拼写匹配，不追踪变量运行时指向。对 `factory().get()` 可以在函数内唯一时使用 `get`。同文件、同名、同参数个数的重载或多次相同调用仍无法区分时，优先用局部注释。外部文件只需包含实际使用的 `calls` 或 `handlers` 数组。

### 混用与迁移

1. 在带注释的工程运行 **One LSP: Preview RPC Bindings from Comments**。编辑器打开未保存的 JSON 草稿。命令只导出当前工作区根目录的注释，保留 `env:NAME` 等源码表达式，不导出解析出的环境变量值。
2. 预览会尝试省略 `file` 和 `arity`，必要时才添加，并用正式匹配逻辑验证能否回到原声明和调用点。无法验证的注释会跳过，原因在 **One LSP RPC** 输出面板。该检查只证明源码定位一致，目标地址与操作仍需用 **One LSP: Show RPC Links** 核对。
3. 审查草稿，合并到 `.one-lsp/rpc-bindings.json` 后保存。VS Code 对两个 JSON 文件提供字段补全和结构校验。预览不会覆盖已有外部规则，也不会删除注释。
4. 打开 **One LSP: Show RPC Links** 检查结果。来源 `both` 表示同一物理调用点有两种描述。操作与 `via` 一致时，只产生一条边。即使两个端点当前解析到同一服务，`via` 写法不同仍视为冲突，暂停该点的远端跳转，避免切换环境后误连。验证后可以删掉已经迁出的注释，来源将变成 `external`。
5. 同一个操作指向两个不同处理函数时保留歧义。同一个处理函数可明确承接多个操作。无效外部规则不会覆盖有效的源码注释，损坏的外部文件也不会沿用上一次成功的旧连接。

VS Code 里的源码调用名保留 F12 本地定义。外部配置没有单独的注释位置，点击调用上方的 CodeLens 或执行“转到实现”即可进入远端。使用标准的引用和调用层次可沿远程关系逆向查看。

## 用注释版示例验证

把 [examples/rpc](../examples/rpc) 作为 VS Code 的工作区根目录打开。示例中的 Kubernetes 文件只保留与导航相关的字段，Kotlin 客户端用接口表示。试用时不需要运行服务、构建项目或连接集群。

```text
checkout/client.go       GET /items/{id}          catalog/Catalog.kt
Lookup ────────── CATALOG_URL ───────────────────▶ item
                  ConfigMap endpoints             │
                  Service shop/catalog-api        │  grpc /shop.Pricing/Quote
                                                  │  PRICING_ADDR
pricing/server.go                                 │  Service billing/pricing
Quote ◀───────────────────────────────────────────┘
```

1. 打开 `checkout/client.go`。在 `http.Get` 的 `Get` 上按 F12 看本地 Go 客户端。在同一处执行“转到实现”，或点击标注上方的 `RPC → shop/catalog`，进入 Kotlin 的 `item`。
2. 点击 `item` 内的另一条 RPC 标注，进入 `pricing/server.go` 的 `Quote`。在 `Quote` 上按 Shift+F12 可回查 Kotlin 调用点。调用层次里也包含远程关系，详情带有 `RPC` 和操作名。
3. 把 `deployment.yaml` 中 ConfigMap 的 `http://catalog-api:8080` 改成 `http://catalog-api:8090` 并保存。`8090` 是 Pod 的 `targetPort`，客户端使用的 Service 端口是 `8080`。标注会报告端口不匹配。改回去后，跳转恢复。
4. 在命令面板执行 **One LSP: Show RPC Links**，可查看来源文件、行号、服务、操作、匹配依据和未解析原因。悬停也会展示当前连接的依据。在注释本身按 F12 直接进入远端。

## 源码注释规则

把 `//` 标注放在调用或声明上一行。可留空行。引擎只解析真实的行注释，字符串里的相同文字没有作用。下一非空行上须能找到唯一的调用标识符，有嵌套调用时用 `at` 指定方法名。

```go
// one-lsp:rpc GET /items/{id} via env:CATALOG_URL
return http.Get(endpoint)
```

```java
// one-lsp:rpc POST /orders via https://orders.shop:8443 at post
return client.post(buildRequest(order));
```

```kotlin
// one-lsp:rpc grpc /shop.Pricing/Quote via dns:///pricing.billing.svc.cluster.local:9090
return pricing.quote(id)
```

`via` 的参数共有三种形式。

| 形式 | 用途 |
| --- | --- |
| `env:CATALOG_URL` | 环境决定地址，优先推荐。更换部署时无需修改代码。 |
| `catalog-api:8080`、`http://catalog-api:8080`、`dns:///pricing.billing:9090` | 固定地址。仅接受主机与可选端口，路径写在操作里。 |
| `service:billing/pricing` | 已知稳定的目标服务 ID，直接绑定，跳过 DNS 和部署检查。适用于服务注册中心、网关或无法提供清单的场景。 |

Spring MVC 使用已有的类和方法路由。对于 Go HTTP、gRPC 或其他框架，在 Go、Java 或 Kotlin 的处理函数上声明同一操作。两个示例如下。

```go
// one-lsp:serve grpc /shop.Pricing/Quote
func (s *Server) Quote(ctx context.Context, req *Request) (*Response, error) {
    return &Response{Cents: 199}, nil
}
```

```go
// one-lsp:serve POST /orders
func createOrder(w http.ResponseWriter, r *http.Request) { /* ... */ }
```

HTTP 先按方法与路径精确匹配，再查相同路径的 `ANY`，最后尝试单段 `{id}` 模板。模板可匹配 `/items/42`，不匹配多级路径。支持 `GET`、`POST`、`PUT`、`PATCH`、`DELETE`、`HEAD`、`OPTIONS` 和 `ANY`。gRPC 按 `/包名.服务名/方法名` 区分大小写精确匹配。标注中的操作要与服务端可见的操作一致。当前版本不计算网关前缀重写、Spring 正则路径、请求头条件或参数重载。

## 两种方式共用的服务边界

在同时包含各服务源码的工作区根目录保存 `.one-lsp/rpc.json`。示例使用以下配置。

```json
{
  "version": 1,
  "manifests": ["deployment.yaml"],
  "services": [
    { "namespace": "shop", "name": "checkout", "root": "checkout", "container": "api" },
    { "namespace": "shop", "name": "catalog", "root": "catalog", "workload": "catalog-v2" },
    { "namespace": "billing", "name": "pricing", "root": "pricing" }
  ]
}
```

- `namespace/name` 是源码服务 ID。`namespace` 默认 `default`。`root` 必填，是相对工作区的目录。嵌套目录以最深者为准。重复 ID、重复目录和越界路径无效。每个工作区根目录的调用图单独解析。跨仓库使用时可以打开共同的上级目录。
- `workload` 绑定同一命名空间下的 Deployment、StatefulSet 或 DaemonSet，默认取 `name`。有多个容器时用 `container` 指定目标容器。工作负载名、源码服务名与 Kubernetes Service 名可以各不相同。
- `manifests` 可省略。按相对路径列出**同一套环境**的渲染后 YAML，支持一个文件多个文档。切换测试和生产环境时替换这份列表，不同时合并多套对象。重名对象会报告错误。配置和每个清单文件限制为 2 MiB，拒绝符号链接。建议清除无关资源和机密后再保存。
- `clusterDomain` 默认为 `cluster.local`。每个服务可以设置 `aliases`，如 `["pricing.dev.example.org:443"]`。别名会优先绑定源码服务，带端口时端口也要匹配。别名不验证 Kubernetes 选择器，适用于显式映射外部 DNS。
- 仅有源码时，下面的最小配置即可解析 `via env:CATALOG_URL`。实际部署依赖配置时，可改为传入清单并删去固定值。

```json
{
  "version": 1,
  "services": [
    {"name":"checkout", "root":"checkout", "env":{"CATALOG_URL":"http://catalog:8080"}},
    {"name":"catalog", "root":"catalog"}
  ]
}
```

## 从环境变量到处理函数

变量按调用方服务 ID 隔离，按以下顺序查找。

1. 客户端显式传给本次 LSP 会话的地址。
2. `rpc.json` 里调用方的 `env` 映射。
3. 工作负载容器的 `env.value` 或 `env.valueFrom.configMapKeyRef`。
4. 容器的 `envFrom.configMapRef`，支持 `prefix`。显式 `env` 优先，多个 `envFrom` 按后声明者优先处理。

找到高优先级但值无效、引用未知或涉及 Secret 时停止解析，避免沿用低优先级的旧配置。不会读取 Secret 的值，也不会执行 shell 展开、Helm、kubectl、DNS 请求或应用代码。若地址由运行时注入，客户端可以显式传入有效的非机密端点。

在 VS Code 的**用户设置**中只列出允许转交的变量名称。变量取自扩展宿主进程的环境，使用 Remote 时通常是远端机器。仅在受信任的工作区生效，项目自身的设置不能新增名单。修改后重新加载窗口。不要列出密码、令牌或带鉴权信息的 URL。

```json
{
  "one-lsp.rpcEnvironment": {
    "shop/checkout": ["CATALOG_URL"],
    "shop/catalog": ["PRICING_ADDR"]
  }
}
```

其他客户端可在 `initialize` 参数中传入以下字段。服务端不会按源码注释任意查询自己的环境。输出报告保留变量名、来源种类、必要的对象名和匹配结果，不回显环境变量原值。

```json
{
  "initializationOptions": {
    "rpcEnvironment": {
      "shop/checkout": {"CATALOG_URL":"http://catalog-api:8080"}
    }
  }
}
```

地址解析顺序如下。

1. 先查显式别名。未命中时按 Kubernetes DNS 解释 `name`、`name.namespace`、`name.namespace.svc` 或 `name.namespace.svc.cluster.local`。短名使用**调用方**命名空间。
2. 若清单中存在对应 Service，地址显式携带端口时检查 TCP `spec.ports[].port`。在相同命名空间内用完整的 `spec.selector` 匹配工作负载 Pod 模板标签。没有匹配、选择器为空或多个工作负载命中时不建立跳转。无对应 Service 清单时，允许按 `namespace/name` 与配置中的源码服务直接匹配，报告会标明此依据。
3. 只在选中的源码服务内查询操作。多个不同处理函数命中会保留歧义。不会按客户端方法名或全局同名函数猜测。确认调用方源码、目标服务和处理函数后，生成一条带来源信息的有向边。

## 排错与工具接入

| 编辑器提示 | 建议 |
| --- | --- |
| `no matching declaration` | 检查服务 ID、完整符号名、可选文件路径和声明参数个数。 |
| `ambiguous declaration` | 用 `arity` 或服务目录内的 `file` 缩小范围。 |
| `ambiguous call` | 在 `call` 中写出接收者，仍有重复时改用局部注释。 |
| `conflicting RPC bindings` | 对照注释与报告中的 `#calls[下标]`，统一操作与 `via`。 |
| `expected one call` | 把标注移到实际调用名的上一行，嵌套调用使用 `at get` 等限定。 |
| `missing or ambiguous environment binding` | 检查调用方、命名空间、容器和 ConfigMap，或由客户端显式提供变量。 |
| `multiple matching Kubernetes workloads` | 确认当前环境的选择器是否同时指向灰度实例。只有业务上已确定单一目标时才用直接绑定。 |
| `no matching workspace service` | 检查 DNS、Service 选择器、工作负载名和源码服务边界。 |
| `no handler` 或 `ambiguous handler` | 检查操作名、请求方法、完整路径与处理函数。 |

源码按未保存缓冲区更新。VS Code 监听 `.one-lsp/rpc.json`、`.one-lsp/rpc-bindings.json` 和 YAML 文件落盘事件，服务端只重载已登记的文件。声明支持 `workspace.codeLens.refreshSupport` 的客户端会收到 `workspace/codeLens/refresh`。没有 CodeLens 的客户端仍可用标准定义、实现、悬停、引用与调用层次请求。

扩展请求 `oneLsp/rpc` 传入 `{}`，返回工作区报告。`issues` 描述项目配置错误、无法定位的外部规则和服务端标注错误。`links` 包含每条调用标注的 `uri`、`range`、`site`、`operation`，以及可用的 `from`、`to`、`evidence`、`caller`、`handler` 和 `issue`。`source` 为 `inline`、`external` 或 `both`，`bindings` 记录匹配到的外部规则下标。`range` 定位注释，纯外部模式下与 `site` 相同。`site` 定位调用名，目标使用 `handler.uri` 和 `handler.selectionRange`。位置为零起始 UTF-16。没有 `handler` 的记录仅用于排错。

客户端可以使用 `oneLsp/previewRPCBindings`，传入工作区根目录的 `{"uri":"file:///path/to/workspace"}`，返回 `bindings` 草稿和 `issues` 列表。CodeLens 命令调用 `oneLsp/rpcTarget`，参数和定义请求相同，只返回此刻仍然有效的远端目标。若配置已失效，返回空数组。

## 后续扩展

当前需要标出客户端调用，并为非 Spring 处理函数补充服务端标注。可以逐步减少手写信息。

1. 从 `.proto`、生成的 gRPC 客户端方法、OpenAPI 和常见路由注册语句提取操作名。匹配必须能追溯到同一份接口定义，人工标注仍可覆盖。
2. 对直接的 `os.Getenv`、Spring `@Value` 和构造器参数做有限数据流追踪。跨函数拼接、动态分支或服务发现无法唯一确定时，保留候选及缺少的信息，允许开发者补一个 `via`。
3. 由用户指定的部署工具导出已脱敏的、按环境区分的服务与路由快照，补足 Ingress、服务网格和注册中心。为每条边保留来源、环境和快照时间。保持普通编辑与导航离线可用。
