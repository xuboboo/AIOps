# 让 Agent 安装 AIOps 演示

目标是在 Windows PowerShell 上启动隔离演示并验证工作台。完整依赖和版本见[部署指南](deploy/README.md#安装)。

1. 获取仓库并进入根目录。检查 Git、Python、Go、Node.js、Docker Compose v2 与 Docker Desktop 的 Linux 容器引擎。
2. 确认本机 18443 端口可用。已有演示环境时使用[恢复步骤](deploy/quickstart.md#无业务数据时直接试用)。
3. 运行以下命令。已有虚拟环境时跳过创建。

```powershell
python -m venv .venv
.\.venv\Scripts\python.exe -m pip install --only-binary=:all: -r tests/requirements.txt
.\.venv\Scripts\python.exe scripts/demo.py up
.\.venv\Scripts\python.exe scripts/demo.py verify
```

4. 报告启动和验证结果，提供[演示工作台](https://localhost:18443/)及账号 `admin` 的本地密码文件路径 `.local/aiops-demo/secrets/install/admin-password`。初始密码留在本机文件中。
