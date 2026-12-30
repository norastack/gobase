"""Install the committed Go tree through a temporary file proxy, without replace."""
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile

from release import CANDIDATE, git

module = "github.com/norastack/gobase"
version = sys.argv[1] if len(sys.argv) == 2 else "v0.0.0"
if not CANDIDATE.fullmatch(version):
    sys.exit("expected a release version")
if git("status", "--porcelain"):
    sys.exit("commit the tested files before verifying the module archive")

with tempfile.TemporaryDirectory() as work:
    root = Path(work)
    proxy = root / "proxy"
    cache = Path(subprocess.check_output(["go", "env", "GOMODCACHE"], text=True).strip())
    dest = proxy / module / "@v"
    dest.mkdir(parents=True)
    (dest / (version + ".mod")).write_bytes(subprocess.check_output(["git","show","HEAD:go.mod"]))
    (dest / (version + ".info")).write_text(json.dumps({"Version":version, "Time":git("log","-1","--format=%cI")}))
    (dest / "list").write_text(version+"\n")
    subprocess.run(["git","archive","--format=zip",f"--prefix={module}@{version}/",
                    "-o",dest / (version + ".zip"),"HEAD"],check=True)
    env = dict(os.environ, GOWORK="off", GOMODCACHE=str(root/"modcache"),
               GOPROXY=proxy.as_uri()+","+(cache/"cache/download").as_uri(),
               GOPRIVATE="", GONOPROXY="none", GONOSUMDB=module)
    def run(*args):
        return subprocess.check_output(args,cwd=root,env=env,text=True)

    run("go","mod","init","example.org/consumer")
    (root/"main.go").write_text('''package main
import "github.com/norastack/gobase/log"
func main(){
 l, err := log.New(log.NewConfig("probe"))
 if err != nil {panic(err)}
 l.Infow("ready", "token", "SYNTHETIC")
 if err=l.Close();err!=nil{panic(err)}
}
''')
    run("go","get",f"{module}/log@{version}")
    run("go","build","-mod=readonly","-o","app",".")
    modules = run("go","version","-m","app")
    print(modules)
    deps = {p[1]:p[2] for line in modules.splitlines() if (p:=line.split()) and p[0]=="dep"}
    if set(deps) != {module,"go.uber.org/zap","go.uber.org/multierr"} or deps[module] != version:
        sys.exit("unexpected core dependency or module version")
    event = json.loads(run("./app"))
    if event["token"]!="[REDACTED]" or event["schema_version"]!=1:
        sys.exit("unexpected log contract")
    print("Local module installation passed", version, git("rev-parse","HEAD"))

    # Build the CLI in a second module so a dependency on the log package
    # cannot be hidden by the imports of the first program.
    root = root / "cli"
    root.mkdir()
    run("go", "mod", "init", "example.org/cli")
    (root / "main.go").write_text('''package main
import (
    "fmt"
    "github.com/norastack/gobase/app"
    "github.com/spf13/cobra"
    "github.com/spf13/pflag"
)
func main() {
    var port int
    cmd, err := app.New(app.Config{
        Use: "probe", NoConfig: true,
        Options: app.FlagsFunc(func(fs *pflag.FlagSet) {
            fs.IntVar(&port, "port", 80, "port")
        }),
        RunE: func(*cobra.Command, []string) error { fmt.Println(port); return nil },
    })
    if err != nil { panic(err) }
    if err := cmd.Execute(); err != nil { panic(err) }
}
''')
    run("go", "get", f"{module}/app@{version}")
    run("go", "build", "-mod=readonly", "-o", "cli", ".")
    env["PROBE_PORT"] = "9000"
    if run("./cli").strip() != "9000" or run("./cli", "--port=0").strip() != "0":
        sys.exit("unexpected CLI configuration precedence")
    modules = run("go", "version", "-m", "cli")
    deps = {p[1]: p[2] for line in modules.splitlines() if (p := line.split()) and p[0] == "dep"}
    if deps.get(module) != version or any(name.startswith(("go.uber.org/zap", "k8s.io/", "gorm.io/")) for name in deps):
        sys.exit("unexpected CLI dependency or module version")
    print("CLI module installation passed", version, git("rev-parse", "HEAD"))

    # Probes can be mounted without importing a CLI or Kubernetes framework.
    root = Path(work) / "health"
    root.mkdir()
    run("go", "mod", "init", "example.org/health")
    (root / "main.go").write_text('''package main
import (
    "context"
    "net/http/httptest"
    "github.com/norastack/gobase/health"
)
func main() {
    s, err := health.New(health.Config{})
    if err != nil { panic(err) }
    defer s.Stop(context.Background())
    s.SetReady(true)
    rr := httptest.NewRecorder()
    s.ServeHTTP(rr, httptest.NewRequest("GET", "/readyz", nil))
    if rr.Code != 200 { panic(rr.Code) }
}
''')
    run("go", "get", f"{module}/health@{version}")
    run("go", "build", "-mod=readonly", "-o", "probe", ".")
    run("./probe")
    modules = run("go", "version", "-m", "probe")
    deps = {p[1]: p[2] for line in modules.splitlines() if (p := line.split()) and p[0] == "dep"}
    if deps != {module: version}:
        sys.exit("health must only depend on the standard library")
    print("Health module installation passed", version, git("rev-parse", "HEAD"))

    # Verify the lightweight packages before adding any optional SDKs.
    root = Path(work) / "core"
    root.mkdir()
    run("go", "mod", "init", "example.org/core")
    core = (
        "atomicfile", "authn", "authz", "distlock", "errorsx", "errorsx/httperror",
        "distlock/sql", "filex", "httpapi", "httpclient", "httpserver", "i18n",
        "netx", "pagination", "ptr", "retry", "sqlpool", "store", "stringsx",
        "structx", "validation", "version",
    )
    run("go", "get", *(f"{module}/{path}@{version}" for path in core))
    (root / "main.go").write_text('''package main
import (
    "context"
    "fmt"
    "github.com/norastack/gobase/authn"
    "github.com/norastack/gobase/authz"
    "github.com/norastack/gobase/netx"
    "github.com/norastack/gobase/retry"
)
func main() {
    if _, err := authn.Bearer("Bearer sample"); err != nil { panic(err) }
    if _, err := authz.New(authz.Policy{Version: 1}); err != nil { panic(err) }
    if err := retry.Do(context.Background(), retry.Policy{MaxAttempts: 1},
        func(context.Context) error { return nil }); err != nil { panic(err) }
    address, err := netx.DialAddress("::1", 443)
    if err != nil { panic(err) }
    fmt.Println(address)
}
''')
    run("go", "build", "-mod=readonly", "-o", "core", ".")
    if run("./core").strip() != "[::1]:443":
        sys.exit("unexpected core package behavior")

    def imports(*paths):
        # Inspect each compiled import graph. A dependency shared by two
        # programs may be in go.mod without belonging to both import graphs.
        entries = run("go", "list", "-mod=readonly", "-deps", "-f",
                      "{{if .Module}}{{.Module.Path}} {{.Module.Version}}{{end}}",
                      *(f"{module}/{path}" for path in paths))
        graph = dict(line.split() for line in entries.splitlines() if line.strip())
        if graph.get(module) != version:
            sys.exit(f"incorrect installed module in {paths}")
        return set(graph)

    if imports(*core) != {module}:
        sys.exit("lightweight packages must only import the standard library and gobase")
    print("Core module installation passed", version, git("rev-parse", "HEAD"))

    root = Path(work) / "adapters"
    root.mkdir()
    run("go", "mod", "init", "example.org/adapters")
    # These are SDK boundaries, not a whitelist of every indirect dependency.
    sdk = {
        "cobra": "github.com/spf13/cobra",
        "cron": "github.com/robfig/cron/v3",
        "gateway": "github.com/grpc-ecosystem/grpc-gateway/v2",
        "gorm": "gorm.io/gorm",
        "grpc": "google.golang.org/grpc",
        "jwt": "github.com/golang-jwt/jwt/v5",
        "mysql": "github.com/go-sql-driver/mysql",
        "otel": "go.opentelemetry.io/otel/sdk",
        "otlp": "go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc",
        "postgres": "github.com/jackc/pgx/v5",
        "prometheus": "github.com/prometheus/client_golang",
        "redis": "github.com/redis/go-redis/v9",
        "mongo": "go.mongodb.org/mongo-driver/v2",
        "etcd": "go.etcd.io/etcd/client/v3",
        "consul": "github.com/hashicorp/consul/api",
        "kafka": "github.com/segmentio/kafka-go",
        "kubernetes": "k8s.io/component-base",
        "klog": "k8s.io/klog/v2",
        "kratos": "github.com/go-kratos/kratos/v2",
        "logr": "github.com/go-logr/logr",
        "otelzap": "go.opentelemetry.io/contrib/bridges/otelzap",
        "pflag": "github.com/spf13/pflag",
        "semver": "golang.org/x/mod",
        "uuid": "github.com/google/uuid",
        "viper": "github.com/spf13/viper",
        "zap": "go.uber.org/zap",
    }
    adapters = {
        "app/health": {"pflag"},
        "app/k8s": {"kubernetes", "klog", "logr", "cobra", "pflag", "viper"},
        "app/kratos": {"kratos"},
        "app/logging": {"pflag", "zap"},
        "authn/jwt": {"jwt", "uuid"},
        "authn/redis": {"redis"},
        "cli": {"cobra", "pflag"},
        "consulclient": {"consul", "kratos"},
        "distlock/redis": {"redis"},
        "errorsx/grpcerror": {"grpc"},
        "etcdclient": {"etcd", "gateway", "grpc", "kratos", "zap"},
        "grpcgateway": {"gateway", "grpc"},
        "grpcserver": {"grpc"},
        "id": {"uuid"},
        "kafkaclient": {"kafka"},
        "log/gorm": {"gorm", "zap"},
        "log/klog": {"klog", "logr", "zap"},
        "log/kratos": {"kratos", "zap"},
        "log/logr": {"logr", "zap"},
        "log/otel": {"logr", "otelzap", "zap"},
        "log/pflag": {"pflag", "zap"},
        "log/store": {"zap"},
        "metrics": {"prometheus"},
        "mongoclient": {"mongo"},
        "redisclient": {"redis"},
        "schedule": {"cron"},
        "semver": {"semver"},
        "sqlpool/mysql": {"mysql"},
        "sqlpool/postgres": {"postgres"},
        "store/gorm": {"gorm"},
        "telemetry": {"otel", "logr", "uuid"},
        "telemetry/otlpgrpc": {"otel", "otlp", "grpc", "gateway", "logr", "uuid"},
    }
    source_packages = subprocess.check_output([
        "go", "list", "-mod=readonly", "-f",
        "{{if .GoFiles}}{{.ImportPath}}{{end}}", "./...",
    ], text=True).split()
    covered = {"app", "health", "log", *core, *adapters}
    # Go's internal visibility rule prevents external installation even
    # when a public package uses the helper.
    public = {path.removeprefix(module + "/") for path in source_packages
              if "internal" not in path.split("/")}
    missing = public - covered
    if missing:
        sys.exit(f"add independent installation checks for {sorted(missing)}")
    run("go", "get", *(f"{module}/{path}@{version}" for path in adapters))
    run("go", "build", "-mod=readonly", *(f"{module}/{path}" for path in adapters))
    for path, expected in adapters.items():
        graph = imports(path)
        actual = {name for name, dependency in sdk.items() if dependency in graph}
        if actual != expected:
            sys.exit(f"{path} imported SDKs {sorted(actual)}, expected {sorted(expected)}")
    print("Adapter module installation passed", version, git("rev-parse", "HEAD"))
