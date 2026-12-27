# 平台备份、校验与隔离恢复

`scripts/platform_backup.py` 为 [compose.yaml](../../compose.yaml) 部署提供平台级备份、完整性校验和**非破坏性隔离恢复**。它覆盖 PostgreSQL 集群（Platform 以及全部模块 schema，含 T05 的 Alertmanager 策略与告警事件）、初始化秘密材料（CA、服务证书、数据库/AMQP/S3 凭据、`platform/vault_key`、Alertmanager 受管配置 `alertmanager/config/alertmanager.yml`、内部 webhook 令牌与 Alertmanager 静默存储 `alertmanager/data/`）、MinIO 对象卷（存在时）以及部署元数据/BOM。**不包含** RabbitMQ 消息卷（队列不是权威状态；重启后任务/事件可按数据库状态重建或进入待核验）、容器日志、镜像本身；镜像由 BOM 与发布流程管理。

> 备份包含 `vault_key` 与初始化机密。它等价于高敏感数据：只允许存放到受控的离线/异机介质，不得提交 Git、不得留在公开工单、不得与生产数据库长期同盘唯一保存。建议把 `secrets.tar.gz` 与 `database.sql.gz` 分开保管；没有 `vault_key` 时加密的凭据密文不可恢复。

## 1. 创建备份

要求 compose 部署正在运行（至少 `postgres` 健康），本机有 Docker 与 Python 3.12；脚本只使用标准库和 Docker CLI，不读取/打印秘密值。

```powershell
# 默认项目 aiops、根 compose.yaml、秘密 .local/aiops/secrets；输出来到 .local/backups/aiops-<UTC>
.\.venv\Scripts\python.exe scripts/platform_backup.py backup

# 指定异机挂载目录（推荐）与自定义 secrets 目录
.\.venv\Scripts\python.exe scripts/platform_backup.py backup `
  --project aiops `
  --secrets-dir .local/aiops/secrets `
  --out D:\backup\aiops-prod\2026-12-27
```

备份过程：

1. `pg_dumpall` 在线导出一致性 PostgreSQL 快照 → `database.sql.gz`。不停止 Platform/业务模块。
2. 归档 secrets 目录 → `secrets.tar.gz`（要求无符号链接，所有文件可被当前部署读取；含 `alertmanager/config/`、`alertmanager/webhook-token` 与 `alertmanager/data/`）。
3. 若 MinIO 与 `aiops_objects` 卷存在，短暂 `docker compose stop minio` 后归档对象卷 → `objects.tar.gz`，随后恢复 MinIO；`--skip-objects` 可显式跳过（备份将不完整，需在恢复时接受对象缺失）。
4. 复制 `compose.yaml`、`.env`（若存在）、`deploy/bom.lock.json` 到 `config/`。
5. 生成 `manifest.json`（UTC 时间、PostgreSQL 版本、关键数据计数、每文件 SHA-256）与 `checksums.sha256`。

输出目录必须为空。退出码非 0 时备份不完整，应按提示清理该目录后重试。

## 2. 校验备份

```powershell
.\.venv\Scripts\python.exe scripts/platform_backup.py verify --from .local/backups/aiops-20261227T103000Z
```

校验内容：manifest 与 schema、每个文件的 SHA-256/大小、数据库 gzip 是否为 `pg_dumpall` 归档、`secrets.tar.gz` 内是否存在 `platform/vault_key`、`platform/tls.crt`、`postgres/password`、`install/admin-password` 且无绝对/穿越路径、对象归档（若有）的结构。`VERIFY_OK` 只证明完整性，不代替恢复演练。

## 3. 隔离恢复（推荐方式）

恢复**总是写入新的 Compose 项目与独立的 secrets 目录**，不会覆盖源生产实例。默认目标项目 `aiops-restore`、端口 `10001`、只绑定 `127.0.0.1`：

```powershell
.\.venv\Scripts\python.exe scripts/platform_backup.py restore `
  --from .local/backups/aiops-20261227T103000Z `
  --project aiops-restore `
  --port 10001 `
  --bind 127.0.0.1
```

脚本步骤（每一步失败即停止；失败后不自动清理，便于留证）：

1. 校验备份；拒绝把 `--project` 设为备份来源项目；拒绝已有容器或卷的目标项目；拒绝被占用的端口和非空 secrets 目录。
2. 将 `secrets.tar.gz` 解压到 `.local/<目标项目>/secrets`（可由 `--secrets-dir` 指向独立目录）；以 `AIOPS_SECRETS_DIR` 环境变量隔离挂载，不读生产 secrets 目录。恢复后的 Alertmanager 配置/令牌/静默存储使隔离实例不会把告警错误地发往生产回调；`init-secrets` 只补齐缺失文件，不覆盖已恢复的 T05 生成配置或轮换令牌。
3. 以 `-p <目标项目>` 启动仅 `postgres`（`--no-deps`，跳过一次性 init），等待 `pg_isready`；将 `database.sql.gz` 通过 `psql ON_ERROR_STOP=1` 导入新建集群。导入时跳过 dump 中重复的 `CREATE/ALTER ROLE postgres`（新集群已有该 superuser），其余角色、数据库、schema、迁移与数据原样恢复。
4. 应用恢复后安全策略：
   - 撤销全部会话、API Token、连接租约、委托，令未用资源票据立即过期（旧会话/旧票据不能复活）；
   - 将在快照中仍为 `active` 的写/读占用改为 `unknown`（`unknown_reason='restore'`），避免恢复旧写锁/旧任务占用；它们会出现在「系统管理 → 待核验」等待双人复核。
   - 备份快照中的用户、角色、授权、业务数据、审计保持原样。
5. 若备份包含对象，解压 `objects.tar.gz` 到 `<目标项目>_objects` 卷。
6. 在目标项目运行 `docker compose up -d --wait`，让幂等的 `init-*` 服务补齐/核对（不重置已有管理员、不覆盖已应用迁移）；探测 `http://127.0.0.1:<port>/api/v1/auth/options`。隔离恢复实例的 Alertmanager 宿主端口仍按 `ALERTMANAGER_PORT`/`ALERTMANAGER_BIND` 环境变量设置（演练时请选未占用端口，不要与生产 `10404` 冲突）。
7. 对照 manifest 校验关键计数（`users`、`groups`、`audit_rows`、`resources`、`connections`、`credentials`、`schemas`）；不一致即报错。

成功后输出 `RESTORE_OK project=... url=...`。用备份时使用的管理员密码登录恢复实例；**密码是备份时刻的有效密码**（可能已不是 install/admin-password 的初值）。

### 恢复后检查与切换

1. 浏览器登录恢复实例，确认登录/授权/资产/监控/工单/审计与抽样数据正常。
2. 打开「系统管理 → 待核验」：恢复时被转为 `unknown` 的占用/任务需以两名管理员分别提交证据、复核解除；这会释放其占用/调度容量，任务原记录仍保留未知结果。
3. 确认恢复实例稳定后，再按维护流程把入口/DNS/反向代理切到恢复实例（或把恢复卷迁移到生产项目）；切换前不要删除原实例卷/旧备份。
4. 演练环境验证完成后可移除：

```powershell
docker compose -p aiops-restore -f compose.yaml down -v
```

> **不在脚本内做原地覆盖恢复**：同一项目原地恢复需要停入口、销毁生产卷，脚本有意拒绝。该设计要求恢复先到新项目并在验证后切换，避免「恢复脚本误清生产」。

## 4. 恢复边界与演练要求

- **一致性边界**：数据库使用在线 `pg_dumpall` 快照；对象卷在 MinIO 停止后归档。数据库与对象不是同一个原子时间点，停机窗口内的 MinIO 写入可能不在对象归档但在数据库里有引用；恢复后请抽样验证附件/录像/制品下载。严格 RPO/RTO 需要停止写入窗口或引入 WAL 归档 + 对象版本化（后续加固，未包含）。
- **RabbitMQ 队列不还原**：未完成投递的事件会在模块 outbox 中重投；等待中的调度由 platform 重新发布；已领取未完成的任务在租约/心跳超时后进入 `unknown` 并由双人核验。这是有意的“不重放未知”语义。
- **Alertmanager**：配置/令牌/静默存储随 secrets 归档；若备份时刻有 active silence，恢复实例会沿用；恢复后旧会话被撤销，告警可继续按恢复后的来源/规则与路由策略进入 T05。Prometheus 在切换后应把写入地址改到恢复实例（演练实例默认 `ALERTMANAGER_PORT` 与生产不同）。本工具不保证 Alertmanager 通知日志/历史重放。
- **凭据与权限**：保留完整恢复时刻的授权/凭据（密文随 `vault_key` 解密）；恢复点之后发生的撤权/改密不会自动补回。恢复时已撤销**全部会话、令牌、委托、租约**，所以不会恢复“仍在登录”的会话；管理员/用户/角色授权本身按快照恢复。若备份已泄露或被恢复介质不受信，按安全事件处理并轮换所有凭据/密钥。
- **灾备等级**：本工具是单机备份/恢复入口，不是高可用或异地自动备份；生产需要按组织制度定期执行、复制到异机/异地、设定保留与恢复演练（建议从日备 + 关键变更前备份开始；更高 RPO 需 WAL 归档/流复制，尚未实现）。
- **校验/恢复测试**：本仓库在本地隔离栈上验证了“备份→校验→恢复到新项目→数据计数/登录/撤权/unknown 处置”，记录见 [生产加固验证记录](evidence/production-hardening-2026-12-27.md)。任何真实上线前仍应使用自己的数据完成一次恢复演练并核对 RPO/RTO。
