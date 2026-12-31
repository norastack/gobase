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

## Invar 工程规范

本库采用按能力分包的架构。使用带 `codemap semantics`、外部提供方及参数校验能力的 Invar CLI。先运行 `invar codemap semantics --help` 确认工具能力。首次检出已有规则的仓库直接执行检查，无需再次初始化。

| 范围 | 维护约定 |
| --- | --- |
| [架构清单](.invar/architecture.yaml) | 公开包不依赖命令和示例。SDK 只进入允许的适配器，禁止反向依赖产品、控制面和 Invar。新增直接依赖须登记，并在独立消费模块检查实际编译依赖。 |
| [Go 规则](.invar/policies/go-core.yaml) | 保留错误链，库函数把失败返回给调用者。pflag 异常转抛、默认日志初始化及 klog 安装所在的三个文件保留原有异常行为，变更时单独审查。 |
| [诊断基线](.invar/baseline.json) | 仅登记 v0.3.0 已有的 httpserver/tls.go 静态检查抑制。该处检查废弃的 NameToCertificate，防止覆盖已验证证书。删除对应抑制时同步移除指纹。不要以重新生成基线处理新告警。 |
| [功能检查](.invar/features.yaml) | 按变更选择公开包、模板消费、服务组合、数据访问及传输测试。完整竞态检查在 ci 配置中执行。 |
| [提供方](invar/README.md) | 只导出显式选择的模板和规范卡。升级兼容清单前在独立模块核对实际选定版本，验证两种入口与失败路径。 |

在 Linux 从仓库根目录执行。使用可写的 Go 模块缓存，设置 `GOWORK=off`，取消本地 `INVAR_WORK` 替换。

```bash
invar deps sync --locked
invar policy validate
invar arch map app
invar verify --profile task --base HEAD
```

测试通过后，如果 Go 源码、模块依赖或功能归属发生变化，执行一次 `invar codemap update`。按[地图维护说明](.agents/skills/invar-code-map/SKILL.md)在当前开发会话核对待处理入口，完成业务说明。将 `.invar/codemap/` 和 `docs/codemap/` 一起评审。

```bash
invar codemap check
invar codemap semantics check
invar verify --profile ci --scope full
```

以上为本地验证流程。当前 GitHub Actions 仍执行原有 Go 与发布检查。配置托管环境时需要固定支持代码地图的 Invar 构建，CI 只读取已保存的地图，禁止自动补写说明。模板可单独用 `python3 -B scripts/check_invar.py` 验证。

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
