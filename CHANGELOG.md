# 变更记录

## [v0.4.0](https://github.com/norastack/gobase/releases/tag/v0.4.0) · 2026-12-31

- 新增 [Invar 提供方](invar/README.md)。消费项目可随 Go 模块锁定 `gobase/cmd-app` 模板和 `gobase/app` 生命周期规范卡，按需生成常驻服务或一次性命令。
- 新增[工程规范](CONTRIBUTING.md#invar-工程规范)与[代码地图](docs/codemap/README.md)，覆盖包边界、直接依赖、SDK 使用范围和功能验证。独立模块测试检查生成保护、端口冲突、就绪、信号退出及资源释放。
- 57 个 Go 包的 API、运行时实现、依赖和支持层级均未改变。最低 Go 版本仍为 1.26。仅使用 Go 包的项目无需接入 Invar。
- 回退至 v0.3.0 时一并恢复消费方的模块依赖、规范声明和锁。v0.3.0 标签未包含提供方目录。

## [v0.3.0](https://github.com/norastack/gobase/releases/tag/v0.3.0) · 2026-12-31

新增 43 个可导入包。原有 14 个包的公开 API 保持兼容。新增包的预览和实验范围见[稳定性表](docs/stability.md)。

### 新增

- 新增 errorsx、validation、i18n 及 HTTP、gRPC 错误映射。稳定分类和可公开文案分开声明。
- 新增 HTTP、gRPC 生命周期与网关、Kratos 传输适配、请求绑定、CLI 流、可信代理与限定源站请求头。
- 新增 authn、JWT 签发验证、内存和 Redis 撤销表、按域授权及策略刷新。旧令牌和权限模型需要显式迁移。
- 提供私有 Prometheus 指标、HTTP 采集、实例级追踪与 OTLP/gRPC 导出。
- 新增 SQL 池、MySQL 和 PostgreSQL 连接器、分页、租户仓储及 GORM 事务适配。新增 Redis、Kafka、MongoDB、etcd 与 Consul 客户端。
- 新增 SQL 与 Redis 租约、可取消的重试和轮询、进程内调度与 ID 生成。数据库保护写入需在同库事务中执行。
- 提供文件原子替换、路径、指针、集合、字段复制和语义版本筛选。升级 x/net 到 v0.64.0。
- 增加[独立组合示例](examples/protected/README.md)、[迁移对照](docs/goutils/migration.md)和[拆包评审](docs/goutils/README.md)。

### 交叉审查修复

- GORM 拒绝身份列自动更新时间、受管列自定义序列化及可能绕开编码的模型配置。新增 sqlpool.ErrProbe 标记连接器移交后的探活失败。
- Kafka 停止时先拒绝新写入，再等待在途调用和 SDK 排空。新增可选 Balancer。MongoDB 直连核对可写角色。Consul 明确命名空间、分区来源并对发现结果稳定排序。
- 收紧定时表达式和目录验证。Kratos 处理迟到注册补偿及启动故障退出码。追踪关闭限制批处理排空，保留实际回收等待能力。
- 迟到的策略载入、身份校验和重试按期限处理。jwt.ErrRevokedLate 表示已确认但迟到的撤销，使用 errors.Is 检查。显式明文 OTLP 与环境证书配置的冲突处理见包说明。
- gRPC 回退与业务原因分开，网关默认不透传上游响应元数据，显式通过 grpcgateway.NewWithMetadata 允许。修正流式首帧状态、校验器配置错误映射、语言协商、IPv6 源站、路由指标和 Unicode 命名边界。
- 新增组合故障测试、原生文件平台检查、模糊测试、基准和供应链材料。见[本次评审闭环](docs/goutils/remediation.md)。

## [v0.2.0](https://github.com/norastack/gobase/releases/tag/v0.2.0) · 2026-12-31

- 提供可选 `Reload[T]` 目录监听，按启动优先级合并新快照，校验失败保留旧配置，兼容原子保存及 ConfigMap 投射卷切换。
- 提供 health、app/health、app/k8s。增加存活、就绪、并发探测合并、缓存、超时、排空与 Kubernetes 分组适配。生命周期会在全部 Stop 之前调用可选的 Drain。
- 新增 `app`，提供 Cobra 命令、pflag 类型化选项、Viper 配置优先级、启动校验与信号取消。
- 提供 NamedFlagSets 分组帮助、显式继承参数、mapstructure 标签、仅文件字段、配置别名和可选搜索目录。
- 修复 JSON 大整数、重复配置路径及重复注册问题。配置来源诊断只展示键名和来源，帮助隐藏常见敏感默认值。
- 新增校验后钩子、组件启动及逆序清理、协作关闭超时、退出码、`app/logging` 和 `version`。支持 `--version=raw` JSON 输出。
- 修正 `log/pflag` 兼容开关的显式标记，避免配置文件或环境变量覆盖旧版 CLI 选择。

## [v0.1.0](https://github.com/norastack/gobase/releases/tag/v0.1.0) · 2026-12-30

首个正式发布的 Go 模块版本，包含下列候选版的日志功能和框架适配器。相较 v0.1.0-rc.1，Go 源码、依赖和日志字段契约保持不变。安装命令已更新为 `go get github.com/norastack/gobase/log@v0.1.0`。0.x 阶段公共 API 仍可能调整。

## v0.1.0-rc.1 · 2026-12-30

### 新增

- 提供独立及默认 Logger、结构化字段、键值对和格式化接口，支持动态级别、采样、分流、多路径、堆栈与同步关闭。
- 提供标准库 log、slog、GORM、Kratos、logr、klog、OpenTelemetry、pflag 和 Store 接入。
- 增加 API 比较、字段快照、基准、模糊测试、独立模块安装预演和版本建议。

### 首版试用期间修正

- 点分组和 Zap 命名空间继承脱敏规则。错误分类容忍带类型的空指针，支持严格 JSON 配置。
- 统一主输出与镜像的耗时和时间字段。保持 klog 非结构化警告级别，修正重复绑定的 span，关闭后停止事件分发。
- 隔离不同输出目标的写锁，统计镜像写失败及晚到事件。Go 1.26 和 1.27 均使用最新补丁版校验。

### 兼容说明

这是首个 Go Module 候选版本，公共 API 仍可能调整。旧 goutils 调用者请按[迁移说明](log/README.md#从-goutils-迁移)核对配置、默认流、错误分类和字段单位。试用代码中的 JSON 未知键现在会返回错误。
