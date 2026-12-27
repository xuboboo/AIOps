#!/usr/bin/env python3
"""Generate and verify the production delivery BOM for compose.yaml.

``python scripts/bom.py generate`` writes deploy/bom.lock.json from the current
checkout. ``python scripts/bom.py verify`` recomputes every hash and checks that
compose.yaml, the image build definitions and the lock file agree. Verification
is file-based and does not need Docker, so it can run in review/CI before any
image is built. Run ``docker compose config --quiet`` separately for Compose
schema validation (it is also done by the deployment verification in docs).

Only the Python standard library plus PyYAML (already in scripts/requirements.txt)
are used. No secrets are read or written.
"""

from __future__ import annotations

import argparse
import hashlib
import json
import re
import subprocess
import sys
from datetime import datetime, timezone
from pathlib import Path

import yaml

ROOT = Path(__file__).resolve().parents[1]
COMPOSE_PATH = ROOT / "compose.yaml"
BOM_PATH = ROOT / "deploy" / "bom.lock.json"
DOCKERFILE = ROOT / "deploy" / "compose" / "images.Dockerfile"
DOCKERIGNORE = ROOT / "deploy" / "compose" / "images.Dockerfile.dockerignore"
ENV_EXAMPLE = ROOT / ".env.example"

MODULES = ["asset", "observability", "automation", "delivery", "alert", "aiops", "knowledge", "itsm", "bastion"]
RUNNERS = ["ops-worker", "build-runner", "release-runner", "session-gateway"]
ONESHOTS = ["init-secrets", "init-db", "minio-init"]
LONG_RUNNING = ["postgres", "rabbitmq", "minio", "alertmanager", "platform", "gateway"] + MODULES + RUNNERS
REQUIRED_SERVICES = ONESHOTS + LONG_RUNNING

EXPECTED_BUILD_TARGET = {
    "init-secrets": "init",
    "init-db": "init",
    "minio-init": "minio-init",
    "minio": "minio",
}

SERVICE_ROLES = {
    "init-secrets": "one-shot: generate/reuse CA, service certificates, DB/AMQP/S3 secrets and RabbitMQ definitions",
    "init-db": "one-shot: apply pending migrations as per-module migration roles, seed empty install, register identities/routes, publish catalog, escrow workload credentials",
    "postgres": "PostgreSQL 17 primary database (aiops_database), TLS + scram-sha-256",
    "rabbitmq": "RabbitMQ 4.1 AMQPS broker (aiops_messages), definitions imported from the secret volume",
    "minio": "MinIO server (aiops_objects), HTTPS on :9000, built from the pinned upstream source lock",
    "minio-init": "one-shot: create buckets, least-privilege users/policies via mc",
    "alertmanager": "managed Alertmanager v0.28.1 (grouping/silencing/inhibition + webhook delivery to T05); policy and silent storage live in the alertmanager secret directory",
    "platform": "T00 platform control plane (mTLS :8443)",
    "gateway": "public HTTP(:80) gateway + frontend shell; only published host port",
    "asset": "T01 asset and configuration module",
    "observability": "T02 observability module",
    "automation": "T03 automation module (broker + ops runner network)",
    "delivery": "T04 delivery module (broker + build/release runner networks + storage)",
    "alert": "T05 alert module",
    "aiops": "T06 intelligent operations module",
    "knowledge": "T07 knowledge module (storage)",
    "itsm": "T08 IT service management module (broker + storage)",
    "bastion": "T10 bastion module (storage + session network)",
    "ops-worker": "execution role: ops pool (ssh-inspection), runner-ops network only",
    "build-runner": "execution role: build pool (native/container package), includes go1.26.12 compiler; runner-build network only",
    "release-runner": "execution role: release pool (release-package), runner-release network only",
    "session-gateway": "execution role: bastion session transport, session network only",
}

# The runtime images are pinned by digest as served by the reachable mirror.
# Every env variable can be overridden; an override is outside this lock's
# verification and must be recorded by the deployment owner.
EXTERNAL_IMAGES = {
    "POSTGRES_IMAGE": {
        "component": "PostgreSQL 17",
        "repo": "docker.m.daocloud.io/library/postgres",
        "tag": "17",
        "license": "PostgreSQL",
        "usedBy": ["postgres"],
        "dockerfileArg": None,
    },
    "RABBITMQ_IMAGE": {
        "component": "RabbitMQ 4.1",
        "repo": "docker.m.daocloud.io/library/rabbitmq",
        "tag": "4.1",
        "license": "MPL-2.0",
        "usedBy": ["rabbitmq"],
        "dockerfileArg": None,
    },
    "ALERTMANAGER_IMAGE": {
        "component": "Alertmanager v0.28.1",
        "repo": "docker.m.daocloud.io/prom/alertmanager",
        "tag": "v0.28.1",
        "license": "Apache-2.0",
        "usedBy": ["alertmanager"],
        "dockerfileArg": None,
    },
    "GO_IMAGE": {
        "component": "Go 1.27.5 builder (bookworm)",
        "repo": "docker.m.daocloud.io/library/golang",
        "tag": "1.27.5-bookworm",
        "license": "BSD-3-Clause",
        "usedBy": ["go-build", "minio-build"],
        "dockerfileArg": "GO_IMAGE",
    },
    "GO_RUNNER_IMAGE": {
        "component": "Go 1.26.12 toolchain for native build-runner jobs",
        "repo": "docker.m.daocloud.io/library/golang",
        "tag": "1.26.12-bookworm",
        "license": "BSD-3-Clause",
        "usedBy": ["go-runner-toolchain", "build-runner"],
        "dockerfileArg": "GO_RUNNER_IMAGE",
    },
    "NODE_IMAGE": {
        "component": "Node.js 24 (bookworm-slim) frontend builder",
        "repo": "docker.m.daocloud.io/library/node",
        "tag": "24-bookworm-slim",
        "license": "MIT (Node.js); npm: Artistic-2.0",
        "usedBy": ["web-build", "gateway"],
        "dockerfileArg": "NODE_IMAGE",
    },
    "PYTHON_IMAGE": {
        "component": "Python 3.12 (slim-bookworm) ops-worker runtime",
        "repo": "docker.m.daocloud.io/library/python",
        "tag": "3.12-slim-bookworm",
        "license": "PSF-2.0",
        "usedBy": ["ops-worker"],
        "dockerfileArg": "PYTHON_IMAGE",
    },
}

LOCKED_FILES = [
    "go.mod",
    "go.sum",
    "frontend/package.json",
    "frontend/package-lock.json",
    "deploy/ops-requirements.txt",
    "deploy/upstream/minio.mod",
    "deploy/upstream/minio.sum",
    "deploy/upstream/mc.mod",
    "deploy/upstream/mc.sum",
    "deploy/trusted-services.json",
    "compose.yaml",
    "deploy/compose/images.Dockerfile",
    "deploy/compose/images.Dockerfile.dockerignore",
    "deploy/compose/minio-data/README.txt",
    "compose_assets.go",
    ".env.example",
]

# Licenses of the main third-party components. This is an engineering inventory,
# not a legal opinion: the full transitive notice bundle is explicitly TODO.
LICENSES = [
    {"component": "PostgreSQL", "version": "17 (pinned image)", "license": "PostgreSQL", "status": "declared",
     "source": "BOM externalImages.POSTGRES_IMAGE"},
    {"component": "RabbitMQ", "version": "4.1 (pinned image)", "license": "MPL-2.0", "status": "declared",
     "source": "BOM externalImages.RABBITMQ_IMAGE"},
    {"component": "Alertmanager", "version": "v0.28.1 (pinned image)", "license": "Apache-2.0", "status": "declared",
     "source": "BOM externalImages.ALERTMANAGER_IMAGE"},
    {"component": "MinIO server", "version": "v0.0.0-20260212201848-7aac2a2c5b7c (source lock)", "license": "AGPL-3.0-only", "status": "declared",
     "source": "deploy/upstream/minio.mod", "note": "Built from source rather than an external image; AGPL source-availability obligations still apply if binaries are distributed."},
    {"component": "MinIO Client (mc)", "version": "v0.0.0-20250813083541-7394ce0dd2a8 (source lock)", "license": "AGPL-3.0-only", "status": "declared",
     "source": "deploy/upstream/mc.mod", "note": "Only used by the one-shot minio-init job; not shipped in application runtime images."},
    {"component": "Go toolchain (application builder + native runner)", "version": "1.27.5 / 1.26.12", "license": "BSD-3-Clause", "status": "declared",
     "source": "BOM externalImages.GO_IMAGE, GO_RUNNER_IMAGE"},
    {"component": "Node.js / npm", "version": "24 (image tag) / npm bundled", "license": "MIT / Artistic-2.0", "status": "declared",
     "source": "BOM externalImages.NODE_IMAGE"},
    {"component": "Python", "version": "3.12 (image tag)", "license": "PSF-2.0", "status": "declared",
     "source": "BOM externalImages.PYTHON_IMAGE"},
    {"component": "Go module dependencies (direct)", "version": "see go.mod/go.sum",
     "license": "pgx MIT; minio-go Apache-2.0; amqp091-go BSD-2-Clause; prometheus Apache-2.0; otel Apache-2.0; coder/websocket ISC; pkg/sftp BSD-2-Clause; google/uuid BSD-3-Clause; x/crypto BSD-3-Clause; snappy BSD-3-Clause",
     "status": "TODO verify transitive notices", "source": "go.mod / go.sum"},
    {"component": "Frontend npm dependencies (direct)", "version": "see frontend/package-lock.json",
     "license": "vue/vue-router/vite/vitest/@xterm/marked/vue-tsc/@vitejs/plugin-vue/@types/node MIT; @lucide/vue ISC; asciinema-player Apache-2.0; dompurify MPL-2.0 OR Apache-2.0; typescript Apache-2.0",
     "status": "TODO verify transitive notices", "source": "frontend/package-lock.json"},
    {"component": "ops-worker Python dependencies", "version": "see deploy/ops-requirements.txt (hash-locked)",
     "license": "ansible-core GPL-3.0-or-later; ansible-runner Apache-2.0; cryptography Apache-2.0 OR BSD-3-Clause; Jinja2/MarkupSafe/pycparser BSD-3-Clause; cffi MIT-0; packaging Apache-2.0 OR BSD-2-Clause; pexpect/resolvelib ISC; PyYAML MIT; python-daemon/lockfile/ptyprocess see package metadata",
     "status": "TODO verify transitive notices", "source": "deploy/ops-requirements.txt",
     "note": "ops-worker is an optional execution role, deployed by default in this full-stack compose."},
]


def sha256_bytes(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def sha256_file(path: Path) -> str:
    return sha256_bytes(path.read_bytes())


def read_product_version() -> str:
    match = re.search(r'^const ProductVersion = "([^"]+)"', (ROOT / "backend/cmd/deploy-init/main.go").read_text(encoding="utf-8"), re.M)
    if not match:
        raise SystemExit("ProductVersion not found in backend/cmd/deploy-init/main.go")
    return match.group(1)


def git_info() -> dict:
    try:
        head = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=str(ROOT), text=True).strip()
        dirty = bool(subprocess.check_output(["git", "status", "--porcelain"], cwd=str(ROOT), text=True).strip())
        return {"head": head, "dirty": dirty}
    except Exception:  # noqa: BLE001 - optional provenance
        return {"head": None, "dirty": None}


def resolve_image(expr: str) -> str:
    """Resolve ${VAR:-default} expressions with their defaults (not the environment)."""
    return re.sub(r"\$\{[A-Za-z0-9_]+:-([^}]*)\}", lambda m: m.group(1), expr)


def image_default(expr: str) -> str:
    """Return the default of a single ${VAR:-default} expression."""
    match = re.fullmatch(r"\$\{[A-Za-z0-9_]+:-([^}]*)\}", expr)
    if not match:
        raise ValueError(f"not a defaulted image expression: {expr}")
    return match.group(1)


def load_compose() -> dict:
    data = yaml.safe_load(COMPOSE_PATH.read_text(encoding="utf-8"))
    if not isinstance(data, dict):
        raise SystemExit("compose.yaml is not a mapping")
    return data


def expected_image(service: str, version: str) -> str:
    if service in ("init-secrets", "init-db"):
        return f"aiops/init:{version}"
    if service == "minio-init":
        return f"aiops/minio-init:{version}"
    if service == "minio":
        return f"aiops/minio:{version}"
    return f"aiops/{service}:{version}"


def expected_target(service: str) -> str:
    return EXPECTED_BUILD_TARGET.get(service, service)


def embedded_files() -> dict[str, str]:
    paths = sorted(
        list((ROOT / "backend/internal").glob("*/module.json"))
        + list((ROOT / "backend/internal").glob("*/migrations/*.sql"))
        + list((ROOT / "backend/pkg/web/migrations").glob("*.sql"))
    )
    return {p.relative_to(ROOT).as_posix(): sha256_file(p) for p in paths}


def assets_digest(files: dict[str, str]) -> str:
    body = "\n".join(f"{path}:{digest}" for path, digest in sorted(files.items()))
    return sha256_bytes(body.encode("utf-8"))


def tool_versions() -> dict:
    go_mod = (ROOT / "go.mod").read_text(encoding="utf-8")
    go_version = re.search(r"^go ([0-9.]+)$", go_mod, re.M).group(1)
    recipe = (ROOT / "backend/internal/delivery/protocol/recipe.go").read_text(encoding="utf-8")
    runner = re.search(r'^\s*Toolchain\s*=\s*"([^"]+)"', recipe, re.M).group(1)
    lockfile = json.loads((ROOT / "frontend/package-lock.json").read_text(encoding="utf-8"))
    return {
        "go": go_version,
        "goRunnerToolchain": runner.removeprefix("go"),
        "nodeBuilder": "24",
        "pythonWorker": "3.12",
        "frontendLockfileVersion": lockfile.get("lockfileVersion"),
        "frontendNpmCi": True,
        "goDependencyLock": "go.mod + go.sum (readonly module mode in image build)",
        "pythonDependencyLock": "deploy/ops-requirements.txt with sha256 hashes (pip --require-hashes)",
        "npmDependencyLock": "frontend/package-lock.json (npm ci)",
        "vendorOrSourceLock": "deploy/upstream/{minio,mc}.{mod,sum}; source module sums checked in the Dockerfile",
    }


def build_bom() -> dict:
    compose = load_compose()
    version = read_product_version()
    services_raw = compose.get("services") or {}
    services = {}
    for name in sorted(services_raw):
        svc = services_raw[name]
        raw_image = str(svc.get("image", ""))
        built = svc.get("build") or {}
        services[name] = {
            "role": SERVICE_ROLES.get(name, ""),
            "resolvedImage": resolve_image(raw_image),
            "imageExpression": raw_image,
            "buildTarget": built.get("target") if built else None,
            "networks": svc.get("networks", []),
            "oneShot": name in ONESHOTS,
        }
    external = {}
    for env_name, spec in EXTERNAL_IMAGES.items():
        expr = f"${{{env_name}:-}}"
        resolved = None
        default = None
        for svc in services_raw.values():
            image = str(svc.get("image", ""))
            if image.startswith(f"${{{env_name}:-"):
                default = image_default(image)
                break
        if default is None:
            args = compose.get("x-build-args") or {}
            if env_name in args:
                default = image_default(str(args[env_name]))
        if default is None:
            raise SystemExit(f"no pinned default found for {env_name}")
        digest = default.split("@sha256:", 1)[1] if "@sha256:" in default else ""
        external[env_name] = {
            "ref": default,
            "repository": spec["repo"],
            "tag": spec["tag"],
            "digest": "sha256:" + digest,
            "component": spec["component"],
            "license": spec["license"],
            "usedBy": spec["usedBy"],
            "override": f"set {env_name} in the environment or .env (outside BOM verification)",
        }
    locks = {}
    for rel in LOCKED_FILES:
        p = ROOT / rel
        locks[rel] = {"sha256": sha256_file(p), "bytes": p.stat().st_size}
    files = embedded_files()
    bom = {
        "schemaVersion": 1,
        "kind": "aiops-production-delivery-bom",
        "generatedAt": datetime.now(timezone.utc).strftime("%Y-%m-%d"),
        "product": {
            "name": "AIOps",
            "version": version,
            "deployment": "single-host Docker Compose (full stack: 9 business modules + 4 execution roles + RabbitMQ + MinIO)",
            "git": git_info(),
        },
        "compose": {
            "file": "compose.yaml",
            "projectName": "aiops",
            "defaultHostBind": "0.0.0.0",
            "defaultHostPort": 10000,
            "gatewayContainerPort": 80,
            "defaultScheme": "http",
            "env": {
                "WEB_PORT": "10000",
                "WEB_BIND": "0.0.0.0",
                "WEB_CONTAINER_PORT": "80",
            "AIOPS_GATEWAY_SCHEME": "http",
            "AIOPS_SECRETS_DIR": "./.local/aiops/secrets",
            "ALERTMANAGER_BIND": "127.0.0.1",
            "ALERTMANAGER_PORT": "10404",
            },
            "optionalHttps": "AIOPS_GATEWAY_SCHEME=https with WEB_CONTAINER_PORT=443 (internal mTLS is always on)",
            "restoreProjectExample": "docker compose -p aiops-restore -f compose.yaml up -d --no-build  (with AIOPS_SECRETS_DIR, WEB_BIND, WEB_PORT overridden; volumes become aiops-restore_database/objects/messages)",
        },
        "services": services,
        "requiredServices": REQUIRED_SERVICES,
        "externalImages": external,
        "buildTools": tool_versions(),
        "volumes": {
            "database": {"composeKey": "database", "defaultProjectName": "aiops_database", "mount": "/var/lib/postgresql/data", "contains": "PostgreSQL data, roles, platform vault ciphertext and audit"},
            "objects": {"composeKey": "objects", "defaultProjectName": "aiops_objects", "mount": "/data", "contains": "MinIO objects (documents, attachments, artifacts, recordings)"},
            "messages": {"composeKey": "messages", "defaultProjectName": "aiops_messages", "mount": "/var/lib/rabbitmq", "contains": "RabbitMQ persistent state (quorum queues can rebuild; keep with backup for exactness)"},
            "pgsocket": {"composeKey": "pgsocket", "defaultProjectName": "aiops_pgsocket", "mount": "/var/run/postgresql", "contains": "ephemeral PostgreSQL unix socket shared only by postgres and init-db; not a backup target"},
        },
        "networks": {
            key: ("public ingress only for gateway" if key == "ingress" else
                  "external egress only for delivery (CI external Git/registry); all other networks internal" if key == "egress" else
                  "internal: true")
            for key in (compose.get("networks") or {})
        },
        "secrets": {
            "defaultHostDir": ".local/aiops/secrets",
            "envOverride": "AIOPS_SECRETS_DIR",
            "serviceMount": "/run/secrets (only that service's own directory)",
            "alertmanagerDir": "alertmanager/{config/alertmanager.yml,webhook-token,data} (T05-generated route/group/inhibit policy, internal webhook bearer token, Alertmanager silence storage; included in secrets backup)",
            "rootKey": "platform/vault_key (32 raw bytes; losing it makes workload_secrets unreadable)",
            "adminPassword": "install/admin-password (mode 0400; env ADMIN_INITIAL_PASSWORD only for first install; never printed by deploy-init)",
            "gitignored": ".local/ is ignored by git; never commit secrets",
        },
        "dependencyLocks": locks,
        "embeddedAssets": {
            "description": "module manifests + migrations embedded into deploy-init; compare with backend/internal/*/module.json and backend/**/migrations/*.sql",
            "digest": assets_digest(files),
            "files": files,
        },
        "licenses": LICENSES,
        "licenseOpenItems": [
            "TODO: generate a full third-party NOTICE/license bundle for transitive Go modules, npm packages and Python wheels; this BOM lists direct/major components only.",
            "TODO: legal review of AGPL-3.0 obligations for MinIO/mc if server binaries or images are redistributed outside the organization.",
            "TODO: review ops-worker's GPL-3.0-or-later (ansible) obligations and whether distributable images must include corresponding source/offers.",
            "TODO: record exact transitive license versions with the release tag (package-lock.json and go.sum are the current source of truth).",
        ],
        "gates": {
            "verifiedBy": "python scripts/bom.py verify + docker compose config --quiet + local compose smoke evidence in docs/deploy/COMPOSE.md",
            "notClosed": "V1.1 P0 gates in docs/V1.1-GAP-ANALYSIS.md remain open; this BOM is deployment packaging, not T09 production acceptance.",
        },
    }
    return bom


def _digest_pattern(value: str) -> bool:
    return bool(re.fullmatch(r"sha256:[0-9a-f]{64}", value or ""))


def verify_bom(bom: dict) -> list[str]:
    errors: list[str] = []
    try:
        compose = load_compose()
    except Exception as exc:  # noqa: BLE001
        return [f"compose.yaml could not be parsed: {exc}"]
    raw_compose = COMPOSE_PATH.read_text(encoding="utf-8")
    raw_dockerfile = DOCKERFILE.read_text(encoding="utf-8")
    services_raw = compose.get("services") or {}
    version = read_product_version()

    if bom.get("product", {}).get("version") != version:
        errors.append(f"BOM product.version {bom.get('product', {}).get('version')!r} != ProductVersion {version!r}")

    required = set(REQUIRED_SERVICES)
    missing_required = sorted(required - set(services_raw))
    if missing_required:
        errors.append(f"compose.yaml is missing required services: {missing_required}")
    if set(services_raw) != set(bom.get("services", {})):
        errors.append("compose services differ from BOM services: "
                      f"only-compose={sorted(set(services_raw) - set(bom.get('services', {})))} "
                      f"only-bom={sorted(set(bom.get('services', {})) - set(services_raw))}")

    targets = set(re.findall(r"^FROM\s+\S+\s+AS\s+([\w.-]+)\s*$", raw_dockerfile, re.M))
    external_only = {"postgres", "rabbitmq", "alertmanager"}
    for name, svc in sorted(services_raw.items()):
        entry = bom.get("services", {}).get(name, {})
        raw_image = str(svc.get("image", ""))
        resolved = resolve_image(raw_image)
        if name not in external_only:
            expected = expected_image(name, version)
            if resolved != expected:
                errors.append(f"{name}: image default resolves to {resolved!r}, expected {expected!r} (script/bom version mismatch or non-default tag)")
        if entry.get("resolvedImage") != resolved:
            errors.append(f"{name}: BOM resolvedImage differs from compose default")
        if entry.get("oneShot") != (name in ONESHOTS):
            errors.append(f"{name}: BOM oneShot marker mismatch")
        if name in ONESHOTS:
            if str(svc.get("restart")) != "no" or svc.get("profiles"):
                errors.append(f"{name}: one-shot init service must have restart: 'no' and no profiles")
            expected_cmd = {"init-secrets": ["secrets"], "init-db": ["database"], "minio-init": ["minio"]}
            if list(svc.get("command") or []) != expected_cmd[name]:
                errors.append(f"{name}: command must be {expected_cmd[name]!r}, got {svc.get('command')!r}")
        else:
            if name in ("init-secrets", "init-db", "minio-init"):
                errors.append(f"{name}: expected one-shot")
        if name == "init-secrets" and "profiles" in svc:
            errors.append("init-secrets must not be behind profiles")
        built = svc.get("build") or {}
        target = built.get("target")
        if name not in external_only:
            if target != expected_target(name):
                errors.append(f"{name}: build.target {target!r} != expected {expected_target(name)!r}")
            if target and target not in targets:
                errors.append(f"{name}: Dockerfile does not declare target {target!r}")
        elif target is not None:
            errors.append(f"{name}: external image service must not declare a build target")
        if entry.get("buildTarget") != target:
            errors.append(f"{name}: BOM buildTarget differs from compose")
        if entry.get("networks") != svc.get("networks", []):
            errors.append(f"{name}: BOM networks differ from compose")
        if list(svc.get("ports", [])) and name not in ("gateway", "alertmanager"):
            errors.append(f"{name}: publishes host ports; only gateway and managed Alertmanager may publish a port")

    # Only gateway publishes; default HTTP 10000 -> 80 on 0.0.0.0.
    gateway = services_raw.get("gateway", {})
    ports = gateway.get("ports") or []
    expected_port = "${WEB_BIND:-0.0.0.0}:${WEB_PORT:-10000}:${WEB_CONTAINER_PORT:-80}"
    if [str(p) for p in ports] != [expected_port]:
        errors.append(f"gateway ports differ from the V1.1 default expression: {ports!r}")
    if gateway.get("environment", {}).get("AIOPS_GATEWAY_SCHEME") != "${AIOPS_GATEWAY_SCHEME:-http}":
        errors.append("gateway AIOPS_GATEWAY_SCHEME default is not http")
    am_ports = [str(p) for p in (services_raw.get("alertmanager", {}).get("ports") or [])]
    if am_ports != ["${ALERTMANAGER_BIND:-127.0.0.1}:${ALERTMANAGER_PORT:-10404}:9093"]:
        errors.append(f"alertmanager ports differ from the loopback Prometheus-ingest default: {am_ports!r}")
    for env_name, default in (("WEB_PORT", "10000"), ("WEB_BIND", "0.0.0.0"), ("WEB_CONTAINER_PORT", "80")):
        if "${" + env_name + ":-" + default + "}" not in raw_compose:
            errors.append(f"compose.yaml does not declare the documented default for {env_name}")
    if "${AIOPS_SECRETS_DIR:-./.local/aiops/secrets}" not in raw_compose:
        errors.append("compose.yaml does not use the documented AIOPS_SECRETS_DIR default")
    if compose.get("name") != "aiops":
        errors.append("compose top-level name must be aiops")
    if set((compose.get("volumes") or {}).keys()) != {"database", "objects", "messages", "pgsocket"}:
        errors.append("compose top-level volumes must be database/objects/messages/pgsocket")
    for volume in ("database", "objects", "messages", "pgsocket"):
        if volume in (compose.get("volumes") or {}) and (compose["volumes"][volume] or {}).get("name"):
            errors.append(f"volume {volume} must not hard-code name (project -p override would reuse production volumes)")
    for net, cfg in (compose.get("networks") or {}).items():
        if net not in ("ingress", "egress") and not (cfg or {}).get("internal"):
            errors.append(f"network {net} must be internal")
    # egress is a narrowly scoped exception for T04 external Git/registry
    # egress (see docs/deploy/COMPOSE.md); only delivery may join it.
    if "egress" in (compose.get("networks") or {}):
        egress_users = sorted(name for name, svc in (compose.get("services") or {}).items() if "egress" in (svc.get("networks") or []))
        if egress_users != ["delivery"]:
            errors.append(f"network egress may only be used by delivery, got {egress_users}")

    # External image pins must equal the BOM and be present in both files.
    external = bom.get("externalImages", {})
    if set(external) != set(EXTERNAL_IMAGES):
        errors.append(f"BOM externalImages keys differ from expected: {sorted(set(external) ^ set(EXTERNAL_IMAGES))}")
    for env_name, spec in EXTERNAL_IMAGES.items():
        item = external.get(env_name, {})
        ref = item.get("ref", "")
        if "@sha256:" not in ref or not _digest_pattern("sha256:" + ref.split("@sha256:", 1)[-1]):
            errors.append(f"{env_name}: BOM ref is not pinned by sha256 digest")
        if not ref.startswith(spec["repo"] + ":" + spec["tag"] + "@sha256:"):
            errors.append(f"{env_name}: BOM ref does not match repo/tag {spec['repo']}:{spec['tag']}")
        if "${" + env_name + ":-" + ref + "}" not in raw_compose:
            errors.append(f"{env_name}: compose.yaml default does not equal the BOM ref")
        if spec["dockerfileArg"] and not re.search(r"^ARG " + re.escape(spec["dockerfileArg"]) + r"=" + re.escape(ref) + r"\s*$", raw_dockerfile, re.M):
            errors.append(f"{env_name}: images.Dockerfile ARG default does not equal the BOM ref")
        if env_name in ("POSTGRES_IMAGE", "RABBITMQ_IMAGE", "ALERTMANAGER_IMAGE"):
            if any(str(s.get("image", "")).startswith(f"${{{env_name}:-") for s in services_raw.values()):
                pass
            else:
                errors.append(f"{env_name}: no compose service image uses this pin")
    # Any remaining external image must be a digest-pinned default too.
    for name, svc in services_raw.items():
        image = str(svc.get("image", ""))
        if image.startswith("${AIOPS_IMAGE_PREFIX"):
            continue
        if "@sha256:" in image and image.startswith("${"):
            continue
        errors.append(f"{name}: external image is not digest-pinned: {image}")

    # Build toolchain expectations.
    tools = bom.get("buildTools", {})
    go_mod = (ROOT / "go.mod").read_text(encoding="utf-8")
    go_version = re.search(r"^go ([0-9.]+)$", go_mod, re.M).group(1)
    if tools.get("go") != go_version:
        errors.append(f"BOM buildTools.go {tools.get('go')!r} != go.mod {go_version!r}")
    recipe = (ROOT / "backend/internal/delivery/protocol/recipe.go").read_text(encoding="utf-8")
    runner_const = re.search(r'^\s*Toolchain\s*=\s*"go([^"]+)"', recipe, re.M).group(1)
    if tools.get("goRunnerToolchain") != runner_const:
        errors.append(f"BOM goRunnerToolchain differs from delivery protocol Toolchain go{runner_const}")
    if f":{go_version}-bookworm@" not in external.get("GO_IMAGE", {}).get("ref", ""):
        errors.append("GO_IMAGE tag does not match go.mod version")
    if f":{runner_const}-bookworm@" not in external.get("GO_RUNNER_IMAGE", {}).get("ref", ""):
        errors.append("GO_RUNNER_IMAGE tag does not match the native runner Toolchain constant")
    if not external.get("GO_RUNNER_IMAGE", {}).get("ref", "").endswith("d82c8c8dab5c865232fec0667bc1d1e7796800739ec1cac0c9ba88dd744adeb0"):
        errors.append("GO_RUNNER_IMAGE no longer points at the pinned go1.26.12-build image; re-check the native runner compiler version")

    # Lock file hashes.
    locks = bom.get("dependencyLocks", {})
    if set(locks) != set(LOCKED_FILES):
        errors.append(f"BOM dependencyLocks keys differ from expected: {sorted(set(locks) ^ set(LOCKED_FILES))}")
    for rel, recorded in sorted(locks.items()):
        path = ROOT / rel
        if not path.is_file():
            errors.append(f"locked file missing: {rel}")
            continue
        actual = sha256_file(path)
        if recorded.get("sha256") != actual:
            errors.append(f"lock hash mismatch for {rel}: BOM {recorded.get('sha256')[:12]}... != actual {actual[:12]}...; regenerate BOM after intentional edits")
        if recorded.get("bytes") is not None and recorded["bytes"] != path.stat().st_size:
            errors.append(f"lock size mismatch for {rel}")

    # Embedded manifests/migrations must match what deploy-init embeds.
    files = embedded_files()
    ea = bom.get("embeddedAssets", {})
    if ea.get("files") != files:
        only_bom = sorted(set(ea.get("files", {})) - set(files))
        only_disk = sorted(set(files) - set(ea.get("files", {})))
        changed = sorted(p for p in set(files) & set(ea.get("files", {})) if files[p] != ea["files"][p])
        errors.append(f"embedded assets changed since BOM generation: added={only_disk} removed={only_bom} changed={changed}")
    if ea.get("digest") != assets_digest(files):
        errors.append("embedded assets digest mismatch")
    manifests = sorted((ROOT / "backend/internal").glob("*/module.json"))
    if len(manifests) != len(MODULES):
        errors.append(f"expected {len(MODULES)} module.json files, found {len(manifests)}")

    # Licenses: major third-party components must be listed, with open TODO items.
    licenses = bom.get("licenses", [])
    names = " ".join(str(x.get("component", "")) for x in licenses)
    for required_name in ("PostgreSQL", "RabbitMQ", "MinIO", "Go", "Node.js", "Python"):
        if required_name not in names:
            errors.append(f"license inventory misses major component {required_name}")
    for item in licenses:
        for field in ("component", "version", "license", "status", "source"):
            if not item.get(field):
                errors.append(f"license entry missing {field}: {item}")
    if not bom.get("licenseOpenItems"):
        errors.append("licenseOpenItems must record the TODO notice/legal review items")
    if not any("TODO" in str(item.get("status", "")) for item in licenses):
        errors.append("license inventory must mark transitive notice verification as TODO")

    # No demo/fixture return.
    for needle in ("demo", "fixture", "showcase"):
        if re.search(r"(?i)\b" + needle + r"\b", raw_compose):
            errors.append(f"compose.yaml contains forbidden demo marker {needle!r}")

    # Docs / env example must document the contract.
    if not ENV_EXAMPLE.is_file():
        errors.append(".env.example is missing")
    else:
        env_text = ENV_EXAMPLE.read_text(encoding="utf-8")
        for var in ("WEB_BIND", "WEB_PORT", "AIOPS_GATEWAY_SCHEME", "AIOPS_SECRETS_DIR",
                    "ADMIN_USERNAME", "ADMIN_INITIAL_PASSWORD", "POSTGRES_IMAGE", "RABBITMQ_IMAGE", "ALERTMANAGER_IMAGE",
                    "ALERTMANAGER_BIND", "ALERTMANAGER_PORT",
                    "GO_IMAGE", "GO_RUNNER_IMAGE", "NODE_IMAGE", "PYTHON_IMAGE"):
            if var not in env_text:
                errors.append(f".env.example does not document {var}")
    guide = ROOT / "docs/deploy/COMPOSE.md"
    if not guide.is_file():
        errors.append("docs/deploy/COMPOSE.md is missing")
    return errors


def report(errors: list[str]) -> int:
    if errors:
        print(f"BOM verification FAILED ({len(errors)} issue(s)):")
        for error in errors:
            print(f"  - {error}")
        return 1
    bom = json.loads(BOM_PATH.read_text(encoding="utf-8"))
    print("BOM verification PASSED")
    print(f"  product={bom['product']['name']} {bom['product']['version']}  generatedAt={bom['generatedAt']}")
    print(f"  services={len(bom['services'])} (one-shot={len(ONESHOTS)}, 9 modules, 4 runners)")
    print(f"  external images pinned by digest={len(bom['externalImages'])}")
    print(f"  dependency lock files verified={len(bom['dependencyLocks'])}")
    print(f"  embedded manifest/migration files verified={len(bom['embeddedAssets']['files'])} digest={bom['embeddedAssets']['digest'][:16]}...")
    print("  no demo/fixture markers; secrets/volume/port defaults match compose.yaml")
    return 0


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("action", nargs="?", default="verify", choices=["generate", "verify"])
    parser.add_argument("--quiet", action="store_true")
    args = parser.parse_args()
    if args.action == "generate":
        bom = build_bom()
        BOM_PATH.parent.mkdir(parents=True, exist_ok=True)
        BOM_PATH.write_text(json.dumps(bom, ensure_ascii=False, indent=2) + "\n", encoding="utf-8", newline="\n")
        print(f"wrote {BOM_PATH.relative_to(ROOT)}")
    bom = json.loads(BOM_PATH.read_text(encoding="utf-8"))
    errors = verify_bom(bom)
    if args.quiet and not errors:
        return 0
    return report(errors)


if __name__ == "__main__":
    sys.exit(main())
