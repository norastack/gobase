# gobase

[NoraStack](https://github.com/norastack/norastack) 各 Go 项目按需引入的公共基础库。它集中解决多个服务都会遇到的运行时问题，例如如何判断服务还能不能接单、数据库连接失败时谁来释放资源。

**当前版本 · [v0.2.0](https://github.com/norastack/gobase/releases/tag/v0.2.0)**　Go 模块为 `github.com/norastack/gobase`，最低 Go 版本为 1.26。提供 [app](app/README.md)、[health](health/README.md)、[log](log/README.md)、[version](version) 和可选的[框架适配器](log/adapters.md)。

配置仓库读取权限后，可以按需安装。例如安装应用入口、健康检查与日志包。

```bash
go get github.com/norastack/gobase/app@v0.2.0 github.com/norastack/gobase/health@v0.2.0 github.com/norastack/gobase/log@v0.2.0
```

[日志字段](log/schema.md) · [兼容范围](docs/compatibility.md) · [贡献指南](CONTRIBUTING.md) · [版本与发布](docs/release.md) · [变更记录](CHANGELOG.md) · [安全报告](SECURITY.md) · [MIT](LICENSE)

在仓库根目录运行 `go test -race ./...`，或直接阅读[网关和后台任务示例](log/example_test.go)。

## 什么值得放进来

优先选择有两个独立使用场景的能力。只有一个使用方时，先放在该项目的 `internal/`。如果公共价值已经过验证，也可以带着证据单独评审。每项提案都应说明以下几点。

- **复用价值**　哪些消费者遇到了相同的失败模式？直接使用标准库或上游客户端还缺什么？
- **依赖成本**　使用一个包应只引入该能力所需的依赖。按包检查 `go list -deps`，避免聚合所有中间件的 `options` 或 `utils` 包。
- **运行契约**　谁持有资源，如何处理取消、超时、部分初始化失败和重复关闭？用反例验证这些约定。
- **维护责任**　明确 API 兼容范围、回归测试、升级和回退方式。借鉴外部实现前核对来源、版本和许可证。

## 建设顺序

| 时机 | 候选能力 | 提供给使用方的能力 | 留给使用方的决定 |
| --- | --- | --- | --- |
| 已发布 | [`app`](app/README.md) | 分组命令、严格配置、热更新、生命周期、版本与退出码 | 业务校验、资源启动顺序、收到取消后的排空策略 |
| 已发布 | [`log`](log/README.md) | 统一配置、分流、采样、字段保护、错误分类和框架接入 | 注入输出和上下文，决定采样参数、错误分类、告警和审计 |
| 已发布 | [`health`](health/README.md) | 分开计算存活与就绪，合并并发探测，支持超时和短时缓存 | 哪些依赖中断时停止接单，何时开始排空 |
| 采用 `database/sql` 后 | `sqlpool` | 接收 `driver.Connector`，校验连接池参数，限时探活，失败关池，成功返回 `*sql.DB` | 选择 MySQL 或 PostgreSQL 驱动，注入凭证，定义事务、迁移与租户隔离 |
| 多个服务出现共同需求后 | HTTP、指标与追踪 | 复用连接配置和可选的观测适配，优先交还原生类型 | 流式中断策略、采样、审计、计费与告警阈值 |
| 选用对应中间件后 | Redis、Kafka | 复用连接校验、探活和资源关闭，按需引入客户端 | 缓存键和失效、消息幂等、提交位点、重试与死信 |

先以一个 Go Module 和独立小包起步。核心包优先只依赖标准库，驱动有独立升级或隔离需求时再评估子模块。基础包不反向依赖产品、Kubernetes 控制面或 Invar 引擎。

## 与其他项目的分工

| 位置 | 维护内容 |
| --- | --- |
| `gobase/<包名>` | 程序运行时实际调用的公共 Go 代码、API 文档、行为测试 |
| `gobase/invar/` | 随库版本维护的接入模板、规范卡、示例与兼容清单。由消费项目显式选用 |
| `gobase/.invar/` | 约束本库自己的包边界与依赖方向 |
| [Invar](https://github.com/norastack/invar) | 跨框架通用规范、生成与检查机制、外部规范的解析和版本锁定 |
| [controlplane](https://github.com/norastack/controlplane) | Kubernetes API Server、Controller 与存储装配，以及该框架自己的接入模板 |
| [NoraFlow](https://github.com/norastack/noraflow) | 组织调研、判断成果归属，记录证据，安排评审和验收 |
| 产品仓库 | 业务状态与策略、协议、权限、配置值、运行环境和真实集成测试 |

### 一次调研如何分工

以数据库连接为例。调研发现多个服务在探活失败后遗留连接，公共的失败清理逻辑可以提给 `gobase/sqlpool`。如何给这个包注入 MySQL 连接器、在哪里注册关闭函数，写进 `gobase/invar/`。如果“先校验配置，再获取资源，失败时逆序释放”对其他框架同样成立，就复用或改进 Invar 的通用装配规范。

消费方仍需验证真实行为。例如 PostgreSQL 连接失败时没有遗留连接，选择 PostgreSQL 的最小程序不会带入 MySQL、Redis、Kafka 或 Kubernetes。模板能生成只说明接线通过静态检查。

接入机制可参考 [Invar 提供方协议](https://github.com/norastack/invar/blob/main/docs/providers/README.md) 和 [controlplane 的规范清单](https://github.com/norastack/controlplane/blob/main/invar/manifest.yaml)。调研成果先形成候选，分别评审后再改动对应仓库。
