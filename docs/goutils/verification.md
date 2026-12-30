# 初版拆包实现验收

> 本文冻结首次交付时的测试计数与行为。最新结果和运行入口见[评审修复与复核](remediation.md)。

[交付清单](README.md) · [旧接口迁移](migration.md) · [组合示例](../../examples/protected/README.md) · [初次调研实验](evidence.md)

验收对象为 `d3a442c` 的 Go 代码、依赖、脚本与工作流。独立安装使用 `8c5245b`，两次提交间只变更了 Markdown。以下结果来自本机 Linux amd64 的隔离运行。未在产品仓库运行验收，也未触发远程工作流。

## 结果

| 检查项 | Go 1.26.12 | Go 1.27.5 |
| --- | --- | --- |
| 测试目标 | 57 个可导入包和 1 个组合示例 | 57 个可导入包和 1 个组合示例 |
| 开启竞态检测，七后端可用 | 234 个顶层 Test、46 个 Example、5 个 Fuzz 种子入口通过，0 跳过 | 234 个顶层 Test、46 个 Example、5 个 Fuzz 种子入口通过，0 跳过 |
| 关闭 CGO，七后端可用 | 58 项通过，0 跳过 | 58 项通过，0 跳过 |
| 依赖整理、完整性、vet、两个演示程序构建 | 通过 | 通过 |

计数排除子测试和重复执行。关闭 CGO 会按构建条件排除依赖原生 SQLite 的用例，不能拿这一组代替竞态测试。另在开发过程中给 app 和 log 的三个模糊目标各运行 10 秒，给分页和字符串反转各运行 15 秒。以上均通过。

- 使用 [API 比对脚本](../../scripts/check-api.sh) 对照 v0.2.0。仅有新增项，含 43 个库包和一个只含测试的示例目录。app、health、log、version 的生产编译依赖路径集与 v0.2.0 一致。
- [独立安装验证](../../scripts/consumer.py) 将提交归档放进临时文件代理，在独立模块执行安装、编译、运行与 SDK 依赖检查。检查覆盖全部生产包，未登记的新包会导致失败。v0.0.0 是本地模拟版本。
- govulncheck 初次检查新增网络调用时发现旧 x/net 的受影响路径。更新至 v0.64.0 后，最终全仓扫描报告可达漏洞 0、导入包级 0。模块级仍有 Kratos v2.9.2 的 [GO-2026-5471](https://pkg.go.dev/vuln/GO-2026-5471)，扫描未发现当前代码调用受影响路径。不同消费者仍需按自身代码扫描。
- gofmt、git diff --check、actionlint、6 个 Python 测试与版本建议脚本通过。没有创建版本或更改已有标签。

## 七个后端如何验证

在配有本地 Docker、Python 3.10 以上、Go 和 C 编译器的机器上，从仓库根目录执行。集成脚本自行创建临时实例，使用回环端口和临时凭据。它会忽略已有 GOBASE_ 端点，结束时按容器 ID 回收自己启动的实例。本次独立运行前后容器清单相同。

```bash
python3 -B scripts/integration.py
```

[脚本](../../scripts/integration.py) 检查 8 个顶层集成测试和 5 个指定子测试，缺失或跳过均判失败。本次 13 项全部通过。[CI](../../.github/workflows/ci.yml) 提供手动触发的 integration 任务，默认测试无需 Docker。

| 后端 | 本次验证的行为 |
| --- | --- |
| PostgreSQL 16、MySQL 8.0 | 建池、GORM 事务、同键租户隔离、大小写对照、16 路抢锁、过期接管。保护事务正常提交，回调失败及持锁超期时写入回滚，旧持有者失去写入资格 |
| Redis 7 | 连接探活、池占满时取消、撤销记录的并发延长和 TTL、单节点互斥与旧令牌不能续期或释放 |
| Kafka 3.9.1 | 创建临时主题，同步与异步发送、独立分区读取、消费组提交和清理 |
| MongoDB 8.0 | 主节点探活、临时库写入与读取、删除测试库和断开连接 |
| etcd 3.5.18、Consul 1.21 | 注册、越过初始 TTL 后发现、Watch 变更与取消、独立实例注销，旧注册不能删除接管者 |

单节点结果只覆盖上述行为。没有验证多副本选主、网络分区、故障切换、生产 TLS 与 ACL、消费组重平衡或跨系统写入一致性。SQL 事务保护只约束同库写入。

## 常规回归

不设后端变量时，普通 go test 会跳过真实后端测试。执行上面的集成脚本可单独覆盖这些路径。不要把集成测试指向生产地址。

```bash
export GOWORK=off
go mod tidy -diff
go mod verify
go vet ./...
go test -mod=readonly -race -shuffle=on -count=1 -cover ./...
CGO_ENABLED=0 go test -mod=readonly -count=1 ./...
python3 -B -m unittest discover -s scripts
python3 -B scripts/consumer.py v0.0.0
```

独立安装要求干净工作树，并使用已缓存的依赖。在仓库中测试完成后再运行该检查。版本与 API 工具的准备步骤见[贡献指南](../../CONTRIBUTING.md)和 [CI 配置](../../.github/workflows/ci.yml)。

## 交叉复核的回归用例

| 已复现问题 | 当前行为 | 回归位置 |
| --- | --- | --- |
| Redis pipeline 尚未执行查询时返回空结果 | 拒绝队列客户端。只有明确的键缺失才判为未撤销 | [撤销表](../../authn/redis/redis_test.go) |
| 指标收集器异常暴露内部消息 | 丢弃部分结果并返回固定错误，不回显采集器原文 | [指标](../../metrics/metrics_test.go) |
| 自定义 BaseContext 阻塞时，首次 Stop 超过截止时间仍返回成功 | 调用方到期返回期限错误，实际完成由 Stopped 表示 | [HTTP 服务](../../httpserver/endpoint_test.go) |
| 并发注销在网络请求之后才能取得锁 | 每个等待者遵循自己的截止时间，实际注销只发起一次 | [Consul](../../consulclient/client_test.go)、[etcd](../../etcdclient/client_test.go) |
| 取得连接或租约的瞬间恰好超出上游期限 | 核对实际截止时刻，拒绝迟到的成功结果 | [SQL](../../sqlpool/sqlpool_test.go)、[Redis](../../redisclient/redisclient_test.go)、[租约](../../distlock/lease_test.go) |
| 迁移清单的表名只在大小写上不同 | 在首次 DDL 前拒绝冲突，避免部分迁移 | [GORM](../../store/gorm/repository_test.go) |
