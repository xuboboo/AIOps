"""Upgrade installed D0 services and workers without bootstrapping new identities."""

import argparse
import json
import os
import shutil
import ssl
import tempfile
import urllib.request

from pathlib import Path

from catalog import TRUST
from runners import active
from d0 import Deployment, LOCAL, ROOT, build_image, run


def target(port):
    matches = []
    if not 1 <= port <= 65535:
        raise ValueError("Invalid port")
    for path in LOCAL.glob("aiops*/compose.json"):
        if path.parent.resolve().parent != LOCAL.resolve():
            continue
        cfg = json.loads(path.read_text(encoding="utf-8"))
        binding = cfg.get("services", {}).get("gateway", {}).get("ports", [])
        if binding == [f"127.0.0.1:{port}:443"]:
            matches.append(path.parent.name)
    if len(matches) != 1:
        raise RuntimeError(
            f"Expected exactly one existing .local/aiops*/compose.json on port {port}, found {len(matches)}. Run from the original deployment checkout."
        )
    return Deployment(matches[0])


def replace_file(path, contents):
    f = tempfile.NamedTemporaryFile(dir=path.parent, delete=False)
    staged = Path(f.name)
    try:
        with f:
            f.write(contents)
            f.flush()
            os.fsync(f.fileno())
        staged.replace(path)
    finally:
        staged.unlink(missing_ok=True)


def upgrade_plan(services):
    modules = [name for name in TRUST if name in services]
    workers = [name for name in active(modules) if name in services]
    return ["platform", "gateway", *modules, *workers], ["platform", *modules]


def verify_existing(where, schemas):
    root = where / "secrets"
    required = [
        "ca/tls.crt",
        "platform/vault_key",
        *[name + "/db_runtime" for name in schemas],
    ]
    for rel in required:
        path = root / rel
        if not path.is_file() or path.stat().st_size == 0:
            raise RuntimeError(
                f"Missing deployment material: {rel}. Restore from the original installation."
            )
    if (root / "platform/vault_key").stat().st_size != 32:
        raise RuntimeError("Invalid vault key size")


def probe(d, port):
    ctx = ssl.create_default_context(cafile=str(d.where / "secrets/ca/tls.crt"))
    opener = urllib.request.build_opener(
        urllib.request.ProxyHandler({}), urllib.request.HTTPSHandler(context=ctx)
    )
    with opener.open(
        f"https://127.0.0.1:{port}/api/v1/auth/options", timeout=10
    ) as res:
        if res.status != 200 or "renewable" not in json.load(res):
            raise RuntimeError("Console did not respond")


def upgrade(port):
    d = target(port)
    old_config, old_lock = d.file.read_bytes(), d.lock.read_bytes()
    config, records = json.loads(old_config), json.loads(old_lock)
    components, schemas = upgrade_plan(config["services"])
    verify_existing(d.where, schemas)
    for key in components:
        if config["services"][key]["image"] != records[key]["image"]:
            raise RuntimeError("Compose and image lock disagree. No changes made.")
    probe(d, port)
    print(
        f"Updating {d.name} at 127.0.0.1:{port}, retaining all volumes, users, service scopes and module settings.",
        flush=True,
    )
    npm = shutil.which("npm.cmd" if os.name == "nt" else "npm")
    if not (ROOT / "frontend/node_modules").is_dir():
        run(npm, "--prefix", "frontend", "ci")
    run(npm, "--prefix", "frontend", "run", "build")
    for key in components:
        records[key] = build_image(key)
        config["services"][key]["image"] = records[key]["image"]
    if (d.file.read_bytes(), d.lock.read_bytes()) != (old_config, old_lock):
        raise RuntimeError("Concurrent deployment detected. No changes made.")

    d.migrate_existing(schemas)

    def apply():
        d.compose(
            "up", "-d", "--no-deps", "--wait", "--wait-timeout", "100", *components
        )
        probe(d, port)

    try:
        replace_file(d.file, json.dumps(config, indent=2).encode())
        apply()
        replace_file(d.lock, json.dumps(records, indent=2).encode())
    except BaseException:
        print("Upgrade interrupted, restoring the original images.", flush=True)
        if d.file.read_bytes() != old_config:
            replace_file(d.file, old_config)
        if d.lock.read_bytes() != old_lock:
            replace_file(d.lock, old_lock)
        apply()
        raise
    print(f"Ready at https://localhost:{port}/system?open=all", flush=True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--port", type=int, required=True)
    upgrade(parser.parse_args().port)
