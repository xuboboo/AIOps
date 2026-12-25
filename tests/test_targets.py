"""Connection targets, host attestations, audit diffs and dead letters.

Everything is registered through the product API against the disposable
aiops-check deployment. SQL is used only to simulate a relay that died while
the platform was unreachable.
"""

import base64
from contextlib import redirect_stdout
from datetime import datetime, timedelta, timezone
import hashlib
import io
import subprocess
import unittest

from client import (
    DEPLOY,
    STORE,
    admin,
    create_user,
    fixture_options,
    group,
    lab_address,
    password,
    scope,
    target,
    uid,
    wait_for,
)
# client.py puts scripts/ on the import path: these tools sign in and call the
# same API as the console.
import attest
import database_target
import monitor_target
from ssh_fixture import LabHost, image
from test_alert import A, deliver, make_source, web_signal
from test_asset import AS, allow_types, grant, server
from test_itsm import iso
from test_observability import OBS
from bootstrap import cert, private
from d0 import LOCAL, POSTGRES, go_environment, run

PROVIDERS = {"prometheus", "signoz", "langfuse", "postgres", "git", "probe", "message", "model"}


def relay(test, a, g):
    """Start an isolated HTTPS relay that answers Bearer probes and deliveries."""
    run(
        "go",
        "build",
        "-trimpath",
        "-o",
        LOCAL / "tools/relayprobe",
        "./tests/relayprobe",
        env=go_environment(),
    )
    label = "relay-" + uid()[:8]
    name = DEPLOY.name + "-" + label
    secret = password()
    folder = STORE / label
    ca, key = cert(STORE, "ca")
    cert(STORE, label, ca, key)
    private(folder / "key", secret)
    run(
        "docker",
        "run",
        "-d",
        *fixture_options(),
        "--name",
        name,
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
        str(LOCAL / "tools/relayprobe") + ":/probe:ro",
        "-v",
        str(folder) + ":/run/secrets:ro",
        "--entrypoint",
        "/probe",
        POSTGRES,
        quiet=True,
    )
    test.addCleanup(subprocess.run, ["docker", "rm", "-f", name], capture_output=True)
    k = a.post(
        "credentials", dict(name=label, kind="key", group=g, days=1, secret=secret)
    )
    return label, k["id"], name


class Targets(unittest.TestCase):
    def test_registration_probe_and_relay(self):
        self.assertEqual(DEPLOY.name, "aiops-check")
        a = admin()
        g = group(a)
        a.put(f"groups/{g}/members/{a.user}", dict(attached=True))
        u, _ = create_user(a, [g])
        trust = (STORE / "ca/tls.crt").read_text()

        # The catalogue fixes the operation list of every kind of target.
        profiles = {p["id"]: p for p in a.get("target-profiles")}
        self.assertEqual(PROVIDERS, set(profiles))
        self.assertEqual(
            ["/api/v1/status/buildinfo", "/api/v1/query", "/api/v1/write"],
            [o["path"] for o in profiles["prometheus"]["operations"]],
        )
        self.assertEqual(
            [("observability", "check", "GET", "<探测路径>")],
            [
                (o["module"], o["operation"], o["verb"], o["path"])
                for o in profiles["probe"]["operations"]
            ],
        )
        for plain in ("postgres", "message", "model"):
            self.assertEqual([], profiles[plain]["operations"])
        # Langfuse signs in with its public key; PostgreSQL needs a login and a database.
        self.assertTrue(profiles["langfuse"]["login"] and profiles["postgres"]["login"] and profiles["postgres"]["database"])
        self.assertFalse(profiles["signoz"]["login"] or profiles["model"]["health_fixed"] or profiles["langfuse"]["database"])
        # A database is reached over TLS, never probed over HTTPS.
        self.assertFalse(profiles["postgres"]["https"])
        self.assertTrue(profiles["probe"]["https"] and not profiles["probe"]["health_fixed"])
        u.get("target-profiles")
        u.get("connection-targets", status=403)
        u.post("connection-targets", {}, status=403)

        label, kid, name = relay(self, a, g)
        signing = a.post(
            "credentials",
            dict(name="ca-" + uid()[:8], group=g, kind="ssh", days=1, secret=password()),
        )
        good = dict(
            name="probe-" + uid()[:8],
            provider="probe",
            host=label,
            port=8443,
            credential_id=kid,
            ca_pem=trust,
            health_path="/ready",
        )
        for change in (
            dict(host="10.0.0.1"),
            dict(host="relay example"),
            dict(provider="redis"),
            dict(health_path="/../admin"),
            dict(health_path="ready"),
            dict(login="someone"),
            dict(port=70000),
            dict(name=""),
            dict(ca_pem=""),
            dict(ca_pem="-----BEGIN CERTIFICATE-----\nbroken\n-----END CERTIFICATE-----\n"),
            dict(ca_pem=trust.replace("CERTIFICATE", "PRIVATE KEY")),
            dict(credential_id=signing["id"]),
        ):
            a.post("connection-targets", {**good, **change}, status=400)
        created = a.post("connection-targets", good, status=201)
        tid = created["id"]
        self.assertEqual(1, created["operations"])
        a.post("connection-targets", good, status=409)
        rows = {t["id"]: t for t in a.get("connection-targets")}
        self.assertEqual(
            [
                {
                    "module": "observability",
                    "operation": "check",
                    "verb": "GET",
                    "path": "/ready",
                }
            ],
            rows[tid]["operations"],
        )
        self.assertNotIn(trust[:40], str(rows))
        a.put("connection-targets/" + tid, dict(host="elsewhere"), status=400)
        a.put("connection-targets/" + tid, dict(port=9443), status=400)
        a.put("connection-targets/" + tid, dict(login="someone"), status=400)
        a.put("connection-targets/" + tid, dict(ca_pem=trust.replace("CERTIFICATE", "PRIVATE KEY")), status=400)
        renamed = "探测-" + uid()[:8]
        a.put("connection-targets/" + tid, dict(name=renamed))
        self.assertEqual(renamed, next(t for t in a.get("connection-targets") if t["id"] == tid)["name"])

        # An availability probe runs through the controlled exchange.
        conn = a.post(
            "connections", dict(name=renamed, target_id=tid, category="observability")
        )["id"]
        a.put(f"connections/{conn}/references", dict(consumer="observability/" + g, attached=True))
        self.assertTrue(a.post(f"connections/{conn}/test")["healthy"])
        allow_types(a, g, "observability", "probe")
        grant(a, g, conn, "connection", "observability.connection.use")
        probe = u.post(
            OBS + "probes",
            dict(group_id=g, name="中继探测", environment="测试", connection_id=conn),
        )
        self.assertEqual("probe", probe["data"]["provider"])
        result = u.post(OBS + "probes/" + probe["id"] + "/check")
        self.assertEqual(("reachable", 204), (result["status"], result["http_status"]))

        # A message target becomes a channel that the alert module can select.
        mid = target(
            a, provider="message", host=label, port=8443, credential=kid, health_path="/ready"
        )
        channel = "通知-" + uid()[:6]
        mconn = a.post(
            "connections", dict(name=channel, target_id=mid, category="message")
        )["id"]
        grant(a, g, mconn, "connection", "alert.connection.use")
        a.put(f"connections/{mconn}/references", dict(consumer="alert/" + g, attached=True))
        self.assertTrue(a.post(f"connections/{mconn}/test")["healthy"])

        agent, _ = create_user(a, [g])
        source, asset, rule, secret, _ = make_source(a, g, agent)
        # Channels are scoped to the group that shares the connection.
        u.get(A + "channels?group=" + uid(), status=403)
        agent.put(
            A + "rules/" + rule,
            dict(state="active", revision=1, channels=[mconn], escalation_minutes=0),
        )
        wait_for(lambda: len(u.get(A + "channels?group=" + g)) == 1, 10)
        # Activating the source requires a completed trigger and recovery drill.
        # A recovery must carry the start time of the alert it closes.
        started = iso()
        drill = deliver(source, secret, [web_signal(asset, started), web_signal(asset, started, iso())])
        self.assertEqual(("test", ["test", "test"]), (drill["stage"], [item["status"] for item in drill["items"]]))
        agent.put(A + "sources/" + source, dict(state="active", revision=2))
        deliver(source, secret, [web_signal(asset, iso())])
        wait_for(lambda: agent.get(A + "incidents?state=active")["total"] == 1, 20)
        incident = agent.get(A + "incidents?state=active")["items"][0]

        def handed_over():
            notices = agent.get(A + "incidents/" + incident["id"])["notifications"]
            return any(n["channel"] == mconn and n["status"] == "sent" for n in notices)

        wait_for(handed_over, 25)
        logs = run("docker", "logs", name, quiet=True).split()
        self.assertGreaterEqual(logs.count("deliver"), 1)
        self.assertNotIn("unexpected", logs)
        self.assertNotIn("unauthorized", logs)

    def test_attestation_audit_and_dead_letters(self):
        image()
        # The application role registers and updates targets and attestations.
        # Deleting them, and every write to deployment-owned tables, stays closed.
        self.assertEqual(
            "t|t|f|f",
            DEPLOY.sql(
                """SELECT has_table_privilege('platform_app','platform.connection_target','INSERT'),
         has_table_privilege('platform_app','platform.ssh_attestations','UPDATE'),
         has_table_privilege('platform_app','platform.connection_target','DELETE'),
         has_table_privilege('platform_app','platform.workload_secrets','INSERT')"""
            ),
        )
        a = admin()
        g = group(a)
        a.put(f"groups/{g}/members/{a.user}", dict(attached=True))
        allow_types(a, g, "asset", "server", "account")
        user, _ = create_user(a, [g])
        host = LabHost(self, a, user, g, module="automation")
        path = AS + "accounts/" + host.account + "/attestations"

        state = a.get(path)
        self.assertTrue(state["eligible"])
        self.assertEqual(
            [host.ip, 2222, "lab"],
            [state["server"]["address"], state["server"]["port"], state["server"]["region"]],
        )
        recorded = state["items"][0]
        self.assertEqual(
            ("automation", True, 1),
            (recorded["module"], recorded["valid"], recorded["generation"]),
        )
        # The product recorded exactly the fingerprint and principal that were verified.
        self.assertEqual(
            (host.host_key, host.principal),
            (recorded["host_key"], recorded["principal"]),
        )
        self.assertTrue(user.get(path)["items"][0]["valid"])
        vouch = dict(host_key=recorded["host_key"], principal=recorded["principal"], days=30)
        outsider, _ = create_user(a, [])
        outsider.get(path, status=404)
        outsider.post(path + "/automation", vouch, status=404)
        outsider.delete(path + "/automation", status=404)
        a.post(path + "/delivery", vouch, status=400)
        for bad in (dict(host_key="SHA256:short"), dict(principal="bad principal"), dict(days=0), dict(days=366)):
            a.post(path + "/automation", {**vouch, **bad}, status=400)
        self.assertEqual(1, a.get(path)["items"][0]["generation"])
        renewed = a.post(path + "/automation", vouch)
        self.assertEqual(2, renewed["generation"])
        # Thirty days were asked for; the one-day signing CA bounds the result.
        self.assertLessEqual(
            datetime.fromisoformat(renewed["expires_at"].replace("Z", "+00:00")) - datetime.now(timezone.utc),
            timedelta(days=1),
        )
        a.delete(path + "/automation")
        withdrawn = a.get(path)["items"][0]
        self.assertEqual((False, False), (withdrawn["enabled"], withdrawn["valid"]))
        # Withdrawing an already withdrawn attestation is idempotent.
        a.delete(path + "/automation")
        self.assertEqual(3, a.post(path + "/automation", vouch)["generation"])
        self.assertTrue(a.get(path)["items"][0]["valid"])
        outsider, _ = create_user(a, [])
        outsider.get(path, status=404)
        outsider.post(path + "/automation", vouch, status=404)
        wait_for(
            lambda: any(
                e["action"] == "account.attest" and e["result"] == "allowed" and e["actor"] == a.user
                for e in a.get("audit?module=asset&q=account.attest")["items"]
            ),
            20,
        )

        # A server named by hostname cannot carry a fingerprint.
        data = server(g)
        plain = user.post(AS + "servers", data)["id"]
        weak = user.post(
            AS + "accounts",
            dict(
                group_id=g,
                resource_id=plain,
                username="viewer",
                reference="vault:" + host.credential,
                purposes=["automation"],
            ),
        )["id"]
        state = a.get(AS + "accounts/" + weak + "/attestations")
        self.assertEqual(
            (False, "服务器的管理地址须为私网 IP，才能绑定主机指纹"),
            (state["eligible"], state["reason"]),
        )
        a.post(
            AS + "accounts/" + weak + "/attestations/automation",
            dict(host_key=recorded["host_key"], principal="other-" + uid()[:8], days=1),
            status=400,
        )

        # Audit rows carry the shape of a change and never its values.
        grant(a, g, plain, "server", "asset.server.update")
        route = AS + "servers/" + plain
        audit = "audit?module=asset&resource=" + plain
        wait_for(
            lambda: any(
                e["action"] == "server.create" and set(e["diff"]) == {"added"} and e["diff"]["added"] > 0
                for e in a.get(audit)["items"]
            ),
            20,
        )
        marker = "改名" + uid()[:6]
        user.put(route, {**data, "name": marker, "revision": 1})
        wait_for(
            lambda: any(e["action"] == "server.update" and e["diff"] == {"updated": 1} for e in a.get(audit)["items"]),
            20,
        )
        # A sibling group that can read the record still cannot change it.
        h = group(a)
        scope(a, h, ["asset"])
        denier, _ = create_user(a, [h])
        grant(a, h, plain, "server", "asset.server.read")
        denier.put(route, {**data, "name": "拒绝", "revision": 2}, status=403)
        wait_for(
            lambda: any(
                e["action"] == "server.update" and e["result"] == "denied" and e["diff"] == {} and e["actor"] == denier.user
                for e in a.get(audit)["items"]
            ),
            20,
        )
        page = a.get(audit)
        self.assertNotIn(marker, str(page["items"]))

        # A relay that gave up while the platform was down is visible and can be requeued.
        denier.get("delivery", status=403)
        denier.post("delivery/asset/retry", status=403)
        a.post("delivery/not-a-module/retry", status=404)
        a.post("delivery/ops-worker/retry", status=404)
        event, rid = uid(), uid()
        DEPLOY.sql(
            f"""SET search_path=asset;
            INSERT INTO outbox(event_id,type,actor,request_id,resource_id,data,destination,attempts,dead_at,last_error)
            VALUES('{event}','asset.server.read.v1','probe','{uid()}','{rid}',
              '{{"action":"server.read","resource":{{"type":"server","id":"{rid}"}},"result":"allowed","receipt":"","diff":{{}}}}',
              'audit',8,now(),'platform.request.dependency');"""
        )

        def asset_report():
            return next(m for m in a.get("delivery")["modules"] if m["id"] == "asset")

        def reported():
            # The module reports every few seconds; wait for this event to show up.
            return next((s for s in asset_report()["samples"] if s["event_id"] == event), None)

        sample = wait_for(reported, 25)
        self.assertEqual("ready", asset_report()["state"])
        self.assertGreaterEqual(asset_report()["dead"], 1)
        self.assertEqual(("platform.request.dependency", 8), (sample["last_error"], sample["attempts"]))
        self.assertNotIn('"diff":{}', str(asset_report()))
        # Every enabled module reports; none of them is read by the platform directly.
        self.assertEqual(
            sorted(m["id"] for m in a.get("module-catalog")["modules"] if m["enabled"]),
            sorted(m["id"] for m in a.get("delivery")["modules"]),
        )
        self.assertTrue(a.post("delivery/asset/retry")["requested"])
        # The module collects the request with its next report and hands the event over.
        wait_for(
            lambda: any(e["event_id"] == event for e in a.get("audit?module=asset&resource=" + rid)["items"]),
            30,
        )
        wait_for(lambda: (asset_report()["dead"], asset_report()["pending"]) == (0, 0), 20)
        # Every dead letter of the module was handed over, not only the one inserted here.
        self.assertEqual("0", DEPLOY.sql("SELECT count(*) FROM asset.outbox WHERE sent_at IS NULL"))
        self.assertFalse(asset_report()["requeue"])

    def test_console_scripts(self):
        """The deployment command-line tools sign in and call the same API as the console."""
        a = admin()
        g = group(a)
        a.put(f"groups/{g}/members/{a.user}", dict(attached=True))
        allow_types(a, g, "asset", "server", "account")
        user, _ = create_user(a, [g])
        tag = uid()[:8]
        ca = str(STORE / "ca/tls.crt")
        key = a.post(
            "credentials", dict(name="cli-" + tag, group=g, kind="key", days=1, secret=password())
        )
        out = io.StringIO()
        with redirect_stdout(out):
            database_target.main(
                [
                    "--deployment-port", "14443",
                    "--name", "cli-db-" + tag,
                    "--host", "postgres",
                    "--database", "postgres",
                    "--user", "cli_ro",
                    "--credential", key["id"],
                    "--ca", ca,
                ]
            )
        rows = {t["name"]: t for t in a.get("connection-targets")}
        self.assertEqual(
            ("postgres", "cli_ro", "postgres", []),
            (
                rows["cli-db-" + tag]["provider"],
                rows["cli-db-" + tag]["login"],
                rows["cli-db-" + tag]["dbname"],
                rows["cli-db-" + tag]["operations"],
            ),
        )
        with redirect_stdout(out):
            monitor_target.main(
                [
                    "langfuse",
                    "--deployment-port", "14443",
                    "--name", "cli-lf-" + tag,
                    "--host", "langfuse.example.test",
                    "--ca", ca,
                    "--credential", key["id"],
                    "--public-key", "pk-lf-" + tag,
                    "--metrics-v1",
                ]
            )
        self.assertIn("registered", out.getvalue())
        rows = {t["name"]: t for t in a.get("connection-targets")}
        self.assertEqual(
            ("langfuse", "pk-lf-" + tag, "/api/public/metrics"),
            (
                rows["cli-lf-" + tag]["provider"],
                rows["cli-lf-" + tag]["login"],
                rows["cli-lf-" + tag]["operations"][1]["path"],
            ),
        )

        # An SSH host attestation is recorded and withdrawn with the same tool.
        address = lab_address()
        host = user.post(AS + "servers", server(g, "命令行主机", address=address))["id"]
        signing = a.post(
            "credentials", dict(name="cli-ca-" + tag, group=g, kind="ssh", days=1, secret=password())
        )
        account = user.post(
            AS + "accounts",
            dict(
                group_id=g,
                resource_id=host,
                username="reporter",
                reference="vault:" + signing["id"],
                purposes=["automation"],
            ),
        )["id"]
        fingerprint = "SHA256:" + base64.b64encode(hashlib.sha256(tag.encode()).digest()).decode().rstrip("=")
        common = ["--deployment-port", "14443", "--module", "automation", "--server", host, "--account", account]
        with redirect_stdout(out):
            attest.main(
                common
                + ["--fingerprint", fingerprint, "--principal", "cli-" + tag, "--days", "30"]
            )
        self.assertIn("Attestation recorded until", out.getvalue())
        state = a.get(AS + "accounts/" + account + "/attestations")["items"][0]
        self.assertEqual(
            (fingerprint, "cli-" + tag, True, address),
            (state["host_key"], state["principal"], state["valid"], state["address"]),
        )
        # Thirty days were asked for; the one-day signing credential bounds the result.
        self.assertLessEqual(
            datetime.fromisoformat(state["expires_at"].replace("Z", "+00:00")) - datetime.now(timezone.utc),
            timedelta(days=1),
        )
        out.truncate(0)
        out.seek(0)
        with redirect_stdout(out):
            attest.main(common + ["--fingerprint", fingerprint, "--principal", "cli-" + tag, "--disable"])
        self.assertIn("Attestation withdrawn.", out.getvalue())
        self.assertFalse(a.get(AS + "accounts/" + account + "/attestations")["items"][0]["enabled"])


if __name__ == "__main__":
    unittest.main(verbosity=2)
