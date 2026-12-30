# structx

按受信任的 Go 字段名白名单做浅提取或浅复制。白名单应在代码中定义，不能把用户请求中的任意字段名直接传进来。

```go
values, err := structx.Extract(source, "Name", "Enabled")
changed, err := structx.Copy(&target, source, "Name", "Enabled")
```

源为结构体或一级非空指针，目标必须为可写结构体指针。只读取直接声明的导出字段，不展开嵌入字段、不解析标签。拒绝空白名单、重复字段、缺失字段、不可访问字段和不可赋值类型。errors.Is 可以区分失败类型。提取失败不返回部分结果。复制在全部检查通过后才写入，错误时 changed 为 false，目标不变。

比较采用 reflect.DeepEqual，值相等不覆盖，即使底层地址不同。不同字段按赋值语义复制，包括零值和带类型的 nil。切片、映射和指针可能共享底层数据。请避免复制锁或其他禁止复制的对象。多协程同时写入同一对象需要调用方同步。

执行 `go test -race ./structx` 验证前一字段可写、后一字段类型错误时零写入，以及重复复制无变更。
