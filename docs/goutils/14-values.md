# 14 · 指针、集合、字符串与反射

> 初次调研以 v0.2.0 为基线。后续范围见[实现设计](implementation.md)，当前代码与验收见[评审入口](README.md)。

**建议不建立聚合 util 包。** 唯一值得先在产品内合并的操作是“去空并按首次出现次序去重”，但要先统一空集合在 JSON 中的含义。普通指针与反射不需要为 GoUtils 的目录结构保留兼容包。

## 值的含义比函数名重要

| 旧能力 | 使用约束与取舍 |
| --- | --- |
| `pkg/ptr/ptr.go:14–66` | To、From、FromOr、IsNil 等一般可用指针语法和 Go 1.26 的 `new(value)`。PATCH 中缺省、显式零值和清空是不同状态。不能用 From 的零值替代字段是否存在的判断。AllPtrFieldsNil 对非结构体没有统一错误出口，不作为公共验证器 |
| `pkg/ptr/ptr.go:76–132` | Clone 是浅拷贝，CloneBy 与 Map 依赖调用方提供复制或转换函数。Equal 要求可比较值。配置快照尤其要复制切片、映射和指针指向的可变对象 |
| `pkg/util/strings/strings.go:19–65` | Diff 保留 base 中未排除元素的顺序与重复项。Include 按第二个切片顺序取交集，保留其中重复。Unique 才按首次出现去重。替换时逐个比较输出次序和重复元素 |
| `pkg/util/strings/strings.go:68–182`、`base64.go` | 查找、增删、忽略大小写比较优先用 [slices](https://pkg.go.dev/slices) 与 strings。Reverse 的粒度是 rune。命名转换、频度并列规则及 Base64 的标准或 URL 编码必须跟随对应协议，不能默认互通 |
| `pkg/util/reflect/reflect.go:35–102,116–238` | GORM 列名规则归[数据适配层](05-store.md)。通用反射更新不应接收未审核的字段列表。CopyObj 不可赋值时跳过该字段仍可能声称变更。CopyObjViaYaml 涉及编码标签和类型变化，不能作为任意对象的复制协议 |

## 两个看似相同的函数

Nora `internal/channel/driver/agent/handoff.go:801` 和 `internal/team/task/loop_transition.go:562` 都做 TrimSpace、去空、首次出现去重。但非空输入全部被过滤掉时，一方可返回空切片，另一方明确返回 nil。`pkg/runnerconfig/decode.go:289` 还要求排序，不能共用同一条路径。

若前两处都愿意统一结果，候选是产品内部 `UniqueTrimmed(values []string) []string`，保持输入不变、区分大小写、首次出现优先，空结果约定为 nil。在 HTTP DTO 层单独把需要输出 `[]` 的字段转换为空切片。协议未确认前维持原状。若另一个独立产品也要求这一语义，再复核公共价值。接口不应提供可堆叠的十余个布尔开关。

## 验证与回退

已运行旧 ptr、strings、reflect 的包级竞态测试。额外实测覆盖零值、nil、浅拷贝与独立切片、交集顺序、稳定去重以及不可赋值字段。发现目标整数仍为 7 时，旧 CopyObj 可能返回 `true, nil`。后续若引入字段更新，先验证全部字段，再写入新对象。无变更返回 false，拒绝字段返回错误，失败不修改原对象。

产品试点先保存旧序列化样例，比较 nil、空值、Unicode、重复和大小写，检查调用方是否依赖排序。出现不同则保留原函数。此处不涉及持久化格式升级。

<details>
<summary>展开独立实验与复跑方法</summary>

将代码块另存至仓库外的临时目录，命名为 `values_test.go`。在 GoUtils 根目录执行，文件路径替换为实际路径。Go 1.27.5，Linux amd64。测试断言包含旧行为，旧实现改变后应审查预期。

```bash
go test -mod=readonly -race -count=1 -timeout=10s /tmp/values_test.go
```

```go
package spike

import (
	"github.com/LiangNing7/goutils/pkg/ptr"
	r "github.com/LiangNing7/goutils/pkg/util/reflect"
	s "github.com/LiangNing7/goutils/pkg/util/strings"
	"slices"
	"testing"
)

func TestValues(t *testing.T) {
	if ptr.FromOr(new(0), 7) != 0 || ptr.FromOr[int](nil, 7) != 7 {
		t.Fatal("zero vs absent")
	}
	src := []int{1}
	a := ptr.Clone(&src)
	b := ptr.CloneBy(&src, slices.Clone[[]int])
	src[0] = 2
	if (*a)[0] != 2 || (*b)[0] != 1 {
		t.Fatal("unexpected slice copy")
	}
	if !slices.Equal(s.Include([]string{"a", "b"}, []string{"b", "b", "a"}), []string{"b", "b", "a"}) {
		t.Fatal("order")
	}
	if !slices.Equal(s.Unique([]string{"b", "a", "b"}), []string{"b", "a"}) {
		t.Fatal("unique")
	}
	dst := struct{ N int }{7}
	changed, err := r.CopyObj(struct{ N string }{"x"}, &dst, []string{"N"})
	if err != nil || !changed || dst.N != 7 {
		t.Fatal(changed, err, dst)
	}
	t.Log("CopyObj reported changed although incompatible field was skipped")
}
```

</details>
