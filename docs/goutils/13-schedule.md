# 13 · 定时任务、取消和调度归属

> 初次调研以 v0.2.0 为基线。后续范围见[实现设计](implementation.md)，当前代码与验收见[评审入口](README.md)。

**建议只保留进程内任务的最小设计，暂缓公共调度器。** GoUtils 的 watch 是周期作业调度，gobase 的 [app.Reload](../../app/reload.md) 监听配置变更。两者生命周期可以共用，触发语义不同。产品级调度仍由 Nora 的状态机负责。

## 为什么不能整包迁移

| 旧路径 | 现状与风险 | 处理建议 |
| --- | --- | --- |
| `pkg/watch/watch.go:88–140`、`options.go:24–36` | cron 开启秒字段、重叠顺延和 panic 恢复。默认启用健康端口 8881，锁名与并发数内置 | 按业务选择重叠策略。监听端口、日志和锁都由调用者显式配置 |
| `pkg/watch/manager/manager.go:76–112` | UpdateJob 持有互斥锁后调用再次取同一把锁的 RemoveJob。GetJobs 返回内部 map | 不搬运现成实现。只读清单必须独立复制。替换先验证新规则，失败保留旧任务 |
| `pkg/watch/registry/registry.go`、`initializer/` | 进程级注册表，重名 panic，ListWatchers 直接返回 map。初始化器把管理器及并发上限注入可选接口 | 使用每实例不可变定义。传入数字不等于执行时已限制并发，需用可测的限流器 |
| `pkg/watch/watch.go:143–245` | newLocker 构造失败记日志后返回，Lock 失败会定期重试直到成功或停止，停止时可能把已经结束的调度 context 用于 Unlock。超时后任务仍可能运行 | 启动失败返回错误，停止时用独立清理预算。租约失效后的陈旧写入防护见[06](06-distlock.md) |
| `pkg/watch/logger.go`、`logger/empty`、`logger/onex` | 既有空实现和旧日志转发 | 在需要 cron 的消费者内接入现有 [log](../../log/README.md)，使用稳定 job 名和分类码，避免再次定义组织 Logger |

## 分清三个场景

- 本地过期数据清理。Nora `internal/usercenter/server/revoked_token_purge.go` 只有一条循环，保留已有周期、抖动和取消。单一循环优先 timer 加 context。
- 一个进程内有多条周期任务时，先试 [robfig/cron 的重叠控制](https://pkg.go.dev/github.com/robfig/cron/v3#SkipIfStillRunning)。消费方定义 `Job{Name, Spec, Run}` 和 `Run(context.Context) error`，适配 [app.Lifecycle](../../app/lifecycle.go) 的 Start、Stop 和可选 Drain。校验重名、时区、表达式字段数、并发上限。启动时全部成功才接受触发。
- 跨进程任务必须有持久化执行权。Nora `internal/team/schedule_reconciler.go:695–748` 已做槽位去重、错过期限、重新授权、预算和并发控制。不能改成仅靠一个定时器或分布式锁。即使交给 [Kubernetes CronJob](https://kubernetes.io/docs/concepts/workloads/controllers/cron-jobs/#job-creation)，也要按业务动作去重。

## 退出与验收

Drain 先禁止新触发。Stop 通知任务取消，等待到统一期限，逐个报告未完成任务。任何有副作用的旧执行者在换主后都要被最终写入方拒绝。任务不响应取消时返回有界错误，不能声称已经终止。一个任务的失败不导致其他任务静默停止。

**已测**　旧 watch 自带测试在竞态检测下通过，但未覆盖已存在任务的更新。隔离进程确认，修改 GetJobs 的结果能改变内部查询。UpdateJob 在 300ms 后仍阻塞，堆栈同时包含 UpdateJob 和 RemoveJob。另测候选 cron.SkipIfStillRunning，重叠触发只执行一次。旧 watch.go:99–102 采用 DelayIfStillRunning，会顺延执行。没有测试多副本锁或真实集群。

**后续门槛**　两条独立服务出现共同调度管理需求后再抽取。用假时钟验证重启、时区边界、重叠和更新失败。启动试点时关闭同任务旧触发器，先排空再切换。回退时保持同一槽位标识和去重记录，不能两套定时器同时执行。

<details>
<summary>展开独立实验与复跑方法</summary>

将代码块另存至仓库外的临时目录，命名为 `schedule_test.go`。在 GoUtils 根目录执行，文件路径替换为实际路径。Go 1.27.5，Linux amd64。测试断言包含旧行为，旧实现改变后应审查预期。

```bash
go test -mod=readonly -race -count=1 -timeout=10s /tmp/schedule_test.go
```

```go
package spike

import (
	"github.com/LiangNing7/goutils/pkg/watch/manager"
	"github.com/robfig/cron/v3"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestLegacyManager(t *testing.T) {
	m := manager.NewJobManager()
	job := cron.FuncJob(func() {})
	if _, err := m.AddJob("a", "@every 1m", job); err != nil {
		t.Fatal(err)
	}
	m.GetJobs()["ghost"] = 99
	if !m.JobExists("ghost") {
		t.Fatal("expected shared map in reviewed revision")
	}
	done := make(chan error, 1)
	go func() { done <- m.UpdateJob("a", "@every 2m", job) }()
	select {
	case err := <-done:
		t.Fatal("update returned", err)
	case <-time.After(300 * time.Millisecond):
	}
	buf := make([]byte, 1<<20)
	stack := string(buf[:runtime.Stack(buf, true)])
	if !strings.Contains(stack, "(*JobManager).UpdateJob") || !strings.Contains(stack, "(*JobManager).RemoveJob") {
		t.Fatal("missing nested lock frames")
	}
	t.Log("observed shared map and blocked UpdateJob -> RemoveJob; process exits after test")
}

func TestSingleFlight(t *testing.T) {
	var runs int
	var wg sync.WaitGroup
	started, release := make(chan struct{}), make(chan struct{})
	job := cron.SkipIfStillRunning(cron.DiscardLogger)(cron.FuncJob(func() { runs++; close(started); <-release }))
	wg.Go(job.Run)
	<-started
	job.Run()
	close(release)
	wg.Wait()
	if runs != 1 {
		t.Fatal(runs)
	}
}
```

</details>
