# ptr

适合可选配置和 PATCH 字段。用 `value, present := ptr.Get(p)` 区分未提供与显式传入零值。需要区分 JSON 缺失和显式 null 时还要在解码层记录字段是否出现，单个指针不能提供三态。

- To 创建值副本的指针。FromOr 仅在 nil 时使用回退值。Map 在 nil 时不调用转换函数。
- Clone 浅拷贝，切片、映射及指针的底层数据仍共享。可用 `ptr.CloneBy(p, slices.Clone[[]int])` 复制切片，元素内的引用仍由业务处理。非空输入需要非空函数。
- Equal 按存在性和值比较。接口内含不可比较的动态值时返回 false。

调用方同步对共享内容的写入。运行 `go test -race ./ptr` 验证零值、nil 及引用共享。
