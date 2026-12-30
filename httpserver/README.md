# httpserver · 独占监听与关闭

适合独立 API 和长流服务。调用方构造全新的 http.Server，完成路由、超时及 TLS 策略选择，再将独占运行权交给 Endpoint。生产包只使用标准库。

```go
endpoint, err := httpserver.New(&http.Server{
    Addr: "127.0.0.1:0", Handler: handler,
    ReadHeaderTimeout: 5*time.Second, IdleTimeout: 90*time.Second,
}, "tcp4")
if err != nil { return err }
if err := endpoint.Start(ctx); err != nil { return err }
select {
case <-ctx.Done():
case <-endpoint.Done():
}
shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
defer cancel()
return endpoint.Stop(shutdown)
```

- 需要明确 Handler、地址和正的 ReadHeaderTimeout。支持 tcp、tcp4、tcp6。端口 0 自动分配，空主机绑定通配地址。长流服务自行选择读体、写入期限。New 后不能再修改或独立启停底层服务器。
- Start 同步绑定，成功后 Addr 返回实际地址。ctx 只约束启动。请求根上下文通过 BaseContext 选择。Done 关闭说明启动失败或 Serve 结束，Err 可读取相应错误。生命周期单次使用，失败后重新创建。
- Stop 可重复并发调用。首次调用在后台执行 Shutdown，失败后强制 Close，并合并实际错误。每个调用者都能按自己的期限结束等待，调用超时后关闭工作仍可能继续。Done 仅表示 Serve 已退出，Stopped 关闭表示底层停止调用也已完成。若 BaseContext 等钩子阻塞，实际关闭会延迟，首次调用的期限错误会保留。劫持的连接和独立任务由应用通知并等待。
- 配合 [app.Lifecycle](../app/lifecycle.go) 时，把 Endpoint 作为组件，RunE 等待上面两个信号。框架负责 Stop，Stop 会报告 Serve 失败。应用负责 [就绪状态](../health/README.md)，启动完成后再接收流量，排空前撤销就绪。

## TLS

明文监听使用 nil TLSConfig。使用 `ServerTLS(ServerTLSFiles{CertFile: cert, KeyFile: key})` 加载静态文件并检查错误，再赋给 server.TLSConfig。加载失败必须终止启动。文件限制为 4 MiB，证书链按叶到根顺序。启动前检查有效期、密钥匹配、用途和链签名。域名和受信根仍需由客户端验证。

要求双向认证时，提供 ClientCAFile 并选 `tls.RequireAndVerifyClientCert`。`tls.VerifyClientCertIfGiven` 允许客户端省略证书。CA 文件只接受一个或多个有效 CA 的 PEM 块，拒绝杂项内容。直接传入 TLSConfig 时由调用方确保信任池来源，禁用动态证书回调和跳过验证。客户端用 `ClientTLS(ClientTLSFiles{ServerName: name, CAFile: roots})`，指定文件替换系统根，省略使用系统根。

运行 `go test -race ./httpserver` 可验证回环监听、端口冲突、排空超时、并发停止和双向 TLS。全部证书为运行时生成的测试数据。
