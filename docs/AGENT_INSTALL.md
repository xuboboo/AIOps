# 让 Agent 安装 AIOps 生产实例

目标：在受控 Docker 主机上通过根 `compose.yaml` 启动单机生产部署，确认全栈健康并报告管理员初始密码文件位置。**不包含任何 demo/示例资产/告警/仓库/SSH 目标/演示凭据；不要使用已删除的 `scripts/demo.py`，也不要对生产实例运行 `tests/` 或旧 `d0.py` 验收。**

1. 获取仓库并进入 `AIOps` 根目录。确认 Docker Engine/Compose v2 可用、宿主 10000 端口空闲，首次构建可访问镜像源（默认 `docker.m.daocloud.io` 镜像与 Go/npm/PyPI 代理，可用 `.env` 覆盖）；不需要宿主安装 Go/Node/Python 来运行应用，只有 BOM/备份辅助脚本需要 Python 3.12 与 `scripts/requirements.txt`（PyYAML）。
2. 阅读 `docs/deploy/COMPOSE.md`、`docs/deploy/BACKUP-RESTORE.md` 与 `docs/V1.1-GAP-ANALYSIS.md`。向部署负责人确认入口绑定/端口、是否放在受控 TLS 反向代理后、初始管理员账号/密码（不要使用公开示例密码）、备份介质与恢复演练安排。**P0 未关闭前不要开放生产写/发布/高权限访问。**
3. 执行：

```powershell
python -m venv .venv
.\.venv\Scripts\python.exe -m pip install --only-binary=:all: -r scripts/requirements.txt
.\.venv\Scripts\python.exe scripts/bom.py verify
docker compose config --quiet
$env:ADMIN_INITIAL_PASSWORD = '<部署负责人提供的 12-72 字符强密码>'   # 推荐；不设则随机生成
# 可选：$env:ADMIN_USERNAME='admin'；仅本机访问可 $env:WEB_BIND='127.0.0.1'
docker compose up -d --build
docker compose ps
```

   首次构建会生成全部自研镜像与一次性 init 服务；`init-secrets` 生成/复用 CA、服务证书、DB/AMQP/S3 凭据与 `vault_key`，`init-db` 只对空库 seed 管理员/目录，`minio-init` 建桶与最小权限用户。**不会打印或写入 demo 数据。**
4. 验证并报告：`docker compose ps` 中 18 个长期服务 healthy、3 个一次性服务 `Exited (0)`；`http://<主机>:10000/` 的登录页/`/api/v1/auth/options` 可访问；报告初始管理员用户名及初始密码文件路径（默认 `.local/aiops/secrets/install/admin-password`），**不要在回复、工单或日志粘贴密码**。提醒首次登录强制改密；改密后初值文件需由部署人更新或妥善保管新密码。
5. 失败时保留脱敏错误摘要（不要回显 `.env`、`docker compose config` 完整输出、秘密文件、数据库连接串、Bearer、完整 inspect）。先检查网络/镜像源/端口/Docker；不要删除/重建已有数据卷。已有 `aiops` 部署时不要重新初始化；升级、备份、恢复严格按 `COMPOSE.md` 与 `BACKUP-RESTORE.md`。
6. 交付前确认：BOM 校验通过；已按文档做一次平台备份 `scripts/platform_backup.py backup` 并 `verify`；生产放行仍以 `docs/V1.1-GAP-ANALYSIS.md` 的 P0 关闭与恢复演练为准。
