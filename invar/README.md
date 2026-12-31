# 在其他项目中使用 gobase

[提供方清单](manifest.yaml) · [消费者声明样例](dependencies.example.yaml) · [生命周期约定](conventions/playbooks/lifecycle.md) · [应用入口](../app/README.md)

适用于 Go 1.26 以上的模块。Invar 需要支持外部提供方、参数校验和受保护路径。规范按消费模块选择，运行时只依赖 Go 包。请保留消费项目自己的 `.invar/` 和测试。

| 选择 | 会生成什么 | 业务代码写在哪里 |
| --- | --- | --- |
| `gobase/cmd-app` 的 `daemon-two-phase` | 独立日志器、健康探针、业务组件和信号退出 | `work.go` 的选项、Start 和 Stop。默认只有探针，无业务监听端口 |
| `gobase/cmd-app` 的 `oneshot-command` | 执行一次并将结果写入命令输出流 | `work.go` 的选项和 Execute。默认输出一条消息 |
| `gobase/app` | 按应用相关 import 提示规范，无代码生成 | 通过 `invar convention gobase/app -p lifecycle` 阅读 |

## 从已发布的模块安装

从一个**已接入 Invar 的消费模块**根目录运行。需要仓库读取权限，并将 `github.com/norastack/*` 加入 `GOPRIVATE`。首次采用显式依赖模式前，核对项目是否使用个人目录中的同名规范。

```bash
export GOWORK=off
unset INVAR_WORK
go get github.com/norastack/gobase/app@v0.4.0
BASE=$(go list -m -f '{{.Dir}}' github.com/norastack/gobase)
test -e .invar/dependencies.yaml || cp "$BASE/invar/dependencies.example.yaml" .invar/dependencies.yaml
```

已有 `.invar/dependencies.yaml` 时，将[声明样例](dependencies.example.yaml)中的 gobase 条目合并到列表。样例的 `source` 与 Go 模块路径相同，`version: auto` 使用 go.mod 实际选定的版本。首次准备运行以下命令，已有锁时将第一行改为 `invar deps update gobase`。

```bash
invar deps sync
invar deps sync --locked
invar pack explain gobase/cmd-app
invar convention gobase/app -p lifecycle
```

## 预览并生成

在空的目标目录中使用。先看来源、文件清单、可编辑位置和摘要。下例在同一个消费模块生成两条命令。正式接入时选需要的一条。

```bash
invar new gobase/cmd-app --variant daemon-two-phase -p binary=worker --dry-run -o json
invar new gobase/cmd-app --variant oneshot-command -p binary=report --dry-run -o json
```

核对预览后，把两个 `planDigest` 分别赋给 `WORKER_PLAN` 和 `REPORT_PLAN`。保留 `sha256:` 前缀。

```bash
invar new gobase/cmd-app --variant daemon-two-phase -p binary=worker --expect-plan "$WORKER_PLAN"
invar new gobase/cmd-app --variant oneshot-command -p binary=report --expect-plan "$REPORT_PLAN"
go mod tidy
invar deps update gobase
invar deps sync --locked
go test -race ./cmd/worker ./cmd/report
go run ./cmd/report --message=done
go run ./cmd/worker --health.check-address=127.0.0.1:8081
```

服务启动后从另一个终端访问 `curl -fsS http://127.0.0.1:8081/readyz`。按 Ctrl+C 检查退出。入口 `main.go` 负责装配和退出码，在 `work.go` 填入业务，在 `main_test.go` 增加测试。重放保留已有文件。更换模式或升级时先在临时目录生成，再人工合并。迁移旧项目请对照[迁移指南](../docs/goutils/migration.md)。

## 升级、回退与本地试用

- 模块 v0.4.0 首次附带此提供方。go.mod 变化后复核实际选定版本、来源和资产摘要，再更新规范锁。将声明、锁、Go 依赖和生成文件一同评审。回退时一起恢复，保留手写业务逻辑。
- v0.3.0 的运行时也兼容此模板，但该标签没有规范目录。需要保留旧运行时时，把样例的 `source` 设置为团队可读的 Git 仓库地址，将 `version` 固定为 `v0.4.0`，单独锁定模板修订。
- 调试本地模板时，保留消费方声明，将 `INVAR_WORK` 指向下述临时工作区文件。用 `invar deps list` 确认实际来源。要同时使用工作区 Go 代码，另在临时模块设置 Go 的本地替换。切回正式版本时取消两种替换，再执行锁定检查。

```yaml
apiVersion: invar.dev/v1alpha1
kind: Workspace
spec:
  replace:
    gobase: /absolute/path/to/gobase/invar
```

`invar pack test gobase/cmd-app` 仅检查外部资产。提供方用 [check_invar.py](../scripts/check_invar.py) 在临时模块执行生成、编译、测试、启动失败、探针就绪、信号退出及端口重绑。每个项目还需验证自己的资源、回滚和部署配置。
