"""Standalone, opt-in local demo. This command never accepts another instance or URL."""

import argparse
import json
import os
from pathlib import Path
import re
import shutil
import sys

from d0 import Deployment, ROOT, run

PROJECT = "aiops-demo"
PORT = 18443


def ensure_local(d):
    config = json.loads(d.file.read_text(encoding="utf-8"))
    if d.name != PROJECT or config["services"]["gateway"].get("ports") != [
        f"127.0.0.1:{PORT}:443"
    ]:
        raise RuntimeError("The demo requires its own loopback-only deployment")
    if d.where.resolve() != ROOT.resolve() / ".local" / PROJECT:
        raise RuntimeError("Refusing a redirected demo directory")
    for service in ("platform", "gateway", "postgres"):
        if service not in config["services"]:
            raise RuntimeError("Incomplete demo configuration")


def helpers(action):
    names = run(
        "docker",
        "ps",
        "-a",
        "--format",
        "{{.Names}}",
        "--filter",
        "label=aiops.scenario=aiops-demo",
        quiet=True,
    )
    for name in names.splitlines():
        if re.fullmatch(r"aiops-demo-(?:sshd|repo|prom)-[0-9a-f-]{8,12}", name):
            run("docker", action, name, quiet=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "action", choices=["up", "seed", "start", "stop", "refresh", "verify"]
    )
    command = parser.parse_args().action
    if not shutil.which("go") and Path("D:/go-toolchain/go/bin/go.exe").is_file():
        os.environ["PATH"] = "D:/go-toolchain/go/bin" + os.pathsep + os.environ["PATH"]
        os.environ["GOPATH"] = "D:/go-toolchain/gopath"
    d = Deployment(PROJECT)
    if d.file.is_file():
        ensure_local(d)
    elif command != "up":
        raise RuntimeError("First run scripts/demo.py up")
    if command == "up":
        run(
            sys.executable,
            ROOT / "scripts/d0.py",
            "up",
            "--project",
            PROJECT,
            "--port",
            str(PORT),
            timeout=3600,
        )
    ensure_local(d)
    if command == "stop":
        helpers("stop")
        d.compose("stop")
        return
    if command == "start":
        d.compose("up", "-d", "--wait", "--wait-timeout", "130")
    if command in ("start", "up"):
        helpers("start")
    sys.path.insert(0, str(ROOT / "tests"))
    import client

    client.DEPLOY = d
    client.STORE = d.where / "secrets"
    client.BASE = f"https://127.0.0.1:{PORT}"
    if command == "verify":
        from browser_demo import verify

        verify()
        return
    from showcase import scenario

    scenario(command)
    print(f"演示工作台 https://localhost:{PORT}/")
    for user in ("admin", "reviewer"):
        print(user, d.where / "secrets/install" / (user + "-password"))


if __name__ == "__main__":
    main()
