# 用外部配置追踪 RPC

启用 One LSP Core 和 One Code 的 Go、Kotlin 扩展，使用 VS Code 打开**本目录**。业务源码不含 One LSP 注释。

1. 打开 `.one-lsp/rpc.json` 查看服务目录和 Kubernetes 清单，再看 `.one-lsp/rpc-bindings.json` 里的两个调用和一个处理函数。Spring 的 `GET /items/{id}` 直接来自源码。
2. 在 `checkout/client.go` 里点击 `http.Get` 上面的 RPC 链接，进入 Kotlin 的 `Catalog.item`。再点击 `pricing.quote` 上方的链接进入 Go 的 `Server.Quote`。在方法名上按 Shift+F12 反查调用。
3. 在 `Lookup` 之前插入空行，链接仍随调用移动。将外部配置第一条的 `http.Get` 改成 `http.Post` 并保存，执行 **One LSP: Show RPC Links** 检查找不到调用点的提示。改回后保存即可恢复。
4. 在 `deployment.yaml` 把 `http://catalog-api:8080` 改成 `http://catalog-api:8090` 并保存，会看到 Service 端口不匹配。改回 `8080` 后恢复。

这是离线导航示例。Kotlin 客户端由接口表示，YAML 只保留导航所需字段。对照源码注释版请打开同级的 `rpc` 文件夹。

在可信工作区打开 `catalog/Catalog.kt`，在 `GetMapping`、`PathVariable` 或 `RestController` 的导入路径上按 F12。Core 0.13.2 默认按需下载本示例的 Spring Web 依赖和源码。RPC 导航本身无需先下载 Spring。
