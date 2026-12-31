# 43 包交叉评审修复与复核

评审基线为 [8217a62](https://github.com/norastack/gobase/commit/8217a6275aa26b92863deb38f409708455606446)。本页记录 v0.3.0 的行为变化。原有的[初版验收](verification.md)和 18 篇设计用于查阅历史。公开接口以当前源码、各包说明和可执行测试为准。

[包与迁移清单](README.md) · [支持层级](../stability.md) · [复跑命令](../../CONTRIBUTING.md) · [发布材料](../release.md)

## 第一阶段 · 数据、调度与关闭

| 风险 | 修复后的约定 | 复核入口 |
| --- | --- | --- |
| GORM 映射绕过约定 | 构造时拒绝身份列自动更新、受管列的自定义序列化，以及带自动更新或默认值的序列化列。更新同时排除身份列。普通无默认值的非受管序列化列仍可往返 | [模型、隐式写入、身份不变](../../store/gorm/repository_test.go) |
| 定时任务误更新 | 先检查范围、通配符、列表和步长，再交给 cron。非法表达式不会替换现有任务。虚拟时钟验证下一次运行次数 | [调度回归与模糊测试](../../schedule/schedule_test.go) |
| Kafka 首次写入与停机重叠 | 互斥地关闭新请求入口，等在途发送退出再执行 SDK Close。同步、异步、取消和多个等待者分别验证 | [停机时的分区元数据等待](../../kafkaclient/shutdown_test.go) |
| Kratos 注册阻塞 | 注册结果与传输停止分开等待。到期后先撤销就绪并停止传输，迟到的成功用原实例快照补偿注销。共享注册客户端等 Stopped 后再释放 | [启动与回滚](../../app/kratos/adapter_test.go)、[组合用例](../../examples/lifecycle/README.md) |
| 追踪停止后仍启动导出 | 关闭预算前 90% 用于批次排空，最后 10% 留给导出器关闭。到期停止新导出，无论预算长短均发起清理。再次 Stop 可等实际结果 | [截止与真实回收](../../telemetry/telemetry_test.go) |

## 第二阶段 · 跨包契约

| 原问题 | 决定与复核 |
| --- | --- |
| 目录清理改变路径身份 | [filex](../../filex/README.md) 校验原始路径与清理后目录的身份，Windows 拒绝歧义父段。JoinLocal 仍只做词法校验 |
| 截止时刻早于取消通知 | [内部期限检查](../../internal/ctxcheck/ctxcheck.go) 同时检查取消和实际截止时刻。JWT、授权快照、重试和注册遵守预算。确认过的迟到撤销匹配 jwt.ErrRevokedLate，不重放已成功写入 |
| 普通错误被误判为业务原因 | [errorsx.WrapKind](../../errorsx/errors.go) 区分类别和原因。[gRPC 映射](../../errorsx/grpcerror/README.md) 仅信任唯一、完整且已批准的详情 |
| 网关头与首帧错误 | [grpcgateway](../../grpcgateway/README.md) 默认不转发上游响应 metadata，可显式选择头与 trailer。普通与流首帧失败共用状态映射，空流也禁止缓存 |
| 内部中断覆盖启动错误 | [Kratos 适配器](../../app/kratos/adapter.go) 区分内部通知与外部取消。监听失败退出 1，外部取消仍为 130 |
| 校验规则错误返回 400 | [httpapi](../../httpapi/README.md) 对声明错误保持内部失败，用户字段校验仍按输入错误处理 |
| 语言回退 | [i18n](../../i18n/README.md) 优先最近的可用父标签，并考虑同层权重和顺序 |
| 导出环境冲突 | [otlpgrpc](../../telemetry/otlpgrpc/README.md) 显式设置目的地、超时与传输凭据。仅在受控环境指定明文 |
| MongoDB 从节点误就绪 | [mongoclient](../../mongoclient/README.md) 直连时另查节点角色，拒绝从节点和只读状态。启动成功不保证未来写入 |
| Kafka 分区不可配置 | WriterConfig 可传 Balancer，默认 LeastBytes。拒绝类型化 nil。需要同键分区的应用应显式选择键策略 |
| 连接器所有权不明 | [sqlpool.ErrProbe](../../sqlpool/README.md) 标记池接管后的失败，兼容 errors.Is 对原始原因的判断 |
| IPv6 默认端口 | [httpclient](../../httpclient/README.md) 统一显式端口和默认端口下 IP 的规范化，继续拒绝跨源请求 |
| HTTP 模板标签 | [metrics](../../metrics/http.go) 识别空格与制表符分隔的请求方法 |
| 分解式重音 | [stringsx](../../stringsx/README.md) 保持组合标记与相邻大小写边界 |
| Consul 重排与作用域 | [consulclient](../../consulclient/README.md) 稳定排序发现结果。命名空间和分区显式指定，拒绝未声明的环境注入 |

## 第三阶段 · 可执行的质量检查

- [CI](../../.github/workflows/ci.yml) 运行双版本验证、原生文件测试、独立安装、API 比较、固定版本 lint、九个模糊目标及三轮基准，保留兼容与供应链材料。与 8217a62 比较的 API 报告只含新增项。与评审基线相比，部分配置结构体新增了字段，应使用具名初始化。
- 七后端脚本增加了 Kafka 两消费者加入与离开的重平衡检查，包含主测试在内共 14 项，漏跑或跳过会失败。独立的三节点 MongoDB 演练在手动和定时工作流运行。两个脚本只使用临时服务。常规 go test 未设置环境变量时仍会跳过真实后端测试。
- [受保护接口](../../examples/protected/README.md)和[生命周期样例](../../examples/lifecycle/README.md)覆盖授权、注册回滚、策略刷新、取消和排空。真实部署仍应核实 ACL、网络分区、跨系统幂等、时钟同步及生产容量。单节点 Redis 使用约束不变。

## 第四阶段 · 开源与发布边界

[稳定性表](../stability.md)登记 57 个公共路径。CI 验证名单、分支规则模板和安装边界，自动生成源码归档、来源提交、模块清单、CycloneDX SBOM、许可证识别记录与 SHA256SUMS。许可识别结果需人工复核。变更见 [CHANGELOG](../../CHANGELOG.md)。

[治理清单](../governance.md)区分随代码提交的策略和站点设置。分支规则只有在维护人启用后才约束远端。公开访问、私密报告接收、备份维护人权限和标签签名需要在具备相应权限与条件时另行确认。发布模块版本不会变更托管平台权限与仓库可见性。
