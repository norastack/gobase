# 12 · 可取消的重试与轮询

> 初次调研以 v0.2.0 为基线。后续范围见[实现设计](implementation.md)，当前代码与验收见[评审入口](README.md)。

**建议试做 `gobase/retry`。** 先共享“什么时候结束等待”，每次请求能否再次发送由调用者决定。核心只依赖标准库，不能导入 Kubernetes、HTTP、数据库驱动、日志库或产品错误枚举。

## 两处真实重复与一个排除项

- Nora `internal/channel/adapter/feishu/adapter.go:466–500` 的消息编辑使用 200、500、1000 毫秒三次等待，错误类别由渠道判断。保持最多四次实际调用，优先从 SDK 取得错误分类，字符串匹配仅在原适配层维护。
- Nora `internal/cli/client/client.go:238–249,292–326,407–416` 在循环外生成请求 ID，按幂等性、状态码和认证刷新区分重试。保留单独的刷新预算和响应体释放顺序，不让通用库理解登录。
- Nora `internal/context/memory/outbox.go:26` 和 `internal/team/wait_event.go:924` 的下一次执行时间属于持久化状态。只复用纯延迟计算时也要保留重启后的时间语义。不得用进程内睡眠替换持久化排程。

旧 `pkg/util/retry/retry.go` 对外暴露 Kubernetes wait.ConditionFunc。Retry 的 false/nil 表示继续，非 nil 立即结束。Poll 和 PollImmediate 用 Background 创建超时，第一次立即调用可能发生在超时计时开始之前。迁移时要特别检查旧函数对 false 和错误的区分。

## 候选接口与行为

```text
type Policy struct {
    MaxAttempts int
    Next func(attempt int, err error) (delay time.Duration, retry bool)
}
func Do(ctx context.Context, policy Policy, fn func(context.Context) error) error
func Poll(ctx context.Context, interval time.Duration, immediate bool,
    ready func(context.Context) (bool, error)) error
```

| 情形 | 必须观察到的结果 |
| --- | --- |
| 次数小于 1、无回调或缺少必须的决策函数 | 先返回配置错误，业务调用次数为零。MaxAttempts 含首次调用，序号从 1 开始 |
| 首次已取消、等待期间取消 | 不执行下一次调用，返回 ctx.Err()。回调自己负责遵守截止时间 |
| 成功、永久错误、次数耗尽 | 立即返回 nil 或最后一次业务错误，保留 errors.Is/As。最后一次失败后不再计算等待 |
| 决策函数返回负延迟 | 作为错误配置终止并保留原始错误。允许零等待但仍检查取消和次数上限 |
| Poll 首次执行 | immediate 为真时只立即检查一次。否则至少等待一次 interval。interval 必须为正，调用者持有总期限 |
| 下游已自行重试 | 指定唯一预算所有者。网关超时、驱动重连和应用重试不能层层放大 |

依赖 [context 取消语义](https://pkg.go.dev/context) 传递上游预算。退避上限、抖动及 Retry-After 放在可测试的策略函数。外部动作必须能说明重放依据。默认不记录每次错误，调用方汇总 attempt、耗时和最终分类。

## 证据、验收与回退

旧包 5 项测试通过。下方最小模型验证 1 次成功、1 次永久失败、3 次耗尽、预取消和等待取消。它没有实现生产策略或完整的 Poll。

先用业务假客户端记录请求序号、请求 ID、重试决策和取消点，离线对比新旧执行轨迹，禁止向外部系统双发。两个入口的成功、取消、不可重试写入、刷新次数、请求体可重放、流式响应已经写出后禁止重试都一致，再考虑提取。任一条件失败则回到消费者原有循环。

<details>
<summary>展开独立实验与复跑方法</summary>

将代码块另存至仓库外的临时目录，命名为 `retry_test.go`。在 GoUtils 根目录执行，文件路径替换为实际路径。Go 1.27.5，Linux amd64。测试断言包含旧行为，旧实现改变后应审查预期。

```bash
go test -mod=readonly -race -count=1 -timeout=10s /tmp/retry_test.go
```

```go
package spike

import (
	"context"
	"errors"
	"testing"
	"time"
)

// Minimal behavioral model. The caller owns delay selection and idempotency.
func do(ctx context.Context, limit int, delay func(error) (time.Duration, bool), fn func(context.Context) error) error {
	if limit < 1 || delay == nil || fn == nil {
		return errors.New("invalid policy")
	}
	for n := 1; ; n++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := fn(ctx)
		if err == nil || n == limit {
			return err
		}
		d, ok := delay(err)
		if d < 0 {
			return errors.Join(err, errors.New("negative delay"))
		}
		if !ok {
			return err
		}
		timer := time.NewTimer(d)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}
func TestBudget(t *testing.T) {
	temp, permanent := errors.New("busy"), errors.New("denied")
	for _, tc := range []struct {
		result, errorWant error
		calls             int
	}{{nil, nil, 1}, {temp, temp, 3}, {permanent, permanent, 1}} {
		n := 0
		err := do(t.Context(), 3, func(e error) (time.Duration, bool) { return 0, e == temp }, func(context.Context) error { n++; return tc.result })
		if !errors.Is(err, tc.errorWant) || n != tc.calls {
			t.Fatal(err, n)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	n := 0
	err := do(ctx, 3, func(error) (time.Duration, bool) { cancel(); return time.Hour, true }, func(context.Context) error { n++; return temp })
	if !errors.Is(err, context.Canceled) || n != 1 {
		t.Fatal(n, err)
	}
	if do(t.Context(), 1, nil, nil) == nil {
		t.Fatal("missing callbacks")
	}
	err = do(t.Context(), 2, func(error) (time.Duration, bool) { return -1, true }, func(context.Context) error { return temp })
	if err == temp || !errors.Is(err, temp) {
		t.Fatal("negative delay", err)
	}
	if do(ctx, 2, func(error) (time.Duration, bool) { return 0, false }, func(context.Context) error {
		t.Fatal("already canceled callback")
		return nil
	}) != context.Canceled {
		t.Fatal("already canceled")
	}
}
```

</details>
