# gobase

[Invar 接入模板](invar/README.md) · [代码地图](docs/codemap/README.md) · [English](README.en.md) · [包稳定性](docs/stability.md) · [维护与审查](docs/governance.md) · [评审修复与验收](docs/goutils/remediation.md)

[NoraStack](https://github.com/norastack/norastack) 各 Go 项目按需引入的公共基础库。它集中解决多个服务都会遇到的运行时问题，例如如何判断服务还能不能接单、数据库连接失败时谁来释放资源。

**当前版本 · [v0.4.0](https://github.com/norastack/gobase/releases/tag/v0.4.0)**　Go 模块为 `github.com/norastack/gobase`，最低 Go 版本为 1.26。提供 57 个可独立导入的包，覆盖应用启动、日志、服务通信、身份与授权、数据访问、可观测性和后台任务。

v0.4.0 新增 [Invar 应用模板和规范卡](invar/README.md)，支持生成常驻服务和一次性命令。Go 运行时代码和依赖与 v0.3.0 一致。采用前请查看[包稳定性](docs/stability.md)和[GoUtils 迁移指南](docs/goutils/migration.md)。配置仓库读取权限并将 `github.com/norastack/*` 加入 `GOPRIVATE` 后，按需安装。

```bash
go get github.com/norastack/gobase/app@v0.4.0 github.com/norastack/gobase/health@v0.4.0 github.com/norastack/gobase/log@v0.4.0
```

[日志字段](log/schema.md) · [兼容范围](docs/compatibility.md) · [贡献指南](CONTRIBUTING.md) · [版本与发布](docs/release.md) · [变更记录](CHANGELOG.md) · [安全报告](SECURITY.md) · [MIT](LICENSE)

从 [受保护的文档接口](examples/protected/README.md) 开始了解各包如何配合。运行 `go test -race -v ./examples/protected` 可在本机验证启动、授权、撤销、指标与排空。[服务启停示例](examples/lifecycle/README.md) 覆盖注册失败回滚、迟到成功补偿和策略刷新失败。只接入日志时可参考[网关和后台任务示例](log/example_test.go)。

## 什么值得放进来

优先选择有两个独立使用场景的能力。只有一个使用方时，先放在该项目的 `internal/`。如果公共价值已经过验证，也可以带着证据单独评审。每项提案都应说明以下几点。

- **复用价值**　哪些消费者遇到了相同的失败模式？直接使用标准库或上游客户端还缺什么？
- **依赖成本**　使用一个包应只引入该能力所需的依赖。按包检查 `go list -deps`，避免聚合所有中间件的 `options` 或 `utils` 包。
- **运行契约**　谁持有资源，如何处理取消、超时、部分初始化失败和重复关闭？用反例验证这些约定。
- **维护责任**　明确 API 兼容范围、回归测试、升级和回退方式。借鉴外部实现前核对来源、版本和许可证。

## 按场景选包

| 场景 | 优先阅读 | 需要单独决定的事 |
| --- | --- | --- |
| 程序入口 | [app](app/README.md)、[app/k8s](app/k8s/README.md)、[health](health/README.md)、[version](version) | 配置来源、运行模式、信号与停止顺序 |
| 日志与观测 | [log](log/README.md)、[metrics](metrics/README.md)、[telemetry](telemetry/README.md)、[OTLP](telemetry/otlpgrpc/README.md) | 采样、脱敏、允许的标签和导出目标 |
| 错误与输入 | [errorsx](errorsx/README.md)、[validation](validation/README.md)、[i18n](i18n/README.md) | 稳定原因、可公开消息与语言 |
| HTTP 服务 | [httpserver](httpserver/README.md)、[httpapi](httpapi/README.md)、[HTTP 错误](errorsx/httperror/README.md) | TLS 身份、路由、输入上限和长流策略 |
| RPC | [grpcserver](grpcserver/README.md)、[grpcgateway](grpcgateway/README.md)、[gRPC 错误](errorsx/grpcerror/README.md)、[app/kratos](app/kratos/README.md) | 服务注册、方法期限、传输层凭据 |
| 身份与权限 | [authn](authn/README.md)、[JWT](authn/jwt/README.md)、[Redis 撤销表](authn/redis/README.md)、[authz](authz/README.md) | 发行方、令牌用途、授权模型和最大陈旧时间 |
| 数据库 | [sqlpool](sqlpool/README.md)、[MySQL](sqlpool/mysql/README.md)、[PostgreSQL](sqlpool/postgres/README.md)、[store](store/README.md)、[GORM](store/gorm/README.md)、[pagination](pagination/README.md) | 池容量、建表、租户、可修改字段、索引和事务边界 |
| 后台任务 | [schedule](schedule/README.md)、[retry](retry/README.md)、[id](id/README.md) | 重叠运行、幂等条件、机器编号与操作身份 |
| 共享租约 | [distlock](distlock/README.md)、[SQL](distlock/sql/README.md)、[Redis](distlock/redis/README.md) | 失效期间的操作处理、同库写入检查和跨系统幂等 |
| 客户端 | [cli](cli/README.md)、[httpclient](httpclient/README.md)、[netx](netx/README.md) | 命令标识、可信代理范围与请求来源 |
| 服务发现 | [etcdclient](etcdclient/README.md)、[consulclient](consulclient/README.md) | 注册身份、续约、发现与实例失效处置 |
| 消息与文档数据库 | [kafkaclient](kafkaclient/README.md)、[mongoclient](mongoclient/README.md) | 确认级别、消费组、写入幂等和选主策略 |
| 数据与路径工具 | [ptr](ptr/README.md)、[stringsx](stringsx/README.md)、[structx](structx/README.md)、[filex](filex/README.md)、[semver](semver/README.md) | 值缺失约定、字段白名单、目录边界与版本范围 |
| 文件与缓存 | [atomicfile](atomicfile/README.md)、[redisclient](redisclient/README.md) | 所有权、文件权限、缓存一致性和失效策略 |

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
