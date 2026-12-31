# app · Cobra、pflag 和 Viper

`github.com/norastack/gobase/app` 用于一次性 CLI 命令和常驻服务。Cobra 处理命令、位置参数、帮助和版本，pflag 定义选项及其类型，Viper 读取配置文件和环境变量。每个命令有自己的选项和配置实例。

自 v0.2.0 起提供。需要 Go 1.26 或更高版本。配置好私有仓库读取权限并将 `github.com/norastack/*` 加入 `GOPRIVATE` 后安装。

```bash
go get github.com/norastack/gobase/app@v0.3.0
```

在 gobase 根目录可以直接运行示例。

## 常驻服务扩展

| 能力 | 接入方式 |
| --- | --- |
| [配置热更新](reload.md) | 使用 Reload[T].Command，读取独立、经校验的最新快照 |
| [健康检查](../health/README.md) | 直接使用 health.Server，或用 app/health 注册参数及生命周期 |
| [Kubernetes 适配](k8s/README.md) | 用 app/k8s.New 接收已有 NamedFlagSets 选项 |

[组合示例](testdata/reload/main.go) 在运行中更新接单开关和轮询间隔，拒绝热改监听地址。普通命令不会主动开端口或启动配置监听器。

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
/tmp/demo-worker --version=raw
DEMO_WORKER_LOG_LEVEL=debug /tmp/demo-worker -c app/testdata/worker/config.yaml --worker.interval=2s
```

`app.Run(cmd)` 监听 SIGINT 和 SIGTERM。RunE 从 `cmd.Context().Done()` 收到取消，应停止接单、排空任务并关闭自己的资源。包不会调用 os.Exit。需要控制取消或测试时，直接调用 `cmd.ExecuteContext(ctx)`。日志器由命令入口在校验后创建，退出时关闭。仅使用 app 的程序不会编译 Zap 或 Kubernetes 依赖。

## 分组参数与配置

简单命令使用 Options 或 FlagsFunc。大型服务可以在 Groups 回调中调用 NamedFlagSets.FlagSet，帮助按首次注册顺序输出各组，组名不会自动添加到参数名前。

```go
type Database struct {
    Timeout time.Duration `mapstructure:"timeout"`
    Password string       `mapstructure:"password"`
}
type Options struct {
    Addr string     `mapstructure:"listen-address"`
    DB   *Database  `mapstructure:"database"`
}
```

下例将结构体交给 Settings，把可公开的参数注册到命令。使用时需在 RunE 中检查可选的 DB 指针或在 Validate 中要求它非空。

```go
o := new(Options)
logs := logging.New("gateway")
cmd, err := app.New(app.Config{
    Use: "gateway", Version: "dev", Settings: o,
    Groups: func(g *app.NamedFlagSets) {
        g.FlagSet("gateway").StringVar(&o.Addr, "listen-address", ":8080", "HTTP address")
        logs.AddFlags(g.FlagSet("log"))
    },
    FileOnly: []string{"database.password"},
    Aliases: map[string]string{"addr": "listen-address"},
    Lifecycle: []app.Lifecycle{logs},
    RunE: func(cmd *cobra.Command, args []string) error {
        logs.Logger().Infow("gateway ready", "addr", o.Addr)
        return nil
    },
})
```

其中 logging 导入 `github.com/norastack/gobase/app/logging`。配置示例使用合成值。

```yaml
listen-address: ":9090"
database:
  timeout: 750ms
  password: example-only
log:
  level: info
  format: json
```

| 注册方式 | CLI | 环境变量 | 文件 |
| --- | --- | --- | --- |
| Options.AddFlags、Groups 中的值参数 | 是 | 是 | 是 |
| 显式 mapstructure 标签、没有同名 flag 的导出字段 | 否 | 是 | 是 |
| FileOnly 指定的未注册为 flag 的字段 | 否 | 否 | 是 |
| PersistentFlags、额外 Cobra flags 和 Func/BoolFunc 回调 | 是 | 否 | 否 |

Settings 必须是结构体指针，缺省时读取 Options 上的标签。支持嵌套结构体、指针、`mapstructure:",squash"`、`mapstructure:"-"`、标量和标量列表。只有显式标签才加入结构体配置。若已有同名 flag，则由该 flag 的绑定目标和解析器负责赋值。一个变量应只有一个规范键，旧文件名通过 Aliases 映射到规范键。别名不能同时与规范键出现。环境变量只使用规范名。

在父命令上设置 `PersistentFlags: app.FlagsFunc(...)` 可把 CLI 参数传给子命令。每个可执行叶子负责自己的配置和生命周期。父命令的本地参数、RunE 和生命周期不会在子命令上重复运行。需要共享一个根目录配置时由入口明确传入各叶子的 ConfigFile 或搜索策略。

## 配置优先级与安全边界

- 值优先级为 **显式 CLI → 环境变量 → 配置文件 → 注册时默认值**。普通环境变量显式置空仍是一个值，命令行的 false、0 和重复数组参数也会保留。配置不会把 flag 标为 Changed，跨来源的必填条件用 Validate 检查。
- 文件来源依次为 `--config/-c`、非空 `<PREFIX>_CONFIG`、ConfigFile、SearchPaths。显式 `--config=` 报错。显式路径缺失或文件损坏时停止启动。默认不搜索文件。设置 `SearchPaths: app.SearchPaths("na-gateway")` 可依次搜索当前目录、用户目录下的 .na 和 /etc/na，每个目录依次尝试命令名加 .yaml、.yml、.json、.toml。只在受信任的目录启用自动搜索。NoConfig 禁用文件，保留普通环境变量。
- EnvPrefix 默认取命令全路径，转为大写并把空格、点和连字符替换为下划线。例如 `demo-worker --log.level` 对应 `DEMO_WORKER_LOG_LEVEL`。可设置固定前缀。
- JSON 保留整数原文，YAML 和 TOML 在合并前解码。结构校验先于来源覆盖。未知字段、null、空节、重复路径、大小写冲突、同一节混用嵌套和点分写法都会失败，即使 CLI 已经给出替代值。结构有效后仅转换最终选中的值。文件列表替换默认值，元素中的逗号原样保留。
- ReportSources 在校验通过后只提供键名和来源（flag、environment、file、default）。常见口令、令牌、凭据键默认不展示帮助默认值，额外字段通过 SensitiveFlags 指定。不要把真实秘密放入 usage、默认值或位置参数。业务返回的错误和解包后的底层错误也可能包含输入。
- 框架解析和校验失败会尝试恢复标准标量、列表参数和已解码的标签字段。自定义 Value 必须能通过 Set(String()) 恢复。用户回调产生的外部副作用、Cobra 自身的解析状态、任意业务对象修改不属于回滚范围。每次执行均应新建命令。重复长短参数由注册边界转成构造错误，业务代码自身的 panic 继续向外传播。

## 生命周期

1. Cobra 解析参数、位置参数和原生钩子。帮助和版本命令提前返回。原生 PreRunE 早于配置合并，需要最终配置的逻辑请放到 BeforeRun。
2. 合并配置后依次调用 Complete、Validate。优先选择 Options 的方法，未提供 Options 时使用 Settings 的方法。两者都是可选的。校验阶段不要打开数据库、文件或监听端口。
3. 按顺序调用 Lifecycle 的 Start，随后调用 BeforeRun 和 RunE。任一步失败均不继续启动。可用 `app.Hook{OnStart: ..., OnStop: ...}` 组合函数。
4. 先逆序调用所有已启动组件的可选 Drain()，再逆序调用 Stop。Drain 应立即停止接单且不能阻塞。一个 Stop 返回错误不阻断后续清理。失败的 Start 负责释放其部分资源。Stop 共享一个与请求取消分离的超时上下文，默认 15 秒，可通过 ShutdownTimeout 设置。关闭期限是协作式的，组件必须处理 ctx.Done()。运行及关闭错误通过 errors.Join 合并。

将日志组件放在 Lifecycle 首位，保证最后关闭。可用 `logging.New("worker")` 配置日志，调用其 AddFlags 注册参数，使用 Logger() 获取实例。设置 StartupVersion 可输出公开的版本和 Go 运行时信息。Global 默认关闭，仅在独占进程默认日志器的程序中开启；退出时恢复原实例。核心 app 不导入 Zap 和 Kubernetes。

## 版本与退出

`Version` 设置短版本。可用 `version.Read("")` 获取运行程序的构建信息，传入 BuildInfo 可补充构建日期。指定版本后，`--version` 输出 Cobra 版本字符串，`--version=raw` 输出 JSON，包含可用的提交、工作树状态、编译器及平台信息。未提供构建元数据的字段会省略。

`app.Run(cmd)` 返回错误，由 main 自行处理。需要整数退出码时用 `app.RunContext(ctx, cmd)`，它负责执行及错误输出，不调用 os.Exit。也可以单独使用 `app.ExitCode(err)`。正常结束为 0，其他运行错误为 1，参数或配置错误为 2，超时为 124，取消为 130。服务处理信号并正常返回 nil 时仍为 0。用 errors.As 匹配 *app.UsageError，用 errors.Is 判断原始原因。

## 从旧 goutils 迁移

已有 Options.AddFlags、Complete 和 Validate 可以直接复用。使用旧 Flags 方法的服务可先将 opts 作为 Settings，在 Groups 中按原 Order 逐组调用 `g.FlagSet(name).AddFlagSet(old.FlagSets[name])`。旧结构已注册 config/version 时需去重。Runner 可把自定义配置搜索改为 SearchPaths，并用 Cobra 原生 AddCommand 挂载已有子命令。不要同时使用旧全局 Viper 加载器。

核心 app 不导入 Kubernetes。需要 component-base 接口时可直接使用 [app/k8s](k8s/README.md)。每个命令自行持有配置，版本信息属于最终执行程序，日志和资源由显式注册的组件管理。
