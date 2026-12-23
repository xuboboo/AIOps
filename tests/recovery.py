"""Cold backup, fresh restore and replica tests in a newly allocated local D0 project.

Only synthetic fixtures are accepted. This exercise deliberately has no project,
volume, SQL, key, or backup import arguments and cannot target an existing stack.
"""

import base64
import hashlib
import json
import os
import re
import secrets
import socket
import subprocess
import time

from cryptography.exceptions import InvalidTag
from cryptography.hazmat.primitives.ciphers.aead import AESGCM

import client
from client import admin, group, password, uid, wait_for, Client
from d0 import Deployment, LOCAL, run
from bootstrap import protect
from catalog import selected, validate, publish_sql
from shared import initialize, mc_shell, credentials
from test_asset import AS, allow_types, grant, server
from test_knowledge import K


def elapsed(t):
    return round(time.monotonic() - t, 2)


def store(name, data, key, location):
    iv = os.urandom(12)
    path = location / (name + ".enc")
    with path.open("xb") as output:
        output.write(iv + AESGCM(key).encrypt(iv, data, name.encode()))
    return path


def read(name, key, location):
    obj = (location / (name + ".enc")).read_bytes()
    return AESGCM(key).decrypt(obj[:12], obj[12:], name.encode())


def project():
    name = "aiops-drill-" + secrets.token_hex(5)
    if (LOCAL / name).exists() or run(
        "docker", "volume", "ls", "-q", "--filter", "name=" + name, quiet=True
    ):
        raise RuntimeError("Refusing existing address space")
    d = Deployment(name)
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        d.port = sock.getsockname()[1]
    client.BASE = "https://127.0.0.1:" + str(d.port)
    client.DEPLOY = d
    client.STORE = d.where / "secrets"
    d.archive = d.where / "backup"
    protect(d.archive)
    d.report = {"project": d.name}
    print("Isolated drill", name, flush=True)
    return d


def counter(d):
    return d.sql("""SET search_path=platform;
    SELECT (SELECT count(*) FROM users), (SELECT count(*) FROM groups),
    (SELECT count(*) FROM roles), (SELECT count(*) FROM bindings),
    (SELECT count(*) FROM migrations), (SELECT count(*) FROM module_catalog),
    (SELECT count(*) FROM services), (SELECT count(*) FROM service_identities),
    (SELECT count(*) FROM initial_policy), (SELECT count(*) FROM platform_settings);""")


def boot(d):
    # Only use validated D0 images already built for the current source checkout.
    start = time.monotonic()
    d.initialize([], d.port)
    assert not admin().get("navigation")
    before = counter(d)
    assert before.split("|")[:2] == ["1", "1"]
    d.initialize([], d.port, rebuild=["platform"])
    assert before == counter(d)
    d.report["empty_core"] = before
    d.report["core_twice_s"] = elapsed(start)
    print("Empty installation and idempotence", before, flush=True)
    replicas(d, admin())
    # Leading hyphens in valid, generated secrets must never be parsed as CLI flags.
    from bootstrap import private
    private(d.bootstrap.root/'minio/root-password','-'+password())
    private(d.bootstrap.root/'install/storage-knowledge','-'+password())
    current = selected(["asset", "knowledge"])
    d.initialize(current, d.port, rebuild=["platform"])
    before = counter(d)
    assert not admin().get("navigation")
    version = int(d.sql("SELECT version FROM platform.active_module_catalog"))
    d.sql(publish_sql(current, version))
    assert counter(d) == before
    for invalid in [
        [current[0], current[0]],
        [dict(current[0], contractVersion="v2")],
        [dict(current[0], requires=["knowledge"])],
        [dict(current[0], callbacks=["/internal/"])],
    ]:
        try:
            validate(invalid)
        except ValueError:
            pass
        else:
            raise AssertionError("Malformed catalog passed validation")
    try:
        d.sql(publish_sql([], version - 1))
    except RuntimeError:
        pass
    else:
        raise AssertionError("Stale catalog accepted")
    assert counter(d) == before
    assert int(d.sql("SELECT version FROM platform.active_module_catalog")) == version
    d.report["catalog"] = {"version": version, "counts": before, "invalid_rejected": 5}
    print("Composition and catalogue OK", version, flush=True)


def replicas(d, a):
    def scale(n):
        d.compose(
            "up",
            "-d",
            "--wait",
            "--wait-timeout",
            "120",
            "--no-recreate",
            "--scale",
            "platform=" + str(n),
            "platform",
            quiet=True,
        )

    def confirm(n, version):
        def consistent():
            return all(
                run(
                    "docker",
                    "exec",
                    f"{d.name}-platform-{i}",
                    "/service",
                    "probe",
                    quiet=True,
                )
                == f"ready settings={version}"
                for i in range(1, n + 1)
            )

        wait_for(consistent, 7)

    scale(2)
    settings = a.get("settings")
    v = settings["version"]
    confirm(2, v)
    start = time.monotonic()
    a.put("settings", {**settings, "title": "D0 " + uid()[:6]}, status=204)
    confirm(2, v + 1)
    change = elapsed(start)
    scale(3)
    confirm(3, v + 1)
    start = time.monotonic()
    a.post("settings/rollback", dict(version=v + 1, target=v), status=204)
    confirm(3, v + 2)
    reverted = elapsed(start)
    assert a.get("settings") == {**settings, "version": v + 2}
    scale(1)
    d.report["replicas"] = {
        "versions": [v, v + 1, v + 2],
        "update_s": change,
        "rollback_s": reverted,
    }
    print("Replica convergence", d.report["replicas"], flush=True)


def populate(d):
    a = admin()
    g = group(a)
    a.put(f"groups/{g}/members/{a.user}", dict(attached=True))
    allow_types(a, g, "asset", "server")
    allow_types(a, g, "knowledge", "library")
    s = a.post(AS + "servers", server(g), status=201)
    lib = a.post(K + "libraries", dict(group_id=g, name="恢复测试"), status=201)
    grant(a, g, lib["id"], "library", "knowledge.library.write")
    url = K + "libraries/" + lib["id"] + "/documents"
    raw = "测试备份 " + uid()
    doc = a.post(url, dict(name="手册.md", format="md", text=raw), status=201)
    d.document = url + "/" + doc["id"]
    d.server = AS + "servers/" + s["id"]
    d.marker = raw
    d.visitor = "visitor-" + uid()[:10]
    d.pwd = password()
    other = group(a)
    a.post(
        "users",
        dict(username=d.visitor, display_name="已撤权", password=d.pwd, groups=[other]),
    )
    client.scope(a, other, ["asset"])
    grant_id = grant(a, other, s["id"], "server", "asset.server.read")
    u = Client(d.visitor, d.pwd)
    assert u.get(d.server)["id"] == s["id"]
    a.delete("bindings/" + grant_id)
    u.get(d.server, status=404)
    d.credential = password()
    k = a.post(
        "credentials",
        dict(name="恢复验证", kind="key", days=1, group=g, secret=d.credential),
    )
    d.credential_id = k["id"]
    d.trace = a.trace
    d.stale = a
    d.report.update(server=s["id"], document=doc["id"], request_id=d.trace)
    wait_for(lambda: a.get("audit?request_id=" + d.trace)["total"] > 0)
    assert a.get(d.document)["version"]["text"] == d.marker
    print("Fixtures ready", d.trace, flush=True)


def pg(d, *args, data=None):
    proc = subprocess.run(
        ["docker", "exec", "-i", d.name + "-postgres-1", *args],
        input=data or b"",
        capture_output=True,
        timeout=120,
    )
    if proc.returncode:
        # pg_restore errors can contain object content or credential hashes.
        raise RuntimeError(f"{args[0]} failed with exit {proc.returncode}")
    return proc.stdout


def object_bytes(d, key, value=None):
    assert re.fullmatch(r"document/[a-f0-9-]{36}/[a-f0-9]{64}", key)
    conf = credentials(d.bootstrap)[0]["knowledge"]
    script = f"""/mc alias set --api S3v4 -- library https://minio:9000 {conf["access"]} {conf["secret"]} >/dev/null
"""
    if value is not None:
        assert key.endswith("/" + hashlib.sha256(value).hexdigest())
        script += f"echo {base64.b64encode(value).decode()} | base64 -d | /mc pipe library/aiops-knowledge/{key} >/dev/null\n"
    script += f"/mc cat library/aiops-knowledge/{key} | base64"
    return base64.b64decode(mc_shell(d, script))


def signature(d):
    return d.sql("""SELECT
    (SELECT string_agg(checksum,',' ORDER BY name) FROM platform.migrations),
    (SELECT string_agg(checksum,',' ORDER BY name) FROM asset.migrations),
    (SELECT string_agg(checksum,',' ORDER BY name) FROM knowledge.migrations),
    (SELECT string_agg(id,',' ORDER BY id) FROM platform.bindings),
    (SELECT string_agg(id,',' ORDER BY id) FROM asset.records),
    (SELECT string_agg(id,',' ORDER BY id) FROM knowledge.records),
    (SELECT string_agg(object->>'digest',',' ORDER BY document,version) FROM knowledge.versions);""")


def backup(d):
    t = time.monotonic()
    d.compose("stop", "gateway", "knowledge", "asset", "platform", quiet=True)
    d.signature = signature(d)
    d.key = AESGCM.generate_key(bit_length=256)
    d.wrap = AESGCM.generate_key(bit_length=256)
    vault = (client.STORE / "platform/vault_key").read_bytes()
    store("vault", vault, d.wrap, d.archive)
    for file, names in [
        ("all", ["platform", "asset", "knowledge"]),
        ("control", ["platform", "asset"]),
        ("module", ["knowledge"]),
    ]:
        params = [opt for name in names for opt in ("-n", name)]
        body = pg(d, "pg_dump", "-U", "postgres", "-Fc", *params, "postgres")
        assert body.startswith(b"PGDMP") and vault not in body
        store(file, body, d.key, d.archive)
    ref = json.loads(d.sql("SELECT object FROM knowledge.versions"))
    d.object = ref["key"]
    content = object_bytes(d, d.object)
    assert (
        content == d.marker.encode()
        and hashlib.sha256(content).hexdigest() == ref["digest"]
    )
    store("original", content, d.key, d.archive)
    for path in d.archive.glob("*.enc"):
        assert (
            vault not in path.read_bytes()
            and d.credential.encode() not in path.read_bytes()
        )
    d.report.update(backup_s=elapsed(t), object_digest=ref["digest"], writes_lost=0)
    print("Encrypted cold snapshot", ref["digest"], flush=True)
    d.compose("down", quiet=True)


def restore(d, partial=False):
    flavor = "single" if partial else "full"
    print("Starting", flavor, flush=True)
    t = time.monotonic()
    config = json.loads(d.file.read_text(encoding="utf-8"))
    for name in ("database", "objects", "messages"):
        volume = d.name + "_" + flavor + "_" + name
        assert not run(
            "docker", "volume", "ls", "-q", "--filter", "name=" + volume, quiet=True
        )
        config["volumes"][name] = {"name": volume}
    # The wrapping key is a separate, short-lived input, never in the archive.
    root = read("vault", d.wrap, d.archive)
    from bootstrap import private

    mounted = client.STORE / ("recovered-" + flavor)
    protect(mounted)
    for filename in ("db_runtime", "tls.crt", "tls.key", "ca.crt"):
        private(mounted / filename, (client.STORE / "platform" / filename).read_bytes())
    private(mounted / "vault_key", root)
    config["services"]["platform"]["volumes"] = [
        f"./secrets/{mounted.name}:/run/secrets:ro"
    ]
    d.file.write_text(json.dumps(config, indent=2), encoding="utf-8")
    d.compose("up", "--wait", "-d", "postgres", quiet=True)
    d.sql(
        "REVOKE CREATE ON SCHEMA public FROM PUBLIC; REVOKE TEMP ON DATABASE postgres FROM PUBLIC;"
    )
    for name in ("platform", "asset", "knowledge"):
        d.sql(d.bootstrap.role_statements(name))
        assert d.sql(f"SELECT 'search_path={name}'=ANY(rolconfig) FROM pg_roles "
                     f"WHERE rolname='{name}_app'") == "t"
    params = [
        "pg_restore",
        "-U",
        "postgres",
        "-d",
        "postgres",
        "--single-transaction",
        "--exit-on-error",
    ]
    pg(
        d,
        *params,
        data=read("control" if partial else "all", d.key, d.archive),
    )
    d.sql("""BEGIN; SET LOCAL search_path=platform;
        UPDATE sessions SET revoked_at=now() WHERE revoked_at IS NULL;
        UPDATE delegations SET revoked_at=now() WHERE revoked_at IS NULL;
        UPDATE tokens SET revoked_at=now() WHERE revoked_at IS NULL;
        UPDATE leases SET revoked_at=now() WHERE revoked_at IS NULL;
        DELETE FROM resource_tickets;
        COMMIT;""")
    if partial:
        assert d.sql("SELECT to_regnamespace('knowledge') IS NULL") == "t"
        before = counter(d)
        module_start = time.monotonic()
        pg(d, *params, data=read("module", d.key, d.archive))
        assert counter(d) == before
        d.report["single_db_s"] = elapsed(module_start)
    assert signature(d) == d.signature
    cipher = bytes.fromhex(
        d.sql(
            "SELECT encode(cipher,'hex') FROM platform.credentials WHERE id='"
            + d.credential_id
            + "'"
        )
    )

    def recover(key):
        return AESGCM(key).decrypt(cipher[:12], cipher[12:], d.credential_id.encode())

    try:
        recover(os.urandom(32))
    except InvalidTag:
        pass
    else:
        raise AssertionError("unrelated vault key accepted")
    assert recover(root) == d.credential.encode()
    initialize(d)
    content = read("original", d.key, d.archive)
    assert object_bytes(d, d.object, content) == content
    d.compose("up", "-d", "--wait", "platform", quiet=True)
    d.compose("up", "-d", "--wait", "asset", "knowledge", "gateway", quiet=True)
    d.stale.get("me", status=401)
    a = admin()
    assert a.get(d.document)["version"]["text"] == d.marker
    assert a.get(d.server)["id"] == d.report["server"]
    assert a.get("audit?request_id=" + d.trace)["total"] > 0
    Client(d.visitor, d.pwd).get(d.server, status=404)
    ref = "credentials/" + d.credential_id
    assert a.post(ref + "/reference")["reference"] == "vault:" + d.credential_id
    a.delete(ref)
    a.post(ref + "/reference", status=403)
    d.report[flavor + "_restore_s"] = elapsed(t)
    print(
        "Restored",
        flavor,
        "and verified identity, revocation, audit, original and reference",
        flush=True,
    )
    d.compose("down", quiet=True)


def cleanup(d):
    if not re.fullmatch("aiops-drill-[a-f0-9]{10}", d.name):
        raise RuntimeError("only isolated test projects may be removed")
    if d.file.exists():
        d.compose("down", quiet=True)
    # Only fresh volumes allocated inside this run bear both the expected
    # resource name and this random project's Compose ownership label.
    names = {
        d.name + "_" + prefix + volume
        for prefix in ("", "single_", "full_")
        for volume in ("database", "objects", "messages")
    }
    owned = run(
        "docker",
        "volume",
        "ls",
        "-q",
        "--filter",
        "label=com.docker.compose.project=" + d.name,
        quiet=True,
    )
    for volume in owned.splitlines():
        if volume in names:
            run("docker", "volume", "rm", volume, quiet=True)


def main():
    if not __debug__:
        raise RuntimeError("Do not disable acceptance assertions")
    d = project()
    try:
        boot(d)
        populate(d)
        backup(d)
        restore(d)
        restore(d, True)
    finally:
        cleanup(d)
    print(json.dumps(d.report, sort_keys=True), flush=True)
    (d.where / "results.json").write_text(
        json.dumps(d.report, indent=2), encoding="utf-8"
    )


if __name__ == "__main__":
    main()
