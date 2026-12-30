# jwt · 固定用途的 Ed25519 凭据

[可执行示例](example_test.go) 覆盖创建实例、签发、认证和撤销。运行 `go test -run Example ./authn/jwt`。后台签发服务持有私钥，API 服务只需可信公钥。示例临时生成密钥，实际部署从受控密钥管理设施取得。

- `Config` 的 Issuer、Audience、Purpose 必填。访问和刷新凭据使用不同的 Purpose，入口根据可信路由选择实例。TTL 为正整数秒，签发时按秒截断，验证时限制最长有效期。自定义 Now 必须并发安全，签发、验证和撤销使用一致时钟。
- `NewSigner` 和 `NewVerifier` 各复制密钥。只接受 EdDSA、Ed25519 与恰为 alg 和 typ=JWT 的头部，不解析远程密钥位置。轮换密钥时在服务层受控替换实例。该格式不能直接消费历史令牌或携带 kid 的外部 OIDC 身份凭据。
- `Issue(ctx, subject)` 每次生成随机 jti。验证要求单一受众、确切用途、主体、iat、nbf 和 exp，并满足 iat ≤ nbf ≤ 当前时间 < exp。令牌最多 8192 字节。缺失约束与解析失败都不给出身份。使用 [golang-jwt/jwt/v5](https://pkg.go.dev/github.com/golang-jwt/jwt/v5) 完成签名和验证。
- `Revocation{Store: store, Timeout: time.Second}` 对读写均设置子期限，存储必须响应取消。校验通过后才查撤销状态，查完再次检查令牌有效期、请求与查询期限，迟到的结果不能用于认证。Revoke 幂等写入，过期返回 authn.ErrExpired，存储失败返回 authn.ErrUnavailable。若存储在期限届满或取消后确认已写入，`errors.Is(err, jwt.ErrRevokedLate)` 为真，无需重放。该错误也匹配 authn.ErrUnavailable 和相应的上下文错误。先检查 ErrRevokedLate，再判断其他错误，未获确认不能推断写入失败。只有明确接受自然到期的用途才选 `Revocation{Disabled: true}`，此时允许缺失 jti，Revoke 返回 ErrDisabled。
- 不将令牌、签发器或验证器对象整体写入日志。JWT 载荷没有加密，不要放入机密。调用方负责业务状态、密钥生命周期、跨服务时钟同步和授权。
