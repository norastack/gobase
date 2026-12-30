# filex

为生成器、清单和缓存提供文件检查与路径组合。目录创建、权限调整和清理由应用负责。小文件发布可使用 [atomicfile](../atomicfile/README.md)。

```go
dir, err := filex.OutputDir("./generated")
if err != nil {
    return err
}
entries, err := filex.MatchEntries(dir, `\.go$`)
```

- IsRegular 和 IsDir 跟随符号链接。缺失返回 false、nil，其他错误向上传递。OutputDir 按原始路径检查目录，清理后的绝对路径须指向同一目录。Windows 会在查询前清理路径，因此直接拒绝 `..` 路径段。检查无法防止并发替换目录。用 filepath.Join 拼接，不依赖末尾分隔符。
- MatchEntries 用正则匹配直接子项的名称，按名称顺序返回完整绝对路径。包含匹配的目录和链接，不递归。读取失败直接返回错误，不列出上一级。
- JoinLocal 接收可信根目录与斜杠分隔的相对路径。拒绝空段、点段、反斜杠、冒号和 NUL。只做词法检查，不能约束符号链接指向。需要在不可信目录中读写时使用 os.OpenRoot。
- ShardPath 从 ASCII 字母、数字、下划线或连字符组成的标识前缀生成分片目录，先验证尺寸再切片。`ShardPath("abc123xyz", 2, 3)` 在 Unix 上得到 abc/123。
- ZIPStored 仅检查 ZIP 目录元数据，至少一个非目录项且全部采用 Store 方式才返回 true。不验证内容完整性、解压路径或资源上限。

运行 `go test -race ./filex` 验证并发目录读取、缺失目录、非法正则、混合 ZIP 和路径边界。
