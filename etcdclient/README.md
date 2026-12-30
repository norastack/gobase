# etcdclient · etcd 连接、注册与发现

使用官方 etcd v3 客户端。Open 在一个启动预算内按端点顺序探测 Status，至少一个成功才移交连接。探测只说明成员可响应，业务所需的 KV 权限需另行验证。存储前缀与服务发现前缀应分开管理。

```go
client, err := etcdclient.Open(ctx, etcdclient.Config{
    Endpoints: []string{"127.0.0.1:2379"}, Timeout: 3*time.Second,
})
if err != nil { return err }
defer client.Close()
reg, err := etcdclient.NewRegistrar(client, "/services", 15*time.Second)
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

- 端点使用 host:port 或匹配 TLS 策略的 http、https 地址。认证必须同时配置用户名、密码和校验证书的 TLS。启动上下文结束不影响已移交的连接。构造和注册错误只报告阶段与上下文状态。连接交还后，业务负责原生 SDK 诊断的脱敏。
- 每个 Registrar 单次注册，借用客户端。建议每次进程启动分配全新实例 ID。名称、ID 与前缀路径段限 ASCII 字母数字开头，允许点、短横线、下划线，每段最长 128 字节。实例 JSON 上限 64 KiB，不能携带凭据。TTL 为 3 秒至 24 小时的整数秒。
- 按 `前缀/名称/实例ID` 有条件地创建键。存在时返回 ErrConflict。续租独立于注册调用，Done 关闭后用 Err 判断是否失去续租。它不监控管理员直接修改键的动作。Deregister 只撤销本次租约，替换者拥有的租约不受影响。并发调用共享一次撤销，每个调用者可以单独超时。注销未确认时由租约到期回收。
- 同一实例实现 Kratos 的 Registrar 和 Discovery，可交给 [app/kratos](../app/kratos/README.md)。GetService 返回一致性快照，Watch 从快照后一版继续，遇到历史压缩重新读取。首次 Next 等待非空结果，后续可以返回空列表。停止时先撤销就绪，停止 Watch，注销并等待，再关闭客户端。

设置独立测试集群的 `GOBASE_ETCD_ADDR=host:port` 后运行 `go test -race -count=1 ./etcdclient`。集成测试只修改随机前缀，覆盖 TTL、重名冲突、旧租约注销、主动撤销、快照和订阅。未设置则跳过集成场景。单机测试不保证网络分区下的写入互斥。
