"""Test both professional adapters across the real platform exchange."""

from pathlib import Path
import subprocess
import unittest
from client import DEPLOY, STORE, admin, create_user, group, password, target, uid, wait_for
from bootstrap import cert, private
from test_asset import grant, allow_types, server, AS
from test_observability import OBS


class Professional(unittest.TestCase):
    def test_providers(self):
        self.assertEqual(DEPLOY.name, "aiops-check")
        a = admin()
        g = group(a)
        a.put(f"groups/{g}/members/{a.user}", dict(attached=True))
        allow_types(a, g, "asset", "server")
        allow_types(a, g, "observability", "instance", "monitor")
        user, _ = create_user(a, [g])
        asset = user.post(AS + "servers", server(g, "专业观测测试"))["id"]
        binding = grant(a, g, asset, "server", "observability.server.read")
        paths = []
        for provider, legacy in (
            ("signoz", False),
            ("langfuse", False),
            ("langfuse", True),
        ):
            host = "obs-" + uid()[:8]
            name = "aiops-check-" + host
            folder = STORE / host
            secret = password()
            cert(STORE, host, *cert(STORE, "ca"))
            private(folder / "fixture", secret)
            script = Path(__file__).with_name("monitor_https.py").resolve()
            subprocess.run(
                [
                    "docker",
                    "run",
                    "-d",
                    "--rm",
                    "--name",
                    name,
                    "--network",
                    "aiops-check_control",
                    "--network-alias",
                    host,
                    "--read-only",
                    "--cap-drop",
                    "ALL",
                    "-v",
                    f"{folder}:/tls:ro",
                    "-v",
                    f"{script}:/fixture.py:ro",
                    "python@sha256:632b142d1919e68b62ff253ce73cec78dc0ea7ae7809f096f50e36311ac3d0b2",
                    "python",
                    "-B",
                    "/fixture.py",
                ],
                check=True,
                capture_output=True,
            )
            self.addCleanup(
                subprocess.run, ["docker", "stop", "-t", "1", name], capture_output=True
            )
            k = a.post(
                "credentials",
                dict(name=host, group=g, secret=secret, days=1, kind="key"),
            )
            # The Langfuse login is the project public key; v3 uses the v1 metrics path.
            ident = target(
                a,
                provider=provider,
                host=host,
                name=host,
                port=9443,
                credential=k["id"],
                login="pk-test" if provider == "langfuse" else "",
                metrics_v1=legacy,
            )
            conn = a.post(
                "connections",
                dict(name=host, target_id=ident, category="observability"),
            )["id"]
            a.put(
                f"connections/{conn}/references",
                dict(consumer="observability/" + g, attached=True),
            )
            wait_for(lambda: a.post(f"connections/{conn}/test")["healthy"], 15)
            grant(a, g, conn, "connection", "observability.connection.use")
            instance = user.post(
                OBS + "instances",
                dict(group_id=g, name=host, connection_id=conn, provider=provider),
            )
            monitor = user.post(
                OBS + "monitors",
                dict(instance_id=instance["id"], target_id=asset, interval_seconds=60),
            )
            prefix = OBS + "monitors/" + monitor["id"]
            if provider == "signoz":
                for metric in ("aiops_cpu_percent", "signoz_logs", "signoz_spans"):
                    paths.append(prefix + "/window?metric=" + metric)
                    self.assertEqual(user.get(paths[-1])["summary"]["last"], 8)
            else:
                paths.append(prefix + "/usage")
                self.assertEqual(user.get(paths[-1])["usage"]["sum_inputTokens"], 45)
        a.delete("bindings/" + binding)
        for path in paths:
            user.get(path, status=404)
