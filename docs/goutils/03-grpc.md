# 03 · gRPC 服务、网关和 Kratos 适配

> 初次调研以 v0.2.0 为基线。后续范围见[实现设计](implementation.md)，当前代码与验收见[评审入口](README.md)。

**建议先在消费侧试验，保留独立模块选项。** Nora 的 Context 和 UserCenter 已经由 Kratos 负责传输与装配。直接新增一套 grpc.Server 封装，不能自动替代这两条路径。应先验证健康状态、关闭期限、服务注册和错误转换中真正共用的部分。下述接口为候选，gobase v0.2.0 还没有 grpcserver。

## 旧版行为及去向

| GoUtils v1.3.0 来源 | 需要解决的具体问题 | 候选归属 |
| --- | --- | --- |
| `pkg/options/grpc_options.go:13–52`、`pkg/server/grpc_server.go:24–50` | 旧配置声明 Network、Addr、Timeout。构造时固定监听 TCP，没有将 Timeout 转为 RPC 期限，且注册服务前已占用端口 | `grpcserver` 负责同步监听和生命周期。拦截器、方法级期限、请求大小和重试交还产品 |
| `pkg/server/grpc_server.go:54–102` | 运行错误调用 Fatal，健康服务名为可变全局量，初值 MiniBlog。反射总是开启。超时分支异步 Stop 后直接返回 | 每个实例自有健康状态，反射由入口显式选择，运行和关闭错误可返回 |
| `pkg/server/reverse_proxy_server.go:27–80,99–108` | 同一 TLS 配置兼作下游客户端与本地服务端，且设置跳过证书验证。连接注册失败未关闭，成功时结构体也只保存了 HTTP 服务器 | 产品网关持有客户端连接、协议选项和生成代码。复用 [HTTP 生命周期](02-http.md) |
| `pkg/server/kratos_server.go:20–71` | 组合 Kratos App，Run 错误会退出进程。GracefulStop 接收 ctx，但仅调用 App.Stop，未等待带期限的 Run 结果 | 先放产品的 Kratos 适配层。日志用已有 [log/kratos](../../log/kratos/kratos.go) |
| `pkg/server/kratos_server.go:73–106` | 构造函数直接创建 etcd 或 Consul 客户端，自行选择注册策略，出错时 panic。仅返回 Registrar 无法表达连接释放责任 | 消费方或[中间件适配](07-middleware.md)构造、注入和释放 Registrar 及底层客户端。服务端不导入注册中心 SDK |

## 现有消费者决定哪些约束

- Nora a283c2e 的 `internal/context/server/server.go:68–146,149–191` 同时组装 HTTP 和 gRPC，Stop 等待 Run 退出或 ctx 到期。App.Stop 本身在该等待之前同步执行。需要分别验证发起停止和等待停止两段耗时。不能只在第二段设置期限。
- `internal/usercenter/server/server.go:45–107` 还可能启动令牌清理任务。`internal/usercenter/server/grpc.go:17–74` 配置认证、观测及 TLS。适配必须保留服务注册名、中间件顺序与后台任务关闭行为。
- `pkg/contextclient/grpc.go:46–119` 和 `pkg/usercenterclient/grpc.go:42–106` 都验证地址、构造 transport credentials 和 ClientConn，但注入的身份与元数据不同。可先比较共同的凭据加载规则，产品保留授权、租户及业务客户端接口。

这两类业务有重复装配。它们不等于已经有两个独立消费者愿意改用原生 grpc.Server，应先通过产品内对照确认。

## 适配契约

原生 gRPC 路径建议接收已注册完成的服务和健康控制器。接入层在构造期间先验证配置，用临时 grpc.ServiceRegistrar 收集待注册的服务描述与实现，先校验名称、必需服务和实现类型，再向新建的 grpc.Server 注册一次。GoUtils 依赖的 grpc-go v1.72.0 在重复注册时会调用 Fatalf（server.go:744–745）。下方实验仅让收集器接收重名，避免触发进程退出。全部完成后再把资源移交 Endpoint。外层拥有者负责停止尚未移交的对象。

```text
// 仅说明职责。Health 接口由接线方提供，避免重复注册健康服务。
type Health interface {
    SetServingStatus(string, healthpb.HealthCheckResponse_ServingStatus)
    Shutdown()
}

func New(server *grpc.Server, h Health, network, address string, names []string) (*Endpoint, error)
func (e *Endpoint) Start(ctx context.Context) error
func (e *Endpoint) SetReady(ok bool)
func (e *Endpoint) Drain()
func (e *Endpoint) Stop(ctx context.Context) error
func (e *Endpoint) Done() <-chan struct{}
func (e *Endpoint) Err() error
```

| 阶段 | 责任与失败判据 |
| --- | --- |
| 装配 | 每实例持有独立健康对象，明确空服务名和实际服务名。空名代表整台服务。重名检查由注册前的装配层负责。对已注册的服务器，New 只能检查传入名称列表及 GetServiceInfo 里缺少的服务。不要在公共库自动启用 [reflection](https://grpc.io/docs/guides/reflection/) |
| Start | 把空名和指定名称全部置为 NOT_SERVING，再同步绑定所选网络地址。失败必须释放已接管的资源。绑定成功才运行 Serve。RunE 等待上下文或 Done，异常退出保留原错误 |
| 就绪 | 依赖和注册均完成后由应用将 HTTP 与 gRPC 的就绪状态联动。依赖中断时可重新回到 NOT_SERVING。若需外部注册先于就绪，明确注册中心允许登记未就绪实例 |
| Drain | 在 [app.Drainer](../../app/lifecycle.go) 阶段不可逆退出就绪，通知 Health.Watch，发起摘流。健康状态不能阻止所有直连请求，需要服务端拦截器或业务准入共同拒绝新工作 |
| Stop | 多次调用共享同一个停止流程。执行 [GracefulStop](https://pkg.go.dev/google.golang.org/grpc#Server.GracefulStop)，在截止时触发 [强制停止](https://grpc.io/docs/guides/server-graceful-stop/)，返回可以识别的期限错误。若仍有不响应取消的业务流，保留未退出状态并让入口决定终止策略 |

注册中心连接应先于服务创建、晚于服务释放。完整停止顺序建议为“退出就绪 → 注销并限时等待 → 关闭传输 → 关闭注册客户端”。注册失败时执行相反方向的清理，释放所有已建资源。服务注销失败也要继续关闭传输并合并错误。采用 Kratos 时让 Kratos 独占注册和传输生命周期，外层只负责启动、等待、停止及返回错误。信号监听只选一个所有者。

### 网关与错误兼容

- 网关只接收已通过验证的客户端凭据，绑定目标服务名与信任根，服务端证书独立管理。明文仅在已明确选择的部署模式使用。旧版网关中的 UseEnumNumbers 影响外部 JSON，切换前重放枚举值样例。
- [grpc.NewClient](https://pkg.go.dev/google.golang.org/grpc#NewClient) 构造成功不说明上游已就绪。按需用有期限的 [健康检查](https://grpc.io/docs/guides/health-checking/) 验证。注册路由失败时立即关闭连接，正常停止时先排空网关请求再关闭连接。外部注入的共享连接由外层持有者释放。
- 传输边界从 [errorsx 候选契约](01-errors.md) 读取稳定分类，转换为 status 与经批准的 ErrorInfo。未知错误使用固定文本。接收方先读结构化详情，再走既有兼容路径。Nora 的 `pkg/contextclient/grpc.go:1313–1334` 依赖媒体类型消息标记，`pkg/usercenterclient/grpc.go:228–242` 依赖产品自己的错误哨兵，二者需分别回放。

## 实测与后续验收

本机 Linux amd64、Go 1.27.5。独立实验使用 GoUtils 的 grpc-go v1.72.0。

- GoUtils 归档 6fceabd 的 `go test -mod=readonly -race -count=1 ./pkg/server` 通过，包含活跃流下的停止返回和可配置健康名称。该测试验证函数最终能返回，业务流由测试另行释放，不证明所有 goroutine 在期限内退出。
- 临时原型在 GoUtils 的依赖组合中，用 bufconn 创建内存传输、注册标准健康服务，为空名及 demo 先设置 NOT_SERVING。通过计数 Dialer 验证 NewClient 返回时尚未拨号。分别验证两个名称的 Check 结果为 NOT_SERVING、SERVING、Shutdown 后 NOT_SERVING。最后调用 GracefulStop 并等 Serve 退出。三轮 `go test -race -count=3` 通过。原型没有接触外部集群或注册中心。

**尚待开发测试**　服务注册失败的连接释放、TLS 服务名不匹配、两个实例健康状态隔离、晚到的 SetReady 不得覆盖 Drain、并发停止、长流强制取消、注册中心中断、旧客户端回读与部署回退。真实验收须分别统计“函数返回”“监听端口可重绑”和“业务处理退出”。

**决策与回退**　先用独立装配样例模拟有无后台任务两种情况，记录参数与依赖差异。若可复用内容只剩标准库调用，保留接入指南。若确有独立的原生 gRPC 使用方且生命周期语义一致，再提案 `gobase/grpcserver`。先评估同仓独立模块，避免只使用日志的消费者被 gRPC 和 Protobuf 升级牵动。保留旧启动工厂和协议样例，出现注册或健康检查不兼容时按实例回退，避免新旧工厂同时监听或双重注册。

## 复现实验

使用 Go 1.27.5，将每个片段分别保存为仓库外的临时测试文件。令 `PROBE` 为该文件的绝对路径，在标注的模块根目录执行。依赖已缓存时可以加 `GOPROXY=off`。临时类型仅用于验证设计假设。

```bash
GOWORK=off go test -mod=readonly -race -count=3 -timeout=30s -v "$PROBE"
```

<details>
<summary>内存传输的健康状态和停机 · GoUtils 6fceabd · grpc_test.go</summary>

```go
package trial

import (
	"context"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	pb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/test/bufconn"
)

type preflight struct {
	seen      map[string]bool
	duplicate string
}

func (p *preflight) RegisterService(d *grpc.ServiceDesc, _ any) {
	if p.seen[d.ServiceName] {
		p.duplicate = d.ServiceName
	}
	p.seen[d.ServiceName] = true
}

func TestDuplicateBeforeRegistration(t *testing.T) {
	p := &preflight{seen: make(map[string]bool)}
	h := health.NewServer()
	pb.RegisterHealthServer(p, h)
	if p.duplicate != "" {
		t.Fatal(p.duplicate)
	}
	pb.RegisterHealthServer(p, h)
	if p.duplicate != pb.Health_ServiceDesc.ServiceName {
		t.Fatal("duplicate not detected")
	}
}

func TestGRPC(t *testing.T) {
	listener := bufconn.Listen(1 << 20)
	defer listener.Close()
	s := grpc.NewServer()
	h := health.NewServer()
	for _, name := range []string{"", "demo"} {
		h.SetServingStatus(name, pb.HealthCheckResponse_NOT_SERVING)
	}
	pb.RegisterHealthServer(s, h)
	defer s.Stop()
	done := make(chan error, 1)
	go func() { done <- s.Serve(listener) }()
	var calls atomic.Int32
	conn, err := grpc.NewClient("passthrough:///probe",
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			calls.Add(1)
			return listener.DialContext(ctx)
		}))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if calls.Load() != 0 {
		t.Fatal("eager dial")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	cli := pb.NewHealthClient(conn)
	check := func(expected pb.HealthCheckResponse_ServingStatus) {
		for _, name := range []string{"", "demo"} {
			r, e := cli.Check(ctx, &pb.HealthCheckRequest{Service: name})
			if e != nil || r.Status != expected {
				t.Fatal(name, r, e)
			}
		}
	}
	check(pb.HealthCheckResponse_NOT_SERVING)
	for _, name := range []string{"", "demo"} {
		h.SetServingStatus(name, pb.HealthCheckResponse_SERVING)
	}
	check(pb.HealthCheckResponse_SERVING)
	h.Shutdown()
	check(pb.HealthCheckResponse_NOT_SERVING)
	s.GracefulStop()
	select {
	case e := <-done:
		if e != nil {
			t.Fatal(e)
		}
	case <-ctx.Done():
		t.Fatal("serve did not exit")
	}
	t.Log("new client no dial, dual health NOT_SERVING > SERVING > NOT_SERVING, graceful exit")
}
```

</details>
