import tempfile
import time
import unittest
from unittest.mock import patch
from pathlib import Path
from cryptography.exceptions import InvalidTag
import client
import business_backup as b


class BusinessBackup(unittest.TestCase):
    def test_drill_and_tampering(self):
        self.assertEqual(client.DEPLOY.name, "aiops-check")
        with (
            tempfile.TemporaryDirectory(dir=b.LOCAL) as path,
            patch.object(b, "STORE", Path(path) / "archives"),
            patch.object(b, "KEYS", Path(path) / "keys"),
        ):
            b.initialize()
            name = "aiops-check-biz-" + client.uid()[:8]
            cid = (
                b.docker(
                    "run",
                    "--rm",
                    "-d",
                    "--name",
                    name,
                    "--network",
                    "none",
                    "--label",
                    b.LABEL + "=business_test",
                    "-e",
                    "POSTGRES_HOST_AUTH_METHOD=trust",
                    "--tmpfs",
                    "/var/lib/postgresql/data:rw,size=256m",
                    b.POSTGRES,
                )
                .decode()
                .strip()
            )
            self.addCleanup(b.docker, "stop", "-t", "2", cid)
            for _ in range(60):
                try:
                    if (
                        b.docker("exec", cid, "cat", "/proc/1/comm").strip()
                        == b"postgres"
                    ):
                        b.docker("exec", cid, "pg_isready", "-U", "postgres")
                        break
                except RuntimeError:
                    pass
                time.sleep(0.5)
            b.docker(
                "exec",
                "-i",
                cid,
                "psql",
                "-X",
                "-v",
                "ON_ERROR_STOP=1",
                "-U",
                "postgres",
                body=b"""
            CREATE ROLE aiops_backup LOGIN;
            CREATE DATABASE business_test;
            \\connect business_test
            CREATE TABLE order_test(id int PRIMARY KEY, amount int);
            INSERT INTO order_test SELECT i,i*5 FROM generate_series(1,100) i;
            GRANT SELECT ON order_test TO aiops_backup;
            """,
            )
            info = b.backup(name)
            ident = info["id"]
            self.assertEqual(b.drill(ident)["restored_tables"], 1)
            copy = b.drill(ident, keep=True)
            self.addCleanup(b.docker, "stop", "-t", "2", copy["container"])
            rows = b.docker(
                "exec",
                copy["container"],
                "psql",
                "-XAt",
                "-U",
                "drill_owner",
                "-d",
                "recovered",
                "-c",
                "SELECT count(*),sum(amount) FROM order_test",
            )
            self.assertEqual(rows.strip(), b"100|25250")
            data = b.STORE / (ident + ".enc")
            data.write_bytes(data.read_bytes()[:-1])
            with self.assertRaises(InvalidTag):
                b.read(ident)
            with self.assertRaises(ValueError):
                b.options("aiops-check-postgres-1")
