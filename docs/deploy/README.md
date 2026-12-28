# AIOps 部署文档

## 生产部署（唯一主入口）

生产部署使用仓库根目录的 **[compose.yaml](../../compose.yaml)** 与 **[deploy/bom.lock.json](../../deploy/bom.lock.json)**，在受控单台 Docker 主机上以一条命令启动 22 个服务（gateway/platform/postgres/rabbitmq、内置 Alertmanager、9 个业务模块、4 个执行角色、3 个一次性引导服务与 MinIO）：

```powershell
Set-Location AIOps
# 可选：首次安装使用自己的初始管理员密码（不设则随机生成写入受保护文件）
# $env:ADMIN_INITIAL_PASSWORD = '<12-72 字符强密码>'

.\.venv\Scripts\python.exe -m pip install --only-binary=:all: -r scripts/requirements.txt
.\.venv\Scripts\python.exe scripts/bom.py verify
docker compose config --quiet
docker compose up -d --build
```

- **完整部署说明、环境变量、镜像/BOM、升级、运维命令与验证边界**：见 [COMPOSE.md](COMPOSE.md)。
- **内置受管 Alertmanager（页面配置分组/抑制/静默）**：见 [COMPOSE.md §2.7](COMPOSE.md) 与 [Alertmanager 集成验证记录](evidence/alertmanager-integration-2026-12-27.md)。
- **自主处置 v1（AI 只读诊断建议 + 白名单动作 + 双人短期机器授权 + 告警事件闭环）**：见 [自主处置 v1 验证记录](evidence/autonomy-v1-2026-12-27.md)；生产主机动作门禁/回滚/全自主仍未开放。
- **持续集成与交付 / OTA 两步走（真实 Git 登记、选项参数、多文件 Go 构建、部署目录、Nexus raw/Harbor OCI、OTA 项目接口）**：见 [持续集成两步走进度](ci-two-step-progress-2026-12-27.md) 与 [本地隔离全栈验证](evidence/ci-ota-local-verification-2026-12-27.md)。
- **备份、校验、隔离恢复**：见 [BACKUP-RESTORE.md](BACKUP-RESTORE.md)。
- **首次登录、强制改密、开通权限与业务上手**：见 [快速上手](quickstart.md)。
- **Agent 辅助安装**：见 [Agent 安装说明](../AGENT_INSTALL.md)。
- **监控/自动化/模型接入**：见 [专业集成](professional.md) 与 [模型接入](../models.md)。
- **生产放行状态**：见 [V1.1 融合与生产接入差距评估](../V1.1-GAP-ANALYSIS.md)。`compose.yaml` 解决“可复现交付 + 一条命令起栈”，**不等于 V1.1 全部 P0 门禁已关闭**。

部署默认：项目名 `aiops`，宿主 `0.0.0.0:10000`（HTTP，按 V1.1 D-01，仅适合受信网络/反向代理后），所有状态在命名卷与 `.local/aiops/secrets` 中；无任何 demo/示例数据。**不要在生产执行 `docker compose down -v`**。同一台主机不要把旧 `d0.py`/`deploy.py` 与 `compose.yaml` 以相同项目名/秘密目录同时运行。

## 旧验收/开发工具（不是生产入口）

以下脚本保留用于一次性验收/开发，不参与生产 compose 启动：

- `scripts/d0.py --project aiops-check --port 14443 --scheme https --bind 127.0.0.1`：一次性 `aiops-check` 集成/浏览器测试夹具（HTTPS/14443，会创建合成数据/隔离 SSH、Git、Prometheus 容器），**绝不能指向生产 `aiops`**。
- `scripts/deploy.py`、`scripts/upgrade.py`、`scripts/console.py` 等：旧的 D0 动态安装/升级/命令行工具，仅服务旧 `.local/<project>/compose.json` 布局，**不操作新的根 `compose.yaml` 项目**；新生产部署的升级与恢复请按 [COMPOSE.md](COMPOSE.md) 与 [BACKUP-RESTORE.md](BACKUP-RESTORE.md) 执行。
- 旧验收证据见 [分模块实测](evidence/first-runs.md)（V1.0 历史范围，含已删除的演示章节）与 [生产加固验证](evidence/production-hardening-2026-12-27.md)。
