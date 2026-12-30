# 框架接入指南

入口先创建一个 `*log.Logger`，再把它传给各适配器。所有示例中的 `log` 指 `github.com/norastack/gobase/log`。只用核心包的程序无需导入任何框架包。各包在同一 Go Module 中，共享依赖版本选择。启用 OpenTelemetry 桥接后当前模块选择 Zap v1.28.0。

## 参数和配置文件

`github.com/norastack/gobase/log/pflag` 只往调用方提供的 FlagSet 注册参数。先加载配置文件，再绑定 flag，最后解析命令行、校验并构造。不要再在同一个 FlagSet 上注册 goutils 的同名参数。

```go
cfg := log.NewConfig("gateway")
fs := pflag.NewFlagSet("gateway", pflag.ContinueOnError)
logflags.AddFlags(fs, &cfg)
if err := fs.Parse(args); err != nil {
    return err
}
logger, err := log.New(cfg)
```

其中 `pflag` 使用 `github.com/spf13/pflag`，`logflags` 是本仓库的 pflag 子包。采样命令行开关默认关闭，开启时默认 1 秒、100、100。

```text
--log.service=gateway --log.level=info --log.format=json
--log.add-caller --log.stacktrace-level=error
--log.output-paths=stdout,/var/log/gateway.log
--log.high-priority-output-paths=stderr
--log.sampling.enabled --log.sampling.tick=1s
--log.sampling.initial=100 --log.sampling.thereafter=100
--log.redact-keys=pin,customer_email
```

`--log.enable-color` 仅支持 console。兼容旧 `--log.disable-caller` 的反向语义和 `--log.disable-stacktrace`（true 关闭，false 从 error 开始）。与新参数并用时，最后指定的值生效。旧版的 disable-* 配置文件字段请在入口转换，CLI 兼容不自动改写文件。

JSON 字段用下划线，mapstructure 标签用连字符。使用 mapstructure 读取时长字符串时，在解码器配置 duration 转换。推荐用 `log.DecodeConfig(r)` 读取单个 JSON 对象并校验，拒绝未知键、重复键、非法大小写、嵌套拼写错误和尾随数据。JSON 的 sampling 可为 null（禁用），其他选项不能显式为 null。需要叠加默认值时用 `json.Unmarshal` 后调用 Validate。不要将 mapstructure 的连字符键直接写入 JSON。

```json
{
  "service": "gateway",
  "level": "info",
  "format": "json",
  "add_caller": true,
  "stacktrace_level": "error",
  "sampling": {"enabled": true, "tick": "1s", "initial": 100, "thereafter": 100},
  "output_paths": ["stdout"],
  "high_priority_output_paths": ["stderr"],
  "redact_keys": ["pin"]
}
```

## 标准库与控制器

| 入口 | 接入方式 | 注意事项 |
| --- | --- | --- |
| log/slog | `s := logger.Slog()`，使用 `s.InfoContext(ctx, ...)` | 保留调用点和请求字段，组名扁平化为点分字段。敏感组下的值也会隐藏。默认不执行 LogValuer。可信代码可用 ResolveLogValuers 开启求值，敏感键仍跳过，结果重新过滤。显式零时间不输出 time |
| 标准库 log | `legacy := logger.StdLog(slog.LevelWarn)` | 只接收已格式化的文本。日志正文不能携带凭证 |
| controller-runtime | `ctrl.SetLogger(logr.New(logger))` | logr 导入本仓库的 `log/logr`。V(0) 对应 Info，V(1) 至 V(4) 对应 Debug，更高详细度关闭。WithName 写入 logger_name |
| klog/v2 | `restore := klogbridge.Install(logger)` | klogbridge 导入 `log/klog`。仅在拥有进程全局配置的入口安装。停止生产者后调用 restore()，再关闭 Logger。结构化 klog.V 同时受原生 v 参数和本包级别控制 |
| Store | `store.New(logger).Error(ctx, err, "lookup failed", "attempt", 1)` | `log/store` 适配旧上下文错误回调，不依赖 goutils |

桥接期间开启 klog 原生头以识别普通文本的严重级别，保留 klog_source，恢复时还原 skip_headers。请在解析命令行之后安装，不要在运行中修改日志头设置。原始文本的详细度不在头里，使用 V(n).InfoS 保留结构化级别。标准库 slog 的组按点展平，兼容性测试会还原分组并在受信任模式下验证 slogtest。

接管已有包级 slog 时，由入口显式调用 `slog.SetDefault(logger.Slog())`，同时检查标准库 log 的转发。不要将同一个日志器的输出再接回自身。Kubernetes 组件若已有 component-base 管理全局日志，保留其现有路径，避免二次安装。

## GORM 与 Kratos

```go
dbConfig := &gorm.Config{
    Logger: gormlog.New(logger, gormlog.Config{
        SlowThreshold: 200 * time.Millisecond,
        IgnoreRecordNotFound: true,
    }),
}
kratosLogger := kratoslog.New(logger)
```

- `gormlog` 为 `log/gorm`。默认 Warn、慢查询阈值 200 毫秒，负值关闭慢查询告警。`LogMode` 返回副本，数据库和主日志器的阈值都要通过。Trace 保留耗时、已知行数和错误分类。非 Trace 诊断只记录模板，省略可能含敏感参数的替换值。
- 默认不输出 SQL。显式 `IncludeSQL: true` 后，ParamsFilter 在方言插值前去掉绑定参数。直接拼进原始 SQL 的字面量仍可能暴露，生产环境请保持关闭。
- `kratoslog` 为 `log/kratos`。将返回值交给 Kratos 的 Logger 选项，或交给 Kratos log.NewHelper，后者的 WithContext 可以传递上下文。以 msg 为消息，拒绝非字符串键和不完整键值对。适配器将 Fatal 映射为 Error，Kratos Helper 自身的 Fatal 方法仍会退出进程。

## OpenTelemetry

`log/otel` 提供两个可独立使用的功能。若节点已经采集标准输出，通常只需关联 ID，避免相同事件重复投递。

```go
cfg := log.NewConfig("gateway")
cfg.ContextFields = otel.TraceFields()
cfg.Mirror = otel.NewCore("gateway", provider)
logger, err := log.New(cfg)
```

`TraceFields` 从有效 SpanContext 提取 trace_id、span_id 和 trace_flags。已有 request_id 时用 maps.Copy 合并映射。用 `logger.WithContext(ctx)` 或 slog 的 Context 方法记录。无有效 Span 时省略追踪字段。

`NewCore` 使用官方 otelzap，接收应用创建的 OpenTelemetry Logs LoggerProvider。只在主分支通过级别与采样之后镜像，使用已清洗字段重建最小 SpanContext，不保留请求正文或原上下文。由入口选择 exporter，停止产生日志后关闭 Logger，再按 Provider 的协议限时排空与关闭。测试使用内存 Recorder，没有向外部服务投递。

## 本地验证

```bash
go test -race -count=1 ./...
go vet ./...
go list -deps ./log
```

开启 CGO 时 GORM 测试会使用真实内存 SQLite 数据库。关闭 CGO 时仍运行 Trace 策略测试。
