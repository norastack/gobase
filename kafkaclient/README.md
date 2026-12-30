# kafkaclient · 独立 Kafka 读写端

基于 kafka-go。生产者和消费者使用独立构造函数。创建成功只说明本地配置可用，消费组会在后台建立连接。业务负责消息键、分区策略、重试幂等、补偿和位点恢复。

```go
cfg := kafkaclient.Config{
    Brokers: []string{"127.0.0.1:9092"}, Topic: "items", Timeout: 3*time.Second,
}
writer, err := kafkaclient.NewWriter(kafkaclient.WriterConfig{
    Config: cfg, RequiredAcks: new(kafka.RequireAll), Balancer: &kafka.Hash{},
})
if err != nil { return err }
defer writer.Close()
return writer.WriteMessages(ctx, kafka.Message{Key: []byte(orderID), Value: payload})
```

- RequiredAcks 必填，传入 RequireNone、RequireOne 或 RequireAll，显式的零也会保留。默认同步发送，异步模式必须提供并发安全的 Completion 回调。回调不得等待本实例关闭。消息超时后结果可能不明，禁止无条件重放。
- Balancer 默认使用 LeastBytes，同键消息也可能分散到不同分区。示例中的 Hash 在分区数不变时把同一键映射到相同分区，无键消息轮询分配。自定义策略需支持并发，传入带类型的 nil（如空的 kafka.BalancerFunc）会返回 ErrConfig。若要求同键顺序，请统一生产者的分区策略、按键串行写入、处理重试和重复消息，并按分区顺序消费和确认。扩分区可能改变键的映射。
- Shutdown(ctx) 停止接收新写入（返回 io.ErrClosedPipe），等待在途写入退出后关闭底层 Writer 并排空异步回调。每个调用者按自己的期限等待。超时不保证消息已经取消，后续 Close 可以等待真实完成。底层连接池归 Writer 所有。
- `NewReader(ReaderConfig{Config: cfg, Partition: new(0)})` 读取指定分区。使用 GroupID 时不得同时指定分区。返回原生 Reader，调用方负责 Close。需要业务处理成功后再确认时，使用 FetchMessage 和 CommitMessages。CommitInterval 为零时同步提交。按分区确认连续完成的位点，避免跳过较小的未完成位点。
- SASLMechanism 接受大小写不敏感的 PLAIN、SCRAM-SHA-256、SCRAM-SHA-512。启用认证必须同时提供用户名、密码和有效校验的 TLS 配置。凭据不会进入构造错误和常规配置输出。上游 SDK 的消息、回调、返回错误和 Reader.Config 仍可能包含敏感数据。

在临时单机 Kafka 设置 `GOBASE_KAFKA_ADDR=host:port` 后运行 `go test -race -count=1 ./kafkaclient`。测试创建独立主题，验证同步、异步、分区读取和消费组提交，再删除该主题。`TestIntegration/Rebalance` 另建双分区主题和随机消费组，验证第二个消费者加入、退出后的分区分配和位点衔接，并删除该组和主题。未配置时只运行本地测试。集成测试没有覆盖多副本故障或生产认证。
