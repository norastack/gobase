# 18 · 已有能力与迁移缺口

> 初次调研以 v0.2.0 为基线。后续范围见[实现设计](implementation.md)，当前代码与验收见[评审入口](README.md)。

**沿用 gobase v0.2.0。** CLI、日志、探针和版本信息都已有实现。剩下的工作是逐个接入点保留用户可见行为，尤其是脚本消费的输出、参数来源、错误退出码和采集规则。

## 接口与行为对照

| GoUtils | 可用入口 | 迁移前要决定的事 |
| --- | --- | --- |
| `pkg/app/options.go`、`app.go` | [app.New](../../app/README.md)、[app/k8s.New](../../app/k8s/README.md) | 旧 FlagSetOptions 实现了 AddFlags(*pflag.FlagSet)，可直接满足 app.Options。旧 NamedFlagSetOptions 用 k8s.New 适配。每条命令持有独立选项。若 app 接管 config，显式省略旧 flag。子命令沿用 Cobra |
| `pkg/options/options.go` | [app.Options](../../app/app.go)、app.FlagsFunc | 旧 IOptions 的 AddFlags 多了可变前缀，Validate 返回 []error。适配器显式传前缀，用 errors.Join 汇总验证错误。只包注册函数会丢失验证步骤。拆分详见[清单](inventory.md) |
| `pkg/options/health_options.go:98–171` | [health](../../health/README.md)、[app/health](../../app/health) | 旧 handler 固定返回 JSON。新 /healthz 与 /livez 检查存活，/readyz 需要显式放行，失败返回 503。原有自定义路径和响应体由入口决定过渡方式。pprof 另行配置 |
| `pkg/log/log.go`、`pkg/log/logger/{kratos,store}` | [log](../../log/README.md)、[适配器](../../log/adapters.md) | 原 timestamp、message 对应 [字段规范](../../log/schema.md) 的 time、msg。先改采集侧与告警查询。逐项核对采样、输出目的地和脱敏。服务退出由 main 管理，旧 Fatal 或 Panic 调用点单独处理 |
| `pkg/logger` 及 empty、onex | 在消费侧注入最小接口 | 旧 Info(message string, keysAndValues ...any) 与强类型字段签名不同。确认键值对合法，适配器处理奇数参数和错误分类。不要为了省略日志隐式改全局实例 |
| `pkg/version/flag.go:92`、`version.go:56`、`dynamic.go` | [version.Read](../../version/version.go)、[app 版本与退出](../../app/README.md#版本与退出) | 旧 raw 输出对齐文本并 os.Exit。新 raw 是 JSON，调用者决定退出。程序版本、构建日期由装配层提供，避免依赖运行时全局版本替换。标签比较另见 [17](17-tooling.md) |

## 接入顺序

1. 先保存旧命令的 help、默认值、版本输出和退出码。覆盖空字符串、显式 false、环境与配置冲突。每个键只允许一个配置所有者。确认 [Reload](../../app/reload.md) 的快照校验失败时旧配置继续有效。
2. 启动顺序由 [Lifecycle](../../app/lifecycle.go) 定义。先日志，后资源和探针，业务准备好再放行。失败时当前组件释放半成品，已启动的组件排空并逆序停止，最后关闭日志。
3. 模拟成功、参数错误、启动失败、运行取消、关闭超时。比较事件字段、标准流、端口与退出码。保留旧命令入口作回退，禁止双重启动或重复加载。使用方完成切换后再删除旧参数别名和解析器。

## 已有回归

在 gobase 根目录运行。完整结果见[验证记录](evidence.md)。这些测试覆盖库行为，尚未验证具体产品的升级。

```bash
GOWORK=off go test -mod=readonly -race -count=1 ./...
GOWORK=off go test -mod=readonly -race -count=1 \
  -run '^Test(Priority|RawVersion|ReloadPriorityRollbackAndShutdown|HTTPAndDrain|IndependentRoutesAndClose|SanitizedMirror)$' \
  ./app ./health ./log ./log/otel
```

保留 [兼容范围](../compatibility.md) 的模块与依赖约束。候选工具增加框架依赖时，同时审查核心包编译依赖和整个模块的版本选择。
