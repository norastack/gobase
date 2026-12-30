# distlock/redis

包名为 `redislease`。使用专用前缀和单节点 Redis。客户端由调用方管理。要求 ContextTimeoutEnabled 为 true、MaxRetries 传入 -1 禁用自动重试，避免重放结果不明的命令。

```go
client, err := redisclient.Open(ctx, &redis.Options{
    Addr: addr, MaxRetries: -1,
}, 2*time.Second)
if err != nil {
    return err
}
defer client.Close()
backend, err := redislease.New(client, "app:lease:")
if err != nil {
    return err
}
lease, err := distlock.Acquire(ctx, backend, "task:7", 15*time.Second)
```

成功后监听 Done，工作结束用独立的限时上下文 Release，详见 [distlock](../README.md)。使用 SET NX 携带过期时间获取，续期和释放以单个 Lua 脚本核对持有标识、剩余寿命并执行修改。部署需允许对应命令，禁止其他写入覆盖锁前缀。不要记录原始参数。

单节点故障、键淘汰、时间跳变或异步复制可能使锁提前消失。此实现不承诺跨故障转移互斥。保护外部写入需要目标端独立校验。实际验收仅在隔离 Redis 设置 `GOBASE_REDIS_ADDR` 并运行 `go test -race -count=1 -run TestBackends ./distlock`。
