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
