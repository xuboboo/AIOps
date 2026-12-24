"""Regression checks for portable deployment and the data egress boundary."""

import subprocess
import time
from pathlib import Path
from tempfile import TemporaryDirectory
import unittest
from unittest.mock import patch

from client import DEPLOY, admin, create_user, group, password, uid
from d0 import ROOT, POSTGRES, Deployment, go_environment
from bootstrap import Bootstrap
from upgrade import replace_file, upgrade_plan, verify_existing


class PortableDeployment(unittest.TestCase):
    def test_atomic_schema_upgrade(self):
        # A throwaway database, no mounts or connections to a deployed platform.
        cid = subprocess.check_output(
            [
                "docker",
                "run",
                "-d",
                "--rm",
                "--network",
                "none",
                "-e",
                "POSTGRES_HOST_AUTH_METHOD=trust",
                "--tmpfs",
                "/var/lib/postgresql/data:rw,size=256m",
                POSTGRES,
            ],
            text=True,
        ).strip()
        self.addCleanup(
            subprocess.run, ["docker", "stop", "-t", "2", cid], capture_output=True
        )
        for _ in range(60):
            if (
                subprocess.check_output(
                    ["docker", "exec", cid, "cat", "/proc/1/comm"]
                ).strip()
                == b"postgres"
            ):
                if not subprocess.run(
                    ["docker", "exec", cid, "pg_isready", "-U", "postgres"],
                    capture_output=True,
                ).returncode:
                    break
            time.sleep(0.5)
        else:
            self.fail("Temporary PostgreSQL did not start")

        def execute(text):
            return subprocess.run(
                [
                    "docker",
                    "exec",
                    "-i",
                    cid,
                    "psql",
                    "-XAtq",
                    "-U",
                    "postgres",
                    "-v",
                    "ON_ERROR_STOP=1",
                ],
                input=text.encode(),
                capture_output=True,
                check=True,
                timeout=60,
            ).stdout.strip()

        schemas = ["platform", "asset"]
        with TemporaryDirectory() as temp:
            with patch.object(Deployment, "__init__", return_value=None):
                project = Deployment()
            project.sql = execute
            project.bootstrap = Bootstrap(Path(temp), schemas)
            for name in schemas:
                project.migrate(name)
            del project.bootstrap
            project.migrate_existing(schemas)
            original = project.migration_sql

            def failed_upgrade(name):
                extra = (
                    "CREATE TABLE audit_probe (id int);"
                    if name == "platform"
                    else "SELECT 1/0;"
                )
                return original(name) + "\n" + extra

            with patch.object(project, "migration_sql", side_effect=failed_upgrade):
                with self.assertRaises(subprocess.CalledProcessError) as caught:
                    project.migrate_existing(schemas)
                self.assertIn(b"division by zero", caught.exception.stderr)
            self.assertEqual(
                execute("SELECT to_regclass('platform.audit_probe') IS NULL"), b"t"
            )

    def test_components(self):
        self.assertEqual(
            upgrade_plan({"platform", "gateway", "postgres"}),
            (["platform", "gateway"], ["platform"]),
        )
        components, databases = upgrade_plan(
            {
                "platform",
                "gateway",
                "asset",
                "automation",
                "ops-worker",
                "delivery",
                "build-runner",
                "minio",
                "postgres",
            }
        )
        self.assertEqual(
            set(databases), {"platform", "asset", "automation", "delivery"}
        )
        self.assertEqual(
            set(components), {*databases, "gateway", "ops-worker", "build-runner"}
        )

    def test_path(self):
        with patch("d0.os.environ", {"PATH": "", "GOPATH": "custom"}):
            with patch("d0.shutil.which", return_value=None):
                with self.assertRaisesRegex(RuntimeError, "PATH"):
                    go_environment()
            with patch("d0.shutil.which", return_value="go"):
                env = go_environment()
                self.assertEqual(env["GOPATH"], "custom")
                self.assertIn(
                    "go " + env["GOTOOLCHAIN"][2:], (ROOT / "go.mod").read_text()
                )

    def test_upgrade_preserves_material(self):
        with TemporaryDirectory() as folder:
            root = Path(folder)
            with self.assertRaises(RuntimeError):
                verify_existing(root, ["platform"])
            self.assertEqual(list(root.iterdir()), [])
            config = root / "compose.json"
            config.write_bytes(b"original")
            with patch.object(Path, "replace", side_effect=OSError("disk")):
                with self.assertRaises(OSError):
                    replace_file(config, b"updated")
            self.assertEqual(config.read_bytes(), b"original")
            self.assertEqual(list(root.iterdir()), [config])


class InferencePolicy(unittest.TestCase):
    def test_business_content_stays_local(self):
        self.assertEqual(DEPLOY.name, "aiops-check")
        a = admin()
        user, _ = create_user(a, [group(a)])
        label = uid()
        remote = dict(
            name=label,
            provider="OpenAI",
            model="audit",
            key=password(),
            endpoint="https://example.invalid/v1",
            timeout=2,
            tokens=32,
            default=False,
        )
        user.post("inference", remote, status=403)
        a.post("inference", remote)
        self.addCleanup(a.post, "inference/remove", dict(name=label))
        profile = next(v for v in a.get("inference") if v["name"] == label)
        self.assertFalse(profile["business_allowed"])
        self.assertTrue(profile["secured"])
        self.assertNotIn(remote["key"], str(profile))
        for mode in ("knowledge", "analysis"):
            body = dict(name=label, mode=mode, prompt="检查业务范围")
            user.post("inference/run", body, status=403)
            self.assertEqual(a.post("inference/run", body), {"reason": "policy"})
        a.post(
            "inference",
            {**remote, "endpoint": "http://aiops-inference:8000/v1", "key": ""},
        )
        profile = next(v for v in a.get("inference") if v["name"] == label)
        self.assertTrue(profile["business_allowed"])
        self.assertFalse(profile["secured"])
