# validation · 字段校验

用于请求参数、配置与 PATCH 的显式校验。只保留字段路径和规则名，按声明顺序返回所有失败项。

```go
err := validation.Validate(
    validation.Required("enabled", req.Enabled),
    validation.Length("display.name", req.Name, 1, 64),
    validation.Range("page", req.Page, 1, 100),
)
var v *validation.Violations
if errors.As(err, &v) {
    issues := v.Issues() // 返回独立副本
    // 用审核过的规则文案展示失败项。
    _ = issues
}
```

`Required` 只检查指针存在，零和 false 都可以明确提交。省略与显式 null 的区分由解码方保留。`Length` 按 Unicode 码点计数，拒绝非法 UTF-8。`NonBlank` 排除纯空白。数值范围包含两端。自定义结果可用 `Check{Field: "start", Rule: "BeforeEnd", OK: start.Before(end)}`。

复用规则或只校验部分字段时，用 `New(Rule[T]{Field: "page", Name: "Positive", Valid: ...})` 声明类型化验证器，再调用 `v.Validate(request, "page")`。省略字段列表将校验全部规则。未知字段返回 ErrField，空规则集、重复声明、无效上下界等返回 ErrRule。验证器可并发复用，调用者保证函数本身并发安全。

业务校验失败会携带 [errorsx](../errorsx/README.md) 的 `InvalidArgument.Validation` 分类。字段路径和规则名必须来自固定声明，不能依赖未审核的输入。字段路径由点分隔，每段以 ASCII 字母开头，每段最长 64 字节，整条最长 256 字节。运行 `go test -race ./validation` 查看反例。
