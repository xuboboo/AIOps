"""A real local model behind a recording front, for acceptance tests of model readings.

llama.cpp serves Qwen 0.5B weights downloaded for this isolated test only. A
recording proxy takes the place and the name of the deployment's own inference
server and forwards to the model on an isolated internal network, so a test can
read what exactly left the platform, and that nothing left it when a reading
was stopped. Only for the disposable acceptance project.
"""

import hashlib
import json
import shutil
import subprocess
import time
import urllib.request

from client import DEPLOY, ROOT
from d0 import LOCAL, POSTGRES, go_environment, run

IMAGE = "ghcr.io/ggml-org/llama.cpp@sha256:f023d5250214d4f28efa3edba6d095d8fe60cd8717d18f195135bf51827c4170"
SHA = "74a4da8c9fdbcd15bd1f6d01d621410d31c6fc00986f5eb687824e7b93d7a9db"
NETWORK = "aiops-check-inference"
SUBNET = "10.238.178.0/28"
LLAMA = "aiops-check-llama"
FRONT = "aiops-check-model-front"
PLATFORM = "aiops-check-platform-1"
MODEL_ID = "qwen2.5-0.5b"
WEIGHTS_URL = "https://huggingface.co/Qwen/Qwen2.5-0.5B-Instruct-GGUF/resolve/main/qwen2.5-0.5b-instruct-q4_k_m.gguf"


def docker(*args, check=True):
    return subprocess.run(["docker", *args], capture_output=True, text=True, timeout=180, check=check)


class Model:
    """The running model and its front."""

    def requests(self, path="/v1/chat/completions"):
        """What the front forwarded to the model for this path, as (method, path, parsed body)."""
        out = []
        for line in run("docker", "logs", FRONT, quiet=True).splitlines():
            if not line.startswith("MODEL_REQUEST "):
                continue
            method, route, body = (line[len("MODEL_REQUEST "):].split(" ", 2) + [""])[:3]
            if route == path:
                out.append((method, route, json.loads(body)))
        return out

    def stop_model(self):
        docker("stop", "-t", "5", LLAMA)


def start_model():
    if DEPLOY.name != "aiops-check":
        raise ValueError("requires disposable project")
    weights = ROOT / ".local/llm/qwen.gguf"
    if not weights.exists():
        weights.parent.mkdir(parents=True, exist_ok=True)
        partial = weights.with_suffix(".partial")
        with urllib.request.urlopen(WEIGHTS_URL, timeout=180) as source, partial.open("wb") as target:
            shutil.copyfileobj(source, target)
        with partial.open("rb") as f:
            if hashlib.file_digest(f, "sha256").hexdigest() != SHA:
                partial.unlink(missing_ok=True)
                raise RuntimeError("model checksum mismatch")
        partial.replace(weights)
    with weights.open("rb") as f:
        if hashlib.file_digest(f, "sha256").hexdigest() != SHA:
            raise RuntimeError("model checksum mismatch")
    run("go", "build", "-trimpath", "-o", LOCAL / "tools/modelproxy", "./tests/modelproxy", env=go_environment())
    if NETWORK not in run("docker", "network", "ls", "--format", "{{.Name}}", quiet=True).split():
        run("docker", "network", "create", "--internal", "--subnet", SUBNET, NETWORK, quiet=True)
    info = json.loads(run("docker", "network", "inspect", NETWORK, quiet=True))[0]
    if not info["Internal"]:
        raise RuntimeError("unexpected inference network")
    run(
        "docker", "run", "-d", "--rm", "--name", LLAMA, "--network", NETWORK, "--network-alias", "llama",
        "--read-only", "--cap-drop", "ALL", "--security-opt", "no-new-privileges", "--memory", "3g", "--cpus", "4",
        "-v", f"{weights}:/models/qwen.gguf:ro", IMAGE,
        "-m", "/models/qwen.gguf", "-a", MODEL_ID, "-c", "4096", "-t", "4", "--host", "0.0.0.0", "--port", "8000",
        "--no-webui", "--no-warmup",
        quiet=True,
    )
    run(
        "docker", "run", "-d", "--rm", "--name", FRONT, "--network", NETWORK, "--network-alias", "aiops-inference",
        "--read-only", "--cap-drop", "ALL", "--security-opt", "no-new-privileges", "--memory", "64m", "--cpus", "0.5",
        "--user", "65532", "-e", "UPSTREAM=http://llama:8000",
        "-v", f"{LOCAL / 'tools/modelproxy'}:/front:ro", "--entrypoint", "/front", POSTGRES,
        quiet=True,
    )
    members = {v["Name"] for v in json.loads(run("docker", "network", "inspect", NETWORK, quiet=True))[0]["Containers"].values()}
    if PLATFORM not in members:
        run("docker", "network", "connect", NETWORK, PLATFORM, quiet=True)
    # The model needs a moment to load; its own health endpoint says when.
    for _ in range(60):
        if subprocess.run(["docker", "exec", LLAMA, "curl", "-fsS", "http://127.0.0.1:8000/health"], capture_output=True, timeout=30).returncode == 0:
            return Model()
        time.sleep(1)
    raise RuntimeError("local model did not become ready")


def stop_model():
    for name in (FRONT, LLAMA):
        docker("stop", "-t", "5", name, check=False)
    docker("network", "disconnect", "-f", NETWORK, PLATFORM, check=False)
    docker("network", "rm", NETWORK, check=False)
