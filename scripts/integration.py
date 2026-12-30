"""Run Go integration tests against disposable loopback Docker containers.

Run from the module root with Python 3.10+, Docker and the Go toolchain.
No configured GOBASE_* endpoints are used. Do not run with a remote daemon.
"""
from contextlib import ExitStack
import json
import os
from pathlib import Path
import re
import secrets
import signal
import socket
import subprocess
import sys
import tempfile
import time


SERVICES = {
    "postgres": ("postgres:16-alpine", 5432),
    "mysql": ("mysql:8.0", 3306),
    "redis": ("redis:7-alpine", 6379),
    "mongo": ("mongo:8.0", 27017),
    "etcd": ("quay.io/coreos/etcd:v3.5.18", 2379),
    "consul": ("hashicorp/consul:1.21", 8500),
    "kafka": ("apache/kafka-native:3.9.1", 9092),
}
TESTS = {
    "sqlpool": "TestDrivers",
    "distlock": "TestBackends",
    "redisclient": "TestRedis",
    "authn/redis": "TestRedis",
    "mongoclient": "TestIntegration",
    "etcdclient": "TestIntegration",
    "consulclient": "TestIntegration",
    "kafkaclient": "TestIntegration",
}
LOOPBACK = "127.0.0.1"


def docker(*args, env=None, timeout=30):
    # Never include container environment values or container logs in reports.
    result = subprocess.run(["docker", *args], env=env, timeout=timeout, check=True,
                            capture_output=True, text=True)
    return (result.stdout + (result.stderr if args[0] == "logs" else "")).strip()


def remove_owned(cidfile):
    if not cidfile.exists():
        return
    cid = cidfile.read_text().strip()
    if not re.fullmatch("[0-9a-f]{64}", cid):
        raise RuntimeError("refusing to remove an unidentified container")
    docker("rm", "-f", "-v", cid)


def free_port():
    with socket.socket() as sock:
        sock.bind((LOOPBACK, 0))
        return sock.getsockname()[1]


def create(stack, directory, name, password):
    image, port = SERVICES[name]
    # Kafka must advertise its externally mapped port before it starts.
    # If another process wins the race Docker fails the bind and we clean up.
    external = str(free_port()) if name == "kafka" else ""
    settings = {
        "postgres": {"POSTGRES_USER": "probe", "POSTGRES_PASSWORD": password,
                     "POSTGRES_DB": "probe"},
        "mysql": {"MYSQL_ROOT_PASSWORD": secrets.token_hex(24), "MYSQL_USER": "probe",
                  "MYSQL_PASSWORD": password, "MYSQL_DATABASE": "probe"},
        "kafka": {
            "KAFKA_NODE_ID": "1",
            "KAFKA_PROCESS_ROLES": "broker,controller",
            "KAFKA_LISTENERS": "PLAINTEXT://:9092,CONTROLLER://:9093",
            "KAFKA_ADVERTISED_LISTENERS": f"PLAINTEXT://{LOOPBACK}:{external}",
            "KAFKA_CONTROLLER_QUORUM_VOTERS": "1@localhost:9093",
            "KAFKA_CONTROLLER_LISTENER_NAMES": "CONTROLLER",
            "KAFKA_LISTENER_SECURITY_PROTOCOL_MAP": "CONTROLLER:PLAINTEXT,PLAINTEXT:PLAINTEXT",
            "KAFKA_OFFSETS_TOPIC_REPLICATION_FACTOR": "1",
            "KAFKA_TRANSACTION_STATE_LOG_REPLICATION_FACTOR": "1",
            "KAFKA_TRANSACTION_STATE_LOG_MIN_ISR": "1",
            "KAFKA_GROUP_INITIAL_REBALANCE_DELAY_MS": "0",
        },
    }.get(name, {})
    opts, command = [], []
    if name == "etcd":
        opts = ["--entrypoint", "/usr/local/bin/etcd"]
        command = ["--listen-client-urls=http://0.0.0.0:2379",
                   "--advertise-client-urls=http://127.0.0.1:2379"]
    elif name == "consul":
        command = ["agent", "-dev", "-client=0.0.0.0"]
    for key in settings:
        opts.extend(["--env", key])
    cidfile = directory / (name + ".cid")
    stack.callback(remove_owned, cidfile)
    docker("create", "--cidfile", str(cidfile), "--publish",
           f"{LOOPBACK}:{external}:{port}", *opts, image, *command,
           env={**os.environ, **settings}, timeout=300)
    cid = cidfile.read_text().strip()
    if not re.fullmatch("[0-9a-f]{64}", cid):
        raise RuntimeError("invalid container identifier")
    docker("start", cid)
    binding = docker("port", cid, f"{port}/tcp")
    if not re.fullmatch(r"127\.0\.0\.1:[1-9][0-9]{0,4}", binding):
        raise RuntimeError(f"{name} did not bind exclusively to loopback")
    return cid, binding


def wait_ready(name, cid):
    probes = {
        "postgres": ["pg_isready", "-h", LOOPBACK, "-U", "probe", "-d", "probe"],
        "mysql": ["mysqladmin", "ping", "-h", LOOPBACK, "--silent"],
        "redis": ["redis-cli", "ping"],
        "mongo": ["mongosh", "--quiet", "--eval", "quit(db.adminCommand({ping:1}).ok ? 0 : 1)"],
        "consul": ["consul", "operator", "raft", "list-peers"],
        "etcd": ["etcdctl", "endpoint", "health"],
    }
    deadline = time.monotonic() + 120
    while time.monotonic() < deadline:
        if docker("inspect", "--format", "{{.State.Running}}", cid) != "true":
            raise RuntimeError(f"{name} exited during startup")
        try:
            if name == "kafka":
                log = docker("logs", "--tail", "500", cid)
                if "Kafka Server started" in log:
                    return
            else:
                docker("exec", cid, *probes[name], timeout=6)
                return
        except (subprocess.CalledProcessError, subprocess.TimeoutExpired):
            pass
        time.sleep(1)
    raise RuntimeError(f"{name} startup timed out")


def test_environment(addresses, password):
    env = {k: v for k, v in os.environ.items() if not k.startswith("GOBASE_")}
    env.update({
        "GOWORK": "off",
        "GOBASE_POSTGRES_DSN": f"postgres://probe:{password}@{addresses['postgres']}/probe?sslmode=disable",
        "GOBASE_MYSQL_DSN": f"probe:{password}@tcp({addresses['mysql']})/probe?parseTime=true",
        "GOBASE_MONGO_URI": f"mongodb://{addresses['mongo']}/?directConnection=true",
    })
    for name in ("redis", "consul", "etcd", "kafka"):
        env[f"GOBASE_{name.upper()}_ADDR"] = addresses[name]
    return env


def verify(env, password):
    pattern = "^(" + "|".join(sorted(set(TESTS.values()))) + ")$"
    result = subprocess.run(
        ["go", "test", "-json", "-mod=readonly", "-race", "-count=1",
         "-timeout=2m", "-run", pattern, *("./" + path for path in TESTS)],
        env=env, text=True, stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
        timeout=900,
    )
    passed, skipped, failures = set(), set(), []
    for line in result.stdout.splitlines():
        try:
            event = json.loads(line)
        except json.JSONDecodeError:
            failures.append(line)
            continue
        case = (event.get("Package", "").removeprefix("github.com/norastack/gobase/"),
                event.get("Test"))
        if event.get("Action") == "pass":
            passed.add(case)
        elif event.get("Action") == "skip":
            skipped.add(case)
        elif event.get("Action") == "output":
            failures.append(event.get("Output", "").strip())
    expected = set(TESTS.items())
    for database in ("GOBASE_POSTGRES_DSN", "GOBASE_MYSQL_DSN"):
        expected.add(("sqlpool", "TestDrivers/" + database))
        expected.add(("distlock", "TestBackends/" + database))
    expected.add(("distlock", "TestBackends/GOBASE_REDIS_ADDR"))
    expected.add(("kafkaclient", "TestIntegration/Rebalance"))
    missing = expected - passed
    if result.returncode or skipped or missing:
        for line in failures[-80:]:
            print(line.replace(password, "[REDACTED]"), file=sys.stderr)
        raise RuntimeError(f"integration incomplete, missing={missing}, skipped={skipped}")
    print(f"Passed {len(expected)} backend checks on {len(SERVICES)} disposable services")


def main():
    if not Path("go.mod").is_file():
        raise RuntimeError("run from the gobase module root")
    daemon = os.environ.get("DOCKER_HOST")
    if not daemon or os.environ.get("DOCKER_CONTEXT"):
        daemon = docker("context", "inspect", "--format", "{{.Endpoints.docker.Host}}")
    if not daemon.startswith(("unix://", "npipe://")):
        raise RuntimeError("use a local Docker daemon")
    password = secrets.token_hex(24)
    with tempfile.TemporaryDirectory() as work, ExitStack() as stack:
        addresses = {}
        for name in SERVICES:
            print(f"Starting disposable {name}", flush=True)
            cid, addresses[name] = create(stack, Path(work), name, password)
            wait_ready(name, cid)
        verify(test_environment(addresses, password), password)


if __name__ == "__main__":
    signal.signal(signal.SIGTERM, signal.default_int_handler)
    try:
        main()
    except (RuntimeError, OSError, subprocess.SubprocessError) as exc:
        sys.exit(str(exc))
