# sqlpool/mysql

使用 go-sql-driver/mysql 的原生 DSN。需要读取 time.Time 字段的应用应按驱动规则配置 parseTime。 凭据和连接串只能来自可信配置。建池遵循 [sqlpool](../README.md) 的参数、探测与回收约定。

```go
db, err := mysql.Open(ctx, dsn, sqlpool.Config{
    MaxOpen: 8, MaxIdle: 2, PingTimeout: 2 * time.Second,
})
if err != nil {
    return err
}
defer db.Close()
```

空连接串与解析错误返回固定消息。驱动探测错误可以用 errors.Is 判断，避免输出展开后的原始错误。需要自定义连接器时直接调用 sqlpool.Open。

执行 `go test ./sqlpool/mysql` 验证配置及取消。仅在独立测试库设置 `GOBASE_MYSQL_DSN`，执行 `go test -count=1 -run TestDrivers ./sqlpool` 会创建随机前缀的临时表，验证 GORM 读写后删除。
