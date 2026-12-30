# store

提供带显式租户的类型化数据访问契约，以及独立于数据库驱动的查询检查。具体实现见 [store/gorm](gorm/README.md)。此包仅依赖标准库和 [pagination](../pagination/README.md)。

```go
policy, err := store.NewPolicy(store.Config{
    Tenant: "tenant_id", ID: "id", Filterable: []string{"active"},
    Sortable: []string{"priority"}, Mutable: []string{"active"},
    DefaultSize: 20, MaxSize: 100,
})
if err != nil {
    return err
}
plan, err := policy.Plan(store.Query{
    Page: 1, Where: []store.Filter{{Column: "active", Value: false}},
    Order: []store.Order{{Column: "priority", Desc: true}},
})
```

- 配置由开发者维护。用实际数据库列名，只接受 ASCII 字母、数字、下划线且不能以数字开头。拒绝仅大小写不同的歧义名称。租户列和主键列不能进入任何白名单，主键自动允许排序。
- Plan 为独立副本，按白名单检查相等过滤和排序，同列不可重复，未显式排序主键时自动追加主键升序。页码从 1 开始，零页长采用配置值。Plan 不包含租户，执行器仍需从可信身份加入租户条件。
- CheckFilters、CheckChanges 只接收内置字符串、布尔、有符号和无符号整数（不含 uintptr）、浮点和 time.Time。拒绝 nil、SQL 表达式、任意结构和自定义类型。更新列必须显式列出，零值不会省略。
- Repository 接口按模型和主键类型约束操作。每次调用明确传递租户；不注册全局身份、模型或日志器。适配器负责用绑定参数和准确类型执行查询。

运行 `go test -race ./store/...` 可检查并发复用、查询边界和适配器事务。
