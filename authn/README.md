# authn · 身份验证边界

HTTP 服务用 `authn.Bearer(r.Header.Values("Authorization")...)` 提取凭据，RPC 拦截器也可以直接注入 `authn.Verifier`。多个 Authorization、拼接值、空值和非法字符都拒绝。提取成功后必须调用 `Verify`，只有 `err == nil` 才能使用返回的 Principal。不同发行方下的 Subject 可能相同，接入授权前由服务映射成唯一主体。

[提取示例](authn_test.go) 与 [JWT 完整签发、验证及撤销示例](jwt/example_test.go) 可用 `go test -run Example ./authn/...` 执行。

| 错误 | 入口处理建议 |
| --- | --- |
| ErrMissing、ErrInvalid、ErrExpired、ErrRevoked | 拒绝认证，按协议返回统一认证失败 |
| ErrUnavailable | 拒绝继续，将依赖故障映射为服务不可用。注销接口不能报告成功 |
| context.Canceled、context.DeadlineExceeded | 结束本次请求，沿用入口取消和超时策略 |

`Revocations` 以发行方、用途和 ID 为键。只有验证器可以从已验证的声明中取键。不要记录原始凭据、完整授权头或后端诊断详情。使用 JWT 时见 [jwt](jwt/README.md)。

`NewMemoryRevocations(limit, nil)` 适合单进程和测试。命中时检查到期，写满时扫描清理已过期记录，空间仍不足则返回 ErrUnavailable。重启会丢失记录，多副本需要共享持久存储及一致的时间源。提供给验证器的存储由调用方管理生命周期。认证完成后，还需单独进行[授权](../authz/README.md)。
