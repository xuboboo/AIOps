from client import DEPLOY
import unittest
from client import admin, create_user, group, password, target, uid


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
        # A database target carries no controlled HTTP operation.
        ident = target(
            a,
            provider="postgres",
            name=role,
            host="postgres",
            port=5432,
            login=role,
            dbname="postgres",
            credential=k["id"],
        )
        listed = {row["id"]: row for row in a.get("connection-targets")}
        self.assertEqual([], listed[ident]["operations"])
        self.assertEqual(role, listed[ident]["login"])
        self.assertNotIn(secret, str(listed))
        conn = a.post(
            "connections", dict(name=role, target_id=ident, category="storage")
        )["id"]
        path = "connections/" + conn
        self.addCleanup(a.delete, path)
        u.post(path + "/database-status", status=403)
        result = a.post(path + "/database-status")
        self.assertGreater(result["bytes"], 0)
        self.assertGreater(result["connections"], 0)
        self.assertNotIn(secret, str(result))
        self.assertNotIn(role, str(result))
