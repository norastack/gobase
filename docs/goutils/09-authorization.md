# 09 · 授权模型与策略刷新

> 初次调研以 v0.2.0 为基线。后续范围见[实现设计](implementation.md)，当前代码与验收见[评审入口](README.md)。

**建议保留 Nora 的授权规则，暂缓新增通用 `gobase/authz`。** 先用隔离策略库验证可停止、可观测的策略加载器。只有第二个服务确实采用相同的四元组决策与失效规则时，再评审共享接口。当前直接导入 GoUtils `pkg/authz` 的 Nora 非测试文件只有 `internal/usercenter/auth/casbin.go`。

## 同一个请求为何会得到不同结果

| 场景 | 旧版实现及运行证据 | 迁移含义 |
| --- | --- | --- |
| 规则表为空 | GoUtils `pkg/authz/authz.go:14–29,129–138` 内置三元组为主体、对象、动作，使用否决优先的效果表达式。`authz_test.go:73–83` 明确断言无匹配时允许，已复跑 | 不可将此默认模型直接套用到新服务。Casbin 的[效果表达式说明](https://casbin.apache.org/docs/syntax-for-models/)解释了该差异 |
| 用户中心 | Nora `internal/usercenter/auth/casbin.go:17–56,72–82` 显式传入 DomainRBACModel，直接取出 SyncedEnforcer 执行主体、命名空间、对象、动作四元组。内存验证无匹配时拒绝 | 旧库默认值不代表 Nora 当前行为。遗漏命名空间或误用三参数 Authorize 会改变契约。参见 [Casbin 域内 RBAC](https://casbin.apache.org/docs/rbac-with-domains/) |
| 产品特例 | Nora `internal/usercenter/biz/auth.go:204–268` 先查用户状态，管理员和两个公共帮助资源有特例，普通请求再调用策略引擎 | 身份由[认证结果](08-identity.md)提供。特例顺序和资源命名规则留在产品。把引擎的空规则拒绝作为整个服务的唯一断言会漏掉特例 |
| Runtime | Nora `internal/runtime/auth/authorizer.go:53–89` 还验证服务、目标 Agent、策略版本、动作、角色和所有权 | 保留其独立授权器。四元组不能替代所有权与执行代际检查，不能把它计作已验证的第二个 Casbin 使用方 |

## 最小决策接口

产品已有的 `internal/usercenter/ports.go:54–60` 将 Enforce、Grant、Revoke 和 List 放在一起。建议只向读取路径注入决策能力，避免普通消费者获得策略写权限。以下为候选签名。

```text
type Request struct {
    Subject, Namespace, Kind, Name, Action string
}

type Decision struct {
    Allowed bool
    Reason, PolicyVersion string
}

type Evaluator interface {
    Decide(context.Context, Request) (Decision, error)
}
```

- 零值 Decision 不授予权限。调用方只在 err 为 nil 且 Allowed 为 true 时继续。无匹配输出明确拒绝。存储故障、超期策略和引擎失败返回非空错误与拒绝，避免把系统故障误判成正常的无权限。遵循 [OWASP 授权检查建议](https://cheatsheetseries.owasp.org/cheatsheets/Authorization_Cheat_Sheet.html#deny-by-default)。
- 主体来自认证层，命名空间由已验证的目标资源确定。请求必须提供主体、命名空间、类型和动作。集合操作如何表示空资源名由产品定义。对象拼接、大小写、通配符和跨域角色必须与现有策略语法对齐，调用者不可把资源名提升为策略表达式。
- Reason 使用稳定枚举。记录策略版本、动作类别、结果、耗时和关联请求 ID。原始策略、完整资源路径和令牌不得写入普通日志。审计记录的持久化与留存由产品维护，不能依靠可采样日志保证完整性。

## 加载、撤销和退出

GoUtils `pkg/authz/authz.go:51–68,85–126` 的默认构造使用 5 秒刷新，DefaultOptions 使用 10 秒。Nora `internal/usercenter/auth/casbin.go:44–56` 在非正间隔时选择 30 秒。三个数字不能合并成一个隐式默认值。同一模型的策略过期预算须由消费方明确。

旧版在构造时启动自动刷新。所用 Casbin v2.105.0 的 [StartAutoLoadPolicy 实现](https://github.com/casbin/casbin/blob/v2.105.0/enforcer_synced.go#L59-L93)在定时循环中忽略 LoadPolicy 错误。Nora `cmd/na-usercenter/app/server.go:45–64` 注册了 SQL 池关闭，当前授权端口没有 Stop。应专门验证停机顺序，现有证据没有证明线上发生泄漏。

| 阶段 | 候选行为 | 必须验证的失败路径 |
| --- | --- | --- |
| 启动 | 入口注入已就绪的存储和显式模型。先校验模型，再加载初始策略，最后注册就绪并启动刷新。刷新周期必须为正 | 模型无效、存储不可达时不启动后台任务、不进入就绪，不关闭借入的数据库 |
| 读写 | 读请求只访问已验证的同一代快照。策略写入由产品事务提交并推进版本。刷新与写入按版本串行或比较后发布 | 慢回读不能覆盖更新的撤销结果。对要求即时撤权的请求，缺少最新提交版本证明时拒绝，不能仅依赖定时器 |
| 刷新 | 单一刷新任务，使用可取消的加载器读取到独立候选。检查格式与版本后原子发布。用固定结果标签记录失败并保留最后成功时间 | 加载失败时，只有产品明确允许且在容忍窗口内才保留旧快照。超期后取消就绪并拒绝决策。不能在失败时重置最后成功时间 |
| 退出 | 先 [Drain](../../app/lifecycle.go)，停止接单并等待在途请求，取消并等待刷新，最后由入口释放 [SQL 池](04-sqlpool.md) | 取消或超时必须能观测。Nora 的原 Enforce 忽略 ctx，不能假设底层支持中断。重复 Stop 不应卡住 |

[配置热更新](../../app/reload.md)可接收刷新间隔等静态设置。数据库策略版本独立演进，不能仅靠配置文件事件同步。两个刷新机制不得同时写同一份策略。

## 验证记录

Go 1.27.5、Linux amd64。下面是已通过的定向竞态测试。GoUtils 归档 6fceabd 生产代码对应 v1.3.0。

```bash
# GoUtils，内存 SQLite
go test -mod=readonly -race -count=1 ./pkg/authz
```

另用临时 Go 测试构造仅用于实验的四元组模型，传给 Casbin v2.105.0 的 NewSyncedEnforcer。按下列顺序执行，两轮竞态测试均通过。

1. 空表下，成员 member 在 alpha 域对 agent:one 执行 use，结果为拒绝。
2. 录入 reader 在 alpha 域对 agent:* 的 use 规则，将 member 加入该域角色。原请求允许，切换到 beta 域或执行 delete 均拒绝。
3. 删除 alpha 域的角色关系，原请求再次拒绝。

实验仅验证合成规则的决策，未验证任何产品模型，未验证 PostgreSQL、跨实例传播、并发撤权或停机期间的慢查询。旧包非标准库编译依赖含自身 122 个，避免把 Wire、Casbin、GORM 和数据库驱动带到普通消费者。

**评审与回退**　先维护用户中心的内存决策矩阵，再旁路比较新旧决策。线上仍只由原路径执行一次写入。未经批准的新增放行必须为零，授权撤销、禁用用户、命名空间切换和公共帮助例外都要单独验收。明确允许的最大传播时延后再灰度。回退时选择保留四元组语义的前一个版本并重新加载最新策略，不能回滚已提交的撤销或改用旧默认模型。

<details>
<summary>独立复现实验（临时 Go 测试）</summary>

使用合成主体、域、对象和动作，按域隔离角色关系。下方实验与现有仓库的回归测试分开运行。将代码保存为仓库外的 `authz_test.go`。在 GoUtils 6fceabd 模块根目录运行，将 `PROBE_DIR` 设为该文件所在目录的绝对路径。依赖已缓存时可离线执行。

```bash
GOWORK=off GOPROXY=off go test -mod=readonly -race -count=2 -v "$PROBE_DIR/authz_test.go"
```

```go
package probe

import (
	"github.com/casbin/casbin/v2"
	"github.com/casbin/casbin/v2/model"
	"testing"
)

func TestDomain(t *testing.T) {
	const text = `[request_definition]
r = sub, dom, obj, act
[policy_definition]
p = sub, dom, obj, act
[role_definition]
g = _, _, _
[policy_effect]
e = some(where (p.eft == allow))
[matchers]
m = r.dom == p.dom && r.act == p.act && g(r.sub, p.sub, r.dom) && keyMatch(r.obj, p.obj)
`
	m, err := model.NewModelFromString(text)
	if err != nil {
		t.Fatal(err)
	}
	e, err := casbin.NewSyncedEnforcer(m)
	if err != nil {
		t.Fatal(err)
	}
	assert := func(dom, op string, want bool) {
		got, err := e.Enforce("member", dom, "agent:one", op)
		if err != nil || got != want {
			t.Fatal(dom, op, got, err)
		}
	}
	assert("alpha", "use", false)
	ok, err := e.AddPolicy("reader", "alpha", "agent:*", "use")
	if err != nil || !ok {
		t.Fatal(err)
	}
	ok, err = e.AddGroupingPolicy("member", "reader", "alpha")
	if err != nil || !ok {
		t.Fatal(err)
	}
	assert("alpha", "use", true)
	assert("beta", "use", false)
	assert("alpha", "delete", false)
	ok, err = e.RemoveGroupingPolicy("member", "reader", "alpha")
	if err != nil || !ok {
		t.Fatal(err)
	}
	assert("alpha", "use", false)
}
```

</details>
