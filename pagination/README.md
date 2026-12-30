# pagination

用 `Window(page, size, fallback, max)` 将从 1 开始的页码换为从 0 开始的偏移和页长。请求提供 page、size，服务端提供默认页长和上限。给 GORM 等接收 int 的 API 使用 `WindowInt`，它还会拒绝当前平台无法表示的值。

```go
offset, limit, err := pagination.WindowInt(2, 0, 20, 100)
if err != nil {
    return err
}
// offset 为 20，limit 为 20。
```

要求 1 ≤ fallback ≤ max、page ≥ 1，size 为 0 采用 fallback。负数、超限和乘法溢出返回可由 errors.Is 区分的错误。出错时丢弃两个返回值，禁止用零或负数解除查询限制。

分页需稳定排序，偏移深度由服务限制。并发写入时偏移分页可能重读或漏读，游标和快照策略由产品定义。运行 `go test ./pagination` 和 `GOARCH=386 CGO_ENABLED=0 go test ./pagination` 可检查两种位宽的边界。
