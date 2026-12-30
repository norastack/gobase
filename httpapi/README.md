# httpapi · 类型化请求与响应

使用标准库为每个路由声明输入类型和大小上限。Query 与 Path 接收请求和 DTO 指针，调用者明确选择允许绑定的字段。回调本身要支持并发调用。

```go
d := httpapi.Decoder[Patch]{
    MaxBytes: 64 << 10,
    Path: func(r *http.Request, p *Patch) error {
        p.ID = r.PathValue("id")
        return nil
    },
    Validate: func(p *Patch) error {
        return validation.Validate(validation.Required("enabled", p.Enabled))
    },
}
input, err := d.Decode(r)
if err != nil { return httpapi.WriteError(w, mapper, err) }
```

- MaxBytes 大于零时要求 application/json 或 application/*+json，正文为单个非 null JSON 值，默认拒绝未知结构体字段，数字解入 any 时保留 json.Number。大小限制同时覆盖未声明长度的正文。MaxBytes 为零时只绑定 Query、Path，不读取请求体。
- Validate 应返回 validation.Validate 的结果，或用 errorsx.InvalidArgument 显式标注输入错误。其他已分类错误保留类别，规则配置错误及未分类的回调故障按内部错误处理，原始原因可用 errors.Is 或 errors.As 检查。
- 顺序为 JSON、Query、Path、Validate。失败丢弃临时值。字段名大小写匹配、重复键处理沿用 encoding/json 规则。身份和授权范围单独从可信上下文读取。只允许路径设置的字段应使用 JSON 忽略标签。PATCH 的零值通过指针保留，区分 null 与缺省需自定义类型。
- WriteJSON 先序列化再提交状态。WriteError 对过大正文、错误媒体类型分别使用 413、415，其他错误复用 [httperror](../errorsx/httperror/README.md)。调用方只输出受审核的响应 DTO，已写入后禁止再写错误响应。

运行 `go test -race ./httpapi` 查看限量、取消和错误路径。
