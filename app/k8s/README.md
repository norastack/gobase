# Kubernetes 分组参数接入

`github.com/norastack/gobase/app/k8s` 将 component-base 的 `cliflag.NamedFlagSets` 接到 gobase/app。适配器只负责命令、选项和校验。它不会自动修改 klog、注册 Kubernetes 全局参数、创建集群客户端或启动控制器。

## 已有服务

传入实现 `Flags() cliflag.NamedFlagSets` 的选项结构体指针。每条命令使用全新实例。下面的 opts 和 run 是消费项目的选项对象和运行函数。

```go
cmd, err := k8s.New(app.Config{
    Use:         "na-gateway",
    Version:     "dev",
    SearchPaths: app.SearchPaths("na-gateway"),
    RunE: func(cmd *cobra.Command, _ []string) error {
        return run(cmd.Context(), opts)
    },
}, opts)
```

原选项含有 config 或 version 时，应明确选择所有者。比如 `k8s.New(cfg, runnerOpts, "config")` 让 app 负责 -c 和 --config，再使用 cmd.AddCommand 挂载原有子命令。若继续让应用自行处理文件，可以设置 NoConfig 并保留旧 flag。不要同时保留两个文件加载入口。

- 保留分组顺序、原有取值目标、帮助、短参数和 NormalizeNameFunc。缺少 Order 记录的组按名字排序追加。遗漏集合、重复项和与内置 flag 的冲突均会报错。
- 适配器复制 flag 元数据，共享其 Value 指向的业务变量。原有 FlagSet 的解析错误策略不会接管 Cobra。旧代码若依赖原始 flag 的 Changed，应改为读取命令上的 flag 或 ReportSources。
- 选项上的 Complete() error、Validate() error 和 Validate() []error 都会被转发。返回多个错误时支持 errors.Is / errors.As。Config.Options 和 Settings 由 New 提供，Config.Groups 可以补充其他独立分组。
- 若 Flags 本身带参数，先自行取得 sets，再调用 `groups, err := k8s.Groups(sets, "config")`，把 groups 放入 Config.Groups。此时由入口提供 Settings、校验和命令级归一化策略。
- 使用 klog 的组件继续遵循现有日志所有权。按需显式安装 [klog 适配器](../../log/adapters.md)，避免与 component-base 重复接管。
