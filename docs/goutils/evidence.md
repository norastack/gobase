# 初次调研的盘点口径与独立验证

[返回评审入口](README.md) · [逐包清单](inventory.md)

所有验收结果均可使用 GoUtils 和 gobase 两个模块复现。产品仓库只用于下文的静态需求分析，不作为测试环境、依赖来源或测试数据。临时实验使用合成输入，不把待开发的 API 计入已交付能力。

## 基线

| 对象 | 固定修订 | 作用 |
| --- | --- | --- |
| GoUtils | `6fceabd3998fd537e3702032c1ba2904aa643f7b` | 旧行为、模块依赖与默认构建。与 v1.3.0 的 pkg 和 addlicense 比较，差异仅在 pkg/app/compatibility_test.go |
| gobase | `33e162cabdac3b210caffbd5560e759371e40164`，v0.2.0 | 现有 API 与回归。本测试分支从该提交派生，以下结果只描述初次调研 |
| 本次运行 | Linux amd64、Go 1.27.5、启用 CGO、GOWORK=off | 使用独立模块的已解析依赖。分别运行，不通过工作区替换版本 |

### 静态需求样本

按各仓库指定提交的 Git 快照遍历 .go 文件，跳过 vendor、testdata 目录和 _test.go，包含生成文件、子模块和带构建条件的源码。用 go/parser 的 ImportsOnly 读取导入声明，解引号后按 `github.com/LiangNing7/goutils/pkg/` 前缀匹配。文件数按仓库内路径去重。这个口径不能说明实际运行频率、间接使用或生产部署情况。

| 快照 | 扫描文件 | 直接导入旧包的文件 |
| --- | ---: | ---: |
| Nora a283c2e | 1,670 | 84 |
| Agent 0f56d09 | 4 | 0 |
| controlplane 6825c5c | 9 | 0 |
| Invar 817b527 | 77 | 0 |
| gobase 33e162c | 29 | 0 |

共 103 条导入记录分布在 84 个文件。errorsx 66、app 14、log 12、options 5、version 4、authz 1、token 1。高频导入帮助判断迁移影响。跨实现的重复行为则通过源码单独判断，例如 [atomicfile](15-atomicfile.md) 没有对应的直接导入。

## 可复跑的结果

| 检查 | 结果 | 限制 |
| --- | --- | --- |
| GoUtils 根模块 | 55 个包路径，151 个非测试文件、62 个测试文件。32 个包测试通过，23 个没有测试文件。337 个顶层测试通过 | 1 个说明尚未验证真实 etcd 的顶层测试跳过，另有 5 个 noop 子测试跳过。四个锁示例只编译 |
| GoUtils examples/echo | 独立模块的 3 个包编译通过 | 没有 Go 测试文件。未运行外部服务 |
| gobase | 14 个包的竞态测试均通过 | 现有功能回归，未增加产品代码 |
| 01 至 17 文档 | 20 段独立 Go 实验全部通过，共 27 个不同的顶层测试函数 | 部分用例专门复现旧行为，例如失效续租与调度阻塞。用例通过意味着观察到预期行为 |
| 额外工具 | [17 的构建标签和文件头检查](17-tooling.md) | 仅临时文件和 Go 构建标签 |

### 两个仓库分别执行

在 GoUtils 的归档副本中运行。依赖已缓存时可另设 `GOPROXY=off`。默认构建不含 bazel 专用文件。非标准库依赖计数包含目标包自身，不能跨包累加。

```bash
export GOWORK=off
go list -mod=readonly -f '{{.ImportPath}} {{.Name}} {{len .GoFiles}} {{len .TestGoFiles}} {{len .XTestGoFiles}}' ./pkg/... ./addlicense
go test -mod=readonly -p 3 -race -v -count=1 -timeout=90s ./pkg/... ./addlicense
go -C examples/echo test -mod=readonly -race -count=1 ./...
go list -mod=readonly -deps -f '{{if not .Standard}}{{.ImportPath}}{{end}}' ./pkg/options | wc -l
```

以下命令在包含文档的初次调研提交 `e7bc214` 根目录运行，保持与 v0.2.0 相同的 Go 代码和依赖。复跑文档需要 Python 3 和上述 GoUtils 副本。将 `GOUTILS_ROOT` 设为其根目录绝对路径。

```bash
export GOWORK=off
go test -mod=readonly -race -count=1 -cover ./...
export GOUTILS_ROOT=/path/to/goutils
```

<details>
<summary>展开批量复跑命令，实验文件在临时目录中自动清理</summary>

每个代码块单独生成测试文件并启动独立进程。01 至 03 每段运行三轮，08 至 10 每段两轮，其余一轮。13 会保留一个被阻塞的 goroutine 直到测试进程结束，不要把它嵌入常驻进程。02 的负例会在回环接口产生预期的握手失败日志。

```bash
python3 - <<'PY'
import os, re, subprocess, tempfile
from pathlib import Path

docs = Path("docs/goutils")
roots = {"G": Path.cwd(), "O": Path(os.environ["GOUTILS_ROOT"]).resolve()}
# 01 的三段分别运行于 GoUtils、GoUtils、gobase。02 有两段。
mapping = {1: "OOG", 2: "GG"}
count = 0
with tempfile.TemporaryDirectory() as tmp:
    for doc in sorted(docs.glob("[0-9][0-9]-*.md")):
        i = int(doc.name[:2])
        blocks = re.findall(r"^```go\n(.*?)^```$", doc.read_text(), re.M | re.S)
        repos = mapping.get(i, "" if i == 18 else "O")
        assert len(blocks) == len(repos), doc
        for j, (code, repo) in enumerate(zip(blocks, repos), 1):
            probe = Path(tmp, f"trial_{i}_{j}_test.go")
            probe.write_text(code)
            print(doc.name, j, roots[repo].name, flush=True)
            subprocess.run(["go", "test", "-mod=readonly", "-race", "-count=" + str(3 if i <= 3 else 2 if 8 <= i <= 10 else 1),
                            "-timeout=45s", "-v", str(probe)], cwd=roots[repo],
                           env=dict(os.environ, GOWORK="off"),
                           check=True)
            count += 1
print("passed", count)
PY
```

</details>

### 后续验收边界

本次没有做真实数据库、注册中心、消息系统、多副本集群或生产流量的端到端验收。设计中的隔离后端、跨进程重启、升级与回退用例属于后续实现门槛。各篇给出的产品路径用于解释约束，执行实验无需访问那些路径。
