# consulclient · Consul 连接、注册与发现

通过官方 Consul API 连接本地或受信任的 Agent。Open 使用调用方超时检查集群是否有 Leader，成功后移交私有 HTTP 连接池。

```go
client, err := consulclient.Open(ctx, consulclient.Config{
    Address: "127.0.0.1:8500", Scheme: "http", Timeout: 3*time.Second,
})
if err != nil { return err }
defer client.Close()
reg, err := consulclient.NewRegistrar(client.Client, 15*time.Second)
if err != nil { return err }
if err := reg.Register(ctx, instance); err != nil { return err }
select {
case <-ctx.Done():
case <-reg.Done():
}
shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
defer cancel()
return errors.Join(reg.Err(), reg.Deregister(shutdown, instance))
```

- 显式选择 http 或 https。ACL Token 仅可通过 https 传入，拒绝跳过证书验证。禁用 HTTP 重定向与环境代理。发现隐式的 CONSUL_HTTP_TOKEN_FILE 或未显式覆盖的 CONSUL_HTTP_TOKEN 时拒绝启动。构造与注册仅返回阶段和上下文信息，业务自行控制原生 API 的错误输出。
- Consul Enterprise 可在 Config 中设置 `Namespace` 和 `Partition`，显式值分别优先于 `CONSUL_NAMESPACE` 和 `CONSUL_PARTITION`。若留空且对应环境变量非空，Open 在发出请求前返回 ErrConfig。两者均留空且环境未设置时，使用服务器默认范围。
- Registrar 借用客户端，每次实例启动新建一个。服务名使用 1 到 63 个 ASCII 字母、数字或连字符，首位须为字母或数字。首个带端口的端点发布给 Consul，完整实例通过元数据保留，序列化后限 512 字节。不要把密钥写入公开元数据或地址。
- 注册时产生独立的 Agent ID，失败只清理自己分配的 ID。并行进程可能临时发布相同业务 ID，建议使用独立业务 ID。TTL 为 3 秒至 24 小时的整数秒，按 TTL 的三分之一刷新。刷新失败关闭 Done，Err 返回 ErrLost，应用负责撤销就绪并执行 Deregister。TTL 检查表示注册心跳，业务就绪另行管理。
- GetService 仅返回本适配器发布并通过健康检查的记录，按业务 ID 排序。相同 ID 的不同记录均保留，仅顺序变化不会触发 Next。Watch 使用一秒的阻塞查询，建议 HTTP 超时至少三秒。首次 Next 等待非空列表，后续可返回空列表。先停止订阅，再注销实例，最后 Close 连接池。并发注销只提交一次，每个调用方可按自己的期限退出等待。未确认注销时需核对健康状态和 Agent 的临界状态清理策略。

设置独立临时实例的 `GOBASE_CONSUL_ADDR=host:port` 后运行 `go test -race -count=1 ./consulclient`。测试使用随机服务名称，覆盖 TTL、发现、同名实例替换与注销。未设置时只运行本地模拟测试。未覆盖多数据中心与真实 ACL 策略。
