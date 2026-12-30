# stringsx

集合操作返回独立切片，空结果为 nil，比较区分大小写。Diff 保留第一个切片中未被排除的每次出现。Include 按第二个切片顺序保留交集及重复项。Unique 首次出现优先，UniqueTrimmed 先去除两端空白并跳过空字符串。FrequencySort 按频次降序去重，同频按首次出现排列。

```go
stringsx.UniqueTrimmed([]string{" a ", "a", "A"}) // [a A]
stringsx.SnakeCase("HTTPServer2ID")               // http_server2_id
stringsx.PascalCase("HTTPServer2ID")              // HttpServer2Id
stringsx.CamelCase("HTTPServer2ID")               // httpServer2Id
```

命名转换把字母、数字及组合标记以外的字符视为分隔符，保留组合标记，按相邻基础字符识别连续大写缩写与大小写边界，不保留原缩写大写方式。Reverse 反转 rune 序列，组合字符和表情序列可能被拆开。对协议字段使用已约定的拼写。

执行 `go test -race ./stringsx` 验证顺序、频次、空值和 Unicode。
