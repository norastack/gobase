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
