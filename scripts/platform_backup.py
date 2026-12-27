"""Platform backup, verification and isolated restore for the compose deployment.

Backup contains:
- database.sql.gz   : pg_dumpall of the PostgreSQL cluster (platform + all module schemas)
- secrets.tar.gz    : bootstrap secrets (CA, service certs, db passwords, vault_key, MinIO/Rabbit material)
- objects.tar.gz    : MinIO data volume when MinIO/objects volume is present (optional)
- config/           : compose.yaml, .env (if present), deploy BOM
- manifest.json     : metadata + SHA-256 checksums + data counts
- checksums.sha256

Restore always targets a NEW compose project (`--project`, default aiops-restore) and a separate
secrets directory. It never overwrites the source deployment. Active sessions/tokens/leases are
revoked and active occupancies are moved to unknown after restore, so a restore cannot revive a
stale grant or leave a pre-restore write lock active.

Usage:
  python scripts/platform_backup.py backup  [--project aiops] [--out DIR] [--secrets-dir PATH] [--skip-objects]
  python scripts/platform_backup.py verify  --from BACKUP_DIR
  python scripts/platform_backup.py restore --from BACKUP_DIR [--project aiops-restore] [--port 10001] [--bind 127.0.0.1] [--secrets-dir PATH]
"""

import argparse
import gzip
import hashlib
import json
import os
import secrets
import shutil
import socket
import subprocess
import sys
import tarfile
import time
import urllib.error
import urllib.request
from datetime import datetime, timezone
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
DEFAULT_COMPOSE = ROOT / "compose.yaml"
DEFAULT_PROJECT = "aiops"
BACKUP_SCHEMA = 1


def sha256(path):
    digest = hashlib.sha256()
    with Path(path).open("rb") as source:
        for block in iter(lambda: source.read(1 << 20), b""):
            digest.update(block)
    return digest.hexdigest()


def fail(message):
    print(f"backup error: {message}", file=sys.stderr)
    raise SystemExit(1)


def run(args, *, env=None, check=True, stdin=None, stdout=None, stderr=None):
    proc = subprocess.run(args, env=env, input=stdin, stdout=stdout, stderr=stderr)
    if check and proc.returncode != 0:
        raise RuntimeError(f"command failed ({proc.returncode}): {args[0]} {args[1] if len(args) > 1 else ''}")
    return proc


def compose_base(compose, project):
    return ["docker", "compose", "--project-name", project, "-f", str(compose)]


def compose_env(project, secrets_dir=None, port=None, bind=None, scheme=None):
    env = os.environ.copy()
    env["COMPOSE_PROJECT_NAME"] = project
    if secrets_dir is not None:
        env["AIOPS_SECRETS_DIR"] = str(secrets_dir)
    if port is not None:
        env["WEB_PORT"] = str(port)
    if bind is not None:
        env["WEB_BIND"] = str(bind)
    if scheme is not None:
        env["AIOPS_GATEWAY_SCHEME"] = scheme
    return env


def compose(compose_file, project, args, *, env=None, check=True, stdin=None, stdout=None, stderr=None):
    return run(compose_base(compose_file, project) + list(args), env=env, check=check, stdin=stdin, stdout=stdout, stderr=stderr)


def compose_capture(compose_file, project, args, env=None):
    proc = subprocess.run(compose_base(compose_file, project) + list(args), env=env, capture_output=True, text=True)
    if proc.returncode != 0:
        raise RuntimeError(f"docker compose {' '.join(args[:2])} failed: {proc.stderr.strip()[:200]}")
    return proc.stdout.strip()


def helper_image(compose_file, project, service, env=None):
    """Return the resolved image for a compose service (never pull an unpinned tag)."""
    proc = subprocess.run(compose_base(compose_file, project) + ["config", "--format", "json"], env=env, capture_output=True, text=True)
    if proc.returncode == 0:
        try:
            return json.loads(proc.stdout)["services"][service]["image"]
        except (KeyError, TypeError, ValueError):
            pass
    return os.environ.get("POSTGRES_IMAGE", "postgres:17")


def psql(compose_file, project, sql, env=None, *, check=True):
    proc = subprocess.run(compose_base(compose_file, project) + ["exec", "-T", "postgres", "psql", "-U", "postgres", "-d", "postgres",
                                                                  "-qAt", "-v", "ON_ERROR_STOP=1", "-c", sql],
                          env=env, capture_output=True)
    if check and proc.returncode != 0:
        raise RuntimeError("psql failed: " + proc.stderr.decode("utf-8", "replace").strip()[:300])
    return proc


def psql_value(compose_file, project, sql, env=None):
    return psql(compose_file, project, sql, env=env).stdout.decode("utf-8", "replace").strip()


def collect_counts(compose_file, project, env=None):
    queries = {
        "schemas": "SELECT count(*) FROM information_schema.schemata WHERE schema_name NOT LIKE 'pg_%' AND schema_name<>'information_schema'",
        "users": "SELECT count(*) FROM platform.users",
        "groups": "SELECT count(*) FROM platform.groups",
        "audit_rows": "SELECT count(*) FROM platform.platform_business_audit",
        "resources": "SELECT count(*) FROM platform.resources",
        "connections": "SELECT count(*) FROM platform.connections",
        "credentials": "SELECT count(*) FROM platform.credentials",
        "sessions_active": "SELECT count(*) FROM platform.sessions WHERE revoked_at IS NULL AND access_until>now()",
        "occupancies_active": "SELECT count(*) FROM platform.occupancies WHERE state='active'",
        "unknown_cases": "SELECT (SELECT count(*) FROM platform.occupancies WHERE state='unknown') + (SELECT count(*) FROM platform.dispatch WHERE state='unknown')",
    }
    out = {}
    for key, sql in queries.items():
        proc = psql(compose_file, project, sql, env=env, check=False)
        out[key] = int(proc.stdout.decode().strip() or 0) if proc.returncode == 0 else None
    return out


def postgres_version(compose_file, project, env=None):
    return psql_value(compose_file, project, "SHOW server_version", env=env)


def ensure_secure(path, *, directory=False):
    try:
        os.chmod(path, 0o700 if directory else 0o600)
    except OSError:
        pass


def writable_output(path):
    if path.exists() and any(path.iterdir()):
        fail(f"output directory is not empty: {path}")
    path.mkdir(parents=True, exist_ok=True)
    ensure_secure(path, directory=True)


def copy_metadata(compose_file, backup_dir):
    config = backup_dir / "config"
    config.mkdir(exist_ok=True)
    ensure_secure(config, directory=True)
    shutil.copy2(compose_file, config / "compose.yaml")
    for name in (".env", "deploy/bom.lock.json", "deploy/BOM.md"):
        source = ROOT / name
        if source.is_file():
            target = config / name
            target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(source, target)
    ensure_secure(config / "compose.yaml")


def tar_add_dir(tar, base, arcbase):
    for item in sorted(base.rglob("*")):
        if item.is_symlink():
            # Secret/config material must not smuggle links outside the archive.
            raise RuntimeError(f"refusing symlink in backup input: {item}")
        tar.add(item, arcname=str(Path(arcbase) / item.relative_to(base)), recursive=False)


def backup(args):
    compose_file = Path(args.compose).resolve()
    if not compose_file.is_file():
        fail(f"compose file not found: {compose_file} (is the new compose.yaml deployed?)")
    project = args.project
    secrets_dir = Path(args.secrets_dir).resolve()
    if not secrets_dir.is_dir():
        fail(f"secrets directory not found: {secrets_dir}")
    stamp = datetime.now(timezone.utc).strftime("%Y%m%dT%H%M%SZ")
    out = Path(args.out).resolve() if args.out else ROOT / ".local" / "backups" / f"{project}-{stamp}"
    writable_output(out)
    env = compose_env(project, secrets_dir=secrets_dir)

    running = compose_capture(compose_file, project, ["ps", "-q", "postgres"], env=env)
    if not running:
        fail("postgres service is not running for this project; start the deployment before backup")

    print("Backing up PostgreSQL cluster ...", flush=True)
    db_path = out / "database.sql.gz"
    cmd = compose_base(compose_file, project) + ["exec", "-T", "postgres", "pg_dumpall", "-U", "postgres"]
    with gzip.open(db_path, "wb", compresslevel=6) as target:
        proc = subprocess.Popen(cmd, env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
        shutil.copyfileobj(proc.stdout, target)
        err = proc.stderr.read().decode("utf-8", "replace")
        if proc.wait() != 0:
            fail(f"pg_dumpall failed; backup incomplete (safe to delete {out})")
        if err.strip():
            print(err.strip()[:300], file=sys.stderr)
    ensure_secure(db_path)
    server_version = postgres_version(compose_file, project, env=env)
    counts = collect_counts(compose_file, project, env=env)

    print("Backing up secrets (CA, certificates, vault_key, bootstrap passwords) ...", flush=True)
    secrets_path = out / "secrets.tar.gz"
    # The init role owns/hardens some secret directories for unprivileged
    # containers (uid 65532, mode 0400 on Linux). Archive via a root helper so a
    # normal host operator does not need read permission on those files.
    image = helper_image(compose_file, project, "postgres", env=env)
    run(["docker", "run", "--rm", "--network", "none",
         "-v", f"{secrets_dir}:/secrets:ro",
         "-v", f"{out}:/backup:rw",
         "--entrypoint", "tar", image,
         "-czf", "/backup/secrets.tar.gz", "-C", "/secrets", "."])
    ensure_secure(secrets_path)

    objects_note = ""
    objects_path = None
    volume_name = f"{project}_objects"
    inspect = subprocess.run(["docker", "volume", "inspect", volume_name], capture_output=True, text=True)
    minio_running = bool(compose_capture(compose_file, project, ["ps", "-q", "minio"], env=env))
    if args.skip_objects:
        objects_note = "skipped by operator (--skip-objects)"
    elif inspect.returncode != 0:
        objects_note = "skipped: no objects volume in this deployment"
    else:
        print("Backing up MinIO objects volume ...", flush=True)
        objects_path = out / "objects.tar.gz"
        restart_minio = False
        if minio_running:
            restart_minio = True
            compose(compose_file, project, ["stop", "minio"], env=env)
        try:
            image = helper_image(compose_file, project, "postgres", env=env)
            helper = ["docker", "run", "--rm", "--network", "none",
                      "-v", f"{volume_name}:/data:ro",
                      "-v", f"{out}:/backup:rw",
                      "--entrypoint", "tar", image,
                      "-czf", "/backup/objects.tar.gz", "-C", "/data", "."]
            run(helper)
        finally:
            if restart_minio:
                compose(compose_file, project, ["start", "minio"], env=env)
        ensure_secure(objects_path)

    print("Writing metadata and checksums ...", flush=True)
    copy_metadata(compose_file, out)
    files = {}
    for path in sorted(out.rglob("*")):
        if path.is_file() and path.name not in ("manifest.json", "checksums.sha256"):
            files[path.relative_to(out).as_posix()] = {"size": path.stat().st_size, "sha256": sha256(path)}
    manifest = {
        "schema": BACKUP_SCHEMA,
        "created_at": datetime.now(timezone.utc).isoformat(),
        "backup_id": f"{project}-{stamp}",
        "project": project,
        "compose_file": str(compose_file),
        "secrets_archive_root": "secrets directory contents",
        "postgres_version": server_version,
        "counts": counts,
        "objects": {"file": "objects.tar.gz", "included": objects_path is not None, "note": objects_note},
        "notes": "Restore to a NEW project. Active sessions/tokens/leases are revoked and active occupancies become unknown after restore. Backup contains plaintext-capable secret material; store off-host.",
        "files": files,
    }
    (out / "manifest.json").write_text(json.dumps(manifest, ensure_ascii=False, indent=2), encoding="utf-8")
    lines = [f"{entry['sha256']}  {name}" for name, entry in files.items()]
    (out / "checksums.sha256").write_text("\n".join(lines) + "\n", encoding="utf-8")
    ensure_secure(out / "manifest.json")
    ensure_secure(out / "checksums.sha256")
    print(f"BACKUP_OK {out}")
    print(f"  db={counts.get('users')} users / {counts.get('audit_rows')} audit rows; objects={'yes' if objects_path else 'no'}; PostgreSQL {server_version}")
    print("  Contains secrets including vault_key. Move it to controlled off-host media; never commit it or keep it only on this host.")


def verify_backup(backup_dir):
    backup_dir = Path(backup_dir).resolve()
    manifest_path = backup_dir / "manifest.json"
    if not manifest_path.is_file():
        fail("manifest.json not found")
    try:
        manifest = json.loads(manifest_path.read_text(encoding="utf-8"))
    except Exception as exc:  # noqa: BLE001
        fail(f"invalid manifest: {exc}")
    if manifest.get("schema") != BACKUP_SCHEMA:
        fail(f"unsupported backup schema: {manifest.get('schema')}")
    files = manifest.get("files") or {}
    required = {"database.sql.gz", "secrets.tar.gz", "config/compose.yaml"}
    missing = required - set(files)
    if missing:
        fail(f"required backup members missing: {sorted(missing)}")
    for name, entry in files.items():
        path = (backup_dir / name).resolve()
        if backup_dir not in path.parents and path != backup_dir:
            fail(f"unsafe member path: {name}")
        if not path.is_file():
            fail(f"missing backup file: {name}")
        if path.stat().st_size != entry.get("size"):
            fail(f"size mismatch: {name}")
        if sha256(path) != entry.get("sha256"):
            fail(f"checksum mismatch: {name}")
    with gzip.open(backup_dir / "database.sql.gz", "rb") as source:
        head = source.read(4096)
        if b"PostgreSQL database cluster dump" not in head:
            fail("database.sql.gz is not a pg_dumpall archive")
    with tarfile.open(backup_dir / "secrets.tar.gz", "r:gz") as tar:
        names = {name[2:] if name.startswith("./") else name for name in tar.getnames()}
        if "platform/vault_key" not in names:
            fail("secrets archive is missing platform/vault_key (cannot decrypt restored credentials)")
        if "install/admin-password" not in names:
            fail("secrets archive is missing install/admin-password")
        if "platform/tls.crt" not in names or "postgres/password" not in names:
            fail("secrets archive is missing service/postgres bootstrap files")
        for member in tar.getmembers():
            if member.name.startswith("/") or ".." in Path(member.name).parts or not (member.isfile() or member.isdir()):
                fail(f"unsafe secrets archive member: {member.name}")
        secrets_root = backup_dir / "secrets.tar.gz"
    objects = manifest.get("objects") or {}
    if objects.get("included"):
        if not (backup_dir / "objects.tar.gz").is_file():
            fail("manifest says objects are included but objects.tar.gz is missing")
        with tarfile.open(backup_dir / "objects.tar.gz", "r:gz") as tar:
            for member in tar:
                if member.name.startswith("/") or ".." in Path(member.name).parts:
                    fail(f"unsafe objects archive member: {member.name}")
    else:
        print("objects archive not included:", objects.get("note", "unknown"))
    print(f"VERIFY_OK {backup_dir} ({len(files)} files; database, secrets, metadata checksums and archive structure valid)")
    print("Integrity is not a restore drill; run restore to a new project and verify health/data before relying on it.")
    return manifest


def extract_tar_safely(archive, target):
    target.mkdir(parents=True, exist_ok=True)
    ensure_secure(target, directory=True)
    with tarfile.open(archive, "r:gz") as tar:
        for member in tar:
            name = member.name[2:] if member.name.startswith("./") else member.name
            if not name or name == ".":
                continue
            member_path = (target / name).resolve()
            if target not in member_path.parents and member_path != target:
                fail(f"unsafe archive member: {member.name}")
            if member.isdir():
                member_path.mkdir(parents=True, exist_ok=True)
                ensure_secure(member_path, directory=True)
            elif member.isfile():
                member_path.parent.mkdir(parents=True, exist_ok=True)
                with tar.extractfile(member) as source, member_path.open("wb") as dest:
                    shutil.copyfileobj(source, dest)
                ensure_secure(member_path)
            else:
                fail(f"unsupported archive member: {member.name}")


def port_free(bind, port):
    try:
        with socket.socket(socket.AF_INET6 if ":" in bind else socket.AF_INET, socket.SOCK_STREAM) as s:
            s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
            s.bind((bind, port))
        return True
    except OSError:
        return False


def project_exists(project):
    containers = subprocess.run(["docker", "ps", "-a", "--format", "{{.Names}}"], capture_output=True, text=True)
    if any(line.startswith(project + "-") for line in containers.stdout.splitlines()):
        return True
    volumes = subprocess.run(["docker", "volume", "ls", "-q"], capture_output=True, text=True)
    return any(name.startswith(project + "_") for name in volumes.stdout.splitlines())


def wait_postgres(compose_file, project, env, timeout=90):
    deadline = time.time() + timeout
    while time.time() < deadline:
        proc = compose(compose_file, project, ["exec", "-T", "postgres", "pg_isready", "-U", "postgres", "-d", "postgres"],
                       env=env, check=False)
        if proc.returncode == 0:
            return
        time.sleep(2)
    fail("restored postgres did not become ready in time")


def probe_http(port, timeout=20):
    deadline = time.time() + timeout
    last = ""
    while time.time() < deadline:
        try:
            with urllib.request.urlopen(f"http://127.0.0.1:{port}/api/v1/auth/options", timeout=5) as response:
                if response.status == 200:
                    return True
            last = f"HTTP {response.status}"
        except (urllib.error.URLError, OSError) as exc:
            last = str(exc)
        time.sleep(2)
    fail(f"gateway did not pass readiness probe on port {port}: {last[:160]}")


def restore(args):
    manifest = verify_backup(args.from_dir)
    compose_file = Path(args.compose).resolve()
    if not compose_file.is_file():
        fail(f"compose file not found: {compose_file}")
    target = args.project
    if target == manifest.get("project"):
        fail("refusing to overwrite the source project; restore to a new project and switch traffic after verification")
    if project_exists(target):
        fail(f"target project {target} already has containers or volumes; choose a new --project or remove the test project explicitly")
    if not port_free(args.bind, args.port):
        fail(f"target port {args.bind}:{args.port} is already in use")
    if not args.secrets_dir:
        secrets_dir = ROOT / ".local" / target / "secrets"
    else:
        secrets_dir = Path(args.secrets_dir).resolve()
    if secrets_dir.exists() and any(secrets_dir.iterdir()):
        fail(f"target secrets directory is not empty: {secrets_dir}")

    backup_dir = Path(args.from_dir).resolve()
    print(f"Restoring backup {manifest.get('backup_id')} into isolated project {target} ...", flush=True)
    extract_tar_safely(backup_dir / "secrets.tar.gz", secrets_dir)
    env = compose_env(target, secrets_dir=secrets_dir, port=args.port, bind=args.bind, scheme="http")
    # init-secrets is idempotent: it reuses the extracted files and re-applies
    # Linux ownership/modes (0400 for uid 65532) needed by the runtime images.
    compose(compose_file, target, ["up", "--no-deps", "init-secrets"], env=env)
    # Only PostgreSQL next; init-db is deferred until the database is restored.
    compose(compose_file, target, ["up", "-d", "--no-deps", "postgres"], env=env)
    wait_postgres(compose_file, target, env)
    print("Restoring PostgreSQL cluster ...", flush=True)
    cmd = compose_base(compose_file, target) + ["exec", "-T", "postgres", "psql", "-U", "postgres", "-d", "postgres",
                                                "-v", "ON_ERROR_STOP=1", "-q"]
    proc = subprocess.Popen(cmd, env=env, stdin=subprocess.PIPE, stdout=subprocess.DEVNULL, stderr=subprocess.PIPE)
    with gzip.open(backup_dir / "database.sql.gz", "rb") as source:
        # pg_dumpall emits CREATE/ALTER ROLE postgres even though a fresh cluster
        # already has that bootstrap superuser. Everything else (including all
        # other roles, databases, schemas and migrations) is restored verbatim.
        for line in source:
            stripped = line.strip()
            if stripped == b"CREATE ROLE postgres;" or stripped.startswith(b"ALTER ROLE postgres WITH "):
                continue
            proc.stdin.write(line)
    proc.stdin.close()
    err = proc.stderr.read().decode("utf-8", "replace")
    if proc.wait() != 0:
        fail(f"psql restore failed: {err.strip()[:300]}")
    print("Applying post-restore revocation/unknown policy ...", flush=True)
    psql(compose_file, target, """
BEGIN;
UPDATE platform.sessions SET revoked_at=now() WHERE revoked_at IS NULL;
UPDATE platform.tokens SET revoked_at=now() WHERE revoked_at IS NULL;
UPDATE platform.leases SET revoked_at=now() WHERE revoked_at IS NULL;
UPDATE platform.delegations SET revoked_at=now() WHERE revoked_at IS NULL;
UPDATE platform.resource_tickets SET expires_at=now() WHERE expires_at>now();
UPDATE platform.occupancy_scope SET state='unknown' WHERE occupancy_id IN (SELECT id FROM platform.occupancies WHERE state='active');
UPDATE platform.occupancies SET state='unknown',unknown_at=now(),unknown_reason='restore',updated_at=now() WHERE state='active';
COMMIT;
""", env=env)
    expected = manifest.get("counts") or {}

    objects = manifest.get("objects") or {}
    if objects.get("included"):
        print("Restoring MinIO objects ...", flush=True)
        image = helper_image(compose_file, target, "postgres", env=env)
        helper = ["docker", "run", "--rm", "--network", "none",
                  "-v", f"{target}_objects:/data",
                  "-v", f"{backup_dir}:/backup:ro",
                  "--entrypoint", "sh", image, "-ec",
                  "tar -xzf /backup/objects.tar.gz -C /data && chown -R 65532:65532 /data"]
        run(helper)
    print("Starting restored services (one-shot init services are idempotent) ...", flush=True)
    compose(compose_file, target, ["up", "-d", "--wait", "--wait-timeout", "240"], env=env)
    probe_http(args.port, timeout=40)
    restored_counts = collect_counts(compose_file, target, env=env)
    for key in ("users", "groups", "audit_rows", "resources", "connections", "credentials", "schemas"):
        if expected.get(key) is not None and restored_counts.get(key) != expected[key]:
            fail(f"restored data count mismatch for {key}: expected {expected[key]}, got {restored_counts.get(key)}")
    print(f"RESTORE_OK project={target} url=http://127.0.0.1:{args.port}/ secrets={secrets_dir}")
    print(f"  restored counts: {restored_counts}")
    print("  active sessions/tokens/leases were revoked and active occupancies are now unknown for two-person review.")
    print("  The restored admin password is the one in use when the backup was taken; the initial password file is not automatically updated.")
    print(f"  To remove this drill instance: docker compose -p {target} -f {compose_file} down -v")


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("command", choices=["backup", "verify", "restore"])
    parser.add_argument("--compose", default=str(DEFAULT_COMPOSE))
    parser.add_argument("--project", default=None)
    parser.add_argument("--out", default=None, help="backup output directory")
    parser.add_argument("--from", dest="from_dir", default=None, help="backup directory")
    parser.add_argument("--secrets-dir", default=None)
    parser.add_argument("--skip-objects", action="store_true")
    parser.add_argument("--port", type=int, default=10001)
    parser.add_argument("--bind", default="127.0.0.1")
    args = parser.parse_args()
    if args.command == "backup":
        if not args.project:
            args.project = DEFAULT_PROJECT
        args.secrets_dir = args.secrets_dir or str(ROOT / ".local" / args.project / "secrets")
        backup(args)
    elif args.command == "verify":
        if not args.from_dir:
            parser.error("--from BACKUP_DIR is required")
        verify_backup(args.from_dir)
    else:
        if not args.from_dir:
            parser.error("--from BACKUP_DIR is required")
        args.project = args.project or "aiops-restore"
        restore(args)


if __name__ == "__main__":
    main()
