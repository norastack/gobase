# distlock/sql

包名为 `sqllease`。借用已探活的 PostgreSQL 或 MySQL 连接池，所有读写走同一个可写主库。显式调用一次 `backend.Migrate(ctx)` 创建 gobase_leases 表。既有表由应用核对二进制键、主键唯一性和事务支持。运行期构造不迁移、不关池。

```go
backend, err := sqllease.New(db, sqllease.Postgres)
if err != nil {
    return err
}
lease, err := backend.Acquire(ctx, "import:7", 15*time.Second)
if err != nil {
    return err
}
err = lease.WithinTx(ctx, func(tx *sql.Tx) error {
    _, err := tx.ExecContext(ctx, "UPDATE imports SET complete=true WHERE id=$1", 7)
    return err
})
cleanup, cancel := context.WithTimeout(context.Background(), time.Second)
defer cancel()
return errors.Join(err, lease.Release(cleanup))
```

申请时先建立或锁住行，取得行锁后再取数据库时间判断是否过期。续期和释放均检查持有者及有效期。进程崩溃时过期记录可由下一次申请覆盖。锁名空间需要控制规模，归档过期行应避开活跃租约，由部署方管理。

WithinTx 对同库的短事务生效。先锁住同一租约行，回调前和提交前验证所有权及有效期。这会阻塞续期和接管，回调需有短期限。只通过 tx 操作事务表，禁止手动提交、DDL、外部调用或跨库写入。提交结果不明时用业务操作 ID 核实。它不向其他资源颁发写入凭据。

仅在隔离测试库设置 `GOBASE_MYSQL_DSN` 或 `GOBASE_POSTGRES_DSN`。从模块根执行 `go test -race -count=1 -run TestBackends ./distlock` 会创建并保留锁表，使用随机键，强制一个测试租约过期，再验证新所有者接管后旧回调不能进入。
