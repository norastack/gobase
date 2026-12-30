# otlpgrpc · OTLP 追踪导出

将 `otlpgrpc.New(otlpgrpc.Config{Endpoint: "collector.example:4317", Timeout: 3*time.Second})` 返回的工厂交给 [telemetry.Config.Exporter](../README.md)。[示例和回环测试](otlpgrpc_test.go) 使用 `go test -race ./telemetry/otlpgrpc` 运行。

仅接受 DNS 名、IPv4 或方括号 IPv6 加显式端口。禁止 URL、用户信息、路径和查询参数。默认使用系统信任根和 TLS 1.2 以上。明文需显式 Insecure，仅限受控环境。工厂显式设置目的地、传输凭据与超时，清空环境提供的请求头。这些设置优先于 OTEL_EXPORTER_OTLP 和 OTEL_EXPORTER_OTLP_TRACES 对应环境变量，包括证书和明文开关。需要特定证书、鉴权头或已有 gRPC 连接时直接注入自定义 SDK 工厂，并明确连接所有权。

[OTLP gRPC 导出器](https://pkg.go.dev/go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc) 在实际导出时建立连接。构造和 Start 成功不能证明接收端可用。使用独立的上报失败监控，退出时为最后一批导出留足时间。
