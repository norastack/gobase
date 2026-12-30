# redisclient

以 go-redis 原生参数构造单节点客户端。Open 在副本上启用 ContextTimeoutEnabled，保留 MaxRetries=-1 禁止命令重试的语义。必须显式提供地址、正的启动探测期限，以及非负读写、连接和池等待时限。为零时采用 SDK 默认值。集群、哨兵和业务键空间由调用方处理。

```go
client, err := redisclient.Open(ctx, &redis.Options{
    Addr: addr, PoolSize: 8, MaxRetries: -1, DialerRetries: 1,
}, 2*time.Second)
if err != nil {
    return err
}
defer client.Close()
```

默认关闭维护通知，以免 SDK 在构造时用独立期限同步查询 DNS。启用维护通知需要显式指定 EndpointType。探测继承更短的父期限。服务端报错、取消或超时时关闭客户端，保留 errors.Is 可检查的错误链。错误消息不拼接连接参数。自定义拨号器返回的错误也以固定消息交给连接池，避免原文进入 SDK 日志。驱动的其他独立诊断、凭据提供者和自定义拨号器仍由应用审查。不要输出原始错误或凭据。自定义回调需遵守上下文；SDK 后台连接尝试可能晚于探测结束。命令重试和连接尝试次数独立配置，写入重试前需确认幂等性。

运行 `go test -race ./redisclient` 验证拒绝连接、超期和回收。提供独立 Redis 的 `GOBASE_REDIS_ADDR` 后还会验证连接池耗尽和恢复。
