"""Offline operator tool for labelled PostgreSQL 17 business containers.

The only restore destination is a new network-isolated instance. No source
write, user SQL, restore into an existing database, or plaintext dump on disk.
"""

import argparse
from datetime import datetime, timezone
import hashlib
import json
import os
import re
import secrets
import subprocess
import time

from cryptography.hazmat.primitives.ciphers.aead import AESGCM
from bootstrap import protect, private
from d0 import LOCAL, POSTGRES

STORE = LOCAL / "business-backups"
KEYS = LOCAL / "business-keys"
LIMIT = 128 * 1024**2
LABEL = "aiops.backup.database"


def docker(*args, body=None):
    result = subprocess.run(
        ["docker", *args],
        input=body,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        timeout=300,
    )
    if result.returncode:
        raise RuntimeError(
            f"docker {args[0]} failed; check service state and backup role permissions"
        )
    return result.stdout


def now():
    return datetime.now(timezone.utc).isoformat()


def event(action, ident, **fields):
    with (STORE / "events.jsonl").open("a", encoding="utf8") as f:
        f.write(json.dumps(dict(at=now(), action=action, id=ident, **fields)) + "\n")


def options(name):
    if not re.fullmatch(r"[a-zA-Z0-9][a-zA-Z0-9_.-]{0,100}", name):
        raise ValueError("Invalid source")
    source = json.loads(docker("container", "inspect", name))[0]
    db = (source["Config"]["Labels"] or {}).get(LABEL, "")
    if not re.fullmatch(r"business_[a-z][a-z0-9_]{0,50}", db):
        raise ValueError("Backup requires an opt-in business database label")
    return source["Id"], db


def backup(name):
    container, db = options(name)
    prefix = [
        "exec",
        "--user",
        "postgres",
        "-e",
        "PGOPTIONS=-c default_transaction_read_only=on",
        container,
    ]
    args = ["-w", "-U", "aiops_backup", "-d", db]
    meta = (
        docker(
            *prefix,
            "psql",
            "-XAt",
            *args,
            "-c",
            "SELECT current_setting('server_version_num'),pg_database_size(current_database())",
        )
        .decode()
        .strip()
        .split("|")
    )
    if int(meta[0]) // 10000 != 17 or int(meta[1]) > LIMIT:
        raise ValueError("Only PostgreSQL 17 databases up to 128 MiB")
    data = docker(
        *prefix,
        "pg_dump",
        *args,
        "-Fc",
        "--no-owner",
        "--no-privileges",
        "--lock-wait-timeout=10s",
    )
    if len(data) > LIMIT or not data.startswith(b"PGDMP"):
        raise ValueError("Invalid or oversized dump")
    ident = secrets.token_hex(16)
    manifest = dict(
        id=ident,
        source=name,
        database=db,
        created=now(),
        version=int(meta[0]),
        bytes=len(data),
        sha256=hashlib.sha256(data).hexdigest(),
    )
    aad = json.dumps(manifest, sort_keys=True).encode()
    key = private(KEYS / (ident + ".key"), AESGCM.generate_key(bit_length=256))
    iv = os.urandom(12)
    with (STORE / (ident + ".enc")).open("xb") as f:
        f.write(iv + AESGCM(key).encrypt(iv, data, aad))
    with (STORE / (ident + ".json")).open("xb") as f:
        f.write(aad)
    event("backup", ident, bytes=len(data))
    return manifest


def read(ident):
    if not re.fullmatch("[0-9a-f]{32}", ident):
        raise ValueError("Invalid backup ID")
    aad = (STORE / (ident + ".json")).read_bytes()
    manifest = json.loads(aad)
    data = (STORE / (ident + ".enc")).read_bytes()
    key = (KEYS / (ident + ".key")).read_bytes()
    raw = AESGCM(key).decrypt(data[:12], data[12:], aad)
    if (
        manifest["id"] != ident
        or manifest["bytes"] != len(raw)
        or manifest["sha256"] != hashlib.sha256(raw).hexdigest()
    ):
        raise ValueError("Backup validation failed")
    return manifest, raw


def drill(ident, *, keep=False):
    retained = False
    manifest, raw = read(ident)
    event("verified", ident)
    name = "aiops-drill-pg-" + secrets.token_hex(6)
    cid = (
        docker(
            "run",
            "--rm",
            "-d",
            "--name",
            name,
            "--network",
            "none",
            "--memory",
            "768m",
            "--pids-limit",
            "100",
            "--security-opt",
            "no-new-privileges",
            "--read-only",
            "--tmpfs",
            "/var/lib/postgresql/data:rw,nosuid,nodev,size=512m",
            "--tmpfs",
            "/var/run/postgresql:rw,nosuid,nodev,size=8m",
            "--tmpfs",
            "/tmp:rw,noexec,nosuid,nodev,size=16m",
            "-e",
            "POSTGRES_HOST_AUTH_METHOD=trust",
            POSTGRES,
            "postgres",
            "-c",
            "listen_addresses=",
        )
        .decode()
        .strip()
    )
    try:
        for _ in range(60):
            try:
                if docker("exec", cid, "cat", "/proc/1/comm").strip() == b"postgres":
                    docker("exec", cid, "pg_isready", "-U", "postgres")
                    break
            except RuntimeError:
                pass
            time.sleep(0.5)
        else:
            raise RuntimeError("Isolated restore instance not ready")
        docker(
            "exec",
            cid,
            "createuser",
            "-U",
            "postgres",
            "--no-superuser",
            "--no-createdb",
            "--no-createrole",
            "drill_owner",
        )
        docker(
            "exec", cid, "createdb", "-U", "postgres", "-O", "drill_owner", "recovered"
        )
        cmd = ["exec", "-i", "--user", "postgres", cid]
        dest = ["-U", "drill_owner", "-d", "recovered"]
        docker(
            *cmd,
            "pg_restore",
            *dest,
            "--no-owner",
            "--no-acl",
            "--exit-on-error",
            "--single-transaction",
            body=raw,
        )
        result = docker(
            *cmd,
            "psql",
            "-XAt",
            *dest,
            "-c",
            "SELECT count(*) FROM pg_catalog.pg_tables WHERE schemaname NOT IN ('information_schema','pg_catalog')",
        )
        tables = int(result)
        if not tables:
            raise RuntimeError("Restored database has no business tables")
        # Force a full read of restored table data, not just a catalog check.
        docker(*cmd, "pg_dump", *dest, "--data-only", "--file=/dev/null")
        result = dict(**manifest, restored_tables=tables)
        if keep:
            event("restored_isolated", ident, tables=tables, container=name)
            result.update(container=name, restored_database="recovered", temporary=True)
            retained = True
        else:
            event("drilled", ident, tables=tables)
        return result
    finally:
        if not retained:
            docker("stop", "-t", "3", cid)


def initialize():
    for folder in (STORE, KEYS):
        protect(folder)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "action", choices=("backup", "verify", "drill", "restore-isolated", "history")
    )
    parser.add_argument("target", nargs="?")
    args = parser.parse_args()
    initialize()
    if args.action == "history":
        history = STORE / "events.jsonl"
        print(history.read_text(encoding="utf8") if history.exists() else "No events")
    elif not args.target:
        parser.error("provide a labelled container name or backup ID")
    else:
        try:
            if args.action == "backup":
                result = backup(args.target)
            elif args.action == "verify":
                result, _ = read(args.target)
                event("verified", args.target)
            else:
                result = drill(args.target, keep=args.action == "restore-isolated")
            print(json.dumps(result))
        except Exception:
            event(
                args.action + "_failed",
                args.target if re.fullmatch("[0-9a-f]{32}", args.target) else None,
            )
            raise
