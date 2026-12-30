# errorsx · 业务错误分类

存储层、HTTP 处理器和后台任务可以保留同一条错误链。生产包只依赖标准库。应用选择 `Kind`，并给每个业务原因分配一个经审核的常量。

```go
const busy = "Conflict.SessionBusy"
err := errorsx.Wrap(errorsx.Conflict, busy, cause)
if e, ok := errorsx.Lookup(err); ok && e.Reason() == busy {
    // 根据操作是否可以重放，决定后续动作。
}
```

- `New` 直接创建分类错误。`Wrap(..., nil)` 返回 nil。`Error()` 只输出类别，`LogCode()` 提供稳定原因给 [log](../log/README.md)。保留 `errors.Is`、`errors.As`，能找回底层错误和领域类型。
- 只有类别时使用 `WrapKind(kind, cause)`，例如上游只提供通用 NotFound 状态。它保留类别和原始错误链，Reason 与 LogCode 均返回保留值 `unknown`，不会匹配同名业务原因。
- Reason 必须以 ASCII 字母开头，总长 1 至 64，后续允许英文字母、数字、点、短横线和下划线。`unknown` 为保留值。无效类别或原因不参与分类。语法检查无法辨别合法形态的敏感数据，严禁用请求值、用户标识和底层错误生成 Reason。
- `Lookup` 按深度优先的先序遍历识别具体的 `*Error`，跳过带类型的 nil。普通错误和 nil 均返回 `nil, false`。不接受第三方 As 产生的虚拟分类，解包发生 panic 或访问超过 4096 个节点时按未分类处理。
- 主业务错误先单独判断，再合并清理错误。否则 `errors.Join` 中的清理分类可能被选中。外层包装文本也可能带有敏感信息。HTTP 输出用 [httperror](httperror/README.md) 显式批准公开文案。
- [app.ExitCode](../app/lifecycle.go) 保留取消和超时语义。CLI 参数错误需要明确包装成 `app.UsageError`，普通业务分类不会自动改变退出码。

运行 `go test -race ./errorsx` 可验证并发读取、错误链、应用退出码及日志脱敏。
