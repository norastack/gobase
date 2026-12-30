# 06 · 分布式锁与租约失效

> 初次调研以 v0.2.0 为基线。后续范围见[实现设计](implementation.md)，当前代码与验收见[评审入口](README.md)。

**建议暂不发布通用 distlock 包。** 先把“旧持有者在新持有者接管后不能继续写”做成产品级断言。若两个独立的非 Kubernetes 使用方能用同一后端和同一失效规则，再提取单后端的 `lease` 适配。不能仅凭旧库支持多种客户端就将其合并到同一公共包。

## 需求与现有实现

Nora `internal/team/locks.go:606–636,1106–1168,1714–1745` 已按资源名排序、续租并使用 Kubernetes Lease 校验持有者和执行令牌，`LockGrant` 还涉及工作流、循环和多锁。资源的命名、任务公平性和重启后的执行授权继续归 Nora。这里未发现 Nora 直接导入 GoUtils distlock。任务调度和重复投递应先检查持久状态及操作 ID，锁不承担历史去重。

GoUtils `pkg/distlock/distlock.go:59–96,113–144,164–188,224–225` 提供 Lock、Unlock、Renew 和可选 Close，默认 TTL 10 秒，最短 1 秒。UUID 区分每次获取的身份，不能证明哪次更新较新。`state.go:24–95,120–170` 串行化公开操作，后台续租脱离获取上下文，释放时取消并等待续租退出。现有接口没有供业务订阅的丢锁信号。归档 `6fceabd` 上 `go list -deps` 排除标准库并含自身，共 262 个非标准库包。

### 各后端单独判断

以下路径均相对 GoUtils `pkg/distlock/`。表中标出的是源码行为与待验证风险，未调用真实远端服务。

| 后端 | 已有能力和边界 | 处理建议 |
| --- | --- | --- |
| `gorm.go:82–92,109–165,209–229` | 自动迁表，以主机时间判过期，按令牌更新。续租条件没有排除已到期的旧记录 | 只在同库有事务内写保护时试点。迁表独立，采用后端权威时间并要求旧租约仍有效 |
| `redis.go:36–55,92–150,169–186` | SET NX 获取，比较令牌再续期或删除。冲突包含持有值，后台续租错误只记录 | 令牌不进入错误或日志。对照 [Redis 锁模式与故障转移限制](https://redis.io/docs/latest/develop/clients/patterns/distributed-locks/) 明确拓扑与失效策略，不能仅凭单节点测试承诺跨故障互斥 |
| `etcd.go:100–152,159–237` | 每次获取创建会话和租约。Renew 检查 session.Done。Close 还关闭自持客户端 | 同一 etcd 的写操作优先在事务里检查 [Mutex.IsOwner](https://pkg.go.dev/go.etcd.io/etcd/client/v3/concurrency#Mutex.IsOwner)。写入其他系统仍需接收方校验 |
| `mongo.go:125–177,221–253` | 条件获取，续租匹配名称和令牌，未检查过期时间。自建客户端需释放 | 适用性需带条件更新和过期边界的真实验证，先不移植 |
| `consul.go:68–95,130–178,237–263` | 10 至 86400 秒的会话 TTL，按会话获取、续约和销毁。部分请求没有绑定调用方的截止时间 | 行为与 1 秒最小值不一致。明确会话丢失、超时和释放不确认时的状态，不共用默认参数 |
| `zookeeper.go:106–135,163–225` | 临时节点、读取令牌和按版本删除。依赖会话语义 | 需覆盖断连、重建同路径和会话重建，不能把节点版本直接视为跨重建的单调代次 |
| `memcached.go:35–45,133–163,185–217` | 续期使用 CAS，释放分为读取和删除两步 | 两步间可能改变归属。没有原子条件释放的证据前，不作为互斥后端 |
| `noop.go:37–103` | 仅当前实例维护状态，两实例之间没有互斥 | 仅测试使用，不得作为连接失败时的降级模式 |

## 候选设计及失败语义

- **一次获取对应一个对象。** 候选 `Acquire(ctx, key, ttl) (Lease, error)`。Lease 只暴露 `Done() <-chan struct{}`、`Err() error` 和 `Release(ctx) error`。自动续期由实例持有，获取 context 只约束获取过程。业务结束即使已取消，也要用新的短期限上下文释放。
- **区分冲突与未知。** 被占用、参数非法、后端故障、当前租约已失效应能分别判定。仅冲突在调用方预算内退避。获取超时且后端状态不明时不执行受保护操作。禁止自动再取一把锁后继续旧工作。
- **失效不可逆。** 续租仅在当前身份一致且未过期时成功。确认归属变化或无法在安全期限内确认续租，立即关闭 Done，停止接收工作。Release 串行停止续租，执行条件释放。重复调用返回相同结果。共享客户端由上层关闭，锁对象不关闭借用资源。
- **资源写入有最后一道检查。** 基础 Lease 只能协调任务。需要拒绝旧写入的路径另用后端条件事务，在获取时签发并绑定持久代次，或在授权事务中原子验证本次租约仍有效。禁止恢复的旧持有者自行递增代次。验收要覆盖 A 获取后暂停、B 接管完成、A 才申请写入授权且被拒的时序。写操作携带代次并由目标资源原子核对。代次与业务写入不在同一事务时，需要在目标端建立有效写权限后再调度。简单的“先读锁、再写资源”有时间窗口。无法拒绝旧写入的远端操作必须单独评审幂等键与核对机制。无相应保证的后端不提供伪造的 Fence 值。

## 验证与迁移

**已验证。** 在 GoUtils v1.3.0 代码上运行 `go test -mod=readonly -race -count=1 -run '^(TestExpiredHolderCannotReleaseSuccessor|TestConcurrentLockHasExactlyOneWinner)$' ./pkg/distlock`。GORM 用内存 SQLite，Redis、Mongo、Consul、ZooKeeper 和 Memcached 使用替身，两项共 12 个子用例通过，noop 两项跳过，etcd 不在该测试表内。

**补充反例。** 让仍存有旧令牌的 SQLite 记录提前到期，不引入新持有者。旧 Renew 成功并将截止时间推进到未来。第二次模拟更晚时刻，附加“尚未到期”条件后更新行数为 0。该反例只验证过期条件，不能证明分布式时钟、网络分区或多主切换下的安全性。

**四个示例的取舍。** `examples/mysql/main.go:28–79` 和 `examples/postgresql/main.go:28–79` 合并为 GORM 合约用例的两种方言，调用者另行关池。`examples/redis/main.go:28–81` 由外层持有客户端，验证释放后再关客户端。`examples/noop/main.go:16–46` 作为无互斥负对照。所有示例都应改为有期限、可取消且只重试竞争的流程。当前未运行其连接外部服务的入口。

**下一次验收。** 需要真实后端下的 16 个并发申请者单胜、续约超时、持有者暂停后恢复、B 接管后 A 的续约/释放/资源写入全被拒绝、取消时无残留协程。先在测试命名空间运行。切换前排空所有旧持有者并核对租约消失，不能新旧后端各自选一个持有者。回退时同样排空，保留已生效的持久化代次。评审先确定由谁签发代次、写入目标如何拒绝过期请求，再决定是否开发。

<details>
<summary>展开独立实验与复跑方式</summary>

在 GoUtils v1.3.0 根目录，使用 Go 1.27.5，把下面的完整片段另存到仓库外的临时目录。令 `PROBE` 指向该文件的绝对路径，文件名为 `lock_test.go`。依赖已缓存的环境可执行 `GOWORK=off GOPROXY=off go test -mod=readonly -race -count=1 -v "$PROBE"`。实验仅用于复核设计依据，不是可安装组件。

```go
package probe

import (
	"github.com/LiangNing7/goutils/pkg/distlock"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"testing"
	"time"
)

func TestLease(t *testing.T) {
	db, e := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if e != nil {
		t.Fatal(e)
	}
	raw, e := db.DB()
	if e != nil {
		t.Fatal(e)
	}
	defer raw.Close()
	raw.SetMaxOpenConns(1)
	l, e := distlock.NewGORMLocker(db, distlock.WithLockName("job"), distlock.WithLockTimeout(time.Minute))
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	if e = l.Lock(t.Context()); e != nil {
		t.Fatal(e)
	}
	r := db.Model(&distlock.Lock{}).Where("name = ?", "job").Update("expired_at", time.Now().Add(-time.Hour))
	if r.Error != nil || r.RowsAffected != 1 {
		t.Fatal(r.Error)
	}
	if e = l.Renew(t.Context()); e != nil {
		t.Fatal(e)
	}
	var row distlock.Lock
	if e = db.Where("name = ?", "job").Take(&row).Error; e != nil || !row.ExpiredAt.After(time.Now()) {
		t.Fatal(e)
	}
	r = db.Model(&distlock.Lock{}).Where("name = ? AND expired_at > ?", "job", time.Now().Add(2*time.Hour)).Update("expired_at", time.Now().Add(3*time.Hour))
	if r.Error != nil || r.RowsAffected != 0 {
		t.Fatal(r.Error)
	}
	t.Log("old renewal revived expired row; expiry predicate refused update")
}
```

</details>
