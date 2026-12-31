"""Exercise the exported pack from an isolated consumer. Run on Linux with Invar."""
import http.client
import json
import os
from pathlib import Path
import shutil
import socket
import subprocess
import tempfile
import time

ROOT = Path(__file__).resolve().parents[1]
MODULE = "github.com/norastack/gobase"
PACK = "gobase/cmd-app"


def check(condition, message):
    if not condition:
        raise RuntimeError(message)


def exercise(service, once, env, cwd):
    def invoke(*args, code):
        result = subprocess.run(args, cwd=cwd, env=env, timeout=10, capture_output=True, text=True)
        check(result.returncode == code, f"{args} returned {result.returncode}: {result.stderr}")
        return result

    check(invoke(once, "--message=done", code=0).stdout == "done\n", "unexpected stdout")
    bad = invoke(once, "--message=", code=2)
    check(not bad.stdout and "message" in bad.stderr, "expected a usage diagnostic on stderr")
    with socket.socket() as listener:
        listener.bind(("127.0.0.1", 0))
        host, port = listener.getsockname()
        arg = f"--health.check-address={host}:{port}"
        listener.listen()
        check(invoke(service, arg, code=1).stderr, "missing bind failure")
    proc = subprocess.Popen([service, arg], cwd=cwd, env=env, stdout=subprocess.PIPE, text=True)
    try:
        deadline = time.monotonic() + 10
        while time.monotonic() < deadline:
            check(proc.poll() is None, "service exited before readiness")
            conn = http.client.HTTPConnection(host, port, timeout=1)
            try:
                conn.request("GET", "/readyz")
                if conn.getresponse().status == 200:
                    break
            except ConnectionRefusedError:
                pass
            finally:
                conn.close()
            time.sleep(0.05)
        else:
            raise RuntimeError("readiness timed out")
        proc.terminate()
        proc.communicate(timeout=10)
        check(proc.returncode == 0, f"SIGTERM exit {proc.returncode}")
    finally:
        if proc.poll() is None:
            proc.kill()
            proc.wait()
    with socket.socket() as listener:
        listener.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        listener.bind((host, port))


def verify(directory):
    env = dict(os.environ, GOWORK="off", INVAR_WORK=str(directory / "invar.work"),
               INVAR_CACHE=str(directory / "cache"))
    for key in tuple(env):
        if key.startswith(("DEMO_", "ONCE_")):
            del env[key]

    def run(*args):
        return subprocess.check_output(args, cwd=directory, env=env, text=True, timeout=90)

    target = directory / ".invar"
    target.mkdir()
    shutil.copy(ROOT / "invar/dependencies.example.yaml", target / "dependencies.yaml")
    (directory / "invar.work").write_text(json.dumps({
        "apiVersion": "invar.dev/v1alpha1", "kind": "Workspace",
        "spec": {"replace": {"gobase": str(ROOT / "invar")}},
    }))
    run("go", "mod", "init", "example.org/consumer")
    run("go", "mod", "edit", f"-require={MODULE}@v0.4.0", f"-replace={MODULE}={ROOT}")
    shutil.copy(ROOT / "go.sum", directory)
    run("invar", "pack", "test", PACK)
    run("invar", "convention", "gobase/app", "-p", "lifecycle")
    bad = subprocess.run(["invar", "new", PACK, "-p", "binary=../escape", "--dry-run"],
                         cwd=directory, env=env, capture_output=True, text=True, timeout=10)
    check(bad.returncode != 0 and "binary" in bad.stderr, "expected binary validation")
    for binary, variant in (("demo", "daemon-two-phase"), ("once", "oneshot-command")):
        args = ("invar", "new", PACK, "--variant", variant, "-p", f"binary={binary}")
        plan = json.loads(run(*args, "--dry-run", "-o", "json"))
        dest = directory / "cmd" / binary
        check(not dest.exists(), "preview wrote files")
        check(plan["protectedPlumbing"] == [f"cmd/{binary}/main.go"], "unprotected entry")
        run(*args, "--expect-plan", plan["planDigest"])
        main = dest / "main.go"
        wiring = main.read_bytes()
        slot = dest / "work.go"
        edited = slot.read_text() + "\n// consumer edit\n"
        slot.write_text(edited)
        run(*args, "--force")
        check(main.read_bytes() == wiring, "regeneration changed the entrypoint")
        check(slot.read_text() == edited, "regeneration lost consumer changes")
    check(not run("gofmt", "-l", "cmd"), "unformatted template")
    run("go", "test", "-mod=mod", "-count=1", "./...")
    run("go", "build", "-mod=readonly", "-o", "bin/", "./cmd/...")
    exercise(directory / "bin/demo", directory / "bin/once", env, directory)
    print("gobase/cmd-app passed both variants, regeneration, bind failure, readiness and SIGTERM")


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as tmp:
        verify(Path(tmp))
