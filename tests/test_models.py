"""T07-14 library references. Only harmless TLS health probes can reach these test endpoints."""

import json
import subprocess
import unittest

from client import (
    DEPLOY,
    STORE,
    admin,
    uid,
    password,
    create_user,
    group,
    scope,
    wait_for,
    Client,
)
from test_asset import allow_types, grant
from test_knowledge import K
from d0 import LOCAL, POSTGRES, go_environment, run
from bootstrap import private, cert


class EndPoint:
    def __init__(self, test, a, g, library):
        if DEPLOY.name != "aiops-check":
            raise ValueError("requires disposable project")
        label = "model-" + uid()[:8]
        self.model = "chat-" + uid()[:8]
        self.name = DEPLOY.name + "-" + label
        self.secret = password()
        folder = STORE / label
        ca, key = cert(STORE, "ca")
        cert(STORE, label, ca, key)
        private(folder / "key", self.secret)
        run(
            "docker",
            "run",
            "-d",
            "--rm",
            "--name",
            self.name,
            "--network",
            "aiops-check_control",
            "--network-alias",
            label,
            "--read-only",
            "--cap-drop=ALL",
            "--memory",
            "32m",
            "--cpus",
            "0.3",
            "--user",
            "65532",
            "-v",
            str(LOCAL / "tools/modelprobe") + ":/probe:ro",
            "-v",
            str(folder) + ":/run/secrets:ro",
            "--entrypoint",
            "/probe",
            POSTGRES,
            quiet=True,
        )
        test.addCleanup(self.stop)
        k = a.post(
            "credentials",
            dict(name=label, kind="key", group=g, days=1, secret=self.secret),
        )
        tid = uid()
        trust = (STORE / "ca/tls.crt").read_text()
        DEPLOY.sql(f"""INSERT INTO platform.connection_target(id,name,provider,host,port,health_path,credential_id,ca_pem)
             VALUES('{tid}','{label}','model','{label}',8443,'/ready','{k["id"]}','{trust}')""")
        self.c = a.post(
            "connections", dict(name=label, category="model", target_id=tid)
        )["id"]
        self.path = "connections/" + self.c
        self.grant = grant(a, g, self.c, "connection", "knowledge.connection.use")
        self.approve(a, library)
        try:
            wait_for(lambda: a.post(self.path + "/test")["healthy"], 8)
        except AssertionError as exc:
            counts = self.count()
            raise AssertionError(f"probe failed, accepted={counts.count('probe')}, "
                                 f"rejected={counts.count('unauthorized')}, other={counts.count('unexpected')}") from exc
        self.spec = dict(
            name=label,
            model_id=self.model,
            version=0,
            connection_id=self.c,
            kind="chat",
            max_context=8192,
            max_output=1024,
            enabled=True,
        )
        a.post("models", self.spec)
        self.before = self.count()

    def approve(self, a, library, attached=True):
        a.put(
            self.path + "/references",
            dict(consumer="knowledge/" + library, attached=attached),
        )

    def stop(self):
        subprocess.run(
            ["docker", "stop", "-t", "2", self.name], capture_output=True, timeout=20
        )

    def count(self):
        return run("docker", "logs", self.name, quiet=True).splitlines()


def prepare(test):
    run(
        "go",
        "build",
        "-trimpath",
        "-o",
        LOCAL / "tools/modelprobe",
        "./tests/modelprobe",
        env=go_environment(),
    )
    a = admin()
    g = group(a)
    a.put(f"groups/{g}/members/{a.user}", dict(attached=True))
    allow_types(a, g, "knowledge", "library")
    username = "librarian-" + uid()[:8]
    pwd = password()
    a.post(
        "users",
        dict(username=username, display_name="知识管理员", password=pwd, groups=[g]),
    )
    u = Client(username, pwd)
    ids = []
    for label in ["正式库", "测试库"]:
        lid = u.post(K + "libraries", dict(group_id=g, name=label))["id"]
        grant(
            a,
            g,
            lid,
            "library",
            "knowledge.library.write",
            "knowledge.library.manage",
            "knowledge.library.model",
        )
        ids.append(lid)
    x, y = [EndPoint(test, a, g, lid) for lid in ids]
    return a, g, username, pwd, ids, x, y


class ModelLinks(unittest.TestCase):
    def test_scope_and_no_egress(self):
        a, g, name, pwd, ids, x, y = prepare(self)
        u = Client(name, pwd)
        first, second = [K + "libraries/" + lid for lid in ids]
        X, Y = first + "/model", second + "/model"

        def binding(target, rev):
            return dict(
                operation="bind",
                revision=rev,
                enabled=True,
                features=["qa", "summary"],
                model_id=target.model,
                model_version=1,
                group_id=g,
            )

        def use(path, feature="qa"):
            result = u.get(path + "/model-use?feature=" + feature)
            self.assertFalse(result["allowed"])
            return result["reason"]

        self.assertFalse(u.get(X)["bound"])
        self.assertEqual([x.model], [o["model_id"] for o in u.get(X)["options"]])
        u.put(X, binding(y, 0), status=403)
        u.put(X, dict(binding(x, 0), features=["other"]), status=400)
        u.put(X, binding(x, 0))
        u.put(X, binding(x, 0), status=409)
        u.put(Y, binding(y, 0))
        self.assertEqual("policy_locked", use(first))
        self.assertEqual("disabled", use(first, "deep_search"))
        self.assertEqual("policy_locked", use(second))
        other = group(a)
        scope(a, other, ["knowledge"])
        grant(a, other, ids[0], "library", "knowledge.library.read")
        v, who = create_user(a, [other])
        v.get(first)
        v.get(X, status=403)
        v.put(X, binding(x, 1), status=403)
        grant(a, other, ids[0], "library", "knowledge.library.model")
        self.assertEqual([], v.get(X)["options"])
        self.assertNotIn(x.model, json.dumps(v.get(X)))
        v.put(X, binding(x, 1), status=403)
        self.assertEqual(
            "unavailable", v.get(first + "/model-use?feature=qa")["reason"]
        )
        y.approve(a, ids[0])
        u.put(X, binding(y, 1))
        self.assertEqual(1, u.get(Y)["config"]["revision"])
        self.assertEqual(y.model, u.get(X)["config"]["model_id"])
        u.put(X, binding(x, 2))
        a.delete("bindings/" + x.grant)
        self.assertEqual("unavailable", use(first))
        self.assertEqual("policy_locked", use(second))
        self.assertNotIn(x.model, json.dumps(u.get(X)))
        grant(a, g, x.c, "connection", "knowledge.connection.use")
        self.assertEqual("policy_locked", use(first))
        u.put(X, dict(operation="disable", revision=3))
        self.assertEqual("disabled", use(first))
        self.assertEqual(x.model, u.get(X)["config"]["model_id"])
        u.put(X, binding(x, 4))
        a.post("models", dict(x.spec, version=1, enabled=False))
        self.assertEqual("unavailable", use(first))
        self.assertNotIn(x.model, json.dumps(u.get(X)))
        u.put(X, dict(operation="detach", revision=5))
        state = u.get(X)
        self.assertFalse(state["bound"])
        self.assertEqual(
            list(range(6, 0, -1)), [r["revision"] for r in state["history"]]
        )
        y.approve(a, ids[1], False)
        self.assertEqual("unavailable", use(second))
        marker = uid()
        doc = u.post(
            second + "/documents", dict(name="运行手册.txt", format="txt", text=marker)
        )["id"]
        u.post(second + "/documents/" + doc + "/rebuild")
        self.assertEqual(1, u.get(K + "search?q=" + marker)["total"])
        for endpoint in (x, y):
            self.assertIn("probe", endpoint.before)
            self.assertEqual(endpoint.before, endpoint.count())
        print("T07 model references", *ids, "probes only", u.trace)


if __name__ == "__main__":
    unittest.main(verbosity=2)
