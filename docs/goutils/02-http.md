# 02 · HTTP 服务启动、关闭与 TLS

> 初次调研以 v0.2.0 为基线。后续范围见[实现设计](implementation.md)，当前代码与验收见[评审入口](README.md)。

**建议从 Gateway 和 Team 的重复代码提取 `gobase/httpserver`。** 最小范围是监听、可观测的运行结果、有时限的关闭与资源释放。两处都是 Nora 内部消费者，跨产品复用仍需评审。本文是候选设计，gobase v0.2.0 尚未提供此包。

## 证据及分工

Nora a283c2e 的 `internal/gateway/server.go:71–101` 与 `internal/team/http.go:754–790` 都设置了 5 秒请求头超时、90 秒空闲超时，在取消时提供 5 秒关闭预算并在超时后调用 Close。两处都会把正常退出时的 ErrServerClosed 归一为 nil，此路径可能丢失此前的关闭错误。提取公共实现前，先确认告警和退出码是否应看到这个错误。

| GoUtils v1.3.0 来源 | 迁移决定 |
| --- | --- |
| `pkg/server/server.go:14–53`、`http_server.go:20–72` | 替换 RunOrDie、Fatal 及内部日志刷新。入口可以知道监听是否成功、Serve 是否提前退出和 Shutdown 是否超时 |
| `pkg/options/http_options.go:12–58` | http.addr、http.network 和 http.timeout 的兼容映射留在入口。旧构造器并未消费 Network，旧超时同时用于读头、读体、写响应。迁移需逐项指定 |
| `pkg/options/insecure_serving.go:11–35` | 明文监听由业务显式启用。拒绝空地址，集成测试允许回环地址与端口 0。不自动采用旧监听地址 |
| `pkg/options/secure_serving.go:13–80,114–132` | 旧 secure.bind-port=0 可能表示禁用。先在入口转换启用状态，再解释监听地址。证书目录、文件对与 pair-name 的解析属于部署配置 |
| `pkg/options/tls_options.go:35–47,66–132` | 用错误可见的加载路径并区分服务端和客户端信任根。旧 MustTLSConfig 在异常时返回空配置，旧 PEM 循环没有将剩余字节赋回输入，需用独立的证书装载逻辑和边界测试 |
| `pkg/server/reverse_proxy_server.go:27–80` | 对上游 gRPC 的连接及注册由 [gRPC 方案](03-grpc.md) 负责。HTTP 侧只接收构造完成的 Handler |

GoUtils `pkg/core` 的三种职责分开处理。

1. `config.go:21` 的全局配置初始化已标为弃用。沿用 [app](../../app/README.md) 明确的路径选择、优先级和错误处理。
2. `core.go:37–118,130–160` 的 Gin 绑定与响应属于产品 HTTP 适配器。保留请求体限额、字段检查和取消信号。普通请求的错误响应通过[稳定分类](01-errors.md)映射到 4xx/5xx，未知原因用固定文案。不要直接返回 binder 的错误文本或任意 metadata。
3. `copier.go:17–104,187–235` 混合 GORM JSON、Protobuf、时间与反射。先由 DTO 所属项目显式转换。PATCH 必须区分“未给出”和“给出零值”，全量替换必须带上 false、0、空字符串。若多个服务有同构协议再设计独立转换器，并测试整数精度、时间范围、nil 和字段缺失。暂不建立聚合 core 包。

## 候选 API 与运行规则

```text
// server 由调用方创建，交给 Endpoint 后由它独占运行生命周期。
func New(server *http.Server, network string) (*Endpoint, error)
func (e *Endpoint) Start(ctx context.Context) error
func (e *Endpoint) Addr() string
func (e *Endpoint) Done() <-chan struct{}
func (e *Endpoint) Err() error
func (e *Endpoint) Stop(ctx context.Context) error
```

- 核心只使用标准库。New 校验 server、Handler、Addr、Network 和超时，不打开端口。首版支持 tcp、tcp4、tcp6。拒绝 nil Handler，避免误用全局 DefaultServeMux。显式配置 ReadHeaderTimeout。读体、写响应和长连接策略由服务类型决定。
- Start 用 net.ListenConfig.Listen 同步占用端口，失败返回可解包的错误。成功后运行 Serve 或 ServeTLS。准备好路由和依赖后，应用才调用 [health.Server.SetReady](../../health/server.go)。启动中某个组件失败，由 [app 生命周期](../../app/lifecycle.go) 逆序清理已启动组件。
- RunE 同时等待应用取消和 Done。Serve 意外返回时传播错误并撤销就绪。Stop 可重复及并发调用，第一次执行决定最终结果。使用调用方传入的关闭期限，Shutdown 超时则 Close，并合并 Shutdown、Close、Serve 的实际错误。仅忽略预期关闭对应的 ErrServerClosed。
- Start 的 ctx 只约束启动。Gateway 和 Team 目前用服务 ctx 作为 BaseContext，迁移首轮保留其取消时机。希望请求继续排空的服务单独选择请求根上下文，并在排空截止时取消。
- [标准库 Shutdown](https://pkg.go.dev/net/http#Server.Shutdown) 不等待已经劫持的连接。WebSocket 等升级连接由产品自己登记、通知和等待。SSE 应响应请求取消，不能跨所有服务统一设置有限的整段写入期限。Gateway 的 `internal/gateway/handler.go:74–125` 专门区分响应头超时、客户端取消和流式传输，保留该逻辑。

## TLS 约束

调用者先组装独立的服务端配置，读取证书与私钥并验证匹配，再交给 Endpoint。配置了 TLS 却缺少可用证书时启动失败，不回退到明文。首版可只接受静态证书，自动签发及轮换由平台处理。服务端校验客户端使用 ClientCAs 与明确的 ClientAuth。客户端使用 RootCAs 和预期服务名，遵循 [crypto/tls.Config](https://pkg.go.dev/crypto/tls#Config)。只允许受信任的配置来源，不在通用适配层跳过校验。

Nora `internal/usercenter/server/grpc.go:64–74` 在提供 CA 时使用 VerifyClientCertIfGiven。它允许没有客户端证书的连接。要求强制证书的入口要单独确认 VerifyClientCertIfGiven 与 RequireAndVerifyClientCert 的差异，不能靠复制字段推断认证策略。

## 实验证据与发布前检查

Go 1.27.5、Linux amd64。GoUtils 归档 6fceabd 中相关实现与 v1.3.0 一致。在旧仓执行以下命令均通过。按 go list -deps 排除标准库、包含各目标包自身，core、server、options 分别有 137、516、450 个包，数字不可相加。

```bash
go test -mod=readonly -race -count=1 ./pkg/core ./pkg/server
go test -mod=readonly -race -count=1 ./pkg/options -run 'Test(SecureServing|TLS)Options'
```

独立原型在本地回环执行三轮竞态测试。先监听 127.0.0.1:0，再对实际地址重复绑定，第二次返回错误。处理器阻塞到请求取消，使用 25ms 的 Shutdown 期限后调用 Close。三轮均保留 DeadlineExceeded、触发请求取消，原端口可重绑。另用 httptest.NewTLSServer 验证空信任池收到 UnknownAuthorityError，只加入测试证书后握手成功。未对旧 PEM 循环执行长时间运行的输入。

**仍需验证**　独立原型没有覆盖完整的 Endpoint 状态机。正式实现须补齐取消先于启动、服务提前失败、并发 Stop、TLS 证书缺失或不配对、CA 文件含多个证书的有界解析、无效配置不能抢占端口、升级连接管理和排空超时错误归属。

**评审与回退**　用独立样例分别模拟短请求与长流，保留原 Handler、Transport 和超时组合，仅替换监听及关闭过程。若首字节延迟、长流中断、就绪或关闭行为发生未批准的变化，切回原入口。禁止在同一地址同时启动两个实现。TLS 错误不得通过关闭证书验证来回退。

## 复现实验

使用 Go 1.27.5，将每个片段分别保存为仓库外的临时测试文件。令 `PROBE` 为该文件的绝对路径，在标注的模块根目录执行。依赖已缓存时可以加 `GOPROXY=off`。临时类型仅用于验证设计假设。

```bash
GOWORK=off go test -mod=readonly -race -count=3 -timeout=30s -v "$PROBE"
```

<details>
<summary>回环端口冲突、超时强关、重新绑定 · gobase v0.2.0 · http_test.go</summary>

```go
package trial

import (
	"context"
	"errors"
	"net"
	"net/http"
	"testing"
	"time"
)

type endpoint struct {
	s    *http.Server
	done chan error
}

func (x *endpoint) start(addr string) (string, error) {
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return "", err
	}
	go func() { x.done <- x.s.Serve(l) }()
	return l.Addr().String(), nil
}

func (x *endpoint) stop(ctx context.Context) error {
	err := x.s.Shutdown(ctx)
	if err != nil {
		err = errors.Join(err, x.s.Close())
	}
	serveErr := <-x.done
	if !errors.Is(serveErr, http.ErrServerClosed) {
		err = errors.Join(err, serveErr)
	}
	return err
}

func TestHTTP(t *testing.T) {
	started, ended := make(chan struct{}), make(chan struct{})
	x := endpoint{&http.Server{ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
		close(ended)
	})}, make(chan error, 1)}
	addr, err := x.start("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer x.s.Close()
	if _, err = x.start(addr); err == nil {
		t.Fatal("bind collision not returned")
	}
	client := http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{}}
	defer client.CloseIdleConnections()
	sent := make(chan error, 1)
	go func() {
		r, e := client.Get("http://" + addr)
		if e == nil {
			r.Body.Close()
		}
		sent <- e
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("handler not started")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Millisecond)
	defer cancel()
	if err := x.stop(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	select {
	case <-ended:
	case <-time.After(time.Second):
		t.Fatal("handler not canceled")
	}
	if err := <-sent; err == nil {
		t.Fatal("unexpected response")
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	ln.Close()
	t.Log("bind conflict, deadline, cancellation, rebind")
}
```

</details>

<details>
<summary>空信任池失败与测试证书成功 · gobase v0.2.0 · tls_test.go</summary>

```go
package trial

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestTLS(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	probe := func(roots *x509.CertPool) error {
		tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}}
		defer tr.CloseIdleConnections()
		client := http.Client{Transport: tr, Timeout: time.Second}
		resp, err := client.Get(srv.URL)
		if err == nil {
			resp.Body.Close()
		}
		return err
	}
	empty := x509.NewCertPool()
	var unknown x509.UnknownAuthorityError
	if err := probe(empty); !errors.As(err, &unknown) {
		t.Fatal(err)
	}
	trusted := x509.NewCertPool()
	trusted.AddCert(srv.Certificate())
	if err := probe(trusted); err != nil {
		t.Fatal(err)
	}
}
```

</details>
