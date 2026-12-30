# schedule · 单进程定时任务

[可运行示例和虚拟时钟测试](schedule_test.go) 可用 `go test -race ./schedule` 执行。适合本地缓存清理、报表和低频维护任务。

1. `New(Config{Location: time.UTC, MaxConcurrent: 4})` 创建实例。Add 登记唯一名称，Spec 使用 [robfig/cron](https://pkg.go.dev/github.com/robfig/cron/v3) 的分、时、日、月、周五字段。字段支持单独的通配符 `*` 或 `?`，也支持数字、英文月份或星期缩写及其范围（如 `MON-FRI`）组成的非空逗号列表。通配符和各列表项均可加正整数步长（如 `*/5`）。拒绝空项、通配符混排及带通配符的范围。设置 <code>Seconds: true</code> 则必须使用前置秒的六字段。两种模式也都接受 <code>@every 5s</code> 等整秒间隔，至少一秒，首次触发对齐到整秒。所有任务使用配置时区，不接受嵌入时区或其他描述符。建议使用 UTC，避免夏令时跳变导致错过触发。
2. Start 传入整个运行期上下文。允许动态 Add、Update 和 Remove。替换先验证，失败保留原任务。正在执行的旧函数继续运行，其并发占用按任务名保留，旧定义的未执行触发失效。List 返回独立快照，定义替换后新一代计数重新开始。
3. 默认 Skip 跳过同名重叠运行。Parallel 允许并行，仍受实例总上限控制。Trigger 手动异步执行，超限返回 ErrBusy，定时触发超限直接计入 Skipped。没有等待队列。错误与 panic 都计入 Failed，panic 还单独计数。业务自行记录必要诊断，避免日志包含敏感参数。
4. Drain 阻止新触发及配置修改。Stop 或父上下文结束会取消任务。Stop 等待至调用者期限，超时返回可用 errors.As 提取的 StopError，Running 含未结束任务的名称与数量。可再次 Stop 等待。任务必须响应取消，不得在自身回调里等待调度器退出。

实例只能启动一次。每副本独立触发。跨副本去重、错过任务补偿、持久化执行权和幂等保护需要业务实现。
