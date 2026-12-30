# 配置热更新

`app.New` 仍只加载一次配置。需要持续更新时，使用 `app.Reload[T]` 的 Command 方法构造同样的 Cobra 命令。使用者通过 Load 读取当前不可变快照。详见[完整可运行示例](testdata/reload/main.go)。

```go
type Settings struct {
    Workers int    `mapstructure:"workers"`
    Address string `mapstructure:"address"`
}

live := &app.Reload[Settings]{
    New: func() *Settings { return &Settings{Workers: 4} },
    Check: func(old, next *Settings) error {
        if old.Address != next.Address {
            return errors.New("address change requires restart")
        }
        return nil
    },
    OnError: func(error) { logger.Warn("configuration rejected") },
}
cmd, err := live.Command(app.Config{
    Use: "worker",
    RunE: func(cmd *cobra.Command, args []string) error {
        return serve(cmd.Context(), live.Load)
    },
})
```

## 复验

在 gobase 根目录构建，使用一份临时配置。示例启动后首条日志包含实际地址。另开终端请求该地址的 /readyz 和 /livez。

```bash
go build -o /tmp/reload-demo ./app/testdata/reload
cp app/testdata/reload/config.yaml /tmp/reload-demo.yaml
/tmp/reload-demo -c /tmp/reload-demo.yaml --worker.interval=2s
```

在另一终端依次修改文件，每次等待 applied 或 rejected 日志。切换到 false 后就绪应为 503，非法值不会替换快照，恢复 true 后就绪回到 200。存活状态始终为 200。

```bash
printf 'worker.accept: false\n' > /tmp/reload-demo.yaml
printf 'worker.unknown: 123\n' > /tmp/reload-demo.yaml
printf 'worker.accept: true\n' > /tmp/reload-demo.yaml
```

## 快照与关闭

1. 每个命令使用独立 Reload。New 必须每次返回新的指针及独立的可变成员，包含默认值。T 的指针可以实现 AddFlags、Complete、Validate。分组参数通过 Reload.Groups 绑定到本次候选对象。不要捕获上一次的 FlagSet 或启动配置指针。Config.Options、Settings、Groups 由该工厂统一提供。
2. 命令需要能选到配置文件。路径来自 -c、环境路径、ConfigFile 或 SearchPaths，启动后固定。帮助和版本查询不创建监听器。首次读取前即订阅父目录，首次校验成功后发布初始快照，组件 Start 时即可读取。Load 在此之前返回 nil。
3. 每次文件事件都重新构造候选，使用同一份启动 CLI 值、当前环境、现有文件及全新默认值。文件删除的字段不会继承旧值。保留显式零值和数组元素。仅修改环境变量不会主动触发重载。CLI 回调和 PersistentFlags 属于进程启动参数，不重复执行。
4. 依次执行解析、Complete、Validate 和可选 Check。Check 只参与更新，适合拒绝需要重启的地址、监听器和资源变化。解析失败、文件被删或校验失败保留旧值，OnError 接收原因。通过后原子替换指针并调用 ReportSources、OnChange。每个操作只调用一次 Load，不修改其返回的对象。
5. 监听文件所在目录，默认去抖 150 毫秒，支持原地写、临时文件重命名、删除再创建以及 Kubernetes 投射卷的 `..data` 链接切换。监听目录本身被移除时停止监听并通过 OnError 报告，需重新启动命令。只适用于能传递文件系统事件的挂载方式。
6. 监听器在其他组件之后启动，最先取消并回收。命令退出和启动失败均关闭文件监听。回调串行运行，必须尽快返回；回调不能直接修改共享配置或泄露包含秘密的错误信息。OnChange 发生在发布之后，不能用作回滚校验。需要拒绝候选时用 Check。

变更配置不会重新构造数据库、日志器或 HTTP 服务。应用按需读取快照或在 OnChange 中调用安全的动态更新接口，例如 logger.SetLevel。检查与更新资源的并发约束由应用负责。
