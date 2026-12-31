# One LSP 的跨服务导航示例

启用 One LSP Core 和 One Code 的 Go、Kotlin 扩展，在 VS Code 中打开**本目录**。确认能看到 `.one-lsp/rpc.json` 和 `deployment.yaml`。

1. 打开 `checkout/client.go`。点击 `http.Get` 上方的 RPC 标注，进入 Kotlin Spring 的 `Catalog.item`。在 `Get` 上也可以执行“转到实现”。按 F12 查看 Go 标准库需要扩展宿主能找到 Go SDK。
2. 点击 `item` 内的 RPC 标注，跳到 Go 的 `Server.Quote`。在 `Quote` 上按 Shift+F12 查看 Kotlin 调用点。
3. 运行 **One LSP: Show RPC Links**。第一段从 ConfigMap 取得 `CATALOG_URL`，使用 `shop/catalog-api` 的标签选择器找到 `catalog-v2`。第二段从工作负载的 `PRICING_ADDR` 取得跨命名空间的 gRPC 地址。
4. 把 `deployment.yaml` 中 `http://catalog-api:8080` 的端口改为 `8090` 并保存，确认第一段标注显示端口错误。改回 `8080` 重新保存。
5. 执行 **One LSP: Preview RPC Bindings from Comments** 生成未保存的 JSON 草稿。可以与同级的 `rpc-external/.one-lsp/rpc-bindings.json` 对照。

这是供编辑器分析的源码与清单片段。Kotlin 客户端是接口，YAML 省略了运行容器所需的镜像等字段，无需部署。完整设计见仓库的 `docs/rpc.md`。

在可信工作区打开 `catalog/Catalog.kt`，在 `GetMapping`、`PathVariable` 或 `RestController` 的导入路径上按 F12。Core 0.13.2 默认按需下载本示例的 Spring Web 依赖和源码。RPC 导航本身无需先下载 Spring。
