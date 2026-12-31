# 兼容范围

| 范围 | 当前承诺 |
| --- | --- |
| 模块 | `github.com/norastack/gobase`，根目录统一打标签。所有子包使用同一版本 |
| Go | go.mod 语言基线 1.26.0，持续测试 1.26.x 与 1.27.x 的最新补丁。生产环境使用有安全修复的最新补丁 |
| 已验证环境 | Linux amd64，Go 1.26.12、1.27.5。CGO 开启时执行真实内存 SQLite 测试，关闭时覆盖纯 Go 路径 |
| 仅使用 log | 编译依赖限定为标准库、gobase/log、zap 和 multierr。zap.Field、zapcore.Entry 与 Core 是公开 API 的一部分 |
| 仅使用 app（v0.2.0 起） | Cobra 1.10.2、pflag 1.0.10、Viper 1.21.0。分组使用独立 pflag 集合，Settings 只发现显式标签。app/logging 单独引入日志实现。见 [app 使用约定](../app/README.md) |
| health 与 app/health | 独立探针只依赖标准库。app/health 可选接入参数与生命周期，启动未就绪，排空后不能恢复 |
| 热更新与 Kubernetes | fsnotify v1.9.0。仅 app/k8s 导入 component-base v0.37.0 的 cli/flag。ConfigMap 更新通过本地投射卷链接切换测试 |
| 适配器 | 版本以 go.mod 为准。GORM 1.31.0、Kratos 2.9.2、klog 2.140.0、logr 1.4.4、pflag 1.0.10、OTel 1.47.0 和 otelzap 0.21.0 |
| 线格式 | [schema_version 1](../log/schema.md)。字段类型、单位、保留键、过滤和默认目标也必须评审 |
| 维护范围 | 0.x 期间支持主线与最新开发版，变更在 CHANGELOG 明示。v1 前确认维护周期及迁移窗口 |

核心与框架在不同包中，仍共用模块图。给框架升级版本可能改变其他消费者选择的版本。若出现不兼容，先回退到上一个可用组合，再评估拆分适配模块。更改最低 Go 版本、破坏性 API 或日志格式都要在发布说明中给出替代方式和回退方案。

## v0.4.0 的 Invar 支持

Go 源码、依赖和日志字段契约与 v0.3.0 一致。消费方可从同版模块选择 [gobase/cmd-app 和 gobase/app](../invar/README.md)。使用已有 Go 包无需安装 Invar。模板需要支持外部规范、参数校验和受保护路径的 Invar。仓内代码地图还需要支持 `codemap semantics` 的构建。

## v0.3.0 的包边界

每个包的支持层级和正常弃用期限见[包稳定性约定](stability.md)。迁移前请核对[本次行为变化](goutils/remediation.md)。

- 新功能沿用单一模块。按 import 路径选择，生产依赖与测试依赖分开计算。仅引用 app、log、health 或 version 的程序无需编译新增驱动和服务框架。MVS 仍在整个模块图上选择版本，服务端应核对自己的依赖解析结果。
- 业务错误和协议错误分别演进。errorsx 不依赖日志、HTTP 或 gRPC。HTTP 与 gRPC 入口根据显式许可表公开原因，旧 ErrorX 与新 Error 需显式转换。具体迁移见[调用对照](goutils/migration.md)。
- sqlpool 只使用标准库。MySQL、PostgreSQL、Redis 分别通过独立路径使用。store 的校验与接口不引入 GORM，store/gorm 使用调用方持有的连接。仓储和 GORM 日志适配器不自动打开数据库、启动迁移或设置全局日志器。
- 本版新增 API 分为预览与实验两级。只保证本文列出的迁移边界。原始请求、旧 token、旧业务角色以及数据库表结构都不会通过升级依赖自动转换。
- 依赖的安全跟踪包括模块、导入和实际调用三个层面。Kratos v2.9.2 的 [GO-2026-5471](https://pkg.go.dev/vuln/GO-2026-5471) 需持续跟踪。引入新的 Kratos 组件时重新运行 govulncheck，并审查服务自身启用的中间件。

## 审查回归

- app 热更新覆盖原子保存、删除恢复、CLI 和环境覆盖、校验失败与并发读取。health 通过真实 HTTP 测试监听失败、超时、并发合并、缓存、排空和端口释放。app/k8s 用真实 component-base 分组检查帮助、冲突、归一化与生命周期。

- `log/review_test.go` 检查作用域脱敏、错误分类、严格解码、关闭、镜像失败、阻塞、全局实例交接和 slog 兼容。两组 Fuzz 测试覆盖配置和命名空间。
- `log/schema_test.go` 逐 token 检查重复键，比较 typed、Infow、slog 的最终数据。OTel 测试比较镜像与主输出的时间、耗时、当前 Span 及敏感字段。
- `log/klog` 覆盖 Warning、Warningf、Warningln、InfoS、ErrorS、V(4) 以及恢复旧设置。GORM 使用合成绑定参数。
- `log/benchmark_test.go` 包括动态上下文、预绑定、脱敏、调用位置、采样、并发和临时文件。文件用例衡量同步追加，未对每行执行 fsync。

公开 API 对照使用 `scripts/check-api.sh <基线提交>`。基线尚无 Go 模块时首次建立接口，后续 PR 对比目标分支提交。CI 在检测到破坏性变更时失败。计划中的主版本迁移需要单独评审模块路径和接口基线，不能仅修改标签。
