# grpcerror · 已批准的 gRPC 错误

服务端 `Mapper.Encode` 将业务错误转换为新 status，客户端 `Decode` 只根据状态码和明确批准的 ErrorInfo 生成分类。映射表可并发使用，零值只提供通用类别。

```go
m, err := grpcerror.New("items.example", grpcerror.Entry{
    Kind: errorsx.Conflict, Reason: "Item.Conflict",
    WireReason: "ITEM_CONFLICT", Message: "请刷新后重试",
})
```

服务端将 `m.Encode(primaryError)` 返回给 gRPC，客户端对 `m.Decode(rpcError)` 使用 `errorsx.Lookup`。HTTP 和 gRPC 可共用同一 Reason。符合 3 至 63 字节大写字母、数字和下划线格式的 Reason 可以省略 WireReason，要求首位为字母、末位不能是下划线。其余原因要显式映射。域名、两个方向的标识及消息都来自可信声明。

未归类错误降为固定 Internal。Conflict 对应 Aborted，AlreadyExists 单独映射，其余已支持类别与 gRPC 同名。未知域名、重复详情、类别不一致时忽略业务原因，使用通用类别。不会转发外部 message 或 metadata。原始远程错误仍位于错误链中，诊断时避免直接输出。运行 `go test -race ./errorsx/grpcerror` 验证映射。
