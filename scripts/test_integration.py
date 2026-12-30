from contextlib import ExitStack, redirect_stderr, redirect_stdout
import io
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch

import integration


class IntegrationTest(unittest.TestCase):
    def test_container_cleanup_on_failure(self):
        cid = "a" * 64
        commands = []

        def fake_docker(*args, **kwargs):
            commands.append(args)
            if args[0] == "create":
                Path(args[args.index("--cidfile") + 1]).write_text(cid)
                self.assertIn("127.0.0.1::5432", args)
                self.assertNotIn("synthetic-value", args)
                self.assertEqual(kwargs["env"]["POSTGRES_PASSWORD"], "synthetic-value")
            if args[0] == "port":
                return "0.0.0.0:5432"
            return ""

        with patch.object(integration, "docker", fake_docker):
            with tempfile.TemporaryDirectory() as work:
                with self.assertRaises(RuntimeError), ExitStack() as stack:
                    integration.create(stack, Path(work), "postgres", "synthetic-value")
        self.assertEqual(commands[-1], ("rm", "-f", "-v", cid))

    def test_refuse_unowned_container(self):
        with tempfile.TemporaryDirectory() as work, patch.object(integration, "docker") as docker:
            path = Path(work) / "redis.cid"
            integration.remove_owned(path)
            path.write_text("someone-elses-container")
            with self.assertRaises(RuntimeError):
                integration.remove_owned(path)
            docker.assert_not_called()

    def test_overwrite_endpoints(self):
        addresses = {name: "127.0.0.1:4321" for name in integration.SERVICES}
        with patch.dict(os.environ, {"GOBASE_REDIS_ADDR": "old", "GOBASE_UNKNOWN": "old"}):
            env = integration.test_environment(addresses, "synthetic-value")
        self.assertNotIn("GOBASE_UNKNOWN", env)
        self.assertEqual(env["GOBASE_REDIS_ADDR"], "127.0.0.1:4321")
        self.assertIn("127.0.0.1:4321", env["GOBASE_MYSQL_DSN"])

    def test_mandatory_subtests(self):
        events = []
        for package, test in integration.TESTS.items():
            names = [test]
            if package in ("sqlpool", "distlock"):
                names += [test + "/GOBASE_MYSQL_DSN", test + "/GOBASE_POSTGRES_DSN"]
            if package == "distlock":
                names.append(test + "/GOBASE_REDIS_ADDR")
            if package == "kafkaclient":
                names.append(test + "/Rebalance")
            for name in names:
                events.append({"Test": name, "Action": "pass",
                               "Package": "github.com/norastack/gobase/" + package})
        with patch.object(integration.subprocess, "run") as run, redirect_stdout(io.StringIO()):
            run.return_value = subprocess.CompletedProcess([], 0, "\n".join(map(json.dumps, events)))
            integration.verify({}, "synthetic-value")
            run.return_value = subprocess.CompletedProcess([], 0, "\n".join(
                json.dumps(e) for e in events if e["Test"] != "TestIntegration/Rebalance"))
            with self.assertRaisesRegex(RuntimeError, "TestIntegration/Rebalance"):
                integration.verify({}, "synthetic-value")
            events[0]["Action"] = "skip"
            events.append({"Action": "output", "Output": "synthetic-value"})
            run.return_value = subprocess.CompletedProcess([], 0, "\n".join(map(json.dumps, events)))
            stderr = io.StringIO()
            with self.assertRaises(RuntimeError), redirect_stderr(stderr):
                integration.verify({}, "synthetic-value")
            self.assertNotIn("synthetic-value", stderr.getvalue())
