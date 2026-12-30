# 08 · 身份认证、令牌用途与撤销

> 初次调研以 v0.2.0 为基线。后续范围见[实现设计](implementation.md)，当前代码与验收见[评审入口](README.md)。

**建议先在消费方验证 `authn` 的最小契约，暂不发布通用签发器。** Nora 有两类令牌，用户中心处理登录、刷新和委托，Runtime 校验限定 Agent 的调用凭据及旧执行者的隔离回执。它们需要相同的身份校验纪律，但用途、有效期和撤销机制不同。优先把策略边界和失败测试统一，产品继续决定谁能签发、哪些操作可以执行。

## 旧包与真实调用

| GoUtils v1.3.0 位置 | 已有能力 | 迁移决定 |
| --- | --- | --- |
| `pkg/authn/authn.go:12–48` | IToken、Authenticator 把签发、解析、销毁与释放放在一起，另有 bcrypt 封装 | 仅验证的服务不应拿到签发能力。密码存储仍由用户中心的 PasswordHasher 负责，见 Nora `internal/usercenter/auth/password.go:19–43` |
| `pkg/authn/jwt/jwt.go:119–143,167–205,208–317`、`token.go:5–27` | 实例选项、签名方法限制、强制到期时间、可选撤销存储、Bearer 返回结构。实现耦合 Kratos 和本地化 | 实例化及强制到期可复用为契约。协议响应、翻译和服务端错误独立，见[错误分类](01-errors.md) |
| `pkg/authn/jwt/store.go:8–19`、`pkg/authn/jwt/store/redis/redis.go:26–79` | Storer 位于 jwt 包，Redis 子包建立客户端，按前缀和完整令牌生成键。未配置存储时 callStore 跳过操作 | 新方案以发行方、用途、令牌 ID 隔离记录。撤销必需时，缺少存储应在启动时失败。Redis 客户端由装配层持有，见[中间件](07-middleware.md) |
| `pkg/token/token.go:43–120,124–158,161–227` | 全局配置、完整自定义声明、显式密钥验证、Gin 和 gRPC 请求提取。格式错误分支会把原请求头写入错误 | Nora 的直接非测试导入仅 `internal/runtime/auth/credentials.go:147–156`，调用 ParseWithKey。替换时不引入 Gin、gRPC 或全局 Init。只返回安全错误分类 |
| `pkg/options/jwt_options.go:14–63`、`authentication_options.go:9–35` | JWT 参数对象与客户端 CA 文件参数。后者的 Validate 为空 | 旧 `jwt.key` 在迁移期由入口显式保护，不输出到帮助和诊断。新配置使用密钥引用。证书链校验、客户端证书要求和主体映射分别交给 TLS 层与产品，见[HTTP 接入](02-http.md) |

GoUtils 的 JWTOptions 默认方法与两个旧签发实现的默认值不同。Nora `cmd/na-usercenter/app/server.go:64–70` 将选项交给自己的 JWTTokenIssuer。新入口要从现网配置逐项映射，不能依靠任一库的默认值推导兼容性。

## 候选契约与处理顺序

拟用独立测试替身验证以下签名。只有两个消费者通过相同契约且需要长期独立版本管理时，才考虑将共同部分移入 `gobase/authn`。

```text
type Principal struct {
    Issuer, Subject, Purpose, TokenID string
    ExpiresAt time.Time
}

type Verifier interface {
    Verify(context.Context, string) (Principal, error)
}

type Revocations interface {
    Revoked(ctx context.Context, issuer, purpose, id string) (bool, error)
    Revoke(ctx context.Context, issuer, purpose, id string, until time.Time) error
}
```

1. 在入口按可信路由选定验证器。每个实例绑定预期发行方、受众规则、用途、允许的签名方法和撤销要求。使用维护中的 JWT 库校验签名和时间声明，禁止把尚未验证的资料作为可信身份或配置。参考 [RFC 8725 第 3 节](https://www.rfc-editor.org/rfc/rfc8725.html#section-3)。
2. 本契约要求非空主体、有效的到期时间，且到达截止点即失效。验证启用时间、发行方、用途和受众。Runtime 现有 `agent:<UID>` 单受众校验、动作、角色、版本与回执绑定保留在产品，见 `internal/runtime/auth/credentials.go:59–144,158–175`。用户中心现有签发字段见 `internal/usercenter/auth/jwt.go:210–226`，没有填充 aud。新增受众前先升级签发端，存量使用单独限时兼容规则，不可将 Runtime 规则直接套给用户凭据。声明语义见 [RFC 7519 第 4.1 节](https://www.rfc-editor.org/rfc/rfc7519.html#section-4.1)。
3. 需要即时撤销的用途必须带唯一 ID。TokenID 来自验证后的 JTI，撤销只用验证结果中的发行方、用途、ID 和到期时间。禁用撤销时可省略 ID。Principal 只是公共投影，Runtime 保留含作用域和角色的产品强类型验证结果，不再次解析原令牌。先验有效性，再用调用者上下文限时查询。命中撤销记录拒绝认证，依赖故障拒绝继续且返回可区分的不可用错误。只保存撤销标识到有效期结束。借入的存储不由 Verifier 关闭。无需即时撤销的用途必须由产品显式选择。
4. 失败返回零值 Principal。缺少或无效凭据由入口按协议处理，撤销存储不可用不可宣称退出登录成功。Nora `internal/usercenter/auth/jwt.go:152–208` 的 VerifyToken 可返回存储错误，RevokeToken 目前统一忽略验证失败。迁移前区分“已过期、已撤销”和“撤销状态未知”。只在外层记录稳定原因码，遵循 [RFC 6750 错误语义](https://www.rfc-editor.org/rfc/rfc6750.html#section-3.1)和 [OWASP 日志排除项](https://cheatsheetseries.owasp.org/cheatsheets/Logging_Cheat_Sheet.html#data-to-exclude)。
5. 用户是否启用、刷新与委托策略、API Key、临时操作授权保留在产品。Nora `internal/usercenter/biz/auth.go:114–155` 明确拒绝用刷新令牌作普通请求。身份通过后还需[独立授权](09-authorization.md)。

## 验证与回退

**已实测**　Linux amd64，Go 1.27.5，GoUtils 归档 6fceabd 执行以下命令，5 个测试均通过。所用测试数据均由测试程序生成。

```bash
# GoUtils
go test -mod=readonly -race -count=1 ./pkg/authn/jwt ./pkg/token -run '^Test(SignWithoutSigningKeyFails|ParseClaimsRequiresExpiry|DestroyValidTokenStoresIt|ParseRejectsTokenWithoutExp|SignWithClaimsDoesNotMutateInput)$'
```

独立内存原型另跑两轮竞态测试。复现时以已完成底层验证的合成声明为输入，固定当前时间为 10、到期时间为 20、用途为 access、发行方 A、受众 service，主体与令牌 ID 均非空。逐行只改变表中一项。检查结果和假存储调用次数。

| 变体 | 结果 | 查询次数 |
| --- | --- | ---: |
| 全部匹配 | 通过 | 1 |
| 刷新用途、错误发行方、空主体、其他受众、缺到期时间、到期等于当前时间、空 ID | 逐项拒绝 | 0 |
| 存储缺失、存储报错 | 均不可用 | 分别 0、1 |
| 已撤销 | 拒绝 | 1 |
| 进入前取消、查询期间取消 | 均返回取消 | 分别 0、1 |

13 个分支均符合预期。实验只验证决策顺序，并未实现候选包。未连接 Redis、PostgreSQL 或真实身份服务。Nora 的刷新流程先校验后写撤销记录，见 `internal/usercenter/auth/jwt.go:110–135` 与 `internal/usercenter/store/postgres/store.go:351–362`。现有顺序测试不能证明并发刷新只有一方成功，需另验原子消费、故障恢复及重复请求语义。

**评审项**　确认各用途的受众、撤销强度、存量最大寿命和停止兼容时间。先旁路比较新旧验证结果，只统计按用途汇总的差异，不双写撤销库。若发生新增放行、凭据内容外泄或撤销状态不明，暂停切换，回到已验证的同用途验证器，继续保留已写撤销记录。不得回退到宽松的跨用途校验。

<details>
<summary>独立复现实验（临时 Go 测试）</summary>

只依赖标准库，使用固定时钟与模拟撤销查询。原型有意省去令牌解码，不验证签发器。下方实验与现有仓库的回归测试分开运行。将代码保存为仓库外的 `identity_test.go`。在 GoUtils 6fceabd 模块根目录运行，将 `PROBE_DIR` 设为该文件所在目录的绝对路径。依赖已缓存时可离线执行。

```bash
GOWORK=off GOPROXY=off go test -mod=readonly -race -count=2 -v "$PROBE_DIR/identity_test.go"
```

```go
package probe

import (
	"context"
	"errors"
	"testing"
)

var denied = errors.New("denied")
var offline = errors.New("unavailable")

// 只测试验签后的用途和状态检查。
type claims struct {
	purpose, issuer, subject, audience, id string
	expiry                                 int64
}

func gate(ctx context.Context, c claims, now int64, check func(string) (bool, error)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.purpose != "access" || c.issuer != "A" || c.subject == "" || c.audience != "service" || c.expiry <= now || c.id == "" {
		return denied
	}
	if check == nil {
		return offline
	}
	revoked, err := check(c.id)
	if err != nil {
		return offline
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if revoked {
		return denied
	}
	return nil
}
func TestIdentity(t *testing.T) {
	valid := claims{"access", "A", "person", "service", "i1", 20}
	for _, row := range []struct {
		key   string
		want  error
		calls int
	}{
		{"valid", nil, 1},
		{"refresh", denied, 0},
		{"issuer", denied, 0},
		{"subject", denied, 0},
		{"aud", denied, 0},
		{"no-exp", denied, 0},
		{"expired", denied, 0},
		{"no-id", denied, 0},
		{"nil-store", offline, 0},
		{"store-error", offline, 1},
		{"revoked", denied, 1},
		{"cancelled", context.Canceled, 0},
		{"cancel-during", context.Canceled, 1},
	} {
		t.Run(row.key, func(t *testing.T) {
			c := valid
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			calls := 0
			check := func(string) (bool, error) {
				calls++
				switch row.key {
				case "store-error":
					return false, offline
				case "cancel-during":
					cancel()
				}
				return row.key == "revoked", nil
			}
			switch row.key {
			case "refresh":
				c.purpose = "refresh"
			case "issuer":
				c.issuer = "B"
			case "subject":
				c.subject = ""
			case "aud":
				c.audience = "other"
			case "no-exp":
				c.expiry = 0
			case "expired":
				c.expiry = 10
			case "no-id":
				c.id = ""
			case "nil-store":
				check = nil
			case "cancelled":
				cancel()
			}
			if got := gate(ctx, c, 10, check); !errors.Is(got, row.want) || calls != row.calls {
				t.Fatal(got, calls)
			}
		})
	}
}
```

</details>
