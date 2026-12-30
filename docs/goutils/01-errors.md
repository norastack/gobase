# 01 · 错误分类、参数校验与本地化

> 初次调研以 v0.2.0 为基线。后续范围见[实现设计](implementation.md)，当前代码与验收见[评审入口](README.md)。

**建议优先建设 `gobase/errorsx`，只依赖标准库。** 先让存储层、服务层和日志器对同一个错误给出一致分类。HTTP、gRPC 响应和面向用户的文案由产品分别生成。旧 `pkg/i18n`、`pkg/validation` 暂留在消费者侧。本文为设计提案，未发布新 API。

## 先解决一个具体误判

GoUtils v1.3.0 的 `pkg/errorsx/errorsx.go:123–162` 在输入普通错误时给出 500，在输入 nil 时给出 200。Nora a283c2e 的两处 PostgreSQL 调用用 `errorsx.Code(err) != 0` 识别“已有业务分类”的错误。普通数据库异常也满足该条件，预期的不可用分类可能被跳过。见 `internal/context/memory/store/postgres/store.go:479–486` 和 `internal/context/knowledge/store/postgres/store.go:471–475`。这是代码路径推断，尚未对真实数据库注入故障。

在 Nora 非测试源码中，直接引用旧 errorsx 的文件有 66 个，Runtime 58 个、Context 7 个、runnerconfig 1 个。下表给出最先验证的调用路径。

| 消费位置 | 需要保留的契约 |
| --- | --- |
| `internal/runtime/errors.go:11–44,73–137` | 既能用稳定 Reason 分支，也能用 errors.As 获取带冲突文件的 MergeConflictError |
| `internal/runtime/transport/http/handler.go:761–787`、`sse.go:161–165` | 维持 JSON 的 code、message、requestId 和特定冲突数据。SSE 保持事件内终止通知 |
| `internal/context/service/service.go:1223–1244`、`pkg/contextclient/grpc.go:1313–1334` | 旧客户端用消息里的标记识别不支持的媒体类型。先部署可识别结构化详情的读端，再移除这条兼容路径 |
| `pkg/runnerconfig/decode.go:1005–1006` | 保留 InvalidArgument.RuntimeConfig，避免把配置原文传给接口或日志 |

## 候选契约

```text
// 签名草案。具体分类名和映射需要消费方评审。
func New(kind Kind, reason string) *Error
func Wrap(kind Kind, reason string, cause error) error
func Lookup(err error) (*Error, bool)
func (e *Error) Kind() Kind
func (e *Error) Reason() string
func (e *Error) LogCode() string
func (e *Error) Error() string
func (e *Error) Unwrap() error
```

- Kind 表示通用类别，Reason 由产品常量定义。同一类别可以对应多个业务原因。构造器只接收分类、标识和可选原因，不接收动态格式串或原始请求。字段私有，首版不开放任意 metadata 映射。
- `Wrap(..., nil)` 返回 nil。未识别和 nil 的 Lookup 都返回 `nil, false`，是否成功由 `err == nil` 单独判断。带类型的 nil 不作为有效分类。普通未知错误仅在协议边界按内部错误处理。
- 使用 `%w` 保留链，errors.Is 匹配具体底层原因，errors.As 恢复产品类型。Lookup 取 [Go 标准错误遍历顺序](https://pkg.go.dev/errors)中的首个有效分类。先单独映射主业务错误，再用 errors.Join 合并诊断。若普通主错误排在已分类的清理错误之前，遍历整棵树仍会选中清理分类。下方实验验证这个反例。[app.ExitCode](../../app/lifecycle.go) 会在合并后检查整棵树上的用法错误和超时等，进程退出码与业务结果分别决定。
- LogCode 使用稳定 Reason，沿用 [log.CodedError](../../log/sugar.go) 的标识约束，非法标识或未知类型返回 unknown。Error 只返回固定的公开分类信息。绝不能据此假定外层 fmt.Errorf 文本也可公开。
- [app.RunE](../../app/app.go) 原样返回错误，参数类错误需显式包为 app.UsageError 才映射到退出码 2。普通业务错误保持退出码 1，取消和期限沿用 [app.ExitCode](../../app/lifecycle.go) 的既有规则。日志入口调用 Errorw，无需 errorsx 导入 log 或 app。

| 场景 | 内部类别 | HTTP / gRPC 映射示例 |
| --- | --- | --- |
| 会话正在处理其他操作 | Conflict | 409 / Aborted，保留 Conflict.SessionBusy |
| 传入无效配置 | InvalidArgument | 400 / InvalidArgument |
| 底层依赖暂不可用 | Unavailable | 503 / Unavailable，由产品决定能否重试 |
| 未分类异常 | 无 | 500 / Internal，固定公开消息，禁止包含 cause |

映射由产品按协议维护。仅 HTTP 状态不足以推断 gRPC 状态，例如同为 409 的资源已存在可映射到 AlreadyExists。已写入 SSE 响应头的请求不再变更 HTTP 状态。

## 校验和本地化怎么处理

| 旧能力 | 归属与替代 | 补充开包的条件 |
| --- | --- | --- |
| `pkg/validation/validation.go:32–53,114–156` 与 `validator.go:39–71` | 由产品为请求定义显式 Validate，按指针或 presence 区分缺失、false 和零值。校验失败返回字段路径和稳定规则名。启动参数沿用 app 的 Complete、Validate | 两个消费者需要相同的字段错误聚合顺序和翻译映射时，再评审 `validation`。原始值不进入错误明细 |
| `pkg/i18n/i18n.go:44–115,137–176`、`options.go`、`context.go` | 产品持有词条文件和默认语言。加载失败明确返回错误，请求选择语言，找不到译文则使用经审核的默认文案。机器识别的 Reason 不翻译 | 两个入口确定共享词条加载、语言协商及回退策略后，再评审 `i18n`。不全局切换当前语言 |

## 实验与验收

本机 Linux amd64、Go 1.27.5。GoUtils v1.3.0 对应归档工作区 6fceabd 中这些包的代码相同。以下命令在旧仓运行可复查基线。

```bash
go test -mod=readonly -race -count=1 ./pkg/errorsx ./pkg/i18n ./pkg/validation
go list -mod=readonly -deps -f '{{if not .Standard}}{{.ImportPath}}{{end}}' ./pkg/errorsx | wc -l
```

旧包测试通过。errorsx 的非标准库依赖含自身 43 个包，原因之一是错误类型直接实现 GRPCStatus。

以下是另外三轮独立竞态测试的最小复现步骤，复现输入均为合成值。

1. 给旧版 WithMetadata 传入含 request=a 的 map，再用 WithCause 派生错误，把原 map 改成 request=b。两个错误均观察到 b。把普通错误 SYNTHETIC 交给 FromError 并序列化，message 包含该文本。说明直接序列化有风险，未证明 Nora 所有接口都会返回原文。
2. 用旧 i18n.New 加载不存在的文件，T 返回词条 ID。未注册校验器的请求返回 nil，ValidateSelectedFields 忽略拼错的字段名，ValidRequired 对整型零值报缺失。
3. 在 gobase v0.2.0 下给临时错误类型实现 Error、Unwrap、LogCode。RunE 返回包装后的该错误，验证 errors.Is 仍找到根因、errors.As 仍找到具体类型、退出码为 1、Errorw 记录 Conflict.SessionBusy 且没有根因明文。另测 errors.Join 保留主错误分类。以上均通过，仅证明这些机制可组合。

**迁移建议**　先在消费侧做双读适配，能识别旧 ErrorX 和新分类。以两处 PostgreSQL 调用为试点，分别断言普通异常、已有业务分类、取消、带类型的 nil、混合错误链。冻结 HTTP、SSE、gRPC 和日志样例，所有对外映射由白名单产生。GoUtils 的 errorsx 与新包位于不同模块，不能假设同名类型可互相 errors.As。回退时先切回旧生产者，保留双读适配到混合版本退出。评审需决定由哪些产品共同维护首批 Reason，以及旧消息标记何时可以移除。

## 复现实验

使用 Go 1.27.5，将每个片段分别保存为仓库外的临时测试文件。令 `PROBE` 为该文件的绝对路径，在标注的模块根目录执行。依赖已缓存时可以加 `GOPROXY=off`。临时类型仅用于验证设计假设。

```bash
GOWORK=off go test -mod=readonly -race -count=3 -timeout=30s -v "$PROBE"
```

<details>
<summary>旧错误元数据共享与安全投影 · GoUtils 6fceabd · error_test.go</summary>

```go
package trial

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	legacy "github.com/LiangNing7/goutils/pkg/errorsx"
)

type problem struct {
	kind   string
	reason string
	cause  error
}

func (e *problem) Error() string   { return e.kind }
func (e *problem) Unwrap() error   { return e.cause }
func (e *problem) LogCode() string { return e.reason }

func TestLegacy(t *testing.T) {
	md := map[string]string{"request": "a"}
	base := legacy.New(409, "Conflict.SessionBusy", "busy").WithMetadata(md)
	child := base.WithCause(errors.New("cause"))
	md["request"] = "b"
	if base.Metadata["request"] != "b" || child.Metadata["request"] != "b" {
		t.Fatal("unexpected copy")
	}
	raw, _ := json.Marshal(legacy.FromError(errors.New("SYNTHETIC")))
	if !bytes.Contains(raw, []byte("SYNTHETIC")) {
		t.Fatal("unexpectedly masked")
	}
	t.Log("shared metadata", base.Metadata["request"], child.Metadata["request"], "unknown", string(raw))
}

func TestPrototype(t *testing.T) {
	root := errors.New("SYNTHETIC")
	original := &problem{"conflict", "Conflict.SessionBusy", root}
	err := errors.Join(fmt.Errorf("reserve: %w", original), errors.New("cleanup"))
	var typed *problem
	if !errors.Is(err, root) || !errors.As(err, &typed) || typed.LogCode() != "Conflict.SessionBusy" {
		t.Fatal("chain lost")
	}
	fields, _ := json.Marshal(map[string]string{"reason": typed.LogCode()})
	if bytes.Contains(fields, []byte("SYNTHETIC")) {
		t.Fatal(string(fields))
	}
	t.Log("chain and projection", string(fields))
}
```

</details>

<details>
<summary>词条缺失、未注册校验器与显式零值 · GoUtils v1.3.0 · presentation_test.go</summary>

```go
package trial

import (
	"context"
	"errors"
	"testing"

	"github.com/LiangNing7/goutils/pkg/i18n"
	"github.com/LiangNing7/goutils/pkg/validation"
)

func TestCatalogAndRules(t *testing.T) {
	i := i18n.New(i18n.WithFile(t.TempDir() + "/missing.yaml"))
	if got := i.T("missing.description"); got != "missing.description" {
		t.Fatal(got)
	}
	type req struct{ Count int }
	r := req{0}
	if validation.ValidRequired(r, "Count") == nil {
		t.Fatal("zero value accepted")
	}
	if err := validation.NewValidator(nil).Validate(context.Background(), &r); err != nil {
		t.Fatal(err)
	}
	invoked := false
	err := validation.ValidateSelectedFields(r, validation.Rules{"Cout": func(any) error { invoked = true; return errors.New("not valid") }}, "Cout")
	if invoked || err != nil {
		t.Fatal(invoked, err)
	}
}
```

</details>

<details>
<summary>应用回调的错误链、日志分类和退出码 · gobase v0.2.0 · logcode_test.go</summary>

```go
package trial

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/norastack/gobase/app"
	"github.com/norastack/gobase/log"
	"github.com/spf13/cobra"
)

type failure struct{ cause error }

func (e *failure) Error() string   { return "session busy" }
func (e *failure) Unwrap() error   { return e.cause }
func (e *failure) LogCode() string { return "Conflict.SessionBusy" }

func TestJoinedCleanup(t *testing.T) {
	primary := errors.New("unclassified")
	cleanup := &failure{errors.New("cleanup")}
	var got *failure
	if errors.As(primary, &got) || !errors.As(errors.Join(primary, cleanup), &got) || got != cleanup {
		t.Fatal("unexpected classification")
	}
	if app.ExitCode(errors.Join(primary, context.DeadlineExceeded)) != 124 {
		t.Fatal("expected deadline to affect exit code")
	}
}

func TestAppAndLog(t *testing.T) {
	var b bytes.Buffer
	l, err := log.New(log.Config{Service: "trial", Output: &b})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	root := errors.New("SYNTHETIC")
	cmd, err := app.New(app.Config{Use: "trial", NoConfig: true,
		RunE: func(*cobra.Command, []string) error { return fmt.Errorf("reserve: %w", &failure{root}) },
	})
	if err != nil {
		t.Fatal(err)
	}
	cmd.SetArgs([]string{})
	err = cmd.ExecuteContext(context.Background())
	var e *failure
	if !errors.As(err, &e) || !errors.Is(err, root) || app.ExitCode(err) != 1 {
		t.Fatal(err)
	}
	l.Errorw(err, "failed")
	if bytes.Contains(b.Bytes(), []byte("SYNTHETIC")) || !bytes.Contains(b.Bytes(), []byte(`"error_code":"Conflict.SessionBusy"`)) {
		t.Fatal(b.String())
	}
}
```

</details>
