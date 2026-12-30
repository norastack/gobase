# 05 · 数据访问与分页

> 初次调研以 v0.2.0 为基线。后续范围见[实现设计](implementation.md)，当前代码与验收见[评审入口](README.md)。

**建议只试点分页边界。** 候选 `gobase/pagination` 可以共用整数转换、上限和溢出检查。继续让产品实现事务、租户隔离、模型注册、查询排序和读写语义。在两个消费方确认有同一种接口需求以前，分页函数也先留在消费方内部。本文未新增可导入的 Go 包。

## 为什么不能直接搬 Store[T]

Nora `internal/usercenter/store/postgres/store.go:50–65,146–161` 将事务传给领域 Store，按 ID 升序查用户。`internal/channel/store/postgres/store.go:56–62,329–331` 也有事务边界，但按 ingest_order 倒序取消息。`internal/context/memory/store/postgres/governance.go:218–245` 需要租户事务、多个过滤条件、总数和双列稳定排序。统一写死主键排序会改变分页结果。

Nora 没有直接导入旧 store。GoUtils `docs/dependencies.md` 记录 KAI 旧样本使用 DBProvider、Where 和 RegisterTenant，不能把该历史样本当成 NoraStack 现有接入。旧库 v1.3.0 与归档 `6fceabd` 的相关实现相同。

| GoUtils 位置 | 保留的经验 | 设计处理 |
| --- | --- | --- |
| `pkg/store/store.go:32–75,79–151` | DBProvider 与类型化 CRUD，更新前检查主键，列表默认按 id desc | 领域负责事务中使用哪个数据库句柄。禁止默认将“更新”解释为“存在则改、否则创建”。更新条件包含租户与期望版本，显式选择可变字段，检查受影响行数 |
| `pkg/store/where/where.go:85–128,222–276,314–319` | 构建查询、处理分页、全局注册租户，奇数键值对写入内部错误 | 不提供进程级租户状态。每次查询显式取得已校验的租户，缺失即失败。业务过滤不能覆盖租户。无效条件必须在执行 SQL 前返回错误，禁止透传任意列名、排序和原始查询 |
| `pkg/store/registry/registry.go:20–53` | 全局或实例化模型列表，依次调用 AutoMigrate | 每个产品显式声明迁移和执行顺序。旧 sync.Once 只保护单例创建，没有串行化列表追加。新方案启动前冻结模型集，应用正常启动不隐式改表 |
| `pkg/store/logger.go:8–11`、`pkg/store/logger/empty/logger.go:10–18`、`pkg/store/logger/onex/logger.go:11–25` | 错误回调、空日志器、全局日志转发 | 已有 [gobase/log/store](../../log/store/store.go)，只用于旧回调签名桥接，入口显式注入。无消费需要时省略回调，不再开两个日志子包。禁止传整行对象、过滤值或 SQL 参数 |
| `pkg/util/pagination/pagination.go:16–24` | 页码小于 1 取 1，负页长置零 | 与 where 负数解除限制、零取 20 的语义不同。迁移入口逐个映射，不保留隐式无限查询 |

## 候选接口及取舍

首轮验证 `Window(page, size, fallback, max int64) (offset, limit int64, err error)`。只用标准库，参数分为调用者输入与服务端限额。要求 `1 ≤ fallback ≤ max`，页码从 1 起算，size 为 0 时使用 fallback，负数、超限、乘法溢出都返回错误。调用者须先检查错误，再将结果转换为驱动所需的 int。目标平台位宽不足时拒绝。不能把无效返回值当作零限制发给 ORM。

**不改变游标协议。** 页码转换不能解决高并发写入下的翻页一致性。游标接口由产品定义排序、租户范围、失效及重放规则。分页偏移非常大时，服务应设置可承受的深度上限。需要全量导出时使用有权限、分批、可取消的单独操作。

**存储层若出现两个独立的重复实现**，先试用小接口 `WithinTx(ctx, func(context.Context, Tx) error) error`，其中 Tx 由产品定义。只允许回调内使用事务，回调失败或被取消时回滚，保留原始错误链与清理错误。回调不得向外发布未提交结果。提交状态不明的操作由业务按操作 ID 核实，不自动重试。提交后才派发任务或使用同事务 outbox。连接池只借用，生命周期见 [04](04-sqlpool.md)。

## 实验与验收

在 GoUtils v1.3.0 对应的生产代码上，使用 GORM v1.30.0 和内存 SQLite，得到以下结果。

1. 空表调用 `Update`，主键为 7，返回成功且出现新记录。主键非零只保证提供了标识。对照组用条件 Updates 更新不存在的 8 号记录，受影响行数为 0。可在 `gorm.io/gorm@v1.30.0/finisher_api.go:75–115` 的 Save 回退逻辑复核。
2. `where.F("id", 7, "dangling")` 记录了 ErrOddKeyValues，Store.Get 仍然执行查询并读到了 7 号行。旧回归能证明构建器记错，但调用方还必须拒绝错误条件。
3. `GetPageOffset(MaxInt64, 2)` 得到 -4。下方 Window 最小模型拒绝该输入、页码 0、负页长和超限，并正确将第二页默认页长转为偏移 20。
4. `go test -mod=readonly -race -count=1 ./pkg/store/... ./pkg/util/pagination` 通过，registry 没有原生测试。没有连接真实 PostgreSQL 或 MySQL。以上结果不表明生产服务发生了同样现象。

**迁移准入。** 先对比两个实际列表的默认值、第一页、最后一页、空结果及超限错误码。存储侧另测不同租户同 ID、空租户、空删除条件、更新零值、并发版本冲突、事务中断、查询与计数条件一致、缺失主键和重复迁移。验证时仅对读查询做结果对照，不双写。回退到旧的分页转换和领域实现时保持租户检查和服务端上限，数据库迁移独立回滚。

**待审决定。** 先确认能否找到两个按页码调用的 HTTP 接口。若消费方实际都使用游标或 offset，保留测试契约即可，不发行分页包。

<details>
<summary>展开独立实验与复跑方式</summary>

在 GoUtils v1.3.0 根目录，使用 Go 1.27.5，把下面的完整片段另存到仓库外的临时目录。令 `PROBE` 指向该文件的绝对路径，文件名为 `store_test.go`。依赖已缓存的环境可执行 `GOWORK=off GOPROXY=off go test -mod=readonly -race -count=1 -v "$PROBE"`。实验仅用于复核设计依据，不是可安装组件。

```go
package probe

import (
	"context"
	"errors"
	"github.com/LiangNing7/goutils/pkg/store"
	"github.com/LiangNing7/goutils/pkg/store/where"
	"github.com/LiangNing7/goutils/pkg/util/pagination"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"math"
	"testing"
)

type row struct {
	ID   uint
	Name string
}
type provider struct{ db *gorm.DB }

func (p provider) DB(ctx context.Context, _ ...where.Where) *gorm.DB { return p.db.WithContext(ctx) }
func TestStore(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	raw.SetMaxOpenConns(1)
	if err = db.AutoMigrate(&row{}); err != nil {
		t.Fatal(err)
	}
	s := store.NewStore[row](provider{db}, nil)
	if err = s.Update(t.Context(), &row{7, "demo"}); err != nil {
		t.Fatal(err)
	}
	w := where.F("id", 7, "dangling")
	got, err := s.Get(t.Context(), w)
	if !errors.Is(w.Err(), where.ErrOddKeyValues) || err != nil || got.ID != 7 {
		t.Fatal(w.Err(), got, err)
	}
	if r := db.Model(&row{}).Where("id = ?", 8).Updates(map[string]any{"name": "demo"}); r.Error != nil || r.RowsAffected != 0 {
		t.Fatal(r)
	}
	if pagination.GetPageOffset(math.MaxInt64, 2) != -4 {
		t.Fatal("expected int64 wrap")
	}
	t.Log("missing Save inserted; odd filter matched; Updates touched 0; offset -4")
}

func window(page, size, fallback, max int64) (int64, int64, error) {
	if fallback < 1 || fallback > max || page < 1 || size < 0 || size > max {
		return 0, 0, errors.New("invalid")
	}
	if size == 0 {
		size = fallback
	}
	if page-1 > math.MaxInt64/size {
		return 0, 0, errors.New("overflow")
	}
	return (page - 1) * size, size, nil
}
func TestWindow(t *testing.T) {
	if off, n, e := window(2, 0, 20, 100); e != nil || off != 20 || n != 20 {
		t.Fatal(off, n, e)
	}
	for _, p := range [][2]int64{{0, 1}, {1, -1}, {1, 101}, {math.MaxInt64, 2}} {
		if _, _, e := window(p[0], p[1], 20, 100); e == nil {
			t.Fatal(p)
		}
	}
}
```

</details>
