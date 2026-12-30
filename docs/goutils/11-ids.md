# 11 · 资源标识、请求标识与短码

> 初次调研以 v0.2.0 为基线。后续范围见[实现设计](implementation.md)，当前代码与验收见[评审入口](README.md)。

**建议保持现有标识格式，按用途分别选择生成器。** 暂缓公共 `id` 和 `rid` 包。先约定哪些 ID 可以重用、谁负责唯一性，以及生成失败时能否执行操作。没有证据表明这些消费者需要共享一套短码算法。

## 三个消费现场

| 对象 | 当前代码 | 迁移约束 |
| --- | --- | --- |
| 任务 Run | Agent `internal/platform/runs/runs.go:74–84` 在提交时使用 rand.Text。外部执行身份另行校验 | 同一任务重试保持 Run 身份。重新分配只改变执行尝试。不能根据新 ID 推断旧动作没有成功 |
| 会话 | Nora `internal/channel/types.go:12–18` 生成带 `s_` 前缀的 ID | 保留前缀、存量索引、URL 和日志查询。原值按不透明字符串回读 |
| 请求 | Nora `internal/cli/client/errors.go:120–126` 与 `client.go:245–249` 在请求循环外分配 UUID，优先 NewV7，失败回退 NewString | 瞬态重试保持原请求标识。跨进程的操作去重仍需产品持久化操作标识及回执，见 [12](12-retry.md) |

## 旧实现的边界

- GoUtils `pkg/id/options.go:113–119` 默认机器编号为 1。`sonyflake.go:34–81` 通过字段保存初始化错误，Id 的签名只返回数字，且没有消费传入的 context。重试分支在再次失败时直接返回，成功时却继续循环。该分支属于静态检查结果。
- `pkg/id/code.go:19–50` 的 NewCode 在部分非法配置下回退为默认值。业务若要求固定格式，要在创建时显式校验。`pkg/rid/rid.go:27–35` 组合前缀与六位显示码，`salt.go:12–49` 依赖宿主信息。不要把显示码用作授权依据，也不要把机器信息或生成参数写入日志。
- **实测**　使用未来起始时间时构造对象携带错误，旧 Id 返回 0。用两字符、一位长度的合法测试配置，两个不同输入产生相同显示码。实验只说明这种可配置格式不能无条件承诺唯一。另用[标准 UUID 库](https://pkg.go.dev/github.com/google/uuid#NewRandom)核对 NewRandom 的 v4 格式，未验证 Nora 的默认 v7 路径，并用预置冲突演示第二次生成。未测多机分配或数据库并发冲突。

## 如果出现第二个相同格式的消费者

候选契约为消费方的小接口 `New(ctx context.Context) (string, error)`，构造时确定命名空间与具体格式，核心不读取节点配置。先尝试直接注入现有生成函数。公共实现需满足下列行为。

1. 写操作前分配一次标识。取消或生成失败向上返回可判断的错误，不能返回 0 继续写入。需要有序数字时单独评审节点编号租约、时钟回退和容量上限。
2. 存储层按业务定义的租户及资源范围建立唯一约束。只对新对象的标识冲突做有限重试。若命中同一操作 ID，先查已有结果。未确认结果时保持原操作 ID，禁止换号重放外部动作。
3. 显示码是独立索引，允许与主键分开演进。先部署可同时识别旧码和新码的读取器，再切换新写入。回退只恢复生成策略，保留两类读路径和已发出的标识。

**评审门槛**　提供两个实际消费者的格式、长度、排序及存储唯一约束，验证空值、重复请求、冲突耗尽、并发创建、历史 ID 回读与恢复后不重复提交。现阶段只采纳测试和标识生命周期约定。

<details>
<summary>展开独立实验与复跑方法</summary>

将代码块另存至仓库外的临时目录，命名为 `ids_test.go`。在 GoUtils 根目录执行，文件路径替换为实际路径。Go 1.27.5，Linux amd64。测试断言包含旧行为，旧实现改变后应审查预期。

```bash
go test -mod=readonly -race -count=1 -timeout=10s /tmp/ids_test.go
```

```go
package spike

import (
	"context"
	old "github.com/LiangNing7/goutils/pkg/id"
	"github.com/google/uuid"
	"testing"
	"time"
)

func TestIDs(t *testing.T) {
	g := old.NewSonyflake(old.WithSonyflakeStartTime(time.Now().Add(time.Hour)))
	if g.Error == nil || g.Id(context.Background()) != 0 {
		t.Fatal("unexpected initialization behavior")
	}
	a, e := old.NewCodeE(1, old.WithCodeL(1), old.WithCodeChars([]rune("AB")))
	if e != nil {
		t.Fatal(e)
	}
	b, e := old.NewCodeE(3, old.WithCodeL(1), old.WithCodeChars([]rune("AB")))
	if e != nil || a != b {
		t.Fatal(a, b, e)
	}
	// A uniqueness conflict is a persistence decision, distinct from generation.
	draws := []string{"taken", "free"}
	allocated := map[string]bool{"taken": true}
	for i, s := range draws {
		if !allocated[s] {
			allocated[s] = true
			if i != 1 {
				t.Fatal(i)
			}
			break
		}
	}
	if !allocated["free"] {
		t.Fatal("unresolved collision")
	}
	u, err := uuid.NewRandom()
	if err != nil || u.Version() != 4 || u.String() == "" {
		t.Fatal("unexpected UUID")
	}
	t.Log("future epoch rejected, old Id returns zero; two supplied inputs share a short display code; UUID format OK")
}
```

</details>
