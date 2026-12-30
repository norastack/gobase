# httperror · HTTP 公开错误映射

API 与网关能复用错误响应策略。映射器构造后可并发读取。零值仅返回通用类别及 HTTP 标准文本，显式允许的“类别与原因”组合才会返回业务原因及指定文案。

```go
m, err := httperror.New(httperror.Entry{
    Kind: errorsx.NotFound, Reason: "Item.Missing", Message: "未找到资源",
})
if err != nil { return err }
return m.Write(w, operationErr)
```

| 分类 | HTTP |
| --- | --- |
| InvalidArgument、Unauthenticated、PermissionDenied、NotFound | 400、401、403、404 |
| AlreadyExists、Conflict、FailedPrecondition、ResourceExhausted | 409、409、412、429 |
| Canceled、DeadlineExceeded、Unavailable、Unimplemented | 408、504、503、501 |
| 未分类、Internal | 500 |

`Map(nil)` 返回零值，`Write(w,nil)` 返回 ErrNoError。先映射主错误，再合并诊断。响应仅含 code、message，禁用缓存。它不会自动输出请求 ID、校验明细、原始错误或 cause。多语言文案可以从 [i18n](../../i18n/README.md) 读取，并按语言预构建映射器。

仅在响应头未发出时调用一次 Write。若请求已经取消，由上层决定是否仍能应答。流式响应中途失败或写出失败后禁止追加第二份 JSON。运行 `go test -race ./errorsx/httperror` 可查看示例和传输失败测试。
