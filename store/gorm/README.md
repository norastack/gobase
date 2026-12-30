# store/gorm

包名为 `gormstore`。使用已经打开的 GORM 根句柄或显式事务，不负责关池。支持 PostgreSQL、MySQL 和 SQLite。配置 GORM 时可注入 [log/gorm](../../log/gorm/gorm.go)；仓库不会替换调用方日志器或重复记录整行数据。

```go
type Item struct {
    Tenant string `gorm:"primaryKey"`
    ID int `gorm:"primaryKey;autoIncrement:false"`
    Version int
    Active bool
}
cfg := store.Config{
    Tenant: "tenant", ID: "id", DefaultSize: 10, MaxSize: 100,
    Filterable: []string{"version"}, Mutable: []string{"active", "version"},
}
err := gormstore.WithinTx(ctx, db, nil, func(ctx context.Context, tx *gorm.DB) error {
    repo, err := gormstore.New[Item, int](tx, cfg)
    if err != nil {
        return err
    }
    return repo.Update(ctx, "tenant-a", 7,
        store.Changes{"version": 4, "active": false},
        store.Filter{Column: "version", Value: 3})
})
```

## 范围与约束

- 使用根句柄或回调提供的事务。每次操作从新会话开始，预拼接的 Where 等条件不会沿用。调用者负责可信身份、模型、插件、钩子及实际数据库约束。模型必须是结构体，主键为 ID 或租户与 ID 组合。构造时核对 GORM 映射的数据库列名，不查询线上表结构。部署时单独核实 DDL，确保租户为不会截断或补齐的字符串、主键唯一且与模型声明一致。
- 租户、主键和过滤、排序、更新白名单列不支持 GORM 自定义序列化器。查询和更新直接绑定原值，无法保证与结构体写入的编码一致。即使未列入白名单，带有默认值或自动更新时间的列也不能使用序列化器，GORM 可能在创建或更新其他字段时绕过编码写入。无默认值且不自动更新的普通非白名单列可使用序列化器。租户和主键也不得配置自动更新时间，注意 GORM 会根据 `UpdatedAt` 字段名推断此设置。上述模型在 New 时返回 store.ErrConfig。更新时排除租户和主键。
- 租户必填且不带首尾空白。字符串标识在普通相等判断外再做精确比较，避免不区分大小写的排序规则把不同标识视为相同。创建需要模型租户与请求一致。非自增主键必须非零。仓库不级联写关联。
- 过滤和更新值的动态类型须与模型字段一致，并遵守 [store 允许类型](../README.md)。更新和删除始终绑定租户和非零主键，附加条件以 AND 合并。更新不会补插记录。零影响行返回 ErrNoMatch，可能是记录缺失、版本不符，或 MySQL 统计实际变化且新旧值相同。并发更新可附加旧版本条件并同时推进版本。
- List 返回当前页、过滤后总数与错误。计数和读取是两条 SQL，一致快照需要选择合适的事务隔离。Get 缺失可用 errors.Is 匹配 store.ErrNotFound。
- WithinTx 回调只能使用借入的事务，禁止外传、手工提交、回滚或嵌套启动。错误与取消触发回滚，保留清理失败。panic 回滚后继续传播。提交状态未知时用业务操作标识核实，不自动重试。
- 单独的迁移任务可调用 `gormstore.Migrate(ctx, db, &Item{})`，传入有序模型指针清单，先检查重名再执行 AutoMigrate。关联迁移依赖 GORM 配置。DDL 可能部分成功，需另行管理版本和回退。正常构造不执行迁移。

在模块根运行 `go test -race ./store/gorm`。SQLite 集成测试需要 CGO，禁用时保留事务故障测试。
