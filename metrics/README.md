# metrics · 私有 Prometheus 指标

[可执行示例](metrics_test.go) 将业务 mux 接入 HTTP 统计，并单独抓取私有 Registry。运行 `go test -run Example ./metrics`。同一进程可为不同服务或独立测试创建多个实例。

- `NewRegistry()` 创建空注册表。按需用 `Register` 批量注册运行时、SQL 池或业务采集器。采集器必须遵循 Prometheus 契约，每次 Describe 提供稳定非空描述符集合。重复注册返回错误，失败按逆序清理本批已注册项，清理错误可用 errors.Is 检测 ErrUnregister。成功返回的清理函数可重复调用。
- 注册至注销期间必须独占相同描述符的所有权，禁止外部先移除再替换。注册表注销后仍保留指标名、帮助与标签一致性约束。需要全量原子切换时先构造新注册表，全部成功再切换抓取入口。
- `Handler(registry)` 只暴露指定采集器。将抓取路由挂到受控运维端点，自行保护访问权限，Gather 失败会丢弃部分结果，返回固定的 500 错误。采集器的指标名、标签和值本身仍需排除敏感信息。没有自动监听端口或注册全局指标。结束抓取后清理采集器，再释放所读数据库等外部资源。

## HTTP

`NewHTTP(registry, cfg)` 注册三项指标。通过 `h.Middleware(mux)` 包裹处理器，退出时调用 `h.Close()`。Namespace 可选，作为名称前缀。Routes 最多 256 个可信静态模板，省略方法前缀。默认请求结束时读取 Request.Pattern，按 ServeMux 语法移除由空格或制表符分隔的方法前缀，框架也可提供并发安全的 Pattern 回调。回调必须能处理未匹配和异常退出，不得抛出 panic。

| 指标 | 标签和含义 |
| --- | --- |
| http_requests_total | method、route、status。常见方法之外归入 OTHER，未知模板归入 unmatched，未知状态码归入 other。没有响应头就退出的异常记为 panic，直接接管连接记为 hijacked |
| http_request_duration_seconds | method、route。覆盖至处理器返回，包含 SSE 持续时间。默认 Prometheus 桶，可传最多 64 个正数递增秒值 |
| http_requests_in_flight | 当前正在处理的请求数，异常退出也会扣减 |

使用 [httpsnoop](https://pkg.go.dev/github.com/felixge/httpsnoop) 保留可选写入接口，支持 Flush、Hijack 和 http.ResponseController。首个最终状态生效，101 表示协议切换。中间件保留原请求上下文，不恢复 panic。不要将真实 URL、参数、主体或会话 ID 填入路由模板。
