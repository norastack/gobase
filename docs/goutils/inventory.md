# GoUtils 归档逐包清单

> 处置建议记录首次对照的判断。当前拆分和实现见[评审入口](README.md)及[实现设计](implementation.md)。

以 6fceabd 的默认构建为准。22 个 pkg 一级目录展开为 50 个库包与 4 个示例命令，加上 addlicense 共 55 项。下表每个导入路径只占一行。设计编号指向负责该项的正文，跨主题的拆分另列在处置建议中。

“源码 / 测试”统计当前构建启用的文件，含外部测试包。直接导入数来自 Nora 源码静态盘点，同一文件可以导入多项。数字 0 仅说明该样本未命中。参见[统计与复验方法](evidence.md)。

| 路径 | 类别 | 源码 / 测试 | 直接导入 | 设计 | 处置建议 |
| --- | --- | ---: | ---: | --- | --- |
| `pkg/app` | 库 | 5 / 4 | 14 | [18](18-baseline.md) | 沿用 app、app/k8s 与 version，逐项比对命令输出 |
| `pkg/authn` | 库 | 2 / 0 | 0 | [08](08-identity.md) | 先在身份层明确验证、用途与撤销边界 |
| `pkg/authn/jwt` | 库 | 4 / 1 | 0 | [08](08-identity.md) | 先在身份层明确验证、用途与撤销边界 |
| `pkg/authn/jwt/store/redis` | 库 | 2 / 0 | 0 | [08](08-identity.md) | 撤销存储按需注入，客户端见 [07](07-middleware.md) |
| `pkg/authz` | 库 | 1 / 1 | 1 | [09](09-authorization.md) | 保留领域策略与决策模型 |
| `pkg/cli/genericclioptions` | 库 | 3 / 0 | 0 | [16](16-net-cli.md) | Cobra 流与产品请求头 |
| `pkg/core` | 库 | 3 / 3 | 0 | [02](02-http.md) | 请求与响应格式归产品，错误映射见 [01](01-errors.md) |
| `pkg/db` | 库 | 7 / 1 | 0 | [04](04-sqlpool.md) | 仅试点 SQL 池，Redis 另见 [07](07-middleware.md) |
| `pkg/distlock` | 库 | 10 / 10 | 0 | [06](06-distlock.md) | 先验证失效与写入权限，暂缓公共锁 |
| `pkg/distlock/examples/mysql` | 命令 | 1 / 0 | 0 | [06](06-distlock.md) | 后端用法样例，不单独发布 |
| `pkg/distlock/examples/noop` | 命令 | 1 / 0 | 0 | [06](06-distlock.md) | 后端用法样例，不单独发布 |
| `pkg/distlock/examples/postgresql` | 命令 | 1 / 0 | 0 | [06](06-distlock.md) | 后端用法样例，不单独发布 |
| `pkg/distlock/examples/redis` | 命令 | 1 / 0 | 0 | [06](06-distlock.md) | 后端用法样例，不单独发布 |
| `pkg/errorsx` | 库 | 4 / 2 | 66 | [01](01-errors.md) | 优先提取稳定错误分类 |
| `pkg/i18n` | 库 | 4 / 2 | 0 | [01](01-errors.md) | 保留调用方的字段约束和语言策略 |
| `pkg/id` | 库 | 4 / 2 | 0 | [11](11-ids.md) | 按标识用途复用成熟生成器 |
| `pkg/log` | 库 | 5 / 2 | 12 | [18](18-baseline.md) | 复用 log 及对应适配器 |
| `pkg/log/logger/kratos` | 库 | 1 / 1 | 0 | [18](18-baseline.md) | 复用 log 及对应适配器 |
| `pkg/log/logger/store` | 库 | 1 / 0 | 0 | [18](18-baseline.md) | 复用 log 及对应适配器 |
| `pkg/logger` | 库 | 1 / 0 | 0 | [18](18-baseline.md) | 在使用方声明最小接口并注入 |
| `pkg/logger/empty` | 库 | 1 / 0 | 0 | [18](18-baseline.md) | 在使用方声明最小接口并注入 |
| `pkg/logger/onex` | 库 | 1 / 0 | 0 | [18](18-baseline.md) | 在使用方声明最小接口并注入 |
| `pkg/options` | 库 | 22 / 8 | 5 | [18](18-baseline.md) | 按组件拆分，见下表 |
| `pkg/ptr` | 库 | 2 / 1 | 0 | [14](14-values.md) | 优先语言特性和标准库，保持零值语义 |
| `pkg/rid` | 库 | 3 / 2 | 0 | [11](11-ids.md) | 按标识用途复用成熟生成器 |
| `pkg/server` | 库 | 6 / 1 | 0 | [02](02-http.md) | 试点 HTTP 生命周期，gRPC 与网关另见 [03](03-grpc.md) |
| `pkg/store` | 库 | 2 / 1 | 0 | [05](05-store.md) | 领域持有数据模型、租户、事务和查询 |
| `pkg/store/logger/empty` | 库 | 1 / 1 | 0 | [05](05-store.md) | 已有 log/store，按旧回调签名适配 |
| `pkg/store/logger/onex` | 库 | 1 / 1 | 0 | [05](05-store.md) | 已有 log/store，按旧回调签名适配 |
| `pkg/store/registry` | 库 | 1 / 0 | 0 | [05](05-store.md) | 领域持有数据模型、租户、事务和查询 |
| `pkg/store/where` | 库 | 2 / 1 | 0 | [05](05-store.md) | 领域持有数据模型、租户、事务和查询 |
| `pkg/token` | 库 | 2 / 4 | 1 | [08](08-identity.md) | 先在身份层明确验证、用途与撤销边界 |
| `pkg/util/controller` | 库 | 1 / 1 | 0 | [16](16-net-cli.md) | 地址解析用标准库，代理信任归入口 |
| `pkg/util/file` | 库 | 2 / 1 | 0 | [15](15-atomicfile.md) | 试点同目录替换，其他操作优先标准库 |
| `pkg/util/gen` | 库 | 2 / 1 | 0 | [17](17-tooling.md) | 保留在代码生成或版本工具内 |
| `pkg/util/ip` | 库 | 2 / 1 | 0 | [16](16-net-cli.md) | 地址解析用标准库，代理信任归入口 |
| `pkg/util/lint` | 库 | 2 / 0 | 0 | [17](17-tooling.md) | 交给工具链，审查构建标签和例外 |
| `pkg/util/lint/errcheck` | 库 | 2 / 0 | 0 | [17](17-tooling.md) | 交给工具链，审查构建标签和例外 |
| `pkg/util/lint/hash` | 库 | 2 / 0 | 0 | [17](17-tooling.md) | 交给工具链，审查构建标签和例外 |
| `pkg/util/lint/pass` | 库 | 2 / 0 | 0 | [17](17-tooling.md) | 交给工具链，审查构建标签和例外 |
| `pkg/util/lint/shadow` | 库 | 2 / 0 | 0 | [17](17-tooling.md) | 交给工具链，审查构建标签和例外 |
| `pkg/util/pagination` | 库 | 2 / 1 | 0 | [05](05-store.md) | 先验证分页范围、溢出与游标边界 |
| `pkg/util/reflect` | 库 | 2 / 1 | 0 | [14](14-values.md) | 优先语言特性和标准库，保持零值语义 |
| `pkg/util/retry` | 库 | 2 / 1 | 0 | [12](12-retry.md) | 试点有取消和次数上限的执行循环 |
| `pkg/util/strings` | 库 | 3 / 1 | 0 | [14](14-values.md) | 优先语言特性和标准库，保持零值语义 |
| `pkg/util/version` | 库 | 2 / 1 | 0 | [17](17-tooling.md) | 保留在代码生成或版本工具内 |
| `pkg/validation` | 库 | 3 / 1 | 0 | [01](01-errors.md) | 保留调用方的字段约束和语言策略 |
| `pkg/version` | 库 | 4 / 2 | 4 | [18](18-baseline.md) | 沿用 app、app/k8s 与 version，逐项比对命令输出 |
| `pkg/watch` | 库 | 3 / 1 | 0 | [13](13-schedule.md) | 暂留进程内调度与注册，隔离实例 |
| `pkg/watch/initializer` | 库 | 2 / 0 | 0 | [13](13-schedule.md) | 暂留进程内调度与注册，隔离实例 |
| `pkg/watch/logger/empty` | 库 | 1 / 0 | 0 | [13](13-schedule.md) | 沿用调度方日志接口，接入见 [18](18-baseline.md) |
| `pkg/watch/logger/onex` | 库 | 1 / 0 | 0 | [13](13-schedule.md) | 沿用调度方日志接口，接入见 [18](18-baseline.md) |
| `pkg/watch/manager` | 库 | 2 / 0 | 0 | [13](13-schedule.md) | 暂留进程内调度与注册，隔离实例 |
| `pkg/watch/registry` | 库 | 1 / 0 | 0 | [13](13-schedule.md) | 暂留进程内调度与注册，隔离实例 |
| `addlicense` | 命令 | 1 / 0 | 0 | [17](17-tooling.md) | 只读检查优先，明确模板后再写入 |

## pkg/options 的 22 个非测试文件

按实际使用方分配依赖和配置所有权。各组件在自己的 FlagSet 注册，启动时由入口做跨组件校验。

| 文件 | 设计 | 所有者与边界 |
| --- | --- | --- |
| `doc.go` | [18](18-baseline.md) | 命令入口适配旧接口，不增加统一选项包 |
| `options.go` | [18](18-baseline.md) | 命令入口适配旧接口，不增加统一选项包 |
| `health_options.go` | [18](18-baseline.md) | health 与 app/health，路径和诊断按部署设置 |
| `helper.go` | [16](16-net-cli.md) | 地址解析、单位和参数前缀留在使用方，监听交给 [02](02-http.md) |
| `http_options.go` | [02](02-http.md) | HTTP 组件与证书装配层 |
| `insecure_serving.go` | [02](02-http.md) | HTTP 组件与证书装配层 |
| `secure_serving.go` | [02](02-http.md) | HTTP 组件与证书装配层 |
| `tls_options.go` | [02](02-http.md) | HTTP 组件与证书装配层 |
| `grpc_options.go` | [03](03-grpc.md) | gRPC 装配层持有网络和 RPC 期限 |
| `mysql_options.go` | [04](04-sqlpool.md) | 驱动与连接参数由使用方映射，池管理单独验证 |
| `postgresql_options.go` | [04](04-sqlpool.md) | 驱动与连接参数由使用方映射，池管理单独验证 |
| `consul_options.go` | [07](07-middleware.md) | 服务发现和存储分别注入客户端 |
| `etcd_options.go` | [07](07-middleware.md) | 服务发现和存储分别注入客户端 |
| `polaris_options.go` | [07](07-middleware.md) | 服务发现和存储分别注入客户端 |
| `kafka_options.go` | [07](07-middleware.md) | 按具体 SDK 接入，先验证失败回收 |
| `mongo_options.go` | [07](07-middleware.md) | 按具体 SDK 接入，先验证失败回收 |
| `redis_options.go` | [07](07-middleware.md) | 按具体 SDK 接入，先验证失败回收 |
| `authentication_options.go` | [08](08-identity.md) | 发行方、用途与撤销策略由身份层维护 |
| `jwt_options.go` | [08](08-identity.md) | 发行方、用途与撤销策略由身份层维护 |
| `jaeger_options.go` | [10](10-observability.md) | OTLP 导出与 Kubernetes 日志和指标选项分别处理 |
| `logs_options.go` | [10](10-observability.md) | OTLP 导出与 Kubernetes 日志和指标选项分别处理 |
| `metrics_options.go` | [10](10-observability.md) | OTLP 导出与 Kubernetes 日志和指标选项分别处理 |

## 统计边界

- pkg/cli、pkg/util、pkg/authn/jwt/store、pkg/store/logger 与 pkg/watch/logger 本身是容器目录。lint/hash/testdata 是分析器样本。它们不增加根模块的导入路径数。
- examples/echo 有独立 go.mod，包含 echo-once、echo-service 和 internal/echo。作为 [18 的应用示例](18-baseline.md) 单独检查。归档相对 v1.3.0 增加的示例不算作新工具。
- [评审入口](README.md) 汇总候选优先级。仅有旧包名称无法证明需要新增同名包。
