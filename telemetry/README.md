# telemetry · 实例级 OpenTelemetry 追踪

[运行示例](telemetry_test.go) 使用无网络导出器。运行 `go test -race ./telemetry/...` 还能验证受控回环 OTLP 导出。该包只管理追踪，指标见 [metrics](../metrics/README.md)，日志关联见 [log/otel](../log/otel)。

- `New(Config)` 创建由当前组件负责的 TracerProvider。指定服务名、Sampler 和导出器工厂。Sampler 由调用者显式选择，例如 `sdktrace.ParentBased(sdktrace.TraceIDRatioBased(0.1))`。OTLP 接入见 [otlpgrpc](otlpgrpc/README.md)。测试可以注入 SDK 内存导出器。
- QueueSize 为 1 至 1048576，BatchSize 不大于队列长度。BatchTimeout、ExportTimeout、ShutdownTimeout 均须为正。使用 SDK 非阻塞批处理，队列满可能丢弃。ExportFailures 仅统计失败批次，不包含未采样和 SDK 内部丢弃。不能作为审计交付保证。
- `Borrow(provider)` 接入已有 SDK 或其他实现，保留调用者所有权。不会替换进程全局 Provider、传播器或错误处理器。由服务直接将 Provider() 的结果交给中间件等生产者。
- Start 成功到 Stop 之间可获取 Provider。工厂必须响应启动取消。失败时限时清理已取得的导出器。先停止生产者和结束 Span，再调用 Stop。首次 Stop 启动一次关闭，从调用时开始计 ShutdownTimeout。前 90% 用于排空批次，到期取消在途导出并丢弃剩余批次，最后 10% 留给导出器关闭。排空被截断或等待超时会返回 context.DeadlineExceeded。无论预算多短，都会在排空结束后调用一次导出器 Shutdown，此时上下文可能已经过期。
- 每次 Stop 的上下文仅限制当次等待。后续 Stop 等待实际清理完成，返回导出器关闭结果，成功不保证所有 Span 已导出。若工厂或导出器不响应取消，实际清理可能超出预算，后续等待应显式传入期限。借入的 Provider 不会被刷新或关闭。

服务名称使用静态字母、数字、连字符、点和下划线。SDK 仍会合并环境资源属性。部署方应审查 OTEL_RESOURCE_ATTRIBUTES，业务应只上报允许的字段，禁止把原始请求、凭据和未过滤错误放入 Span。自建 Provider 禁用自动 panic 记录。
