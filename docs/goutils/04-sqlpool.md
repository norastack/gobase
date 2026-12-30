# 04 · SQL 连接池的启动与回收

> 初次调研以 v0.2.0 为基线。后续范围见[实现设计](implementation.md)，当前代码与验收见[评审入口](README.md)。

**建议先做 `gobase/sqlpool` 的消费方试点。** 三个 Nora 服务都需要打开 PostgreSQL、初始化 GORM、在退出时关池。先把参数校验、带期限的连接探测和失败清理验证清楚。业务自行选择驱动、凭据、事务和迁移策略。本文是候选设计，未向 Go 模块新增包。

## 重复工作在哪里

| 对照点 | 源码事实 | 迁移含义 |
| --- | --- | --- |
| Nora `cmd/na-usercenter/app/server.go:45–53,148`、`cmd/na-channel/app/server.go:70–78,209` | 两个入口分别从 PostgreSQL 选项建库、取底层池、延后关闭、注册 PingContext 就绪检查 | 用两个入口对比启停行为。仍需单独验证不同产品下的复用价值 |
| Nora `cmd/na-context/app/server.go:57–102,286–292,350–370` | 目录库外还有独立 Cell 连接。额外连接用了另一套 GORM 打开与池参数处理 | 第 N 个池失败时逆序释放前 N−1 个。同一池在多个路由中只登记一次关闭 |
| GoUtils `pkg/db/mysql.go:32–101`、`pkg/db/postgresql.go:32–100` | 构造器写回部分默认值，空闲与最大连接数默认均为 100，寿命 10 秒。PostgreSQL 按冒号分割地址并固定连接参数 | 这些值保留在老入口的迁移配置里。连接串、IPv6 和凭据引用交给驱动。避免引入会 panic 的 MustRawDB |
| GoUtils `pkg/options/mysql_options.go:37–76,80–137`、`postgresql_options.go:35–74,80–117` | 空地址在选项层表示禁用，直接调用底层建库却能补默认地址。MySQL 支持 host 与 addr 两名，命令行 log-mode 与结构体 log-level 不同 | 禁用在入口提前分支，不进入建池。迁移需逐个映射名称并拒绝矛盾输入 |
| GoUtils `pkg/db/db.go:9–13`、`logger.go:21–34`、`plugin.go:35–83` | Wire 集合同时注册 MySQL、Redis。TracePlugin 用回调计时，GORM 日志支持参数占位 | 业务自行装配，优先复用 [log/gorm](../../log/gorm/gorm.go) 的 Trace 和 ParamsFilter，避免双份耗时日志。Redis 另见 [07](07-middleware.md) |

`go list -deps` 排除标准库并计入自身，旧 `pkg/db` 有 67 个包，`pkg/options` 有 450 个。测试环境为 Linux amd64、Go 1.27.5、归档修订 `6fceabd`。该修订与 v1.3.0 的以上生产文件相同。计数只衡量编译依赖。

## 最小契约

拟定 `Open(ctx context.Context, connector driver.Connector, cfg Config) (*sql.DB, error)`，核心只导入 Go 标准库。

| 配置 | 待评审的取值 |
| --- | --- |
| MaxOpen | 正数。调用方根据后端配额、服务副本及 Cell 数显式设置 |
| MaxIdle | 0 到 MaxOpen，0 明确表示不保留空闲连接。禁止静默缩小超配值 |
| MaxLifetime、MaxIdleTime | 非负时长，0 沿用标准库无时间上限语义 |
| PingTimeout | 正时长，服从父 context 更短的剩余期限 |

1. 在资源移交前拒绝 nil、带类型的 nil、已取消上下文和非法配置。此前连接器仍由调用方负责。连接器应为本次 Open 独享。
2. `sql.OpenDB` 后由池管理连接器，先设置池参数，再用派生上下文进行 [PingContext](https://pkg.go.dev/database/sql#DB.PingContext)。驱动必须能响应连接和探活取消。禁止用无人接收结果的异步 Ping 伪造硬超时。驱动不支持专门的 Ping 时，不能把建连成功解释为有权限执行业务查询。
3. 失败返回空池并调用 DB.Close，保留探测与清理的错误链。成功后只向调用方转移一个池。若连接器还实现 io.Closer，不得在该路径上再手动重复关闭它。参考 Go 1.27.5 `src/database/sql/sql.go:931–963`。
4. 由消费方传入已有池构建 GORM，显式评估 `DisableAutomaticPing`，避免重复无期限探活。GORM v1.31.0 `gorm.go:236–239` 启用自动探测时调用 Ping。GORM 初始化失败由当前启动组件自行关池，不能等未成功启动的组件收到 Stop。
5. 接入 [app 生命周期](../../app/lifecycle.go) 时，先初始化日志，再获取池。接单前注册 [health](../../health/README.md) 的 Ready 探测，沿用应用启动与排空策略。停止接单并等待请求释放事务后再关闭池。DB.Close 本身无 context 参数，停机总时限依赖调用方先排空。仅导出池利用率、等待时长等聚合值，避免记录连接串和原始错误。

## 试验与准入

**已验证。** 下面的最小模型只覆盖数量校验、带限 Ping、资源转移与回收。伪驱动在 Ping 内等待 context 超时，实测 50ms 限时路径返回 DeadlineExceeded，失败连接关闭一次，随后成功建池返回上限 2，调用方关闭后累计关闭两次。旧库运行以下回归也通过，采用内存 SQLite 或配置检查。

```bash
go test -mod=readonly -race -count=1 -run '^(TestDefaultGormLoggerDoesNotLeakParameters|TestMySQLDefaultsUseParameterizedLogger|TestPostgreSQLDefaultsUseParameterizedLogger|TestTracePluginInitialize)$' ./pkg/db
```

**开发前仍需验证。** 先选 PostgreSQL，使用隔离库验证特殊字符地址参数、启动取消、探测失败加 Close 失败、事务占满池后等待超时、开第二个 Cell 失败、重复关闭及停机端口复用。MySQL 只在消费方明确后开同样的矩阵。最小程序用 `go list -deps` 验证没有捎带其他驱动、GORM、Redis 或 Kubernetes。没有连接真实数据库，也没有证明 Nora 现有服务发生了泄漏。

**迁移与回退。** 新旧工厂用同一份显式池参数分批切换，比较就绪延迟、池等待和关闭次数，避免同一进程同时持有两套生产池。回退到旧工厂时恢复原日志和事务选项。候选不改变表结构。评审重点是是否接受显式 MaxOpen、旧的 0 值应如何转换，以及先从哪两个入口验证。

<details>
<summary>展开独立实验与复跑方式</summary>

在 GoUtils v1.3.0 根目录，使用 Go 1.27.5，把下面的完整片段另存到仓库外的临时目录。令 `PROBE` 指向该文件的绝对路径，文件名为 `sqlpool_test.go`。依赖已缓存的环境可执行 `GOWORK=off GOPROXY=off go test -mod=readonly -race -count=1 -v "$PROBE"`。实验仅用于复核设计依据，不是可安装组件。

```go
package probe

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"testing"
	"time"
)

type fake struct {
	driver.Connector
	closed int
	ping   func(context.Context) error
}
type conn struct {
	driver.Conn
	f *fake
}

func (f *fake) Connect(context.Context) (driver.Conn, error) { return &conn{f: f}, nil }
func (c *conn) Ping(ctx context.Context) error               { return c.f.ping(ctx) }
func (c *conn) Close() error                                 { c.f.closed++; return nil }
func open(ctx context.Context, f driver.Connector, idle, max int, wait time.Duration) (*sql.DB, error) {
	if idle < 0 || max <= 0 || idle > max || wait <= 0 {
		return nil, errors.New("bad limits")
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	db := sql.OpenDB(f)
	db.SetMaxOpenConns(max)
	db.SetMaxIdleConns(idle)
	if err := db.PingContext(ctx); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return db, nil
}
func TestPool(t *testing.T) {
	f := &fake{ping: func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }}
	db, err := open(t.Context(), f, 1, 2, 50*time.Millisecond)
	if db != nil || !errors.Is(err, context.DeadlineExceeded) || f.closed != 1 {
		t.Fatal(db, err, f.closed)
	}
	if _, err = open(t.Context(), f, 3, 2, time.Second); err == nil {
		t.Fatal("invalid accepted")
	}
	f.ping = func(context.Context) error { return nil }
	db, err = open(t.Context(), f, 1, 2, time.Second)
	if err != nil || db.Stats().MaxOpenConnections != 2 || f.closed != 1 {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil || f.closed != 2 {
		t.Fatal(err, f.closed)
	}
}
```

</details>
