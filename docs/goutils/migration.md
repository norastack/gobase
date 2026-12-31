# 从旧包迁移一次请求

[设计与实现范围](implementation.md) · [历史清单](inventory.md)

以下按旧 API 的调用位置说明迁移。路径前缀由 `github.com/LiangNing7/goutils/pkg/` 改为 `github.com/norastack/gobase/`。两套库允许同一程序分阶段接入，同名类型分属不同模块，调用方必须处理过渡，不能全仓替换导入路径。

## 从错误开始

| 旧调用 | 新入口 | 可观察变化 |
| --- | --- | --- |
| `errorsx.Code(err) != 0` | [errorsx.Lookup](../../errorsx/errors.go) | 以命中标志判断是否已有分类。普通数据库错误保持未分类，只有协议边界决定默认状态 |
| 带任意消息、元数据的 ErrorX | `errorsx.Wrap(kind, reason, cause)` | 错误链保留原因，公开字段由产品自有类型承载。通过 errors.As 取类型，errors.Is 判断底层哨兵 |
| 根据错误文本判断类型 | 稳定 Reason 与 Kind | 先让客户端接受结构化原因，再清理旧文本兼容。日志可以直接使用 Errorw，保留固定消息 |
| 直接序列化错误 | [httperror.New](../../errorsx/httperror/httperror.go) 的公开条目 | 按类别与原因对选用批准过的消息。已开始写流后使用原协议允许的错误事件 |
| ValidRequired、ValidateSelectedFields | [validation.Required 与 Validator](../../validation/validation.go) | 用指针表示字段是否存在。显式 false 或 0 可以是合法值。拼错字段要报告规则错误，聚合结果按声明顺序返回 |
| 全局翻译器 | [i18n.Load、WithLocale 和 Text](../../i18n/catalog.go) | 在入口加载词条。根据请求选择语言并检查命中结果。只翻译展示消息，保留机器识别用的错误标识 |

对外错误、进程退出码、运维诊断分别决定。业务错误和清理错误合并后，不能再从整棵树推断主业务结果。先在旧响应格式上验证业务状态与新映射一致，再决定是否升级响应格式。

## 认证和授权分别迁移

旧 `token.Init` 的全局配置拆到 [JWT 签发与验证实例](../../authn/jwt/jwt.go)。这里使用独立的签发密钥和验证公钥，并强制声明用途和有效期。原令牌缺少新要求的声明、算法不符或依赖自定义权限字段时，需要独立的迁移策略，不能直接互认。

1. 在可信路由上选择已配置的验证器。将全部 Authorization 头交给 [authn.Bearer](../../authn/authn.go)。仅验证成功后读取 Principal。用户标识的唯一范围包含发行方。
2. 撤销依据已验证的发行方、用途、令牌 ID 与过期时间。进程内撤销表适合单机测试，多实例必须共享撤销状态。存储故障拒绝继续，不能把失败返回为注销成功。
3. 授权请求从验证结果和已解析的资源生成。入口在多发行方场景中先统一主体命名。只在 [authz.Decision](../../authz/authz.go) 的 Allowed 为真且 error 为 nil 时执行业务。
4. 更换旧策略引擎前，单独核对域隔离、通配、显式拒绝、空规则、旧版本重放和最大陈旧时间。角色继承与产品特例不自动转换。旁路决策不得触发第二次写操作。

## 数据读写

| 要解决的问题 | 迁移步骤 |
| --- | --- |
| MySQL 或 PostgreSQL 选项隐式启用 | 在入口判断该后端是否启用，传入专用连接器和显式池限制。[sqlpool.Open](../../sqlpool/sqlpool.go) 在移交后负责失败回收，成功后由调用方关闭池 |
| 全局 RegisterTenant、动态 Where | 每个模型声明租户列、主键、过滤、可排序与可更新字段。每次操作传入可信租户，禁止用请求自报的租户覆盖授权结果。见 [store.Config](../../store/store.go) |
| 页码、页长和“全量”混用 | [pagination.Window](../../pagination/pagination.go) 的页码从 1 开始，页长 0 选回退值。处理错误后才能使用返回窗口。导出改用有上限、可取消的分批读取 |
| 自动迁移和隐式事务 | [store/gorm](../../store/gorm/lifecycle.go) 由调用方显式指定模型顺序与事务回调。在回调内将仓储绑定到事务句柄，禁止跨协程沿用已经结束的事务 |
| 直接写配置文件 | 使用 [atomicfile.Replace](../../atomicfile/atomicfile.go)，调用方先准备可信目录并选择权限。读取者只依赖已提交内容。独立保留跨进程写入仲裁和崩溃恢复策略 |

切换存储实现时对照排序、总数、更新零值、无命中、权限、回滚和受影响行数。一次业务写入只走一个实现。原数据库的约束、列类型、字符集与触发器仍需按业务核实。

## 服务启停和观测

- [httpserver.New](../../httpserver/endpoint.go) 接管独占的 http.Server。调用者设置非空 Handler、监听地址和正的 ReadHeaderTimeout。TLS 文件由 [ServerTLS 和 ClientTLS](../../httpserver/tls.go) 分开读取。Start 返回成功后再发布地址，运行期同时等待 Done 和应用取消。
- 就绪、存活与请求是否准入分别处理。[health](../../health/README.md) 的 /readyz 放行前，先确保必需资源与服务注册完成。长连接要有应用自己的退出机制。
- [metrics.NewRegistry](../../metrics/metrics.go) 为每个程序创建独立注册表。HTTP 路由使用模板白名单，日志的 duration_ms 和指标直方图的秒数分别校验。确认新采集成功后再移除旧采集路径。
- CLI、健康路径、日志字段和版本输出分别按 [18 的兼容清单](18-baseline.md) 迁移。保持原命令和告警规则的回退窗口。

## 原生 gRPC、Kratos 与 HTTP 网关

选择一个负责启停的组件。若入口已经使用 Kratos 传输，使用 [app/kratos](../../app/kratos/README.md) 注入 transport.Server 与注册器。若直接使用生成的服务注册函数，选择 [grpcserver](../../grpcserver/README.md)。一个监听地址不能同时交给两个组件。

| 旧路径 | 新接法 | 容易遗漏的步骤 |
| --- | --- | --- |
| JSON、查询与路径绑定 | [httpapi.Decoder](../../httpapi/README.md) | 在解码前设请求体上限，明确各字段允许的来源。路径标识与主体从可信路由或验证结果获取。响应写入失败时避免再次写头 |
| 手动构造 grpc.Server | 在 grpcserver.New 的回调中交给 grpc.ServiceRegistrar，由实例注册健康服务 | 声明必需服务名单，等所有依赖就绪后再调用 SetReady。Drain 后不可恢复 |
| gRPC 错误透传 | [grpcerror.Mapper](../../errorsx/grpcerror/README.md) | 两端批准同一个类别与原因，拒绝不受信的服务域和任意详情。用流式终止样例单独验证 |
| 同一 TLS 配置供两个方向使用 | [grpcgateway.New](../../grpcgateway/README.md) 分开上游客户端与下游 HTTP 服务器 | 明确服务器名、信任根和连接所有者。检查枚举是数字还是名称。上游连接就绪需要显式探测 |
| 服务注册 | Kratos 适配器只在 Ready 成功后尝试注册 | 实例 ID 每次启动独享，撤销失败仍要停止传输。注册结果不明时由注册器核实，禁止仅凭服务名删除其他记录 |

## 定时任务、租约与重试

- 将旧 watch 的秒字段表达式交给 [schedule](../../schedule/README.md) 时显式设置 Seconds。旧顺延执行改为跳过或受并发上限约束的并行执行。需要逐次补偿的任务应先持久化每个槽位。更新规则失败时保留原任务。
- 任务名称、一次执行的 ID、重复投递的操作 ID 各有生命周期。用 [id](../../id/README.md) 创建资源或请求标识，按同一操作复用。短码仅用于展示，机器编号由部署方分配，旧 ID 继续按不透明字符串读取。
- [retry.Do](../../retry/README.md) 的次数包含首次调用。旧 wait 回调返回 false、nil 的路径应对照 Poll 验证首次触发时间。不能把每次非空错误都归为可重试，也不能同时让 SDK 和外层无限重放。
- 已经确认提交的请求，即使随后上下文取消也要保留结果。无法确定提交结果时，用操作 ID 查询状态。单一锁的持有状态不能证明历史写入是否成功。

## 不同后端的接入选择

| 旧调用 | v0.3.0 的组合 | 所有权及失效边界 |
| --- | --- | --- |
| db.NewMySQL、db.NewPostgreSQL | [sqlpool/mysql](../../sqlpool/mysql/README.md) 或 [sqlpool/postgres](../../sqlpool/postgres/README.md) 构造底层池，再交给所选 ORM | 驱动负责解析 DSN，调用方显式选择数据库、TLS 和凭据来源。禁止默认口令或把 DSN 写进启动日志。已探活的池避免在 ORM 再次无期限 Ping |
| RedisOptions.NewClient | [redisclient.Open](../../redisclient/README.md) | 只处理单节点。明确命令和拨号重试的不同预算。关闭由持有客户端的组件负责，借用它的锁、撤销表先停止 |
| jwt/store/redis | [authn/redis.New](../../authn/redis/README.md) | 撤销键按发行方、用途、令牌 ID 隔离。绝对截止时间要求时钟同步。高可用、持久化和淘汰策略是部署责任，不把通用缓存配置视为可靠撤销表 |
| 旧 distlock 单例 | [distlock.Acquire](../../distlock/lease.go) 返回每次获取专用的对象 | 把竞争、后端故障、已失去租约分开处理。在任务运行期间观察 Done，最终用新的有限期限释放。租约失效后禁止恢复旧操作 |
| SQL 任务更新 | [distlock/sql](../../distlock/sql/guard.go) 的 Acquire 与 WithinTx | 在相同数据库和事务中检查持有者并写入。回调只使用传入的 tx，不做 DDL 或外部调用。事务持有行锁时会阻塞续期，必须远短于租约期限 |
| Redis 任务协调 | [distlock/redis](../../distlock/redis/redis.go) | 使用有独立前缀的权威节点。按令牌核对后才能续租或删除。跨库写入仍需目标端保护，不能从协调成功推断数据提交成功 |

### 从旧锁切换

先停止产生新任务，等待旧执行者退出、旧租约清除，再启用新适配器。两个不同后端即便用同一个键也不能互斥。迁移时保留已提交的操作 ID。若当前后端只有“先读取、再删除”两个独立步骤，禁止把这种操作包装成原子释放。回退采用相同的排空顺序。
