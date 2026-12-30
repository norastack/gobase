# grpcgateway · 上游连接与生成路由

用 grpc-gateway 生成的 RegisterServiceHandler 函数装配上游。网关实现 http.Handler，监听、请求限制和下游证书由 [httpserver](../httpserver/README.md) 或应用管理。

```go
g, err := grpcgateway.New(ctx, grpcgateway.Config{
    Target: "dns:///items.example:443", TLS: clientTLS,
    GRPCErrors: grpcMapper, HTTPErrors: httpMapper,
}, pb.RegisterItemsHandler)
```

- 新连接需要带 ServerName 且启用校验的客户端 TLS，或显式选择 Plaintext。若传 Conn，请只使用该共享连接，凭据由创建者配置。Dialer 可用于自定义网络和内存测试。
- NewClient 延迟拨号。需要确认可用性时，单独给 Check 传入带期限的上下文及服务名。多个生成函数中任一失败，立即关闭自建连接。正常退出先排空 HTTP 再调用 Close，借用连接始终由外部关闭。
- UseEnumNumbers 控制枚举 JSON。一般失败先通过 [grpcerror](../errorsx/grpcerror/README.md) 验证状态，再由 [httperror](../errorsx/httperror/README.md) 生成受控响应。流中错误使用重新构造的状态。应用仍负责路由授权、请求头策略、正常结果和业务字段脱敏。

运行 `go test -race ./grpcgateway` 通过内存 gRPC、标准健康服务和合成 HTTP 请求验证连接、关闭与枚举格式。
