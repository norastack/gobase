"""Exercise MongoDB elections on an isolated, disposable three-node replica set.

From the module root run python3 -B scripts/failover.py with local Docker,
Go and Python 3.10+. Only Docker exec against freshly created container IDs
can issue cluster management commands. The Go test only observes roles.
"""
from contextlib import ExitStack
import json
import os
from pathlib import Path
import re
import secrets
import signal
import subprocess
import sys
import tempfile
import time

from integration import docker, remove_owned


TEST = "TestReplicaFailover"
LABEL = "io.norastack.gobase.failover"


def remove_run(name):
    # Also handles interruption between network creation and reading its ID.
    selector = f"label={LABEL}={name}"
    # A failed Docker create might have created an object before writing
    # its cidfile. Reconcile only objects carrying this run's random label.
    leftover = docker("container", "ls", "--all", "--no-trunc", "--quiet",
                      "--filter", selector).splitlines()
    if leftover:
        if len(leftover) > 3 or not all(re.fullmatch("[0-9a-f]{64}", cid) for cid in leftover):
            raise RuntimeError("refusing to remove ambiguous containers")
        docker("rm", "-f", "-v", *leftover)
    cid = docker("network", "ls", "--no-trunc", "--quiet", "--filter", selector)
    if cid:
        if not re.fullmatch("[0-9a-f]{64}", cid):
            raise RuntimeError("refusing to remove ambiguous network")
        docker("network", "rm", cid)


def start(stack, work, name, index):
    cidfile = work / f"node{index}.cid"
    stack.callback(remove_owned, cidfile)
    docker("create", "--cidfile", str(cidfile), "--network", name,
           "--network-alias", f"node{index}", "--publish", "127.0.0.1::27017",
           "--label", f"{LABEL}={name}", "--memory", "768m", "--cpus", "1",
           "--pids-limit", "384", "--tmpfs", "/data/db:rw,size=512m",
           "--log-opt", "max-size=8m", "--log-opt", "max-file=1",
           "mongo:8.0", "mongod", "--replSet", name, "--bind_ip_all",
           "--wiredTigerCacheSizeGB", "0.25", "--oplogSize", "64", timeout=180)
    cid = cidfile.read_text().strip()
    if not re.fullmatch("[0-9a-f]{64}", cid):
        raise RuntimeError("invalid container identifier")
    docker("start", cid)
    address = docker("port", cid, "27017/tcp")
    if not re.fullmatch(r"127\.0\.0\.1:[1-9][0-9]{0,4}", address):
        raise RuntimeError("MongoDB did not bind exclusively to loopback")
    return cid, address


def shell(cid, js):
    return docker("exec", cid, "mongosh", "--quiet", "--norc",
                  "mongodb://127.0.0.1:27017/admin?directConnection=true&serverSelectionTimeoutMS=2000",
                  "--eval", js, timeout=20)


def wait_ready(cid):
    deadline = time.monotonic() + 45
    while time.monotonic() < deadline:
        if docker("inspect", "--format", "{{.State.Running}}", cid) != "true":
            raise RuntimeError("mongod exited during startup")
        try:
            shell(cid, "if (!db.runCommand({ping:1}).ok) quit(2)")
            return
        except subprocess.CalledProcessError:
            time.sleep(1)
    raise RuntimeError("mongod did not become ready")


def primary(cid, previous=None):
    deadline = time.monotonic() + 60
    while time.monotonic() < deadline:
        output = shell(cid, "print(JSON.stringify(rs.status().members.map(m =>"
                       " [m._id, m.health === 1 ? m.stateStr : 'DOWN'])))")
        roles = dict(json.loads(output))
        if set(roles) == {0, 1, 2} and sorted(roles.values()) == ["PRIMARY", "SECONDARY", "SECONDARY"]:
            elected = next(i for i, role in roles.items() if role == "PRIMARY")
            if elected != previous:
                return elected
        time.sleep(1)
    raise RuntimeError("replica set did not converge on a new healthy primary")


def verify(name, nodes, elected):
    env = {k: v for k, v in os.environ.items() if not k.startswith("GOBASE_")}
    env["GOWORK"] = "off"
    env["GOBASE_MONGO_FAILOVER"] = json.dumps({"Replica": name, "Nodes": nodes, "Primary": elected})
    result = subprocess.run(
        ["go", "test", "-race", "-mod=readonly", "-json", "-count=1",
         "-timeout=45s", "-run", f"^{TEST}$", "./mongoclient"],
        env=env, text=True, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=300,
    )
    needed = {TEST, *(f"{TEST}/node{i}" for i in range(3))}
    skipped = False
    for line in result.stdout.splitlines():
        try:
            event = json.loads(line)
        except json.JSONDecodeError:
            print(line, file=sys.stderr)
            continue
        if event.get("Action") == "pass":
            needed.discard(event.get("Test"))
        elif event.get("Action") == "skip":
            skipped = True
        elif event.get("Action") == "output":
            print(event["Output"], end="")
    if result.returncode or skipped or needed:
        raise RuntimeError(f"replica probes incomplete, missing={needed}")
    print(f"Verified primary node{elected} and both secondaries", flush=True)


def main():
    if not Path("mongoclient/failover_test.go").is_file():
        raise RuntimeError("run from the gobase module root")
    daemon = os.environ.get("DOCKER_HOST")
    if not daemon or os.environ.get("DOCKER_CONTEXT"):
        daemon = docker("context", "inspect", "--format", "{{.Endpoints.docker.Host}}")
    if not daemon.startswith(("unix://", "npipe://")):
        raise RuntimeError("use a local Docker daemon")
    name = "gobase" + secrets.token_hex(12)
    with tempfile.TemporaryDirectory() as work, ExitStack() as stack:
        stack.callback(remove_run, name)
        print("Starting three disposable MongoDB nodes", flush=True)
        docker("network", "create", "--driver", "bridge",
               "--label", f"{LABEL}={name}", name)
        nodes = [start(stack, Path(work), name, i) for i in range(3)]
        cids = [cid for cid, _ in nodes]
        addresses = [addr for _, addr in nodes]
        for cid in cids:
            wait_ready(cid)
        config = {"_id": name, "members": [{"_id": i, "host": f"node{i}:27017"} for i in range(3)]}
        shell(cids[0], f"if (!rs.initiate({json.dumps(config)}).ok) quit(2)")
        before = primary(cids[0])
        verify(name, addresses, before)
        shell(cids[before], "if (!db.runCommand({replSetStepDown:90, secondaryCatchUpPeriodSecs:10}).ok) quit(2)")
        after = primary(cids[0], before)
        verify(name, addresses, after)
    print("MongoDB failover passed and disposable resources removed")


if __name__ == "__main__":
    signal.signal(signal.SIGTERM, signal.default_int_handler)
    try:
        main()
    except (RuntimeError, OSError, subprocess.SubprocessError) as exc:
        sys.exit(str(exc))
