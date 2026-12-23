from client import DEPLOY
from database_target import register
import unittest
from client import STORE, admin, create_user, group, password, uid


class Status(unittest.TestCase):
    def test_database_status(self):
        self.assertEqual(DEPLOY.name, "aiops-check")
        a = admin()
        g = group(a)
        a.put(f"groups/{g}/members/{a.user}", dict(attached=True))
        u, _ = create_user(a, [g])
        secret = password()
        role = "checkdb_" + uid()[:10].replace("-", "")
        k = a.post(
            "credentials", dict(name=role, group=g, kind="key", days=1, secret=secret)
        )
        DEPLOY.sql(f"""
        BEGIN;
        CREATE ROLE {role} LOGIN PASSWORD '{secret}' CONNECTION LIMIT 1;
        GRANT CONNECT ON DATABASE postgres TO {role};
        COMMIT;""")
        self.addCleanup(
            DEPLOY.sql,
            f"REVOKE CONNECT ON DATABASE postgres FROM {role}; DROP ROLE {role}",
        )
        target = register(
            DEPLOY,
            name=role,
            host="postgres",
            port=5432,
            database="postgres",
            user=role,
            credential=k["id"],
            ca=STORE / "ca/tls.crt",
        )
        conn = a.post(
            "connections", dict(name=role, target_id=target, category="storage")
        )["id"]
        path = "connections/" + conn
        self.addCleanup(a.delete, path)
        u.post(path + "/database-status", status=403)
        result = a.post(path + "/database-status")
        self.assertGreater(result["bytes"], 0)
        self.assertGreater(result["connections"], 0)
        self.assertNotIn(secret, str(result))
        self.assertNotIn(role, str(result))
