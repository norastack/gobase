# sqlpool

在进程启动时配置一个独立的 database/sql 连接池并完成限时探测。核心包只依赖标准库。连接地址、密钥、TLS 和连接器由驱动及应用提供。

```go
// connector 是已经创建好的非空 driver.Connector。
db, err := sqlpool.Open(ctx, connector, sqlpool.Config{
    MaxOpen: 16, MaxIdle: 4, MaxLifetime: time.Hour,
    MaxIdleTime: 5 * time.Minute, PingTimeout: 2 * time.Second,
})
if err != nil {
    if closer, ok := connector.(io.Closer); ok && !errors.Is(err, sqlpool.ErrProbe) {
        return errors.Join(err, closer.Close())
    }
    return err
}
// 将 db 交给服务，停止接单、排空事务后由服务调用 db.Close。
```

- MaxOpen 和 PingTimeout 必须为正。MaxIdle 范围为 0 到 MaxOpen，零表示不保留空闲连接。两项回收时长均须非负，零表示无该时限。
- 每次提供独占连接器。配置无效、空连接器、空上下文或已取消时，Open 不接管资源。通过校验后由池接管，探测失败会关闭池并合并探测和关闭错误。此时错误可用 `errors.Is(err, sqlpool.ErrProbe)` 识别，调用方不要再重复关闭连接器。仅凭 context.Canceled 无法判断归属。成功后仅关闭返回的池。关闭没有硬超时保证。
- PingTimeout 服从调用方更短的期限，驱动必须支持取消。缺少 driver.Pinger 时只能验证连接获取。定期就绪和业务权限需要单独检查。保留底层错误便于 errors.Is，日志不要直接输出错误全文或连接串。
- 若将池传给 GORM，评估 DisableAutomaticPing 避免重复探测。ORM 初始化失败由当前持有方主动关闭池。多个分片建池时按逆序清理成功项，同一池只登记一次。

在模块根执行 `go test -race ./sqlpool`。测试使用可控连接器，覆盖启动失败、超时、清理失败、并发关闭和池耗尽，无需数据库服务。
