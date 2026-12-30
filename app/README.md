# app · Cobra、pflag 和 Viper

`github.com/norastack/gobase/app` 用于一次性 CLI 命令和常驻服务。Cobra 处理命令、位置参数、帮助和版本，pflag 定义选项及其类型，Viper 读取配置文件和环境变量。每个命令有自己的选项和配置实例。

**当前在开发分支，已发布的 v0.1.0 仅包含 log。** 在 gobase 根目录可以直接运行示例。

## 一次性命令

小命令可以用 `app.FlagsFunc` 注册参数。完整可运行示例见 [example_test.go](example_test.go)。

```go
var limit int
cmd, err := app.New(app.Config{
    Use: "list TEAM",
    Args: cobra.ExactArgs(1),
    Options: app.FlagsFunc(func(fs *pflag.FlagSet) {
        fs.IntVar(&limit, "limit", 20, "maximum jobs")
    }),
    RunE: func(cmd *cobra.Command, args []string) error {
        _, err := fmt.Fprintln(cmd.OutOrStdout(), args[0], limit)
        return err
    },
})
if err != nil {
    return err
}
return cmd.ExecuteContext(ctx)
```

`app.New` 返回原生 `*cobra.Command`，可直接调用 `SetOut`、`SetErr`、`SetArgs`，也可作为子命令传给现有的 `root.AddCommand`。每次执行创建新的命令和 Options，对象上的 pflag 值会随解析修改。多个子命令应分别构造各自的选项，公共父命令可以直接使用 Cobra。

## 常驻服务

[示例 worker](testdata/worker/main.go) 同时使用 `gobase/log` 和 `log/pflag`。在仓库根目录运行以下命令，用 Ctrl+C 停止。

```bash
go test -run Example -v ./app
go build -o /tmp/demo-worker ./app/testdata/worker
/tmp/demo-worker --help
/tmp/demo-worker --version
DEMO_WORKER_LOG_LEVEL=debug /tmp/demo-worker -c app/testdata/worker/config.yaml --worker.interval=2s
```

`app.Run(cmd)` 监听 SIGINT 和 SIGTERM。RunE 从 `cmd.Context().Done()` 收到取消，应停止接单、排空任务并关闭自己的资源。包不会调用 os.Exit。需要控制取消或测试时，直接调用 `cmd.ExecuteContext(ctx)`。日志器由命令入口在校验后创建，退出时关闭。仅使用 app 的程序不会编译 Zap 或 Kubernetes 依赖。

## 配置来源与优先级

优先级从高到低为 **显式命令行参数 → 环境变量 → 配置文件 → 注册时的默认值**。配置文件路径依次取 `--config/-c`、`<PREFIX>_CONFIG`、`Config.ConfigFile`。没有指定路径就跳过文件加载。不会自动搜索当前目录、HOME 和 /etc。显式文件不存在或无法解析时返回错误。设置 `NoConfig` 可关闭文件入口，环境变量仍然生效。

| 命令行 | 环境变量（示例命令 demo-worker） | YAML / JSON 的嵌套路径 |
| --- | --- | --- |
| `--worker.interval=2s` | `DEMO_WORKER_WORKER_INTERVAL=2s` | `worker.interval` |
| `--log.level=debug` | `DEMO_WORKER_LOG_LEVEL=debug` | `log.level` |
| `--log.add-caller=false` | `DEMO_WORKER_LOG_ADD_CALLER=false` | `log.add-caller` |

- 环境前缀默认取命令的完整路径，可通过 EnvPrefix 设置。转成大写，并将点、连字符和空格替换为下划线。显式空环境变量也是一个值。非法类型停止启动，不会回退到低优先级。
- 文件读取支持 YAML、JSON、TOML，按扩展名识别。选项的长参数名就是可配置的键，按点划分层级，叶子支持标量和标量数组。读取时使用 Viper 的大小写和格式解析规则，拒绝其枚举出的未知叶子键和 null 值。请勿同时混用嵌套键和同名点分键。
- pflag 负责转换标量，包括 duration、布尔值和逗号分隔的列表。文件中的数组替换默认列表，保留元素中的逗号。命令行显式指定的 false、0、空字符串及重复列表参数不会被覆盖。
- 只为通过 Options 注册的键加载配置。额外 Cobra flags、父命令的 persistent flags 和 pflag.Func / BoolFunc 回调仅通过 CLI 设置。日志配置文件应使用 log.add-caller 和 log.stacktrace-level，旧 disable-* 开关只兼容命令行。
- 配置文件和环境变量不会将 flag 标记为 Changed。Cobra 的必传标志和互斥组按实际 CLI 参数判定。跨来源的必填和组合限制放在 Validate 中。

## 启动顺序与边界

1. Cobra 先处理命令行、帮助、版本、位置参数与原生钩子。默认不接受位置参数。设置 Version 后提供 --version。
2. 进入 RunE 包装器，加载并合并配置，按需执行 `Complete() error`、`Validate() error`，最后执行用户的 RunE。任一步失败都不会继续启动。配置相关的操作请放在上述方法中，原生 PreRunE 早于配置合并。
3. 库返回错误，调用者负责输出和退出码。不会自动打印全量配置。类型转换错误保留错误链，默认错误文本不打印输入值。不要设置包含密钥的默认值，Cobra 帮助会展示默认值。业务校验和运行错误也应避免包含秘密。

与旧 goutils/pkg/app 的差异包括无进程级 Viper、无全局初始化钩子、不自动启动健康检查、不自动读取隐式文件和热更新。已有服务可复用 AddFlags、Complete、Validate，把原来的带上下文回调接到 RunE。Kubernetes 的 NamedFlagSets 和产品生命周期仍由各自入口管理。
