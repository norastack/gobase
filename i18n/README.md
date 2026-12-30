# i18n · 不可变译文表

同一份词条支持 CLI 的显式语言选择和服务端逐请求语言选择。支持内存映射和 fs.FS。每次成功创建独立表，切换由应用管理，失败时可继续使用前一份。

```go
c, err := i18n.Load(files, "messages", "zh")
if err != nil { return err }
lang, ok := c.Negotiate(r.Header.Get("Accept-Language"))
if !ok { /* 上层可返回 406，或明确允许回退到默认语言 */ }
text, found := c.Text(i18n.WithLocale(r.Context(), lang), "Item.Missing")
```

- 在可信目录中放置 `zh.json`、`en.json` 等文件。内容形如 `{"Item.Missing":"未找到资源"}`，单文件最多 1 MiB。仅加载本层 JSON。非法 JSON、重复 ID、空文案和默认语言缺词条都会使加载失败。
- `New` 会复制调用方提供的两层映射。ID 最长 128 字节，限英文字母、数字、点、短横线、下划线。文案按字面值返回，不执行模板。原因标识始终保留原值。
- 语言标签支持 2 到 8 字母的主语言和连字符分隔的 1 到 8 位字母数字子标签，统一转小写。查找顺序为完整标签、逐级父标签、默认语言。缺失返回空串和 false，应用提供最终的固定文案。
- `Negotiate` 对每种支持的语言选择最具体的范围，按 q 值及顺序决定，支持星号和拒绝权重 0。缺失、完全无效或大于 8192 字节的输入选择默认语言。有效但无法匹配时返回空串和 false。该策略不做语言别名和区域推断。

运行 `go test -race ./i18n` 验证文件加载、请求隔离和回退。
