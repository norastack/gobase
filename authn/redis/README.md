# authn/redis · 共享撤销记录

将 `redis.New(client, "service")` 的结果交给 [jwt](../jwt/README.md) 的 Revocation.Store，并提供正数 Timeout。命名空间为 1 到 64 位字母、数字、下划线或连字符。实例与测试应使用不同的命名空间。客户端由调用方关闭。

- 需要 Redis 6.2 及以上的 EVAL、GET 与 [SET PXAT](https://redis.io/docs/latest/commands/set/)。一个 Lua 脚本按绝对毫秒截止时间原子地延长记录，重复或并发撤销不会缩短有效期。只向验证通过的令牌写入撤销记录。
- 键中分段编码发行方、用途和 jti，编码可逆，避免将这些值写入诊断日志。值是到期毫秒数。部署方须保证时钟同步、持久化、主节点读取和容量保障，提前淘汰、丢数据或从陈旧副本读取都可能导致撤销失效。
- 使用直接执行的 go-redis 客户端，拒绝 Pipeline 和 TxPipeline。只有 Redis 明确回复键不存在才判为未撤销。空响应、未执行和写入未确认均视为不可用。若写入确认与取消交错，存储保留已确认的成功结果，由 jwt.Revoke 标记迟到确认。配置 ContextTimeoutEnabled、I/O 超时和重试上限。错误统一为 authn.ErrUnavailable 或上下文取消，入口必须拒绝继续。
- [可执行示例与测试](redis_test.go) 默认离线。仅在专用临时 Redis 上设置 GOBASE_REDIS_ADDR，运行 `go test -race -count=1 ./authn/redis` 可检查并发写入和原生 TTL。测试仅使用随机前缀。
