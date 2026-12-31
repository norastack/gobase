# GoUtils 拆包评审

gobase v0.3.0 在 v0.2.0 的基础上拆分了 GoUtils 的公共能力。原有 app、health、log 和 version 的公开接口保留。新代码按使用场景分包，入口与 SDK 适配器独立导入。新增包的支持范围见[稳定性表](../stability.md)。

[本次修复与验收](remediation.md) · [初版拆包验收](verification.md) · [从旧调用迁移](migration.md) · [按场景选择新包](../../README.md#按场景选包) · [实现范围与验收条件](implementation.md)

## 交付清单

本轮新增 **43 个可导入包**，与 v0.2.0 的 14 个包合计 57 个。另有[受保护接口](../../examples/protected/README.md)、[服务启停](../../examples/lifecycle/README.md)两个组合测试和一个内部期限检查包，不计入公共 API。

| 场景 | 新增包与使用方法 | 重点行为 |
| --- | --- | --- |
| 业务错误、校验与语言 | [errorsx](../../errorsx/README.md)、[errorsx/httperror](../../errorsx/httperror/README.md)、[errorsx/grpcerror](../../errorsx/grpcerror/README.md)、[validation](../../validation/README.md)、[i18n](../../i18n/README.md) | 错误链可追溯，协议原因显式批准，字段值不会进入违规列表 |
| 服务与传输 | [httpserver](../../httpserver/README.md)、[httpapi](../../httpapi/README.md)、[grpcserver](../../grpcserver/README.md)、[grpcgateway](../../grpcgateway/README.md)、[app/kratos](../../app/kratos/README.md) | 启动冲突、重复注册、强制关闭、连接所有权与实例注销 |
| 身份与权限 | [authn](../../authn/README.md)、[authn/jwt](../../authn/jwt/README.md)、[authn/redis](../../authn/redis/README.md)、[authz](../../authz/README.md) | 限定发行方、用途与受众，拒绝无匹配策略、过期或已撤销的凭据 |
| 观测 | [metrics](../../metrics/README.md)、[telemetry](../../telemetry/README.md)、[telemetry/otlpgrpc](../../telemetry/otlpgrpc/README.md) | 标签值有界、导出器归属明确、回环接收端实际收到 Span |
| 数据访问 | [sqlpool](../../sqlpool/README.md)、[sqlpool/mysql](../../sqlpool/mysql/README.md)、[sqlpool/postgres](../../sqlpool/postgres/README.md)、[pagination](../../pagination/README.md)、[store](../../store/README.md)、[store/gorm](../../store/gorm/README.md) | 池初始化失败回收、页码溢出、同键不同租户的读写隔离 |
| 中间件 | [redisclient](../../redisclient/README.md)、[mongoclient](../../mongoclient/README.md)、[kafkaclient](../../kafkaclient/README.md)、[etcdclient](../../etcdclient/README.md)、[consulclient](../../consulclient/README.md) | 连接失败的清理，消息确认，注册、发现、续约与注销 |
| 租约与后台任务 | [distlock](../../distlock/README.md)、[distlock/sql](../../distlock/sql/README.md)、[distlock/redis](../../distlock/redis/README.md)、[schedule](../../schedule/README.md)、[retry](../../retry/README.md)、[id](../../id/README.md) | 争抢单一获胜、过期拒绝、同库条件事务、任务热替换与取消 |
| 命令与网络 | [cli](../../cli/README.md)、[httpclient](../../httpclient/README.md)、[netx](../../netx/README.md) | 机器输出与诊断分离，原请求不被修改，按可信代理边界取地址 |
| 值、文件与版本 | [atomicfile](../../atomicfile/README.md)、[filex](../../filex/README.md)、[ptr](../../ptr/README.md)、[stringsx](../../stringsx/README.md)、[structx](../../structx/README.md)、[semver](../../semver/README.md) | 替换前失败不产生半文件，字段复制先校验，按主版本和范围选择标签 |

## 明确保留的差异

- 旧 options 的配置按资源拆分。旧 core 的请求处理迁往标准库 HTTP，字段复制迁往 structx。旧空日志器、包装器与进程级注册表由显式注入替代。复用原有 CLI、日志、探针与版本工具。
- 共享锁本轮支持 MySQL、PostgreSQL 与单节点 Redis。etcd 和 Consul 负责服务发现。MongoDB 提供客户端。旧库的其他锁后端不自动取得相同保证。Noop 不作为生产降级选项。
- 不新增全局工具包、Polaris 空配置壳或默认会写仓库文件的命令。旧 addlicense、Bazel 检查和生成器约束详见 [17](17-tooling.md)。业务授权策略、数据迁移、密钥管理与幂等记录归应用。
- 新包按职责设计，不能直接与 GoUtils 做 import 路径替换。旧 token、短码、日志查询、配置前缀和协议格式要按[迁移步骤](migration.md)核对。

## 怎么评审

1. 先看[旧包与选项清单](inventory.md)。归档有 50 个库包、5 个命令，pkg/options 单独按 22 个文件拆解。
2. 查看各包 README、Example 与[验收记录](verification.md)。优先核对错误类别、租户隔离、凭据用途、连接和任务的所有权。
3. [初次验证记录](evidence.md) 和以下 18 篇调研保留当时的候选接口和反例。文中的“暂缓”和“建议”反映当时的判断。分支已将原先排在五个优先包之后的多项能力一起实现。

<details>
<summary>展开原始的优先级、18 篇设计与复现材料</summary>

## 首轮调研的五个优先方向

| 顺序 | 候选 | 立项依据 | 首版边界与验收 |
| --- | --- | --- | --- |
| 1 | [errorsx](01-errors.md) | 静态样本中有 66 个文件直接引用旧包。旧 Code 对普通错误返回 500，无法用非零判断是否已有业务分类 | 只共享分类、原因链和日志错误码。验证未分类错误、带类型的 nil、包装与合并。协议映射由调用方负责 |
| 2 | [atomicfile](15-atomicfile.md) | CLI 配置与编译缓存都有同目录写入和替换需求，权限要求不同 | 小文件替换。验证短写、同步失败、临时文件清理、权限与并发读取。明确只支持已验证的文件系统 |
| 3 | [retry](12-retry.md) | 客户端和消息适配器都要处理预算与取消，幂等条件各异 | 先做 Do，Poll 单独决定。禁止隐式重试写请求。预取消、等待中取消、次数耗尽都应可观测 |
| 4 | [httpserver](02-http.md) | 两个服务重复处理监听、关闭超时和强制关闭 | 只接管标准库服务器的生命周期。用回环端口验证冲突、长流、提前失败和停机后的资源释放 |
| 5 | [sqlpool](04-sqlpool.md) | 三个服务有类似的连接池启动与清理工作，失败时需要明确谁关池 | 以 database/sql 为边界。先测部分初始化失败和池所有权。真实驱动与数据库验收通过后再推广 |

第一项按迁移影响排序。其余依次考虑跨项目复用、独立可测性和外部依赖成本。多个入口可能属于同一产品，并不证明整个组织都需要这个包。建议每项独立评审 API 与回退方式，首批不增加统一 options、util 或框架入口。

## 其他 13 个主题的初步取舍

| 处置 | 设计 | 改变决定需要什么证据 |
| --- | --- | --- |
| 复用 | [18 应用、日志、健康、版本](18-baseline.md) | 外部命令、配置或采集规则无法通过现有适配入口保留时，再补兼容能力 |
| 先验证 | [03 gRPC、网关与 Kratos](03-grpc.md) | 原生服务与现有框架能共用同一套就绪、注册和关闭状态管理 |
| 先验证 | [05 存储与分页](05-store.md) | 两个调用方接受同一分页边界。事务、租户过滤和稳定排序仍由产品持有 |
| 先验证 | [08 认证与撤销](08-identity.md) | 有相同的可信身份投影、用途判定和撤销失败规则 |
| 先验证 | [10 指标与追踪](10-observability.md) | 对照原生 Registry 后仍有重复的注册回收、标签限制与接入成本 |
| 暂缓 | [06 分布式锁](06-distlock.md) | 明确持久代次的签发与原子写入检查，通过真实后端故障测试 |
| 暂缓 | [07 中间件客户端](07-middleware.md) | 某一个 SDK 已有独立使用方和同类初始化问题，能持续维护集成环境 |
| 暂缓 | [09 授权与策略刷新](09-authorization.md) | 多个使用方共享相同的主体、域、资源、动作和撤权时效 |
| 暂缓 | [13 周期任务](13-schedule.md) | 共同的重叠执行、持久去重和失效策略可以独立验收 |
| 优先复用上游 | [11 标识与短码](11-ids.md) | 现有 ID 格式无法满足明确的容量、时序或唯一性要求 |
| 优先复用语言和标准库 | [14 指针、集合、字符串与反射](14-values.md) | 多个调用者对零值、顺序和复制深度有相同协议 |
| 由入口控制 | [16 CLI、请求头与地址](16-net-cli.md) | 第二个客户端需要相同的请求头处理，并且信任边界一致 |
| 独立工具链 | [17 生成、版本比较、静态检查与文件头](17-tooling.md) | 仓库间有可验证的共同检查规则，需要统一维护 |

</details>

## 评审时先看这三个反例

1. [错误映射](01-errors.md)中，普通主错误与已分类的清理错误合并后，遍历整棵错误树可能选中清理分类。业务响应应先独立确定。
2. [旧租约](06-distlock.md)在内存 SQLite 实验中能续期已过期的记录。锁对象本身也不能让目标资源拒绝旧写入。
3. [旧调度器](13-schedule.md)更新已有任务时嵌套获取同一把互斥锁，隔离测试观察到阻塞。旧测试通过并不覆盖这条路径。

## 采用前的检查

- [ ] 按实际接口、示例与失败反例审查每一项变更，确认适用范围和迁移成本。
- [ ] 确认依赖边界。核心包尽量只依赖标准库，重型 SDK 留在对应的独立包。沿用 [gobase 兼容范围](../compatibility.md)。
- [ ] 为每项确认可接受的行为变化、独立验收用例与回退条件。若复用价值不足，可只保留接入指南。

验收以独立样例、假实现、本地回环或隔离后端为准。产品源码仅用于辨认需求。本轮实现随 [v0.3.0](https://github.com/norastack/gobase/releases/tag/v0.3.0) 发布。
