# 参与 gobase

[English quick start](README.en.md) · [行为准则](CODE_OF_CONDUCT.md) · [维护职责](docs/governance.md) · [稳定性](docs/stability.md)

请说明真实使用场景、预期行为、失败反例和回退办法。敏感问题走[私密报告流程](SECURITY.md)。所有公开样例和测试使用合成数据。

## 开发环境

Go 语言基线为 1.26.0，CI 测试 1.26.x 和 1.27.x 的最新补丁。完整测试需要 C 编译器、Python 3.10 以上。质量脚本使用 Bash 和固定版本的工具，首次运行需要下载依赖。在仓库根目录执行。

```bash
export GOWORK=off
go mod tidy -diff
go mod verify
go vet ./...
go test -mod=readonly -race -count=1 -cover ./...
CGO_ENABLED=0 go test -mod=readonly -count=1 ./...
python3 -B -m unittest discover -s scripts
python3 -B scripts/policy.py
```

## 提交前验证

使用 Go 1.27.x 运行以下工具。不要把生产地址或凭据传入测试，手工设置的 GOBASE_ 变量可能触发集成测试。

| 命令 | 验证目标 |
| --- | --- |
| `scripts/quality.sh lint` | 固定 golangci-lint v2.16.0 的默认规则，包含生产和测试代码 |
| `scripts/quality.sh fuzz` | 逐个检查并运行九个模糊目标，每个默认 10 秒。可用 FUZZTIME 调整 |
| `scripts/quality.sh bench` | 运行三轮，按同一工具链和机器对比分配次数与耗时中位数 |
| `python3 -B scripts/integration.py` | 需要本机 Docker。七个临时服务，运行 14 项必测检查，包括 Kafka 消费组重平衡 |
| `python3 -B scripts/failover.py` | 需要本机 Docker。三节点 MongoDB 主从切换，验证直连时的可写角色 |
| `python3 -B scripts/consumer.py v0.0.0` | 在干净提交上将代码打包并通过临时代理安装，检查全部公共包及其 SDK 边界。先跑常规测试以填充依赖缓存 |
| `scripts/quality.sh evidence /tmp/gobase-evidence` | 在干净提交上生成源码包、CycloneDX、许可证记录和校验值。目标目录必须尚不存在 |
| `scripts/check-api.sh v0.2.0` | 按 [CI](.github/workflows/ci.yml) 固定的 apidiff 版本安装工具后，与正式标签比较公开 API |

## 代码审查

- 每次变更附失败用例与修复结果。主题采用 `type(scope): summary`。修复用 fix，新增用 feat，文档用 docs，测试用 test。破坏性变化使用 ! 或正文中的 BREAKING CHANGE 标记。
- 公共接口、Go 版本、字段含义或采样规则发生变化时，更新[兼容约定](docs/compatibility.md)、[日志字段](log/schema.md)、示例和 [CHANGELOG](CHANGELOG.md)。新增公共路径需同步更新稳定性表和 scripts/consumer.py。
- 新功能请给出两个可复用场景或独立公共价值说明。框架适配留在子包。说明资源何时移交、故障如何清理、停止是否可再次等待。升级 SDK 时比对独立消费者安装和依赖图。
- 在 PR 说明已执行和未覆盖的环境。发布授权、分支规则及签名检查见[发布指南](docs/release.md)。
