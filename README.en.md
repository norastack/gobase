# gobase

[Invar templates](invar/README.md) · [Code map](docs/codemap/README.md) · [中文](README.md) · [API stability](docs/stability.md) · [Contributing](CONTRIBUTING.md) · [Security](SECURITY.md) · [MIT](LICENSE)

Go libraries for command-line tools and long-running services. Import the packages you need. The Go language baseline is 1.26. Use a patched toolchain. Repository access is currently required.

The v0.4.0 module includes optional Invar templates for services and one-shot commands. Go packages and dependencies are unchanged from v0.3.0.

## Run a small program with v0.4.0

In a new directory with repository access configured, install the released health package.

```bash
go mod init example.org/healthcheck
go get github.com/norastack/gobase/health@v0.4.0
```

Save this as `main.go` and run `go run .`. The example uses an in-memory HTTP recorder and opens no ports.

```go
package main

import (
    "context"
    "fmt"
    "net/http/httptest"

    "github.com/norastack/gobase/health"
)

func main() {
    probes, err := health.New(health.Config{})
    if err != nil {
        panic(err)
    }
    defer probes.Stop(context.Background())
    check := func() {
        w := httptest.NewRecorder()
        probes.ServeHTTP(w, httptest.NewRequest("GET", "/readyz", nil))
        fmt.Println(w.Code)
    }
    check()
    probes.SetReady(true)
    check()
    probes.Drain()
    check()
}
```

Expected output is 503, 200 and 503 on separate lines. A service should advertise readiness only after required dependencies are available. Withdraw readiness before releasing resources.

## Explore the library

The [package index](docs/goutils/README.md) covers 43 packages introduced in v0.3.0. Check their [stability levels](docs/stability.md) before adopting them. Run the examples from the module root.

```bash
go test -race -v ./examples/protected ./examples/lifecycle
```

- [Protected HTTP endpoint](examples/protected/README.md) exercises authentication, policy decisions, revocation, metrics and graceful drain with synthetic data.
- [Service lifecycle](examples/lifecycle/README.md) covers registration rollback, delayed success, failed policy refresh and shutdown.
- [SQL pools](sqlpool/README.md), [tenant-scoped repositories](store/gorm/README.md) and [leases](distlock/README.md) keep transaction scope and resource ownership explicit. A lease alone cannot authorize writes to a different system.
- [Logging](log/README.md), [metrics](metrics/README.md) and [tracing](telemetry/README.md) can be used independently. Avoid secrets in messages, labels, traces and errors.

Use `GOWORK=off` for development. Full tests require a C compiler. The optional local Docker checks create disposable instances. Never point backend tests at production. For upgrade guidance see the [migration notes](docs/goutils/migration.md) and [changelog](CHANGELOG.md).
