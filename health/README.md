# health · 存活、就绪和排空

`github.com/norastack/gobase/health` 只依赖 Go 标准库。可以挂到现有的 HTTP mux，也可以作为 app.Lifecycle 独立监听。New 只校验配置，不打开端口。

| 路径 | 200 条件 | 503 条件 |
| --- | --- | --- |
| `/livez`、`/healthz` | 所有 Live 检查通过 | 进程内部检查失败、超时或服务已停止 |
| `/readyz` | 显式调用 SetReady(true) 后，所有 Ready 检查通过 | 启动中、暂停、排空、依赖失败、超时或停止 |

只接受 GET 和 HEAD。正文只返回 ok 或 unavailable，响应不包含错误原文，也不注册 pprof。数据库等外部依赖应放在 Ready，避免依赖异常导致存活探针反复要求重启。

## 接入现有 HTTP 服务

```go
probes, err := health.New(health.Config{
    Timeout:  500 * time.Millisecond,
    CacheTTL: 100 * time.Millisecond,
    Ready:    []health.Check{db.PingContext},
})
if err != nil {
    return err
}
defer probes.Stop(context.Background())
for _, path := range []string{"/healthz", "/livez", "/readyz"} {
    mux.Handle(path, probes)
}
// 在所有启动依赖准备好后放行。
probes.SetReady(true)
```

挂载模式下，外部 HTTP 服务负责关闭自己的监听器。调用 `probes.Drain()` 立即拒绝就绪请求，随后排空业务并调用 Stop。SetReady(false) 是可恢复的暂时停用，Drain 不可逆。

## 独立监听

`Start(ctx)` 同步绑定地址，端口被占用时直接返回错误。默认地址为 `127.0.0.1:0`，通过 Addr 取得实际端口。启动后监听 Done 并检查 Err 能发现意外退出。ctx 取消会发起排空，最终仍由所有者调用 Stop。Stop 取消探测并使用传入期限执行 HTTP Shutdown，超时时强制关闭连接。实例只启动一次，Stop 可重复调用。

配合 [app/health](../app/health/health.go) 可以使用 `--health.check-address`、`--health.timeout`、`--health.cache-ttl`。在 Groups 里调用组件的 AddFlags，把组件放入 Lifecycle，在 RunE 内调用 `component.Server().SetReady(true)`。也可把独立的 *health.Server 直接放进 Lifecycle。

## 运行约定

- 每组检查并行执行，默认共享 1 秒期限。同类并发请求合并，单个请求取消不会取消其他等待者。Live 和 Ready 分别运行。
- CacheTTL 默认为零。正值同时缓存成功与失败，在检查批次完成后开始计时。就绪开关、Drain 和 Stop 不受缓存延迟影响。检查 panic 转为失败，错误详情由应用自行记录。
- 检查必须响应 context 取消。超时会结束 HTTP 等待。若检查不返回，保留该组在途状态，避免每次探测都创建新的阻塞协程。库无法强行结束用户回调。
- 对 Kubernetes 使用独立端口时，应显式绑定探针可达的地址并配置访问范围。以下为 Pod 容器配置片段，需同步设置监听地址，例如 `--health.check-address=0.0.0.0:8081`。

```yaml
ports:
  - name: probes
    containerPort: 8081
livenessProbe:
  httpGet: {path: /livez, port: probes}
  timeoutSeconds: 2
  periodSeconds: 10
readinessProbe:
  httpGet: {path: /readyz, port: probes}
  timeoutSeconds: 2
  periodSeconds: 5
```
