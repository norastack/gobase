# gobase 代码地图

下载或从检出目录打开[交互地图](index.html)。[业务说明](semantics.json)记录每个入口的规则、异常、影响及证据。静态调用关系只能说明可能的路径，接口分派、回调和运行结果请结合实际装配及测试判断。

| 想追踪的行为 | 入口和关键分支 | 验证位置 |
| --- | --- | --- |
| 配置、启动及回滚 | [app.New](../../app/app.go) 合并输入并校验，[生命周期](../../app/lifecycle.go) 排空后逆序清理。启动失败的组件自行回收部分资源 | [组件失败与超时](../../app/review_test.go) |
| 服务接单和退出 | [探针组件](../../app/health/health.go) 启动独立端口，[健康服务](../../health/server.go) 在明确就绪后放行。排空不可逆 | [健康检查测试](../../health/server_test.go) |
| 身份与访问 | [凭据](../../authn/jwt/jwt.go) 确认身份后仍须[授权](../../authz/authz.go)，撤销及过期策略单独处理 | [受保护接口](../../examples/protected/README.md) |
| 租户与事务 | [查询策略](../../store/store.go) 校验参数，[仓储](../../store/gorm/repository.go) 绑定租户，同库写入可用[租约事务](../../distlock/sql/guard.go) | [租户与事务测试](../../store/gorm/repository_test.go) |
| 观测与关闭 | [日志实例](../../log/log.go) 管理自有输出，[追踪](../../telemetry/telemetry.go) 区分借入和自建提供者 | [追踪关闭预算](../../telemetry/telemetry_test.go) |

```bash
invar codemap 'app::New' --relation flow --direction out --depth 3 --limit 30
invar codemap 'health::Server.Drain' --relation calls --direction in
invar codemap check
invar codemap semantics check
```

变更流程见[参与指南](../../CONTRIBUTING.md)。提供给其他项目的生成模板和规范卡见[接入指南](../../invar/README.md)。
