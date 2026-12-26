"""Renew the short-lived credentials of the local demonstration in place.

Every credential issued by the demo fixture lasts one day.  Rather than
rebuilding the demo (which would discard its approvals, analysis records and
audit trail), this rotates each credential through the product API: same
group, kind and name, so the credential gains a version instead of a new
identity.  The matching synthetic Prometheus, Git mirror and SSH fixtures are
updated with the new secret, and host attestations and the bastion policy
window are renewed so the restored credentials can actually be used.

Run through `python scripts/demo.py rotate` and do not run it while a build,
release, inspection or session is in progress.
"""

from datetime import datetime, timedelta, timezone
import json
import subprocess
import time

from client import BASE, DEPLOY, STORE, admin, fixture_options, password
from d0 import POSTGRES, run

AS = "/api/asset/v1/"
B = "/api/bastion/v1/"
A = "/api/alert/v1/"
D = "/api/delivery/v1/"
STATE = DEPLOY.where / "demo-state.json"


def _credential(a, *, credential_id=None, name=None, kind=None):
    rows = a.get("credentials")
    for row in rows:
        if credential_id is not None and row["id"] != credential_id:
            continue
        if name is not None and row["name"] != name:
            continue
        if kind is not None and row["kind"] != kind:
            continue
        return row
    raise RuntimeError("演示凭据不存在：" + (name or credential_id or kind or ""))


def _renew(a, row, secret, days):
    """Rotate a credential in place; the id stays, the version increases."""
    result = a.post(
        "credentials",
        dict(name=row["name"], group=row["group_id"], kind=row["kind"], secret=secret, days=days),
    )
    if result["id"] != row["id"] or result["version"] != row["version"] + 1:
        raise RuntimeError("凭据版本不符合预期")
    return result["version"]


def _wait_healthy(a, connection, seconds=45):
    end = time.monotonic() + seconds
    healthy = False
    while time.monotonic() < end:
        healthy = a.post("connections/" + connection + "/test")["healthy"]
        if healthy:
            return True
        time.sleep(1)
    raise RuntimeError("连接测试未恢复：" + connection)


def _credential_of_connection(a, connection):
    conn = next(c for c in a.get("connections") if c["id"] == connection)
    target = next(t for t in a.get("connection-targets") if t["id"] == conn["target_id"])
    return _credential(a, credential_id=target["credential_id"])


def _rotate_git(a, state, days):
    connection = state["mirror"][0]
    row = _credential_of_connection(a, connection)
    if row["kind"] != "key":
        raise RuntimeError("Git 镜像连接不是密钥凭据")
    secret = password()
    key = STORE / row["name"] / "key"
    key.write_text(secret, encoding="utf-8")
    _renew(a, row, secret, days)
    container = DEPLOY.name + "-" + row["name"]
    subprocess.run(["docker", "restart", container], check=True, capture_output=True)
    # The mirror reads its bearer key once at start; confirm the bind mount
    # exposes the new contents before calling the connection healthy.
    visible = ""
    for _ in range(30):
        visible = subprocess.run(
            ["docker", "exec", container, "cat", "/run/secrets/key"], capture_output=True
        ).stdout.decode("utf-8", "replace").strip()
        if visible == secret:
            break
        time.sleep(1)
    if visible != secret:
        raise RuntimeError("Git 镜像未读取到新密钥")
    _wait_healthy(a, connection)
    print("Git 连接凭据已轮换：", row["name"], "→ v" + str(row["version"] + 1), flush=True)


def _rotate_ssh(a, state, days):
    from attest import approve
    from ssh_fixture import keys

    for module, key in (
        ("automation", "automation.host"),
        ("bastion", "bastion.host"),
        ("delivery", "delivery.host"),
    ):
        entry = state[key]
        account = entry["account_id"]
        record = a.get(AS + "accounts/" + account + "/attestations")
        att = next(v for v in record["items"] if v["module"] == module)
        name = record["server"]["name"]
        row = _credential(a, name=name, kind="ssh")
        secret, public = keys()
        tag = att["principal"].removeprefix("test-")
        folder = STORE / "test-hosts" / tag
        (folder / "ca.pub").write_bytes(public + b"\n")
        container = name
        seen = b""
        for attempt in range(2):
            seen = subprocess.run(
                ["docker", "exec", container, "cat", "/lab/ca.pub"], capture_output=True
            ).stdout.strip()
            if seen == public:
                break
            subprocess.run(["docker", "restart", container], check=True, capture_output=True)
            time.sleep(1)
        if seen != public:
            raise RuntimeError("SSH 目标未读取到新的 CA：" + container)
        _renew(a, row, secret.decode(), days)
        # A rotated CA has to be attested again: the old attestation is bound
        # to the previous credential version.  The host key and principal did
        # not change and were verified when the demo was created.
        approve(
            a,
            module=module,
            server=entry["server_id"],
            account=account,
            fingerprint=att["host_key"],
            principal=att["principal"],
            days=days,
        )
        after = a.get(AS + "accounts/" + account + "/attestations")["items"][0]
        if not after["valid"] or after["credential_rotated"]:
            raise RuntimeError("主机证明未恢复有效：" + module)
        print(
            "SSH 凭据已轮换并重新证明：",
            module,
            name,
            "→ v" + str(row["version"] + 1),
            "generation",
            after["generation"],
            flush=True,
        )


def _refresh_delivery_environment(a, state):
    """Re-resolve the delivery target after its SSH attestation changed.

    An environment snapshots the attested SSH endpoint, including credential
    version and attestation generation.  Re-attestation increments the
    generation, so a previously created environment is expected to reject
    new releases.  Delivery has no environment edit API: create it again from
    the same server and account and grant the same release actions.
    """
    server = state["delivery.host"]["server_id"]
    current = DEPLOY.sql(
        "SELECT x.credential_version || '|' || x.generation FROM platform.ssh_attestations x "
        "JOIN platform.services s ON s.id=x.issuer WHERE s.name='delivery' AND x.server_id='" + server + "'"
    ).strip()
    snapshot = DEPLOY.sql(
        "SELECT coalesce(data->'target'->'host'->>'credential_version','') || '|' || "
        "coalesce(data->'target'->'host'->>'generation','') FROM delivery.records WHERE id='" + state["env"] + "'"
    ).strip()
    if current and snapshot == current:
        print("交付环境快照与当前主机证明一致。", flush=True)
        return
    group = (STORE / "install/group").read_text(encoding="utf-8").strip()
    stamp = datetime.now(timezone.utc).strftime("%Y%m%d-%H%M%S")
    new = a.post(
        D + "environments",
        dict(name="商城集成环境 · 轮换 " + stamp, application_id=state["app"], **state["delivery.host"]),
    )["id"]
    role = a.post(
        "roles",
        dict(
            name="演示 · 测试环境发布 · " + stamp,
            description="轮换后重新核验的发布环境",
            permissions=["delivery.environment.publish", "delivery.environment.rollback"],
        ),
    )["id"]
    a.post("bindings", dict(group_id=group, role_id=role, resource_type="environment", resource_id=new))
    state["env"] = new
    staged = STATE.with_suffix(".next")
    staged.write_text(json.dumps(state, indent=2, ensure_ascii=False), encoding="utf-8")
    staged.replace(STATE)
    print("交付环境已按新的主机证明重建：", new, "（原环境快照 " + snapshot + "，当前 " + current + "）", flush=True)


def _renew_bastion_window(a, state):
    """The demo's bastion policy is also bounded to about one day."""
    policy = a.get(B + "policies/" + state["policy"])
    data = policy["data"]
    now = datetime.now(timezone.utc)
    body = dict(
        server_id=data["server_id"],
        account_id=data["account_id"],
        mode=data["mode"],
        starts_at=(now - timedelta(seconds=120)).isoformat(timespec="seconds"),
        ends_at=(now + timedelta(seconds=85000)).isoformat(timespec="seconds"),
        max_seconds=data["max_seconds"],
        idle_seconds=data["idle_seconds"],
        operations=data["operations"],
        recording=data["recording"],
        retention_days=data["retention_days"],
        require_ticket=data["require_ticket"],
        allow_parallel=data["allow_parallel"],
        name=policy["name"],
        state=policy["state"],
        revision=policy["revision"],
    )
    saved = a.put(B + "policies/" + state["policy"], body)
    print("堡垒机策略时段已续期至", saved["data"]["ends_at"], flush=True)


def _source(a, source_id):
    return next(v for v in a.get(A + "sources")["items"] if v["id"] == source_id)


def _rotate_alert(a, state, days):
    from test_alert import deliver, web_signal

    source = state["source"]
    row = _credential(a, credential_id=state["webhook"])
    secret_path = STORE / "install/demo-webhook"
    old_secret = secret_path.read_bytes().decode()
    secret = password()
    secret_path.write_text(secret, encoding="utf-8")
    _renew(a, row, secret, days)

    record = _source(a, source)
    if record["state"] != "active":
        raise RuntimeError("告警来源当前不在启用状态")
    # The old bearer token must stop working with the rotated credential.
    now = datetime.now(timezone.utc)

    def signal(start, end=None):
        return web_signal(
            state["host"],
            (now - timedelta(minutes=start)).isoformat(timespec="seconds").replace("+00:00", "Z"),
            (now - timedelta(minutes=end)).isoformat(timespec="seconds").replace("+00:00", "Z") if end else None,
        )

    deliver(source, old_secret, [signal(14)], status=401)
    # Going through test state re-validates the same rule with the new token.
    a.put(A + "sources/" + source, dict(state="test", revision=record["revision"]))
    out = deliver(source, secret, [signal(14), signal(14, 13)])
    if out["stage"] != "test" or any(v.get("status") != "test" for v in out["items"]):
        raise RuntimeError("新令牌的测试投递未被接受")
    current = _source(a, source)
    a.put(A + "sources/" + source, dict(state="active", revision=current["revision"]))
    if _source(a, source)["state"] != "active":
        raise RuntimeError("告警来源未恢复激活")
    print("告警来源令牌已轮换并重新演练：", row["name"], "→ v" + str(row["version"] + 1), flush=True)


def _run_prometheus(container, label, folder):
    """Recreate the synthetic Prometheus exactly as the fixture created it."""
    from bootstrap import cert
    from prom_fixture import BINARY

    # docker stop/start or restart does not restore the non-root
    # Prometheus's tmpfs permissions; recreate the container instead.
    subprocess.run(["docker", "rm", "-f", container], check=False, capture_output=True)
    ca, key = cert(STORE, "ca")
    cert(STORE, label, ca, key)
    run(
        "docker", "run", "-d", *fixture_options(), "--name", container,
        "--network", DEPLOY.name + "_control", "--network-alias", label,
        "--read-only", "--tmpfs", "/tsdb:rw,noexec,size=160m", "--cap-drop=ALL",
        "--security-opt", "no-new-privileges", "--memory", "256m", "--cpus", "0.7",
        "--user", "65534", "-v", str(BINARY) + ":/prometheus:ro",
        "-v", str(folder) + ":/etc/tls:ro", "--entrypoint", "/prometheus", POSTGRES,
        "--web.enable-remote-write-receiver", "--config.file=/etc/tls/prometheus.yml",
        "--web.config.file=/etc/tls/web.yml", "--storage.tsdb.path=/tsdb",
        "--storage.tsdb.retention.time=3h", "--log.level=error", quiet=True,
    )
    state_name = ""
    for _ in range(30):
        state_name = subprocess.run(
            ["docker", "inspect", container, "--format", "{{.State.Status}}"],
            capture_output=True, text=True,
        ).stdout.strip()
        if state_name == "running":
            break
        time.sleep(1)
    if state_name != "running":
        raise RuntimeError("合成 Prometheus 未启动")
    time.sleep(3)


def ensure_prometheus():
    """Bring the demo's synthetic Prometheus back after demo.py start.

    A stopped container gets a fresh /tsdb tmpfs that uid 65534 cannot
    write, so it exits again. The store is ephemeral by design: recreate
    the container with the existing files and let demo.py refresh add
    samples. This does not change any credential."""
    if DEPLOY.name != "aiops-demo" or BASE != "https://127.0.0.1:18443":
        raise RuntimeError("Only the isolated local demo is supported")
    state = json.loads(STATE.read_text(encoding="utf-8"))
    a = admin()
    container, connection = state["prom"]
    label = container.removeprefix(DEPLOY.name + "-")
    folder = STORE / label
    status = subprocess.run(
        ["docker", "inspect", container, "--format", "{{.State.Status}}"],
        capture_output=True, text=True,
    ).stdout.strip()
    if status == "running":
        try:
            _wait_healthy(a, connection, seconds=5)
            return
        except RuntimeError:
            pass
    _run_prometheus(container, label, folder)
    _wait_healthy(a, connection)
    print("合成 Prometheus 已按原参数重建。", flush=True)


def _rotate_monitoring(a, state, days):
    import bcrypt
    import yaml

    container, connection = state["prom"]
    label = container.removeprefix(DEPLOY.name + "-")
    folder = STORE / label
    web = folder / "web.yml"
    config = yaml.safe_load(web.read_text(encoding="utf-8"))
    row = _credential_of_connection(a, connection)
    secret = password()
    config["basic_auth_users"] = {
        "observer": bcrypt.hashpw(secret.encode(), bcrypt.gensalt(10)).decode()
    }
    web.write_text(yaml.safe_dump(config), encoding="utf-8")
    _run_prometheus(container, label, folder)
    _renew(a, row, secret, days)
    _wait_healthy(a, connection)
    print("监控连接凭据已轮换：", row["name"], "→ v" + str(row["version"] + 1), flush=True)


def rotate(days=1):
    """Rotate every demo credential, renew attestations and revalidate alert auth."""
    if DEPLOY.name != "aiops-demo" or BASE != "https://127.0.0.1:18443":
        raise RuntimeError("Only the isolated local demo is supported")
    if days < 1 or days > 30:
        raise RuntimeError("演示凭据只应短期有效")
    state = json.loads(STATE.read_text(encoding="utf-8"))
    a = admin()
    _rotate_monitoring(a, state, days)
    _rotate_git(a, state, days)
    _rotate_ssh(a, state, days)
    _refresh_delivery_environment(a, state)
    _renew_bastion_window(a, state)
    _rotate_alert(a, state, days)
    print("演示凭据已全部轮换，有效期为", days, "天。", flush=True)
