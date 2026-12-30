# retry · 有界重试和条件轮询

[运行示例](retry_test.go) 可用 `go test -run Example ./retry` 执行。适合可重复的读取或有幂等保证的操作，也可用于等待后台资源就绪。

- `Do(ctx, policy, fn)` 串行执行。MaxAttempts 含首次，第一个失败序号是 1。次数耗尽或 Next 返回 false 时保留最后一个错误。负延迟同时返回 ErrConfig 与业务错误。每次调用前核对实际期限，零延迟仍检查预算。成功优先，避免提交成功后误重放。
- `Exponential` 从 Initial 开始逐次翻倍并封顶 Max。Jitter 在 0 到 1 之间，0 关闭随机缩短，1 在 1 纳秒至当前上限之间取值。由调用方明确提供可重试错误分类。需要遵守 Retry-After 时可自定义 Policy.Next。
- `Poll(ctx, interval, immediate, ready)` 在首次立即或延迟检查后，每次回调结束再等待完整间隔。仅 false、nil 继续，迟到的就绪信号返回上下文错误。传入带总期限的 ctx，回调必须响应取消。每次等待都能被取消。

请求 ID、去重记录和重放边界由业务管理。不要对已经输出的流或执行结果未知的非幂等操作盲目重试。驱动、网关与应用应统一分配预算。
