# 16 · CLI 输入输出、请求头与地址解析

> 初次调研以 v0.2.0 为基线。后续范围见[实现设计](implementation.md)，当前代码与验收见[评审入口](README.md)。

**建议直接用 Cobra 和 Go 标准库，代理信任策略由网关持有。** 旧目录里的 controller 只做端口补全。当前没有证据需要新增通用 controller、ip 或 CLI 模块。

## 旧行为与取舍

| 旧入口 | 现状 | 建议 |
| --- | --- | --- |
| `pkg/cli/genericclioptions/io_options.go:11–40` | 聚合标准输入、输出与错误流 | Agent `cmd/agentctl/main.go:24` 已显式接收流。Cobra 入口注入 SetIn、SetOut、SetErr，子命令用 InOrStdin、OutOrStdout、ErrOrStderr。机器可读输出与诊断分开 |
| `command_headers.go:29–34,43–70` | 生成 Kubectl-Command 和会话 UUID，取命令路径，原地改写请求头 | Nora `internal/cli/client/client.go:209–218,245–249,276–281` 已有 X-Client、traceparent、X-Request-Id。沿用产品协议，禁止从原始参数、环境或完整 URL 推导标识 |
| `pkg/util/ip/ip.go:18–88` | 本机查找失败时回退到 IPv4 回环。RemoteIP 优先取客户端头和转发链最左地址，将 IPv6 回环改写为 IPv4 | 服务发布地址显式配置。保留实际对端及地址族。Nora `internal/gateway/setupui/auth.go:231–253` 的直连检查不能被转发头替代 |
| `pkg/util/controller/controller.go:12`、`pkg/options/helper.go` | 已带端口则保留，裸 IP 用 Kubernetes 宽松规则，监听验证允许空主机 | 分别建模监听地址与拨号目标。只在明确接受 IP 的参数上使用 [netip](https://pkg.go.dev/net/netip#ParseAddrPort)，DNS 名独立校验，拼接用 net.JoinHostPort。监听、端口 0 及关闭责任见 [02](02-http.md) |

## 如果第二个客户端也需要

先在消费侧验证 `WithHeaders(next http.RoundTripper, headers http.Header) http.RoundTripper`。构造时复制允许的静态头，调用时按 [RoundTripper 契约](https://pkg.go.dev/net/http#RoundTripper) 用 `req.Clone(req.Context())`，在副本补齐缺失的头。原 Header 可能为 nil。请求体仍共享，禁止额外读取。动态身份、重定向目标与认证范围由客户端掌握。重试见 [12](12-retry.md)。

对端地址来自连接。直连和不受信任的代理忽略转发头。只有部署已限定入口代理并定义头部重写规则才解析转发链，按可信代理列表从右向左核对。非法或超限输入返回未知，禁止据此放宽访问。参考 [MDN 转发头与信任边界](https://developer.mozilla.org/en-US/docs/Web/HTTP/Reference/Headers/X-Forwarded-For#security_and_privacy_concerns)。

## 实验与验收

内存传输确认旧装饰器修改了原请求，先 Clone 后原头不变。构造与直连地址不同的转发头，旧方法取了头部值。另测了 IPv6 端口拼接和 Cobra 输出捕获。无外部请求。

后续用假传输检查并发调用、取消、重定向跨域、用户已设置的请求 ID 和 nil 头。复测直接访问、双代理、重复头、IPv6、空主机与非法端口。回退按客户端移除装饰器，保持原请求头协议和网关信任设置。

<details>
<summary>展开独立实验与复跑方法</summary>

将代码块另存至仓库外的临时目录，命名为 `transport_test.go`。在 GoUtils 根目录执行，文件路径替换为实际路径。Go 1.27.5，Linux amd64。测试断言包含旧行为，旧实现改变后应审查预期。

```bash
go test -mod=readonly -race -count=1 -timeout=10s /tmp/transport_test.go
```

```go
package spike

import (
	"bytes"
	"context"
	cli "github.com/LiangNing7/goutils/pkg/cli/genericclioptions"
	ctrl "github.com/LiangNing7/goutils/pkg/util/controller"
	ip "github.com/LiangNing7/goutils/pkg/util/ip"
	"github.com/spf13/cobra"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

type trip func(*http.Request) (*http.Response, error)

func (f trip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestHeaders(t *testing.T) {
	req := httptest.NewRequest("GET", "http://example.invalid/path", nil)
	req.RemoteAddr = "192.0.2.1:8080"
	req.Header.Set("X-Forwarded-For", "198.51.100.1")
	if ip.RemoteIP(req) != "198.51.100.1" || ctrl.AppendPortIfNeeded("2001:db8::1", 80) != "[2001:db8::1]:80" {
		t.Fatal("unexpected address handling")
	}
	h := &cli.CommandHeaderRoundTripper{Headers: map[string]string{"X-Probe": "ok"}, Delegate: trip(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 204, Body: http.NoBody}, nil
	})}
	_, _ = h.RoundTrip(req)
	if req.Header.Get("X-Probe") != "ok" {
		t.Fatal("expected original request to change")
	}
	req.Header.Del("X-Probe")
	_, _ = h.RoundTrip(req.Clone(context.Background()))
	if req.Header.Get("X-Probe") != "" {
		t.Fatal("changed original")
	}
	out := new(bytes.Buffer)
	c := &cobra.Command{Use: "probe", RunE: func(c *cobra.Command, args []string) error {
		_, err := io.WriteString(c.OutOrStdout(), "ok")
		return err
	}}
	c.SetOut(out)
	c.SetArgs([]string{})
	if c.Execute() != nil || out.String() != "ok" {
		t.Fatal(out)
	}
}
```

</details>
