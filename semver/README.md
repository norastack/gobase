# semver

复用 golang.org/x/mod/semver 比较 Go 标签，并要求完整的 `v主.次.补丁`。允许预发布和构建元数据，拒绝缺少 v 的版本、不完整版本、多余空白和非法前导零。Parse 保留原标签。Compare 验证两端，按版本优先级返回 -1、0 或 1，忽略构建元数据。

```go
best, err := semver.Highest(tags, semver.Constraints{
    Major: "v2", Min: "v2.1.0", Max: "v3.0.0",
})
```

Major 为空时不限主版本，可显式选择 v0。Min 包含边界，Max 不包含。默认排除预发布，AllowPrerelease 开启后同样按给定区间比较。Filter 保留输入顺序及重复项，全无匹配时返回 nil 切片。Highest 优先选择第一个并列标签，无匹配返回 ErrNoMatch。任一候选版本格式错误都会使整次选择失败。此包不判断模块路径是否匹配主版本，也不替代仓库发布规则。

运行 `go test -race ./semver` 验证严格解析、跨主版本、预发布、构建元数据和空集合。
