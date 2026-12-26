"""T06 model readings against the real local model and its recording front.

What leaves the platform is read from the front's log: the facts of one
investigation under their aliases, nothing else, and nothing at all when a
reading is stopped before it is sent.
"""

import json
import subprocess
import time
import unittest

from client import (
    DEPLOY,
    STORE,
    admin,
    create_user,
    group,
    password,
    target,
    uid,
    wait_for,
)
from bootstrap import cert, private
from d0 import LOCAL, POSTGRES, go_environment, run
from model_fixture import MODEL_ID, start_model, stop_model
from test_aiops import AI, setup_group
from test_asset import AS, allow_types, grant, server
from test_observability import OBS, prepare_prom, push, start_prom, stop_prom, token


def https_model(test, a, g, consumer):
    """A model on an ordinary HTTPS endpoint: it answers probes, nothing else."""
    run("go", "build", "-trimpath", "-o", LOCAL / "tools/modelprobe", "./tests/modelprobe", env=go_environment())
    label = "model-" + uid()[:8]
    name = DEPLOY.name + "-" + label
    secret = password()
    folder = STORE / label
    ca, key = cert(STORE, "ca")
    cert(STORE, label, ca, key)
    private(folder / "key", secret)
    run(
        "docker", "run", "-d", "--rm", "--name", name, "--network", "aiops-check_control", "--network-alias", label,
        "--read-only", "--cap-drop=ALL", "--memory", "32m", "--cpus", "0.3", "--user", "65532",
        "-v", str(LOCAL / "tools/modelprobe") + ":/probe:ro", "-v", str(folder) + ":/run/secrets:ro",
        "--entrypoint", "/probe", POSTGRES, quiet=True,
    )
    test.addCleanup(lambda: subprocess.run(["docker", "stop", "-t", "2", name], capture_output=True, timeout=20))
    k = a.post("credentials", dict(name=label, kind="key", group=g, days=1, secret=secret))
    tid = target(a, provider="model", name=label, host=label, port=8443, credential=k["id"], health_path="/ready")
    c = a.post("connections", dict(name=label, category="model", target_id=tid))["id"]
    a.put(f"connections/{c}/references", dict(consumer=consumer, attached=True))
    test.remote_grant = grant(a, g, c, "connection", "aiops.connection.use")
    wait_for(lambda: a.post(f"connections/{c}/test")["healthy"], 8)
    model = "chat-" + uid()[:8]
    a.post("models", dict(name=label, model_id=model, version=0, connection_id=c, kind="chat", max_context=8192, max_output=1024, enabled=True))
    return model, name


class Reading(unittest.TestCase):
    def test_local_model_reading(self):
        model = start_model()
        self.addCleanup(stop_model)
        prepare_prom()
        a = admin()
        g = group(a)
        a.put(f"groups/{g}/members/{a.user}", dict(attached=True))
        allow_types(a, g, "asset", "server", "business")
        allow_types(a, g, "observability", "instance", "monitor")
        setup_group(a, g, "settings configure analyze feedback stats")
        u, _ = create_user(a, [g])
        other, _ = create_user(a, [g])

        # The deployment's own inference server, registered for this group.
        k = a.post("credentials", dict(name="local-" + uid()[:8], kind="key", group=g, days=1, secret=password()))
        tid = target(a, provider="model", name="本机模型-" + uid()[:6], host="aiops-inference", port=8000, credential=k["id"], health_path="/health")
        conn = a.post("connections", dict(name="本机模型-" + uid()[:6], category="model", target_id=tid))["id"]
        a.put(f"connections/{conn}/references", dict(consumer="aiops/" + g, attached=True))
        access = grant(a, g, conn, "connection", "aiops.connection.use")
        self.assertTrue(a.post(f"connections/{conn}/test")["healthy"])
        # The identifier is the name the inference server answers to; each group
        # binds its own connection as a new version of it.
        latest = max([m["version"] for m in a.get("models") if m["model_id"] == MODEL_ID] or [0])
        version = a.post("models", dict(name="本机 Qwen 0.5B", model_id=MODEL_ID, version=latest, connection_id=conn, kind="chat", max_context=4096, max_output=256, enabled=True))["version"]

        url = AI + "settings?group=" + g
        config = u.get(url)
        self.assertTrue(config["local_allowed"])
        self.assertFalse(config["external_allowed"])
        cfg = config["policy"]
        self.assertEqual([(MODEL_ID, version, True)], [(m["model_id"], m["version"], m["local"]) for m in config["models"]])
        self.assertNotIn("host", config["models"][0])
        # A budget without a model is still refused.
        u.put(url, dict(revision=0, policy={**cfg, "max_models": 2}), status=400)
        rev = u.put(url, dict(revision=0, policy={**cfg, "model_id": MODEL_ID, "model_version": version, "max_models": 2}))["revision"]
        saved = u.get(url)["policy"]
        # The level follows the endpoint the platform confirmed, not the form.
        self.assertEqual(("M3", 2, version), (saved["trust"], saved["max_models"], saved["model_version"]))

        # An investigation with one abnormal metric.
        container, conn_prom = start_prom(a, g)
        self.addCleanup(stop_prom, container)
        grant(a, g, conn_prom, "connection", "observability.connection.use")
        instance = u.post(OBS + "instances", dict(group_id=g, name="调查后端", connection_id=conn_prom, provider="prometheus"))
        grant(a, g, instance["id"], "instance", "observability.instance.write")
        host = u.post(AS + "servers", server(g, env="生产"))["id"]
        grant(a, g, host, "server", "observability.server.read", "observability.server.collect")
        monitor = u.post(OBS + "monitors", dict(instance_id=instance["id"], target_id=host, interval_seconds=15))
        grant(a, g, monitor["id"], "monitor", "observability.monitor.write")
        write = token(u, monitor["id"], "write")["token"]
        now = int(time.time() * 1000)
        push(write, monitor["id"], host, [(now - 75000, 94), (now - 60000, 96), (now - 45000, 98)])
        first = u.post(AI + "runs", dict(group_id=g, question="CPU", target_id=host, confirmed=True), status=201)
        run_id = first["id"]
        view = u.get(AI + "runs/" + run_id)
        fact = {"entity": "R1", "source": "T02", "evidence": "E1", "kind": "metric", "direction": "high"}
        self.assertEqual([fact], view["assist"]["facts"])
        self.assertTrue(view["assist"]["allowed"])
        self.assertEqual((2, []), (view["assist"]["remaining"], view["assist"]["attempts"]))
        self.assertEqual([], model.requests())

        # Nobody else may ask about this investigation.
        other.post(AI + "runs/" + run_id + "/interpret", {}, status=404)
        self.assertEqual([], model.requests())
        out = u.post(AI + "runs/" + run_id + "/interpret", {}, status=201)
        self.assertEqual("ok", out["outcome"], out)
        self.assertIn(out["code"], ("check_load", "verify_dependency", "insufficient"))
        self.assertEqual(["E1"], out["evidence"])
        self.assertTrue(out["reading"])
        sent = model.requests()
        self.assertEqual(1, len(sent))
        method, path, body = sent[0]
        self.assertEqual(("POST", "/v1/chat/completions", MODEL_ID), (method, path, body["model"]))
        self.assertFalse(body["stream"])
        prompt = body["messages"][1]["content"]
        self.assertIn('"evidence":"E1"', prompt)
        self.assertIn('"entity":"R1"', prompt)
        # No identifier, name or address of the investigation is in what was sent.
        for hidden in (host, monitor["id"], instance["id"], g, u.user, "调查后端"):
            self.assertNotIn(hidden, json.dumps(body))
        view = u.get(AI + "runs/" + run_id)
        self.assertEqual((out["code"], ["E1"], 1, 1), (view["assist"]["reading"]["code"], view["assist"]["reading"]["evidence"], len(view["assist"]["attempts"]), view["assist"]["remaining"]))
        self.assertEqual(1, view["assist"]["attempts"][0]["attempt"])
        usage = u.get(AI + "usage?group=" + g)["usage"]
        self.assertEqual((1, 0, 1), (usage["calls"], usage["failed"], usage["unknown_cost"]))
        self.assertTrue(usage["input_tokens"] > 0 and usage["output_tokens"] > 0)
        # The raw answer is not kept anywhere; only its registered reading is.
        self.assertNotIn("content", str(view["assist"]))

        # The budget is two readings. The third is refused and nothing is sent.
        u.post(AI + "runs/" + run_id + "/interpret", {}, status=201)
        self.assertEqual(2, len(model.requests()))
        u.post(AI + "runs/" + run_id + "/interpret", {}, status=409)
        self.assertEqual(2, len(model.requests()))
        self.assertEqual(0, u.get(AI + "runs/" + run_id)["assist"]["remaining"])
        self.assertFalse(u.get(AI + "runs/" + run_id)["assist"]["allowed"])

        # Losing the right to use the model stops the reading before it is sent.
        second = u.post(AI + "runs", dict(group_id=g, question="CPU", target_id=host, confirmed=True), status=201)
        a.delete("bindings/" + access)
        stopped = u.post(AI + "runs/" + second["id"] + "/interpret", {}, status=201)
        self.assertEqual("denied", stopped["outcome"], stopped)
        self.assertEqual(2, len(model.requests()))
        view = u.get(AI + "runs/" + second["id"])
        # A reading that was not sent is recorded, and does not use the budget.
        self.assertEqual((["denied"], 2), ([s["outcome"] for s in view["assist"]["attempts"]], view["assist"]["remaining"]))

        # A model on any other endpoint may be registered and probed, never chosen.
        remote, endpoint = https_model(self, a, g, "aiops/" + g)
        options = {m["model_id"]: m["local"] for m in u.get(url)["models"]}
        # The local model left the list together with the right that was revoked.
        self.assertEqual({remote: False}, options)
        u.put(url, dict(revision=rev, policy={**saved, "model_id": remote, "model_version": 1}), status=400)
        self.assertEqual({"probe"}, set(run("docker", "logs", endpoint, quiet=True).split()))
        self.assertEqual(saved, u.get(url)["policy"])

        # A model that cannot answer is a recorded failure; the rules still stand.
        grant(a, g, conn, "connection", "aiops.connection.use")
        self.assertIn(MODEL_ID, {m["model_id"] for m in u.get(url)["models"]})
        third = u.post(AI + "runs", dict(group_id=g, question="CPU", target_id=host, confirmed=True), status=201)
        model.stop_model()
        failed = u.post(AI + "runs/" + third["id"] + "/interpret", {}, status=201)
        self.assertIn(failed["outcome"], ("provider", "network"), failed)
        self.assertTrue(failed["reason"])
        view = u.get(AI + "runs/" + third["id"])
        # The failed call used one of the two readings; the rules are untouched.
        self.assertEqual((1, 1), (view["assist"]["remaining"], len(view["candidates"])))
        self.assertNotIn("reading", view["assist"])
        usage = u.get(AI + "usage?group=" + g)["usage"]
        self.assertEqual((4, 2), (usage["calls"], usage["failed"]))

        # The platform audited every call: three reached the model, one was denied.
        audit = [e for e in a.get("audit?q=model.call")["items"] if e["actor"] == u.user]
        self.assertEqual({"allowed": 2, "denied": 1, "failed": 1}, {r: [e["result"] for e in audit].count(r) for r in ("allowed", "denied", "failed")})
        first = u.get(AI + "runs/" + run_id)["assist"]["attempts"][0]
        print("T06 local model reading", out["code"], out["reading"], first["in_tokens"], first["out_tokens"], first["duration_ms"], "ms", view["trace_id"])


if __name__ == "__main__":
    unittest.main(verbosity=2)
