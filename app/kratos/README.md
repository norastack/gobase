# app/kratos · Kratos 传输与注册

将阻塞式 transport.Server 交给 [app.Lifecycle](../lifecycle.go)，由应用统一处理信号、日志和停机顺序。每个服务只交给一个生命周期所有者。

```go
component, err := kratos.New(kratos.Config{
    Servers: []transport.Server{httpTransport, grpcTransport},
    Timeout: 5*time.Second, Ready: waitForListeners, Drain: withdrawReadiness,
    Registrar: registrar, Instance: instance,
})
```

- Ready 必须等待所有监听成功并响应取消，Drain 必须非阻塞。Timeout 限制启动和启动失败后的独立回滚。启动前已取消时不会调用任何传输方法。Server.Start 使用独立运行上下文。
- 可以省略 Registrar。配置注册时需显式提供服务名、端点和本次启动独享的全新实例 ID。只有 Register 成功才调用 Deregister。注册阻塞时，取消启动或超时会先排空并停止传输。迟到的成功会用原始实例快照和新的 Timeout 补偿注销，调用方应等 Stopped 关闭再释放注册客户端。结果不明时，注册器负责凭所有权证明核对与撤销。应用继续持有注册客户端，最后关闭。
- RunE 等待 Done 或应用取消。非预期退出通过 Err 暴露。Stop 先撤销就绪，再注销，随后并行停止传输。注销失败仍会继续关闭。截止时取消运行上下文并返回期限错误。Stopped 等待所有回调真正退出。不响应取消的传输、探测或注册器必须由应用另行治理。

运行 `go test -race ./app/kratos` 可检查注册失败、防误注销、启动取消和超时场景。适配器不创建额外的 Kratos App，也不改变核心 app 的依赖。
