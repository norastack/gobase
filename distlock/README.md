# distlock

对一个资源只尝试获取一次，成功后自动续租。支持 [PostgreSQL / MySQL](sql/README.md) 和[单节点 Redis](redis/README.md)。通用层只依赖标准库。

```go
lease, err := distlock.Acquire(ctx, backend, "export:42", 15*time.Second)
if err != nil {
    return err
}
select {
case <-lease.Done():
    err = lease.Err()
case <-ctx.Done():
    err = ctx.Err()
case err = <-workDone:
}
cleanup, cancel := context.WithTimeout(context.Background(), 2*time.Second)
defer cancel()
return errors.Join(err, lease.Release(cleanup))
```

- key 为 1 到 200 个 ASCII 字母、数字或 `_./:-`，TTL 为整毫秒，范围 1 秒到 24 小时。每次申请生成独立随机持有标识。用户代码只调用 Acquire，Backend 的底层方法供驱动实现和测试使用。
- 获取上下文只约束首次请求。ErrBusy 表示占用，可由调用方在预算内退避。ErrBackend 表示后端故障或结果不明，不能开始受保护工作。服务端可能已创建租约，此时等待过期。不要输出标识或展开后的驱动错误。
- 从请求发起时计时，每约三分之一 TTL 续租，最多信任至该次请求起点的 90% TTL。后端拒绝、续期错误或超时立即关闭 Done 并使 Err 匹配 ErrLost。即使响应迟到也不恢复。后端必须遵守取消，调用方须能停止并排空正在运行的工作。
- Release 发出停止信号，等待续期退出，再按持有标识条件删除。第一次调用决定清理结果，后续调用复用；并发等待者自己的期限可提前结束等待。使用新的限时上下文。释放失败时远端状态可能不明，应等到过期再处理。借入的客户端由应用关闭。
- 网络分区、后端时钟改变、进程暂停和故障转移可能打破调用方对独占执行的假设。Done 只通知本地停止。外部副作用仍需接收方原子检查权限、持久代次或操作幂等。不要把随机持有标识当作单调代次。

运行 `go test -race ./distlock/...` 验证时钟、迟到续期、取消和并发释放。设置对应适配器的隔离测试环境变量后，`go test -race -count=1 -run TestBackends ./distlock` 还会验证 16 个竞争者、过期与接管、拒绝旧续期和旧释放。
