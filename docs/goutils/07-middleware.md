# 07 · 中间件客户端按实际接入拆分

> 初次调研以 v0.2.0 为基线。后续范围见[实现设计](implementation.md)，当前代码与验收见[评审入口](README.md)。

**建议先修订接入契约，暂不发行六个客户端。** 对同一种后端有两个独立使用场景、相同的失败模式和可运行的验收环境后，才提取对应的小包。SQL 见 [04](04-sqlpool.md)，租约另见 [06](06-distlock.md)。下列 API 均为候选，尚未对真实服务发起请求。

## 消费依据

Nora `a283c2e` 的 go.mod 在 193–213 行包含 Redis、Kafka、MongoDB 相关间接依赖。非测试 Go 源码未发现对这些客户端或 Consul、Polaris SDK 的直接导入。不能按 go.mod 判定已部署。etcd 例外，`pkg/apiserver/storage/options/etcd_client.go:128–184` 有真实客户端构造与后台健康检查，controlplane `6825c5c` 的 `storage/storage.go:124–159` 已封装存储客户端、部分失败清理与限时检查。

GoUtils 归档 `6fceabd` 的 `pkg/options` 在 Linux amd64、Go 1.27.5 下由 `go list -deps` 统计，共有 450 个非标准库包（含自身）。因此不建议把六套 SDK 放入同一 options 包。下列源码路径均从 GoUtils 根目录起算，相关生产文件与 v1.3.0 相同。

## 六项候选决策

### Redis · 放在首个缓存消费方验证

`pkg/options/redis_options.go:33–61,82–107` 处理连接池、重试、超时和跟踪钩子，Validate 会改写原值。`pkg/db/redis.go:26–50` 使用后台上下文 Ping，失败时已经尝试关闭客户端。

候选 `redisclient.Open(ctx, cfg) (*redis.Client, error)`。复用 go-redis 原生参数，在副本补默认值并保留显式禁用重试的选项。启动探测必须继承父期限，失败释放已建资源。成功交还原生实例。跟踪接入由上层选择。键空间、失效、分布式锁和重试的业务幂等性由产品定义。验收要包含连接拒绝、连接池用尽、调用取消、可选缓存故障后主服务是否仍可接单。单节点和集群分别验证，不预先统一返回类型。

### MongoDB · 优先解决初始化和报错中的凭据边界

`pkg/options/mongo_options.go:50–90,110–157` 的 URI 校验错误会拼入原输入。Connect 成功而 Ping 失败时直接返回，未在该函数里调用 Disconnect。旧版还将数据库名、集合名和连接混在同一选项中。

候选 `mongoclient.Open(ctx, cfg) (*mongo.Client, error)`。数据库/集合选择留给业务，认证库在凭据配置中单独定义。厂商 SDK 大版本确定后才固化公开类型。连接、选主和 Ping 使用启动预算，失败清理用独立、有上限的上下文，保留安全错误类别和阶段。对 URI、查询参数及驱动错误执行合成标记测试，错误字符串和日志均不回显原文。验收加入启动时无可用主节点、清理时原请求已取消的场景。

### etcd · 对齐存储和发现的职责

`pkg/options/etcd_options.go:22–62` 只有端点、超时、TLS、凭据和 flags。`pkg/server/kratos_server.go:73–90` 实际创建了客户端，构造异常会 panic，且注册器返回值未明确传递底层客户端的关闭权。

Nora 仍自行管理 API Server 存储。其 etcd_client.go:128–159 注入客户端证书、CA 与指标，controlplane 的 storage.Config 尚无对应证书字段。待证书、前缀、指标与关闭行为对齐再评估迁移。若普通服务需要发现，候选 `NewRegistrar(client *clientv3.Client, cfg) (registry.Registrar, error)` 放到框架适配层。外部注入的客户端由调用方关闭，注册器只负责自身续约和撤销。分别验证空白端点、首次注册失败、租约丢失、撤销超时和共享客户端仍可供其他使用方操作。不要用存储库健康检查结果代替注册成功信号。

### Kafka · 先定交付语义

`pkg/options/kafka_options.go:184–248,302–382` 既有读写配置，文件内只提供 Writer 构造。默认异步，RequiredAcks 虽有字段和 flag，却没有写入实际 WriterConfig。Validate 对认证机制做大小写折叠，GetMechanism 只识别全大写或全小写。

候选 `kafkaclient.NewWriter(cfg) (*kafka.Writer, error)` 和 `NewReader(cfg) (*kafka.Reader, error)` 分开评审。先统一枚举值再校验并传入 SDK。显式确定同步确认、异步完成回调、最大批次和停机排空预算。构造返回成功不能证明 broker 可用。Reader 用可选分区值区分未设置和分区 0，拒绝与消费组同时设置。并行消费按分区追踪连续完成位置，不能只看最大已完成 offset。参见 [kafka-go CommitMessages](https://pkg.go.dev/github.com/segmentio/kafka-go#Reader.CommitMessages)。

验收模拟发送结果不明、异步回调失败、同分区乱序完成、重平衡和进程中途退出。幂等写、死信、补偿和位点恢复由产品决定。旧版未透传确认配置，升级前必须比较实际对象，而非仅比较配置文本。

### Consul · 框架按需集成

`pkg/options/consul_options.go:19–40` 的 Validate 为空。`pkg/server/kratos_server.go:92–106` 构造客户端并显式关闭了该注册器的内置健康检查。候选 `NewRegistrar(client *api.Client, cfg) (registry.Registrar, error)`，借用客户端。配置校验覆盖地址、协议和探针来源。上线前演练探针失败后实例是否退出发现列表、重复注销和注册失败的资源回收。健康检查由平台或注册器中的一方明确承担。不能仅凭进程监听成功推断实例已可发现。

### Polaris · 保留在项目配置

`pkg/options/polaris_options.go:10–36` 暴露地址及读写超时，Validate 为空，未确定 SDK 构造和销毁契约。只建议先在消费方定义 `Config.Validate() error`，检查地址与正超时。待确定服务发现或路由用途、实例命名空间、SDK 的订阅停止方法和真实回归环境后再定接口。不得从三个字段推断已具备热更新和故障转移能力。

## 试验、验收和回退

**已验证。** 仅使用当前归档中已有的构造器与配置对象，未连接任何 broker、数据库或注册中心。下方实验的第一项测试通过表示复现旧行为，不代表旧行为应保留。

| 探针 | 实际观察 |
| --- | --- |
| Kafka | 配置默认要求 1，构造出的 Writer 为 RequireAll。使用混合大小写 Plain 时 Validate 放行而机制为空。对照模型显式映射后得到 RequireOne，规范化后机制非空。核对 `kafka-go@v0.4.48/writer.go:499–511` 可见旧构造器的零值回退 |
| MongoDB | 使用合成的非法 URI，错误中仍可找到输入标记 |
| Redis | 读超时 3 秒、写和池超时为 0，Validate 后原对象变成写 3 秒、池 4 秒 |
| etcd / Consul / Polaris | 分别提交空白端点列表元素、非法 scheme、负读超时，三个旧 Validate 均未报错 |

**待验证。** 每个后端需在选定版本上验证依赖图、并发关闭、取消和超时、非敏感诊断、资源所有权。先在隔离环境用可注入工厂复测启动失败，再运行真实客户端集成。客户端只在需要时初始化，使用 [app.Lifecycle](../../app/lifecycle.go) 管理有明确所有者的资源。共享依赖由创建者最后关。回退按单一使用方切换，先排空再撤销旧连接。消息客户端在切换前另核对位点与业务回执，禁止双写生产消息。涉及注册器的实现与对应服务框架评审合并，避免两个团队维护同一套状态。

**待审决定。** 确认首个真实后端及由谁承担升级。若所有业务仅依赖已有的上游客户端并无重复的初始化失败模式，本设计以验收清单交付即可。

<details>
<summary>展开独立实验与复跑方式</summary>

在 GoUtils v1.3.0 根目录，使用 Go 1.27.5，把下面的完整片段另存到仓库外的临时目录。令 `PROBE` 指向该文件的绝对路径，文件名为 `middleware_test.go`。依赖已缓存的环境可执行 `GOWORK=off GOPROXY=off go test -mod=readonly -race -count=1 -v "$PROBE"`。实验仅用于复核设计依据，不是可安装组件。

```go
package probe

import (
	"github.com/LiangNing7/goutils/pkg/options"
	"github.com/segmentio/kafka-go"
	"strings"
	"testing"
	"time"
)

func TestAdapters(t *testing.T) {
	k := options.NewKafkaOptions()
	k.Brokers = []string{"unit.invalid:9092"}
	k.Topic = "test"
	w, e := k.Writer()
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	if k.WriterOptions.RequiredAcks != 1 || w.RequiredAcks != kafka.RequireAll {
		t.Fatal("mapping changed")
	}
	k.TLSOptions.UseTLS = true
	k.SASLMechanism = "Plain"
	if len(k.Validate()) != 0 {
		t.Fatal("validate rejected mixed case")
	}
	m, e := k.GetMechanism()
	if e != nil || m != nil {
		t.Fatal("mechanism changed")
	}
	o := options.NewMongoOptions()
	o.URL = "invalid-SYNTHETIC"
	if !strings.Contains(o.Validate()[0].Error(), "SYNTHETIC") {
		t.Fatal("URI behavior changed")
	}
	r := options.NewRedisOptions()
	r.ReadTimeout = 3 * time.Second
	r.WriteTimeout = 0
	r.Validate()
	if r.PoolTimeout != 4*time.Second || r.WriteTimeout != 3*time.Second {
		t.Fatal(r.PoolTimeout)
	}
	a := options.NewEtcdOptions()
	a.Endpoints = []string{""}
	b := options.NewConsulOptions()
	b.Scheme = "bad"
	c := options.NewPolarisOptions()
	c.ReadTimeout = -1
	if len(a.Validate())+len(b.Validate())+len(c.Validate()) != 0 {
		t.Fatal("validation changed")
	}
	t.Log("6 configuration probes reproduced")
}

func TestConfigMapping(t *testing.T) {
	k := options.NewKafkaOptions()
	k.TLSOptions.UseTLS = true
	k.SASLMechanism = strings.ToLower("Plain")
	if m, e := k.GetMechanism(); e != nil || m == nil {
		t.Fatal("normalized mechanism absent")
	}
	w := &kafka.Writer{RequiredAcks: kafka.RequiredAcks(k.WriterOptions.RequiredAcks)}
	if w.RequiredAcks != kafka.RequireOne {
		t.Fatal(w.RequiredAcks)
	}
}
```

</details>
