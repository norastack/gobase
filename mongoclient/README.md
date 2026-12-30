# mongoclient · MongoDB v2 启动与探活

通过官方 v2 驱动建立独立池，连接成功后用主节点 Ping 验证可用性。启用 `directConnection=true` 时还会发送 `hello` 核对节点报告的可写状态。仅在服务器不支持该命令时回退到 `isMaster`。独立实例和可写主节点可以通过，从节点和明确报告只读的直连实例返回 ErrPing。探测反映启动时的节点角色，不能保证写权限或后续写入成功。数据库、集合、事务及迁移仍由业务选择。

```go
client, err := mongoclient.Open(ctx, mongoclient.Config{
    URI: trustedURI, Timeout: 5*time.Second, CleanupTimeout: 2*time.Second,
    MaxPoolSize: 32,
})
if err != nil { return err }
// 业务排空后，再用独立关闭预算执行 client.Disconnect(shutdown)。
```

- 只接受可信的 mongodb:// 直连种子配置。驱动处理 SRV 的解析过程不能由启动上下文控制，所以这里不接受 mongodb+srv://。URI 与外部 TLS 配置只能有一个来源，拒绝跳过证书验证。调用方决定加密要求，禁止通过不可信输入设置 URI。
- Timeout 和 CleanupTimeout 都必须为正。前者上限覆盖建连、选主和探测，并服从父上下文。探测失败时使用新的清理期限执行 Disconnect。MinPoolSize 与 MaxPoolSize 的零值保留 URI 或驱动原有选项。
- 构造错误只暴露 ErrConfig、ErrConnect、ErrPing、ErrCleanup 及可识别的取消或超时。避免透传可能携带 URI、命令或凭据的驱动诊断。客户端移交后，业务自行规范原生驱动的错误输出。

可设置独立临时实例的 `GOBASE_MONGO_URI` 后运行 `go test -race -count=1 ./mongoclient`。集成测试创建随机命名的数据库、写入并查询一条文档，然后删除本次测试库。未配置时跳过集成测试。未覆盖多节点选举与真实证书部署。
