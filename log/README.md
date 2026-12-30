# log

服务入口用 `log.New` 创建实例，各组件接收 `*log.Logger`。通过 Zap 的类型化字段记录事件，使用 zapcore 分流和采样。也可用 `log.Init` 配置本包的默认实例。默认不修改标准库、Kratos 或 Kubernetes 的全局配置。详见[框架接入](adapters.md)与[字段契约](schema.md)。

## 快速开始

需要 Go 1.26 或更高版本。当前为候选版本。访问私有仓库时，请先配置 GitHub 读取权限，并将 `github.com/norastack/*` 加入 `GOPRIVATE`。

```bash
go get github.com/norastack/gobase/log@v0.1.0-rc.1
```

在本仓库根目录用 `go test -v ./log -run Example` 运行[两个完整示例](example_test.go)。其他本地模块可用临时 go.work 同时引用本仓库与消费项目。

```go
package main

import (
    "fmt"
    "os"
    "time"

    "github.com/norastack/gobase/log"
    "go.uber.org/zap"
)

func main() {
    logger, err := log.New(log.Config{
        Service: "gateway",
        Sampling: &log.SamplingConfig{
            Tick: time.Second, Initial: 100, Thereafter: 100,
        },
    })
    if err != nil {
        fmt.Fprintln(os.Stderr, err)
        os.Exit(1)
    }
    proxy := logger.With(zap.String("component", "proxy"))
    proxy.Info("proxy ready", zap.Int("port", 8080))
    proxy.Error("upstream failed",
        zap.String("error_code", "upstream_timeout"),
        zap.Int("status", 504),
        zap.Int64("duration_ms", 3012),
    )
    if err := logger.Close(); err != nil {
        fmt.Fprintln(os.Stderr, "log close failed")
        os.Exit(1)
    }
}
```

上例的 Error 输出示意如下。

```json
{"level":"ERROR","time":"2026-12-30T10:00:00Z","msg":"upstream failed","service":"gateway","schema_version":1,"component":"proxy","error_code":"upstream_timeout","status":504,"duration_ms":3012}
```

## 实例与包级函数

`log.NewConfig("worker")` 返回可修改的配置值，构造前可以调用 `cfg.Validate()`。实例和默认日志器共用三组调用方式。

| 用法 | 行为 |
| --- | --- |
| `logger.Info("ready", zap.Int("port", 8080))` | 类型化字段，`log.Field` 是 `zap.Field` 的别名 |
| `logger.Infow("ready", "port", 8080)` | 成对的字符串键和值，非法键和落单参数会被丢弃并计数 |
| `logger.Infof("processed %d rows", 7)` | 只格式化公开的基本标量，未经批准的对象和错误替换为脱敏标记。格式化后的整条消息参与采样 |
| `logger.Errorw(err, "query failed", "attempt", 2)` | 记录错误分类和类型，保留原始错误给调用方处理 |

四个级别均有上述类型化、w、f 三种形式。只有 `Errorw` 首参为 error。包级 `log.Info` 等操作使用当前 `log.Default()`。首次使用前默认服务名为 default。服务启动时应显式传服务名。CLI 应把普通输出也设为 stderr。

```go
cfg := log.NewConfig("worker")
cfg.AddCaller = true
cfg.StacktraceLevel = "error"
if err := log.Init(cfg); err != nil {
    return err
}
log.Infow("ready", "workers", 4)
log.Named("purge").Infof("processed %d rows", 7)
return log.Close()
```

- `log.Init` 先构造再替换，构造失败时保留原实例。成功交换后关闭上一个由 Init 持有的实例。若收到可通过 `errors.As` 识别的 `*log.RetireError`，新实例已经安装，错误来自旧实例的回收。仅在启动或已排空旧日志调用时更换，运行中调级用 `SetLevel`。已保存的指针和框架适配器不会自动重新绑定。
- `old := log.SetDefault(l)` 原子替换，返回原实例，双方都由调用者管理。若测试需要临时接管，结束时恢复 old 并关闭测试实例。不要传 nil。
- `log.NewContext(ctx, logger)` 绑定实例，`log.FromContext(ctx)` 回退到默认值。`log.W(ctx)` 在此基础上提取上下文字段。`logger.W(ctx)` 等价于 `logger.WithContext(ctx)`。
- `logger.Named("api").Named("proxy")` 将组件名记录为 api.proxy。自定义包装函数用 `AddCallerSkip(1)` 调整调用点。`logger.Config()` 返回配置快照，切片和映射独立，外部资源和回调仍共享。
- `Errorw`、键值对中的 err/error 和 slog 错误字段可提取 `error_type` 与 `error_code`。支持取消、超时、拒绝连接、权限、文件不存在及 EOF。其他错误默认 unknown。业务错误可实现 `LogCode() string` 返回固定公开标识，最长 64 字节。也可显式提供 error_code。禁用原始错误正文，类型化调用用 `log.ErrorFields(err)...`。

## 级别、分流与采样

- `Service` 必填。默认级别 `info`，支持 `debug`、`info`、`warn`、`error`。`Format` 支持 `json`（默认）和 `console`。`AddCaller` 默认关闭。时间使用 UTC RFC3339Nano，`zap.Duration` 编码为浮点毫秒，850 微秒输出为 0.85。
- `logger.SetLevel("debug")` 影响同实例的全部子日志器。非法级别返回错误，保留原值。昂贵字段可先通过 `logger.Enabled(zap.DebugLevel)` 判断级别。授权和定时恢复由入口负责。
- 默认将 Debug 和 Info 发往 stdout，Warn 和 Error 发往 stderr。只设置 `Output` 时全部级别共用它，适合 CLI 设置 `Output: os.Stderr` 保护 stdout。设置 `HighPriorityOutput` 可单独指定 Warn 和 Error 的输出。两路都受最低级别控制。
- `Sampling` 默认为 nil，保留全部通过级别过滤的事件。开启后，仅普通分支启用 [Zap 采样器](https://pkg.go.dev/go.uber.org/zap/zapcore#NewSamplerWithOptions)。同一实例内按级别与消息计数，子日志器共享计数，字段值不参与。消息要稳定。每个周期保留前 Initial 条，此后每 Thereafter 条保留一条。设为 0 时跳过其余条目。Tick 和 Initial 必须为正数。JSON 的 Tick 可用字符串 `"1s"` 或纳秒整数。设置 `enabled: false` 可保留参数并暂停采样。
- 采样在高并发下为近似值，精确次数由业务指标记录。审计、计费、任务交付不能依赖本包保证持久化。

## 字段与隐私

通过 `Config.ContextFields` 注册可信提取函数，例如从已校验的上下文获取 `request_id`、`trace_id`。稳定的请求字段可以通过 `logger.WithContext(ctx)` 绑定一次。切换 Span 时重新调用 WithContext 以替换快照，或向 slog 的 Context 方法传入当前上下文。后者优先使用新提取出的非空值，缺失的值回退到绑定的快照。该方法仅保留提取出的非空值，不保存 ctx。不要将已绑定请求的子实例复用到下一次请求。

字段名（含组路径）最长 256 字节，以英文字母开头，可包含字母、数字、下划线、点和连字符。建议用 snake_case。系统字段 `time`、`level`、`msg`、`caller`、`logger`、`stacktrace`、`service`、`schema_version` 和已注册的上下文键由对应来源独占。其他同名字段按区分大小写的精确键匹配，先绑定的值生效。无效键与重复键被丢弃。

- 内置敏感后缀包括 password、passwd、token、secret、apikey、privatekey、secretkey、accesskey、authorization、cookie、credential、credentials、connectionstring、dsn。匹配时忽略大小写以及 `_`、`-`、`.`。可在 `RedactKeys` 添加按相同规则规范化后完整匹配的键。
- 仅记录字符串、布尔值、普通整数、浮点数、时间和时长。有效键上的敏感值和非白名单类型统一替换为 `[REDACTED]`，包括原始 error、对象、字节串和数组。不要依赖 `zap.Error(err)` 输出详情，优先用业务定义的 `error_code`。Zap Namespace 和 slog Group 统一展开为点分字段，组名也参与敏感匹配。
- **字段规则无法识别消息和普通字符串里的秘密**。消息使用固定短语，禁止拼接令牌、请求体、完整 URL、提示词或错误原文。字段名也不能包含用户输入。Debug 同样遵守这些约定。

## 写入和故障处理

同一输出目标串行写入。普通流和高优先级流使用独立 Writer 时可并行，同一可比较 Writer 共享锁。相同类型且无法比较的 Writer 保守共用一把锁。同步写可能阻塞调用者。多个独立实例共用 Writer 时，调用者须保证该 Writer 并发安全。

`Stats()` 返回累计写入成功数 Written、短写或写错误数 WriteErrors、采样丢弃数 SampledOut，以及拒绝和脱敏的字段数 RejectedFields、RedactedFields。镜像同步写错误计入 MirrorErrors，Hook 错误计入 HookErrors。关闭后的直接写入被拒绝，达到阈值的调用同时计入 LateWrites 和 WriteErrors。已被上游 Enabled 拦截的事件不计数。预绑定字段在绑定时计数。没有自动重试，写错误只计数，建议由监控读取并告警。

通过 `OutputPaths` 和 `HighPriorityOutputPaths` 指定路径列表，可混合 stdout、stderr 和本地文件。父目录须已存在，文件追加写入，新文件创建权限 0600。只配置普通路径时全部级别共用。每个分支只能选 Writer 或路径列表。文件打开失败时会关闭本次已经打开的文件。多目标以一次逻辑写入计数。

- `Sync()` 同步支持 Sync 的 Writer，跳过 stdout 和 stderr。停止产生日志后调用 `Close()` 等待进行中的分发、同步并关闭本包打开的文件，之后不再分发到 Hook 或镜像，重复关闭安全，子实例与父实例共享关闭状态。
- 自行注入的 Writer 不会被关闭。bufio.Writer 由调用者 Flush，再同步底层文件。异步队列、日志轮转和外部传输的生命周期由应用管理。
- `Config.Hooks` 接收通过级别和采样的 Zap Entry 元数据，不含字段列表。Hook 同步执行，返回错误会增加 `HookErrors`。Writer、提取器、Hook、镜像等回调不得重入同一实例的日志、Sync、Close 或 Init 操作。写入成功数仅统计主输出，不代表外部系统已持久化。
- `Config.Mirror` 可将已通过级别和采样的记录连同脱敏字段交给其他 Core。外部 Core 和 Provider 由调用者持有及刷新。镜像失败不触发主输出重试。

## 从 goutils 迁移

先让采集端兼容旧 timestamp/message 和新 time/msg、级别大小写、输出流及浮点毫秒。旧包默认 console、stdout 和调用位置，新默认 JSON、分级输出且关闭 caller。用 `log.NewConfig` 明确设置这些值再切换。`log.W(ctx).Infow(...)` 和 `log.Errorw(err, ...)` 可保留调用风格。退出、panic 和资源回收由进程入口决定。

CLI、GORM、Kratos 和其他框架要显式接入[对应适配器](adapters.md)。停用原入口的重复 flags 和日志转发，核对一次失败只输出一次。需要回退时切回旧实例和原采集规则。
