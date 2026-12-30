from contextlib import redirect_stdout
import io
import json
import os
from pathlib import Path
import subprocess
import unittest
from unittest.mock import call, patch

import failover


class FailoverTest(unittest.TestCase):
    def test_local_only(self):
        with patch.dict(os.environ, {"DOCKER_HOST": "tcp://remote", "DOCKER_CONTEXT": ""}), \
             patch.object(failover, "docker") as docker:
            with self.assertRaisesRegex(RuntimeError, "local Docker"):
                failover.main()
            docker.assert_not_called()

    def test_cleanup_after_bad_publish(self):
        cid, network = "a" * 64, "b" * 64
        run = "gobase" + "c" * 24
        selector = f"label={failover.LABEL}={run}"

        def fake(*args, **kwargs):
            if args[0] == "create":
                self.assertIn("127.0.0.1::27017", args)
                self.assertIn(run, args)
                Path(args[args.index("--cidfile") + 1]).write_text(cid)
            if args[0] == "port":
                return "0.0.0.0:1234"
            if args[:2] == ("network", "ls"):
                self.assertIn(selector, args)
                return network
            return ""

        with patch.dict(os.environ, {"DOCKER_HOST": "unix:///local", "DOCKER_CONTEXT": ""}), \
             patch.object(failover.secrets, "token_hex", return_value=run[6:]), \
             patch("integration.docker", side_effect=fake) as docker, \
             patch.object(failover, "docker", docker), redirect_stdout(io.StringIO()):
            with self.assertRaisesRegex(RuntimeError, "loopback"):
                failover.main()
            self.assertIn(call("rm", "-f", "-v", cid), docker.call_args_list)
            self.assertEqual(docker.call_args, call("network", "rm", network))

    def test_refuse_ambiguous_network(self):
        with patch.object(failover, "docker", side_effect=["", "a" * 64 + "\n" + "b" * 64]) as docker:
            with self.assertRaisesRegex(RuntimeError, "ambiguous network"):
                failover.remove_run("gobase" + "c" * 24)
            self.assertEqual(docker.call_count, 2)

    def test_require_all_nodes(self):
        tests = [failover.TEST, *(f"{failover.TEST}/node{i}" for i in range(3))]
        events = [json.dumps({"Action": "pass", "Test": t}) for t in tests]
        with patch.dict(os.environ, {"GOBASE_MONGO_URI": "unused"}), \
             patch.object(failover.subprocess, "run") as execute, redirect_stdout(io.StringIO()):
            execute.return_value = subprocess.CompletedProcess([], 0, "\n".join(events))
            failover.verify("demo", [], 1)
            self.assertNotIn("GOBASE_MONGO_URI", execute.call_args.kwargs["env"])
            execute.return_value = subprocess.CompletedProcess([], 0, "\n".join(events[:-1]))
            with self.assertRaisesRegex(RuntimeError, "node2"):
                failover.verify("demo", [], 1)
