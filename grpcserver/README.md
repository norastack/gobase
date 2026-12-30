# grpcserver · 原生 gRPC 生命周期

使用 `New(Config, register)` 装配每个独立实例。注册函数只向给定的 grpc.ServiceRegistrar 调用生成的 Register 方法。校验完成前没有创建 gRPC 服务器或监听端口。

```go
e, err := grpcserver.New(grpcserver.Config{
    Network: "tcp4", Addr: "127.0.0.1:0",
    Required: []string{"example.Items"},
    Options: []grpc.ServerOption{grpc.Creds(credentials.NewTLS(serverTLS))},
}, func(r grpc.ServiceRegistrar) error {
    pb.RegisterItemsServer(r, impl)
    return nil
})
```

- 服务名、重复注册、实现类型、重复或空方法、必需服务均在注册前检查。标准健康服务由实例创建，禁止业务重复注册。nil 注册函数可启动仅健康服务的实例。Options 由应用构造并保证相容，不自动启用反射、证书、身份验证或方法超时。
- 接入 [app](../app/README.md) 时，Start 同步绑定 TCP，成功后通过 Addr 读取实际地址。依赖准备好后调用 SetReady(true)。空名和各服务名共用就绪策略。未就绪仍可能有直连请求，鉴权和准入交给业务拦截器。
- 运行中同时观察 Done 和上游取消，Err 记录 Serve 失败。Drain 不可逆地将所有名称置为 NOT_SERVING，并通知 Watch。Stop 首次调用决定期限，先 GracefulStop，再按需强制 Stop。长流要监听取消。
- Stop 返回超时后，Stopped 仍可能未关闭。只有 Stopped 关闭才表示底层停止调用全部结束。不要过早释放处理器仍在访问的资源。重新启动须新建 Endpoint。

运行 `go test -race ./grpcserver` 查看端口冲突、健康隔离、Watch 取消和并发关闭测试。
