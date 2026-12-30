# 10 · 指标、追踪与现有日志的分工

> 初次调研以 v0.2.0 为基线。后续范围见[实现设计](implementation.md)，当前代码与验收见[评审入口](README.md)。

**建议先对比原生 Prometheus 与候选 `gobase/metrics` 的接入成本，暂缓通用 `telemetry` 包。** 用户中心与 Context 都有 SQL 池和就绪监控需求，但目前共用 Nora 的实现。先证明合并注册、失败回收或标签约束能被其他项目复用，再把它移出产品。保留现有 [log/otel](../../log/otel/otel.go)、[health](../../health/README.md) 和 [log/klog](../../log/klog/klog.go)，不增加默认监听端口。

## 三类旧选项分别由谁承担

| GoUtils v1.3.0 文件 | 现状 | 处理建议 |
| --- | --- | --- |
| `pkg/options/metrics_options.go:12–59` | 包装 Kubernetes metrics.Options，控制隐藏版本、禁用指标和标签白名单 | 保留在 Kubernetes 组件入口。不能把这些选项误当成普通服务的 Prometheus 注册与暴露能力 |
| `pkg/options/logs_options.go:14–66` | logs.format、logs.verbosity、logs.vmodule 以及单数前缀 log.flush-frequency。Validate 为空 | 沿用原生 logsapi.ValidateAndApply。Nora `cmd/na-agent-controller/app/controller.go:103–106` 已接管日志。普通 Go 进程使用 [log/pflag](../../log/pflag/pflag.go)，不要双重注册、安装全局日志器或修改日志级别 |
| `pkg/options/jaeger_options.go:28–49,57–105,118–197` | 实际创建 OTLP/gRPC 导出器。裸 host:port 分支启用明文，URL 分支调用 WithEndpointURL。使用批量处理器，改写全局 TracerProvider 后保留指针供 Shutdown | 旧参数在入口转换。新调用者显式选择协议、传输与资源标识。优先注入 SDK 的实例，避免库内替换全局 Provider。即使接受 URL 也不能据此推断改用了 OTLP/HTTP，参照 [OTLP gRPC 导出器文档](https://pkg.go.dev/go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc) |

Nora a283c2e 的 `cmd/na-usercenter/app/options/options.go:125–126,146–147,225–226` 和 `cmd/na-context/app/options/options.go:174–175,213–214,336–337` 同时注册、验证两组选项。运行中用户中心 `cmd/na-usercenter/app/server.go:143–157` 和 Context `cmd/na-context/app/server.go:281–305` 分别使用产品的 observability.NewMetrics、RegisterDBStats、NewHealthRegistry 和独立运维服务。判断旧参数是否仍生效要看最终采集结果，不能只看帮助页面。

## 指标试点的最小边界

Nora `pkg/observability/metrics.go:69–142,182–203` 已有私有 Registry、运行时指标、构建信息、HTTP 计数与直方图、连接池统计。先用[原生 Registry](https://pkg.go.dev/github.com/prometheus/client_golang/prometheus#NewRegistry) 做对照。只有原生组合缺少统一失败处理时，才考虑以下候选 API。

```text
func Register(reg prometheus.Registerer, collectors ...prometheus.Collector) (
    unregister func() error, err error,
)
func Handler(gatherer prometheus.Gatherer) http.Handler
```

- 由入口创建 Registry。此接口只接收 Describe 给出非空、稳定描述符集合的收集器，批量注册前先检查全部输入。client_golang v1.22.0 的 registry.go:108–125,329–332 对未给出描述符的收集器允许重复注册且无法注销，下方有反例。这类收集器只能在独立 Registry 中整体替换。每次调用只拥有当次成功注册的收集器。第 N 个注册失败时按逆序撤销本次前 N−1 个，保留注册错误和撤销错误。重复注册不静默成功，也不能删除别人的收集器。调用方须独占注册与注销阶段。若要严格隔离描述符，构建新 Registry，整批成功后才挂载，失败直接丢弃该实例。
- 复用 `promhttp.HandlerFor` 接入现有运维 mux，避免第二个 /metrics。独立包装 Handler 若没有稳定的额外行为，直接删除。Nora `pkg/observability/server.go:43–80` 同时拥有探针与可选 pprof。迁移同一路径前选择唯一处理器，不默认开放诊断端点。
- [SQL 池](04-sqlpool.md) 的持有者负责关闭数据库。采集器只读 sql.DBStats，关闭前停止抓取和注销采集器。池标签用预先登记的低基数名称，Context 动态 Cell 的统计先确定允许的 Cell 数和未知项汇总策略。
- [HTTP 适配](02-http.md) 使用模板路由与受限方法名，未知路由合并为 unmatched。用例需保持 SSE Flush、WebSocket 连接接管、返回码与取消语义。Nora `pkg/observability/http_middleware.go:21–45,69–118` 可作对照。gRPC 方法名来自已登记服务描述，避免直接使用用户输入。
- 保持旧 `nora_http_request_duration_seconds` 的秒单位、桶与标签。日志 [duration_ms](../../log/schema.md) 为浮点毫秒，在采集边界显式换算。原始用户、租户、会话、请求 ID 以及 URL 参数不作为指标标签。每一组标签值都可能增加时间序列，见 [Prometheus 命名与标签实践](https://prometheus.io/docs/practices/naming/)。

## 追踪、隐私与停止

产品已经具备 Nora `pkg/otelgenai/recorder.go:280–364,1099–1187,1282–1294` 的可注入导出器、批次、指标读端、限时关闭和模型维度。模型与工具语义属于产品。普通服务只需要日志关联时，配置 `log/otel.TraceFields()` 和有效 Span 即可。若需直接镜像，另注入 LoggerProvider。应明确同一条日志是否同时由标准流和 SDK 上报，避免统计重复。

1. 构造时校验服务名、端点与协议是否一致。禁止把用户信息和机密查询参数拼入端点或诊断内容。是否允许明文、采样率、队列大小与失败降级由部署层指定。
2. 未来如需抽取 `telemetry`，只适配 `Start(context.Context) error`、`Stop(context.Context) error` 与原生 Provider 注入。分清“该组件创建”和“从调用方借入”。初始化中途失败要清理已获得的资源。已启动组件先排空生产者，最后一条日志写完后，再在共享关闭期限内关闭所拥有的 Provider。外部 Provider 由持有者关闭。若日志器依赖该 Provider，生命周期中先启动 Provider、再启动日志器，逆序回收。
3. 记录有限结果码、导出丢弃与刷新失败，避免在故障回调中递归写同一导出通道。运维遥测故障是否影响就绪由服务决定，审计、计费和交付记录必须有独立的持久化路径。
4. Nora `pkg/otelgenai/capture.go:26–80` 默认 metadata_only。无效模式降到最小采集，不能因为打开 Debug 就捕获提示、回复、工具输入或输出。参见 [OpenTelemetry 敏感数据处理](https://opentelemetry.io/docs/security/handling-sensitive-data/)。

## 验证与上线判断

Linux amd64、Go 1.27.5。以下定向竞态测试均通过。GoUtils 归档 6fceabd 使用伪导出器，gobase v0.2.0 使用内存 Recorder。

```bash
# GoUtils
go test -mod=readonly -race -count=1 ./pkg/options -run '^TestJaegerOptions_(DefaultEndpointIsHostPort|ParseEndpoint|Validate|ExportSpans|Shutdown)$'
# gobase
go test -mod=readonly -race -count=1 ./log/otel -run '^Test(SanitizedMirror|CrossOutputUnitsAndCurrentSpan)$'
```

**独立原型**　使用 GoUtils 的 client_golang v1.22.0，在私有 Registry 注册 operations_total，标签为 operation 和 outcome。以 query 为唯一允许的操作名，将 1,000 个不同的合成名称汇总为 other/ok，再记录一次 query/failed。两轮竞态测试均观察到恰好 2 个样本行，other/ok 值为 1,000，响应不含合成名称。重复注册返回错误，另建 Registry 为空，注销后原 Registry 为空。测试仅验证这些上游行为，未完成候选的多收集器回滚、真实抓取链路和故障压测。

**评审条件**　先比较两个入口原始和候选的指标名、桶、标签与请求数，验证协议能力与基数上限。增加注册到一半失败、收集器注销失败、导出队列满、取消、后端不可达和重复关闭测试。若保留原生调用已足够，沿用 Nora 的实现并只共享接入示例。需要回退时恢复旧 mux 和 Provider，停止新一套采集器，不在同一目标同时暴露重复指标。

<details>
<summary>独立复现实验（临时 Go 测试）</summary>

通过 httptest 对私有 Registry 执行一次内存抓取。测试仅使用合成标签，不启动网络监听器。下方实验与现有仓库的回归测试分开运行。将代码保存为仓库外的 `observe_test.go`。在 GoUtils 6fceabd 模块根目录运行，将 `PROBE_DIR` 设为该文件所在目录的绝对路径。依赖已缓存时可离线执行。

```bash
GOWORK=off GOPROXY=off go test -mod=readonly -race -count=2 -v "$PROBE_DIR/observe_test.go"
```

```go
package probe

import (
	"fmt"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type unchecked struct{}

func (unchecked) Describe(chan<- *prometheus.Desc) {}
func (unchecked) Collect(chan<- prometheus.Metric) {}

func TestUnchecked(t *testing.T) {
	r := prometheus.NewRegistry()
	c := unchecked{}
	for range 2 {
		if err := r.Register(c); err != nil {
			t.Fatal(err)
		}
	}
	if r.Unregister(c) {
		t.Fatal("unexpected rollback")
	}
}

func TestBounded(t *testing.T) {
	r := prometheus.NewRegistry()
	counter := prometheus.NewCounterVec(prometheus.CounterOpts{Name: "operations_total", Help: "Test."}, []string{"operation", "outcome"})
	if err := r.Register(counter); err != nil {
		t.Fatal(err)
	}
	if err := r.Register(counter); err == nil {
		t.Fatal("duplicate")
	}
	for i := 0; i < 1000; i++ {
		name := fmt.Sprintf("CANARY_%d", i)
		if name != "query" {
			name = "other"
		}
		counter.WithLabelValues(name, "ok").Inc()
	}
	counter.WithLabelValues("query", "failed").Inc()
	rec := httptest.NewRecorder()
	promhttp.HandlerFor(r, promhttp.HandlerOpts{}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	body := rec.Body.String()
	if rec.Code != 200 || strings.Contains(body, "CANARY") || strings.Count(body, "operations_total{") != 2 || !strings.Contains(body, `operations_total{operation="other",outcome="ok"} 1000`) {
		t.Fatal("unexpected series")
	}
	second := prometheus.NewRegistry()
	families, err := second.Gather()
	if err != nil || len(families) != 0 {
		t.Fatal("global leak")
	}
	if !r.Unregister(counter) {
		t.Fatal("not removed")
	}
	families, err = r.Gather()
	if err != nil || len(families) != 0 {
		t.Fatal("leak")
	}
}
```

</details>
