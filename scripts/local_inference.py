"""Start and verify an isolated llama.cpp server for the aiops-demo installation."""

import hashlib
import json
import shutil
import subprocess
import sys
import time
import urllib.request

from demo import Deployment, PROJECT, ROOT, PORT, ensure_local

IMAGE = "ghcr.io/ggml-org/llama.cpp@sha256:f023d5250214d4f28efa3edba6d095d8fe60cd8717d18f195135bf51827c4170"
WEIGHTS = "https://huggingface.co/Qwen/Qwen2.5-0.5B-Instruct-GGUF/resolve/main/qwen2.5-0.5b-instruct-q4_k_m.gguf"
SHA = "74a4da8c9fdbcd15bd1f6d01d621410d31c6fc00986f5eb687824e7b93d7a9db"
NETWORK = "aiops-demo-inference"
MODEL = "aiops-demo-qwen"
PLATFORM = "aiops-demo-platform-1"


def docker(*args):
    return subprocess.check_output(["docker", *args], text=True).strip()


def verify(path):
    with path.open("rb") as f:
        if hashlib.file_digest(f, "sha256").hexdigest() != SHA:
            raise RuntimeError("Model checksum mismatch")


def main():
    deployment = Deployment(PROJECT)
    ensure_local(deployment)
    path = ROOT / ".local/llm/qwen.gguf"
    if not path.exists():
        path.parent.mkdir(exist_ok=True)
        temp = path.with_suffix(".partial")
        with urllib.request.urlopen(WEIGHTS, timeout=90) as src, temp.open("wb") as dst:
            shutil.copyfileobj(src, dst)
        verify(temp)
        temp.replace(path)
    verify(path)
    if NETWORK not in docker("network", "ls", "--format", "{{.Name}}").splitlines():
        docker(
            "network", "create", "--internal", "--subnet", "10.238.177.0/28", NETWORK
        )
    net = json.loads(docker("network", "inspect", NETWORK))[0]
    members = {v["Name"] for v in net["Containers"].values()}
    if not net["Internal"] or members - {PLATFORM, MODEL}:
        raise RuntimeError("Unexpected inference network")
    if MODEL not in docker("ps", "-a", "--format", "{{.Names}}").splitlines():
        docker(
            "run",
            "-d",
            "--name",
            MODEL,
            "--label",
            "aiops.scenario=aiops-demo",
            "--network",
            NETWORK,
            "--network-alias",
            "aiops-inference",
            "--health-cmd",
            "curl -fsS http://127.0.0.1:8000/health",
            "--health-interval",
            "10s",
            "--health-timeout",
            "4s",
            "--health-start-period",
            "30s",
            "--read-only",
            "--cap-drop",
            "ALL",
            "--security-opt",
            "no-new-privileges",
            "--memory",
            "2g",
            "--cpus",
            "4",
            "-v",
            f"{path}:/models/qwen.gguf:ro",
            IMAGE,
            "-m",
            "/models/qwen.gguf",
            "-a",
            "qwen2.5-0.5b",
            "-c",
            "4096",
            "-t",
            "4",
            "--host",
            "0.0.0.0",
            "--port",
            "8000",
            "--no-webui",
            "--no-warmup",
        )
    info = json.loads(docker("inspect", MODEL))[0]
    if set(info["NetworkSettings"]["Networks"]) != {NETWORK} or info["Image"] != docker(
        "image", "inspect", IMAGE, "--format", "{{.Id}}"
    ):
        raise RuntimeError("Unexpected model container")
    if not info["State"]["Running"]:
        docker("start", MODEL)
    if PLATFORM not in members:
        docker("network", "connect", NETWORK, PLATFORM)
    sys.path.insert(0, str(ROOT / "tests"))
    import client

    client.DEPLOY = deployment
    client.STORE = deployment.where / "secrets"
    client.BASE = f"https://127.0.0.1:{PORT}"
    a = client.admin()
    profiles = a.get("inference")
    name = "本地 Qwen 0.5B"
    existing = next((r for r in profiles if r["name"] == name), None)
    endpoint = "http://aiops-inference:8000/v1"
    if not existing:
        a.post(
            "inference",
            dict(
                name=name,
                provider="兼容接口",
                endpoint=endpoint,
                model="qwen2.5-0.5b",
                key="",
                tokens=160,
                timeout=25,
                default=not any(r["selected"] for r in profiles),
            ),
        )
    elif (
        existing["endpoint"] != endpoint
        or existing["secured"]
        or existing["model"] != "qwen2.5-0.5b"
    ):
        raise RuntimeError("Profile name in use")
    for _ in range(20):
        if a.post("inference/run", dict(name=name, mode="test")).get("answer"):
            print("Demo model inference succeeded")
            return
        time.sleep(2)
    raise RuntimeError("Demo model did not answer")


if __name__ == "__main__":
    main()
