# 包的稳定性与弃用约定

本表针对 v0.4.0。57 个 Go 包的支持层级与 v0.3.0 一致。模块版本统一，已发布能力以[变更记录](../CHANGELOG.md)和对应 Git 标签为准。应用使用具名字段构造配置，避免在适配器新增可选字段时依赖字段位置。

| 层级 | 包路径，相对 github.com/norastack/gobase | 承诺 |
| --- | --- | --- |
| 稳定 | `app` `app/health` `app/k8s` `app/logging` `health` `log` `log/gorm` `log/klog` `log/kratos` `log/logr` `log/otel` `log/pflag` `log/store` `version` | 已随正式标签交付。维护原 API 与已说明的行为，日志另受字段规范约束 |
| 预览 | `errorsx` `errorsx/httperror` `errorsx/grpcerror` `validation` `i18n` `httpserver` `httpapi` `grpcserver` `grpcgateway` `app/kratos` | 重点验证协议、错误分类、语义和生命周期 |
| 预览 | `authn` `authn/jwt` `authn/redis` `authz` `metrics` `telemetry` `telemetry/otlpgrpc` | 生产采用前验证策略来源、凭据、失效窗口与导出预算 |
| 预览 | `sqlpool` `sqlpool/mysql` `sqlpool/postgres` `pagination` `store` `redisclient` | 优先维持窄接口，驱动的连接和 TLS 约定需根据部署确认 |
| 预览 | `cli` `httpclient` `netx` `retry` `id` `atomicfile` `filex` `ptr` `stringsx` `structx` `semver` | 按文档验证平台、格式、路径、标识和调用预算 |
| 实验 | `store/gorm` `distlock` `distlock/sql` `distlock/redis` `schedule` `kafkaclient` `mongoclient` `etcdclient` `consulclient` | 先在隔离环境验证模型、拓扑、故障与恢复。没有跨系统事务或故障切换期间互斥的保证 |

## 接口变化

1. 任何已发布 API 的变动都要提供 API 对照、影响范围、迁移示例和回退方法。补丁版本保持向后兼容。新增包先进入预览或实验层级，进入稳定层需要维护人确认使用案例、故障演练、回归测试和长期支持成本。
2. 稳定 API 正常弃用时，用 Go 的 Deprecated 注释指明替代入口，在 CHANGELOG 标出起始版本。至少保留两个完整的后续次版本，0.x 只在明确标注不兼容的次版本中移除。v1 起只在更高主版本移除，遵循 Go 模块主版本路径规则。
3. 预览 API 在首次发布后通常保留至少一个后续次版本的迁移期。实验 API 可在次版本中调整，也必须列出迁移与回退。所有层级仍需通过 CI 对比。确需破坏兼容时应另行评审迁移方案，不能靠修改基线绕过检查。
4. 紧急安全修复若需收紧输入范围或关闭旧行为，按[安全流程](../SECURITY.md)记录原因、受影响版本及迁移方式。已发布的模块标签不移动。
5. internal 目录与只含测试的示例不对外提供 API。每次新增公共路径都要更新本表和[独立安装清单](../scripts/consumer.py)。CI 核对清单不遗漏、不重复。

Linux amd64 是完整集成环境。Windows 和 macOS 运行原生文件与路径测试，其余包在这两个平台的可用性按实际验证记录判断。单个组件的兼容边界见[兼容说明](compatibility.md)。
