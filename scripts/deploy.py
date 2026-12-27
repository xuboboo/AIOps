"""Production deployment entry point for a single-host AIOps installation.

This wraps the same container builder, PostgreSQL migrations and module catalog
as the acceptance harness, but starts no demo fixtures, seeds no sample data and
requires an operator-owned initial administrator password. It is intentionally
separate from the disposable ``aiops-check`` acceptance project.
"""

import argparse
import json
import os
import re
import secrets
import shutil
import socket
import subprocess
import sys

from bootstrap import private, protect
from d0 import Deployment, ROOT, selected
from upgrade import target, probe


DEFAULT_PROJECT = "aiops"
DEFAULT_PORT = 10000


def fail(message):
    print(f"deployment aborted: {message}", file=sys.stderr)
    raise SystemExit(1)


def validate_project(name):
    if "demo" in name.lower():
        fail("project name must not contain 'demo'; the demo deployment has been removed from this repository.")
    if not re.fullmatch(r"aiops(?:-[a-z0-9-]{1,20})?", name):
        fail("--project must be aiops or aiops-<lowercase letters, digits, hyphens>")


def validate_initial_password(value):
    if not (12 <= len(value) <= 72 and len(value.encode("utf-8")) <= 72 and value == value.strip()
            and "\n" not in value and "\r" not in value):
        fail("ADMIN_INITIAL_PASSWORD must be 12-72 characters (at most 72 UTF-8 bytes) with no surrounding whitespace.")


def prepare_initial_admin(d):
    """A fresh production install never uses the published example password.

    An explicit ADMIN_INITIAL_PASSWORD wins; otherwise a random high-entropy
    password is stored in the same protected secret file and shown only as a path.
    """
    path = d.where / "secrets/install/admin-password"
    if path.exists():
        if os.environ.get("ADMIN_INITIAL_PASSWORD"):
            print("An initial administrator password file exists; ADMIN_INITIAL_PASSWORD is ignored and the account is not reset.")
        return path
    supplied = os.environ.get("ADMIN_INITIAL_PASSWORD")
    if supplied:
        validate_initial_password(supplied)
        value = supplied
    else:
        value = secrets.token_urlsafe(24) + "!Aa"
        validate_initial_password(value)
    path.parent.mkdir(parents=True, exist_ok=True)
    protect(d.where / "secrets")
    private(path, value)
    return path


def tool(name):
    return shutil.which(name)


def docker_ok():
    if not tool("docker"):
        return False, "docker was not found"
    proc = subprocess.run(["docker", "version", "--format", "{{.Server.Version}}"], capture_output=True, text=True)
    if proc.returncode != 0:
        return False, "the Docker engine is not available"
    return True, proc.stdout.strip()


def port_available(bind, port):
    try:
        with socket.socket(socket.AF_INET6 if ":" in bind else socket.AF_INET, socket.SOCK_STREAM) as s:
            s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
            s.bind((bind, port))
        return True
    except OSError:
        return False


def existing_matches(d, args):
    cfg = json.loads(d.file.read_text(encoding="utf-8"))
    gateway = cfg.get("services", {}).get("gateway", {})
    target_port = "443" if args.scheme == "https" else "80"
    expected = f"{args.bind}:{args.port}:{target_port}"
    bindings = gateway.get("ports", [])
    if bindings != [expected]:
        fail(f"existing gateway binding {bindings} differs from {[expected]}; start it with its original port/protocol "
             "or use upgrade.py. Do not overwrite a production configuration.")
    env = gateway.get("environment", {})
    if not isinstance(env, dict) or env.get("AIOPS_GATEWAY_SCHEME", "https" if target_port == "443" else "http") != args.scheme:
        fail("existing gateway protocol differs from --scheme; use the original protocol.")
    return cfg


def preflight(d, args, *, fresh):
    problems = []
    ok, detail = docker_ok()
    if not ok:
        problems.append(detail)
    else:
        print(f"Docker {detail}")
    if fresh:
        for name in ("go", "git"):
            if not tool(name):
                problems.append(f"building images requires {name}, which is not on PATH")
        npm = tool("npm.cmd" if os.name == "nt" else "npm")
        if not npm and not (ROOT / "frontend/node_modules").is_dir():
            problems.append("building the frontend requires npm, which is not on PATH")
        if not port_available(args.bind, args.port):
            problems.append(f"port {args.bind}:{args.port} is already in use; use --port or a free host")
        if args.scheme == "http" and args.bind not in ("127.0.0.1", "localhost", "::1"):
            print("NOTE: V1.1 D-01 uses plain HTTP by default. Keep this entry on a trusted network or behind a controlled TLS reverse proxy; "
                  "do not expose it directly to an untrusted network.")
        print(f"Project {d.name} will listen on {args.bind}:{args.port} ({args.scheme}).")
    if problems:
        for p in problems:
            print(f"  - {p}", file=sys.stderr)
        fail("preflight did not pass.")


def command_preflight(args):
    validate_project(args.project)
    d = Deployment(args.project)
    fresh = not d.file.exists()
    preflight(d, args, fresh=fresh)
    if not fresh:
        print(f"Existing deployment directory {d.where}; existing data volumes and configuration will be used.")
    print(f"Initial administrator: {os.environ.get('ADMIN_USERNAME', 'admin').strip().lower()}; "
          f"initial password file: {d.where / 'secrets/install/admin-password'}")
    print("Preflight passed. Before production release, complete the P0 gates in docs/V1.1-GAP-ANALYSIS.md.")


def command_up(args):
    validate_project(args.project)
    d = Deployment(args.project)
    fresh = not d.file.exists()
    preflight(d, args, fresh=fresh)
    if not fresh:
        existing_matches(d, args)
        print("Existing deployment detected: starting/recovering with existing volumes, images and grants; use scripts/upgrade.py for code upgrades.")
        d.compose("up", "-d", "--wait", "--wait-timeout", "180")
    else:
        prepare_initial_admin(d)
        manifests = selected([] if args.core else (args.modules or None))
        print(f"Starting production initialization with {len(manifests)} business modules"
              + (" (core only)" if args.core else "")
              + ". The first build needs network access and time; no sample data or fixture credentials are written.")
        d.initialize(manifests, args.port, scheme=args.scheme, bind=args.bind,
                     rebuild=args.rebuild, assets=True)
    g = target(args.port)
    if g.deployment.name != d.name:
        fail("the deployment found on this port does not match the project; check .local and --port.")
    try:
        probe(g)
    except Exception as exc:  # noqa: BLE001 - operator-facing diagnostic
        fail(f"gateway readiness probe did not pass: {type(exc).__name__}")
    print(f"Production entry point: {args.scheme}://{g.display_host}:{args.port}/")
    print(f"Initial administrator: {os.environ.get('ADMIN_USERNAME', 'admin').strip().lower()}; "
          f"initial password file: {d.where / 'secrets/install/admin-password'}; changing it on first login is mandatory.")
    print("No demo, sample assets, synthetic alerts, sample Git/SSH/Prometheus or fixture credentials were created.")
    print("Before production release, complete the P0 gates in docs/V1.1-GAP-ANALYSIS.md and perform a platform backup/restore drill.")


def command_status(args):
    validate_project(args.project)
    d = Deployment(args.project)
    if not d.file.is_file():
        fail("no deployment manifest for this project; run scripts/deploy.py up first.")
    d.compose("ps")
    g = target(args.port)
    if g.deployment.name != d.name:
        fail("the deployment found on this port does not match the project.")
    try:
        probe(g)
    except Exception:
        fail("HTTP(S) readiness check failed; inspect docker compose logs platform gateway.")
    print(f"Healthy: {g.scheme}://{g.display_host}:{args.port}/")


def command_down(args):
    validate_project(args.project)
    d = Deployment(args.project)
    if not d.file.is_file():
        print("No deployment to stop.")
        return
    d.compose("down")
    print("Containers and networks were removed; named data volumes and secret/backup material under .local were preserved.")


def command_logs(args):
    validate_project(args.project)
    d = Deployment(args.project)
    if not d.file.is_file():
        fail("no deployment manifest for this project.")
    services = [s for s in args.services if s]
    d.compose("logs", "--tail", str(args.tail), *services)


def build_parser():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("command", choices=["preflight", "up", "status", "down", "logs"])
    parser.add_argument("--project", default=DEFAULT_PROJECT)
    parser.add_argument("--port", type=int, default=DEFAULT_PORT)
    parser.add_argument("--scheme", choices=["http", "https"], default="http")
    parser.add_argument("--bind", default="0.0.0.0", help="gateway host bind; use 127.0.0.1 for loopback only")
    parser.add_argument("--modules", nargs="*", help="explicit business module ids; default installs all supported modules")
    parser.add_argument("--core", action="store_true", help="install L0 gateway/platform/PostgreSQL only")
    parser.add_argument("--rebuild", nargs="*", help="only pass on first install or when rebuilding named images")
    parser.add_argument("--services", nargs="*", default=[], help="services for logs")
    parser.add_argument("--tail", type=int, default=200)
    parser.set_defaults(_parser=parser)
    return parser


def main():
    parser = build_parser()
    args = parser.parse_args()
    if args.core and args.modules:
        parser.error("--core and --modules cannot be combined")
    if not 1 <= args.port <= 65535:
        parser.error("--port is out of range")
    if args.rebuild is not None and not args.rebuild:
        args.rebuild = None
    commands = {"preflight": command_preflight, "up": command_up, "status": command_status,
                "down": command_down, "logs": command_logs}
    commands[args.command](args)


if __name__ == "__main__":
    main()
