# Compose 生产部署入口（`compose.yaml` + BOM）

- 状态日期：2026-12-27
- 适用版本：AIOps `1.1.0`（`ProductVersion`/compose 默认镜像标签）单机 Docker Compose 全栈部署
- 入口文件：[compose.yaml](../../compose.yaml)；BOM：[deploy/bom.lock.json](../../deploy/bom.lock.json)；校验脚本：[scripts/bom.py](../../scripts/bom.py)；环境模板：[.env.example](../../.env.example)
- 原有 [scripts/deploy.py](../../scripts/deploy.py) / [d0.py](../../scripts/d0.py) / [upgrade.py](../../scripts/upgrade.py) 保留不动；本文件只描述 compose 入口，不改写旧验收工具。

> **它不是 V1.1 生产验收通过声明。** 本入口解决“当前仓库一条 compose 命令拉起全栈 + 可校验 BOM”的部署交付问题；内置受管 Alertmanager 与 T05 页面（分组/抑制降噪/静默/热加载）、平台备份/隔离恢复、写占用/unknown 双人收口、R18 复发窗口与 R21 工单提醒/兜底已实现并完成本地实测/单测，但 [V1.1 差距评估](../V1.1-GAP-ANALYSIS.md) 中仍有未关闭的 P0 门禁（默认可观测链、WeKnora、R19 独立应急通知、真实执行/访问门禁、AI 外发治理/评测等）。**默认 HTTP 10000 对 `0.0.0.0` 是 V1.1 D-01 的决策，不等于可直接暴露公网**；生产请置于受控网络/防火墙后，或改写 `WEB_BIND=127.0.0.1` 并前置 TLS 反向代理。

## 1. 一条命令启动

前置：Docker Engine 29 / Docker Compose v2（本机实测 Docker 29.8.0、Compose v5.5.1）；端口 10000 空闲；首次构建可访问镜像源、Go/npm/PyPI 源（见 §6）。

```powershell
Set-Location AIOps

# 推荐：首次安装前在 shell 提供管理员初始密码（不写进仓库；不设则随机生成）
# $env:ADMIN_INITIAL_PASSWORD = '<12-72 字符、<=72 UTF-8 字节的强密码>'
# $env:ADMIN_USERNAME = 'admin'          # 可选，默认 admin

docker compose up -d --build
docker compose ps
```

打开 `http://<主机>:10000/`（仅本机试用时先 `$env:WEB_BIND='127.0.0.1'` 再 `up`，访问 `http://127.0.0.1:10000/`）。

- 标准启动等价于“构建 18 个自研镜像（15 个应用/执行角色 + init + minio-init + minio）+ 外部 Alertmanager 镜像 + 拉起 22 个服务”。无需宿主安装 Go/Node/Python/npm，无需先跑 `deploy.py`，无需手工编辑任何生成文件、无需手工 SQL。
- 首次构建冷启动需要数分钟（Go 全量编译 + 前端构建 + 从锁定源码编译 MinIO/mc + pip 安装 ansible）。构建成功后再次 `up` 不会重复全量编译。
- 默认 **不写任何 demo/示例资产/合成告警/示例仓库/测试 SSH 主机/演示模型/示例凭据**；数据库为空业务库，只创建平台管理员、平台运维组、服务身份与目录清单。
- `docker compose down` **不会删数据卷**。绝对不要用 `docker compose down -v`（除非明确要销毁并已备份）。
- 默认项目名来自顶层 `name: aiops`。可用 `-p <project>` 做恢复演练（见 §7）；首次安装不建议换项目名，否则卷名不同，旧 `deploy.py` 也不会识别。

首次登录：

1. 初始管理员为 `ADMIN_USERNAME`（默认 `admin`）+ 初始密码。
2. 初始密码来源（优先级固定，不会静默重置）：
   - 已有 `.local/aiops/secrets/install/admin-password` 文件（首次安装后始终以该文件为准）；
   - 否则首次 `init-secrets` 若收到 `ADMIN_INITIAL_PASSWORD` 就用它；
   - 否则随机生成 24 字节高熵密码并写入 `install/admin-password`（权限 0400 由 init 收紧；`.local/` 被 git 忽略）。
3. `deploy-init` **不会打印密码**，只打印文件路径与用户名。读取：
   ```powershell
   Get-Content .\.local\aiops\secrets\install\admin-password
   ```
   或直接查看 `.local/aiops/secrets/install/admin-password`（默认位置，首次 `up` 成功后才会生成；文件不存在说明尚未初始化成功）。
4. 首次登录强制改密（V1.1 D-05 既有行为）：改密前除个人资料/改密/登出外返回 `403 password_change_required`；改密后初始密码失效。之后在「系统管理」为组授予业务权限；生产不预置任何业务角色/资产/凭据。
5. 注意：`.env` 与 `docker compose config` 会显示 `ADMIN_INITIAL_PASSWORD` 的插值；不要把 `.env` 提交 Git 或在共享日志中输出完整 `docker compose config`。优先用当前 shell 环境变量或外部 secret manager 传入；`docker compose logs init-secrets init-db` 不含密码。

## 2. 服务、网络、卷与秘密布局

### 2.1 服务清单（22 个，服务名与旧 d0 一致）

| 类别 | 服务 | 构建 target（`deploy/compose/images.Dockerfile`） | 说明 |
| --- | --- | --- | --- |
| 一次性引导 | `init-secrets` | `init` | 生成/复用 CA、各服务证书、DB 密码、vault key、MinIO root、Rabbit 配置与工作负载凭据；只写文件，不连 DB |
| 一次性引导 | `init-db` | `init` | 经共享 `pgsocket` 卷以 postgres 超级用户走 local socket（hba 仅允许本地 socket 管理）；建角色/schema、跑迁移、空库 seed、注册服务身份/调度路由、发布目录、escrow 工作负载凭据 |
| 一次性引导 | `minio-init` | `minio-init` | 等 MinIO 就绪后，用 `mc` 建桶/用户/策略（最小权限、幂等） |
| 数据/共享 | `postgres` | 外部镜像 `POSTGRES_IMAGE` | 平台主库，SSL-only + scram-sha-256，宿主不发布端口 |
| 数据/共享 | `rabbitmq` | 外部镜像 `RABBITMQ_IMAGE` | AMQPS 5671，从 secret 卷导入 vhost/用户/ACL/队列/绑定；宿主不发布端口 |
| 数据/共享 | `minio` | `minio` | 由锁定源码构建；HTTPS :9000；宿主不发布端口 |
| 数据/共享 | `alertmanager` | 外部镜像 `ALERTMANAGER_IMAGE`（v0.28.1） | 内置受管 Alertmanager；HTTP :9093，仅宿主 `127.0.0.1:10404` 给 Prometheus 写入；策略/静默由 T05 页面管理并经 `/-/reload` 热加载 |
| 核心 | `platform` | `platform` | T00 控制面，mTLS :8443 |
| 核心 | `gateway` | `gateway` | 唯一公网 Web 入口，HTTP :80（可选 443），静态前端 + 反代；仅 gateway 与 loopback Alertmanager 发布宿主端口 |
| 业务模块 | `asset` `observability` `automation` `delivery` `alert` `aiops` `knowledge` `itsm` `bastion` | 同名 target | 全部 9 个业务模块，mTLS :8080 |
| 执行角色 | `ops-worker` `build-runner` `release-runner` `session-gateway` | 同名 target | 独立容器/网络/账号/凭据引用；无宿主端口 |

镜像命名：`${AIOPS_IMAGE_PREFIX:-aiops}/<name>:${AIOPS_VERSION:-1.1.0}`。`init-secrets`/`init-db` 共用 `aiops/init:1.1.0`；`minio-init` 为 `aiops/minio-init:1.1.0`；`minio` 为 `aiops/minio:1.1.0`；应用 15 个镜像各自独立；Alertmanager 使用 BOM 锁定的外部 digest 镜像。

### 2.2 网络（除 `ingress` 与 delivery 专用 `egress` 外全部 `internal: true`）

沿用 d0/runners.py 的隔离拓扑；`gateway` 在 `ingress` + `control` + `alertmanager`；`platform` 因 worker 需通过 mTLS 访问它而加入全部执行网段。`alertmanager` 服务只在 `alertmanager`（internal）与 `ingress`：前者供 T05 调 API 与向 gateway 回调，后者用于宿主发布 Prometheus 写入端口（Docker Desktop 下 internal-only 容器不能发布宿主端口）。

| 网络 | 成员 |
| --- | --- |
| `ingress` | gateway、alertmanager |
| `control` | gateway、platform、9 业务模块 |
| `data` | postgres、init-db、platform、9 业务模块（init-db 实际通过 `pgsocket` 卷的 unix socket 连库；仍保留 data 网络但不用 TCP 管理连接） |
| `storage` | minio、minio-init、knowledge、itsm、delivery、bastion |
| `broker` | rabbitmq、platform、asset、alert、itsm、automation、delivery |
| `runner-ops` | rabbitmq、platform、automation、ops-worker |
| `runner-build` | rabbitmq、platform、delivery、build-runner |
| `runner-release` | rabbitmq、platform、delivery、release-runner |
| `session` | platform、bastion、session-gateway |
| `alertmanager` | alert、gateway、alertmanager（T05 配置/静默 API + webhook 回调；internal） |
| `egress` | delivery（仅用于读取真实 Git 仓库及推送 Nexus raw / Harbor OCI 制品，非 internal） |

`gateway` 发布公网 Web 端口（默认 `0.0.0.0:10000→80`，HTTPS 可选时再多一个）；`alertmanager` 仅发布 `127.0.0.1:10404→9093`（`ALERTMANAGER_BIND`/`ALERTMANAGER_PORT` 可改），供 Prometheus 的 `alerting.alertmanagers` 写入告警。远程 Prometheus 需通过受控网络/防火墙访问，默认不暴露公网；**不要无认证地把 Alertmanager API 暴露到不可信网络**。模块/runner 的容器端口仅集群内可达；调试用 `docker compose exec <svc> ...` 或临时端口转发，不要长期发布。执行网段仍是 `internal`，build/release/ops/session runner **不能直连外部 Git/仓库/SSH/镜像源**。delivery 模块另接 `egress` 网络以拉取真实 Git 源码、读取平台凭据并推送外部 Nexus raw / Harbor OCI；它仍不持有 SSH 私钥明文，也不直接连接目标机。生产启用前请按实际网络放通 Git/制品仓库域名并保留日志审计。

### 2.3 命名卷（默认项目 `aiops` 下实际名称）

| compose key | 实际卷名 | 挂载 | 内容 |
| --- | --- | --- | --- |
| `database` | `aiops_database` | postgres `/var/lib/postgresql/data` | PostgreSQL 数据（角色、platform/业务 schema、审计、vault 密文） |
| `objects` | `aiops_objects` | minio `/data` | 知识库原件、附件、制品、堡垒机会话录像 |
| `messages` | `aiops_messages` | rabbitmq `/var/lib/rabbitmq` | RabbitMQ 持久状态（quorum 队列；可重建但可能与业务 outbox 状态不一致，建议与其它卷同批备份） |
| `pgsocket` | `aiops_pgsocket` | postgres + init-db `/var/run/postgresql` | **临时** unix socket 目录（仅 postgres 超级用户走 local socket；不承载持久数据、不需备份；恢复项目由 compose 自动重建） |

卷定义**不写死 `name:`**：`-p aiops-restore` 会得到 `aiops-restore_database` / `aiops-restore_objects` / `aiops-restore_messages` / `aiops-restore_pgsocket`，这是恢复演练的安全边界。请不要给卷加固定 `name:`。`platform_backup.py` 只归档 `aiops_database` 与 `aiops_objects`（及 secrets 文本归档），忽略 `aiops_messages` 与 `aiops_pgsocket`。

### 2.4 Secrets 目录（默认 `.local/aiops/secrets`，可 `AIOPS_SECRETS_DIR` 覆盖）

与 d0 `Bootstrap(where=.../.local/aiops)` 的 `secrets/` 布局兼容；由 `init-secrets` 在首次 `up` 时写入/复用，**不在镜像或 env 默认值中**。

```
.local/aiops/secrets/
  ca/tls.crt|tls.key                 内部 CA（自签，180 天）
  <service>/tls.crt|tls.key|ca.crt   每服务独立 ECDSA P-256 证书（365 天）；public/postgres/minio/rabbitmq 仅 serverAuth
  gateway/public.crt|public.key      可选 HTTPS 用的公网证书副本（由 public/ 复制）
  platform/vault_key                 32 字节根密钥（AES-GCM 封存 workload_secrets）
  <name>/db_runtime                  仅 platform+9 模块；DSN 使用 sslmode=verify-full，sslrootcert=/run/secrets/ca.crt
  postgres/password|tls.crt|tls.key
  minio/root-user|root-password|private.key|public.crt|...
  rabbitmq/rabbitmq.conf|definitions.json|*.salt
  alertmanager/config/alertmanager.yml  由 T05 生成的受管路由/分组/抑制策略（init 只写引导默认值，不覆盖已有）
  alertmanager/webhook-token            平台与 Alertmanager 内部 webhook 共用的 32 字节随机令牌（自动生成，不打印）
  alertmanager/data/                    Alertmanager 自身状态（静默等；随 secrets 备份/恢复）
  install/admin-password|group|user
  install/<name>.db|<name>.migration|amqp-<name>|storage-<name>
```

- 每个长期服务只 bind 自己的 `<service>/` 到 `/run/secrets:ro`；`init-secrets` 写根目录，`init-db`/`minio-init` 只读根目录。`install/`、`ca/`、`public/` 不挂给业务容器。
- 文件权限：应用目录及 minio 目录 `65532:65532`、`0400`；postgres 目录 root 持有，`tls.crt/ca.crt` 0444、`tls.key/password` 0400（entrypoint 复制到数据目录并 chown postgres）；rabbitmq 目录 0444（只挂给它自己的容器）；`alertmanager/` 由 T05 与 Alertmanager（均 uid 65532）共同读写，目录 0700、文件 0600。Windows Docker Desktop bind 不使用该 POSIX 权限，运行时以 Linux 为准（init 在 Windows 上跳过 chmod/chown，生产容器内是 Linux）。
- **绝不把 secrets 目录提交 Git 或打进镜像**；`.local/` 已被忽略。备份时必须把整个 secrets 目录与两个数据卷一起保存；丢了 `platform/vault_key`，`workload_secrets` 里的 S3/AMQP 凭据将不可解；丢了 `install/<name>.db` 与 DB 角色不匹配，应用无法连库（见 §7）。
- 现有自签证书静态生成、**没有轮换/到期提醒**（未关闭的 P0 加固项）；不要去手工编辑生成文件，确需轮换请按未来轮换工具/重建证书与 `service_identities` 流程处理。
- `init-secrets` 复用已有文件，绝不静默轮换：重复 `up` 后 CA、证书、vault key、密码、admin 密码保持不变；新生成 `rabbitmq/definitions.json` 与 `rabbitmq/rabbitmq.conf` 来自当前 secrets，内容确定。

### 2.5 健康检查与启动顺序

- `postgres`：`pg_isready -h /var/run/postgresql -U postgres -d postgres`（3s/3s/30，start 5s）。走本地 socket，不触发 pg_hba 的 TCP reject/FATAL 日志；entrypoint initdb 临时 socket-only 阶段可能短暂被判 healthy，因此 `init-db` 连接后再检查 `current_setting('listen_addresses')` 非空才继续迁移。
- `minio`：`/deploy-init minio-health`（5s/5s/20，start 5s）→ 以 `/run/secrets/ca.crt` 校验 `https://localhost:9000/minio/health/ready`（与 MinIO 镜像内证书 SAN 匹配）。
- `rabbitmq`：`rabbitmq-diagnostics -q ping`（10s/8s/12，start 10s）。
- `alertmanager`：`wget -q -O /dev/null http://127.0.0.1:9093/-/healthy`（10s/5s/12，start 5s），同等 `/-/healthy`；`--cluster.listen-address=` 关闭单节点 gossip。
- `gateway/platform/9 模块/4 runner`：`/service probe`（10s/5s/6，start 10s/15s），走各程序既有探针（mTLS/就绪检查）；镜像内不再内置 HEALTHCHECK，compose 显式声明。
- 一次性服务（无 profile、`restart: "no"`）：
  - `init-secrets`（`network_mode: none`，只写 bind）；
  - `postgres`/`rabbitmq`/`minio` `depends_on: init-secrets: service_completed_successfully`；
  - `init-db` 等 `postgres: service_healthy` + `init-secrets` 完成；
  - `minio-init` 等 `minio: service_healthy` + `init-secrets` 完成；
  - `platform` 等 `init-db` 完成、`postgres`/`rabbitmq` healthy、`init-secrets` 完成；
  - 各模块等 `platform: service_healthy` + `init-db` 完成，需要 broker 的等 `rabbitmq: service_healthy`，需要对象存储的等 `minio-init` 完成；
  - `gateway` 等 `platform: service_healthy`；worker 等 `platform` + `rabbitmq` + 所属模块 healthy；`session-gateway` 等 `bastion: service_healthy`。
- `alertmanager` 等 `init-secrets` 完成 + `alert: service_healthy`（T05 先启动/reconcile 配置）+ `gateway: service_healthy`（回调入口可用）；`alert` 额外加入 `alertmanager` 网络并挂载 `${AIOPS_SECRETS_DIR}/alertmanager:/etc/alertmanager:rw`；`gateway` 加入 `alertmanager` 网络以转发 `/hooks/alert/alertmanager`。
- `docker compose up -d --wait` 可等待全部 healthy/one-shot 成功；`up -d` 由依赖保证引导失败会阻断上层。
- 每次 `docker compose up -d` 都会重新执行三个 one-shot：它们必须幂等（当前实现是幂等的：复用 secrets、迁移按 checksum 只补未应用项、seed 只在 `platform.users` 为空时执行、服务身份 `ON CONFLICT`/`NOT EXISTS`、dispatch 路由 `ON CONFLICT DO NOTHING`、escrow `ON CONFLICT DO NOTHING`、MinIO 桶/用户/策略存在则跳过/更新）。

### 2.6 引导逻辑与旧脚本的对应关系（不重写身份协议）

- 证书/CA/SPIFFE URI/EKU、`db_runtime` DSN 格式、postgres 的 `hba.conf` + TLS 参数、RabbitMQ 配置与 `definitions.json` 的 SHA-256 加盐哈希/ACL/队列参数、S3 policy、`dispatch_routes` 与 `workload_secrets` 的 AES-GCM（AAD=`<service>/<purpose>`）分布，逐项对齐 [scripts/bootstrap.py](../../scripts/bootstrap.py)、[scripts/shared.py](../../scripts/shared.py)、[scripts/runners.py](../../scripts/runners.py)、[scripts/d0.py](../../scripts/d0.py) 的既有实现。内部身份协议未改。
- `init-db` 经 `pgsocket` 卷的 `/var/run/postgresql` unix socket 以 `postgres` 超级用户连接（与 d0 的 `compose exec postgres psql` 同一 local-trust 管理通道；**不开放 postgres 用户 TCP 管理访问**，hba 规则逐字保留 d0）。应用角色仍走 TCP + `sslmode=verify-full`。不依赖 psql 元命令、不挂 docker socket、不依赖宿主 Python。迁移按 d0 的规则：`pkg/web/migrations/*.sql` 先于 `internal/<name>/migrations/*.sql`；按文件 SHA-256 校验；每个模块一个事务；`SET LOCAL ROLE <name>_migration` + `search_path=<name>` + `LOCK TABLE migrations`；失败全回滚；之后以 superuser 授予 `_app` 权限并执行 platform 的部署专属 REVOKE。
- `init-db` / `minio-init` 为 `cap_drop: [ALL]` + `cap_add: [DAC_OVERRIDE]`：它们以 root 一次性任务身份读取应用 uid 65532 持有的只读证书/vault_key/凭据文件；运行期业务容器仍是 `cap_drop: [ALL]`、只读 rootfs、非 root `65532`，不共享该 capability。
- 与 `bootstrap.py` 的一处有意差异：`init-db` 在创建角色时若角色已存在也会 `ALTER ROLE ... PASSWORD` 对齐当前 secrets 文件中的密码（d0 只在角色不存在时设置密码）。这让“DB 卷与 secrets 同批恢复”或“仅 secrets 恢复不一致”更容易修复；不会静默改 secrets，只有 secrets 文件本身变化才改 DB 角色密码。其它角色属性/授权一致。
- `init-db` 在空库写入管理员（bcrypt cost 12，`must_change_password=true`）、平台运维组与成员关系，与 `d0.py seed` 一致；`platform.users` 非空时不创建/不重置管理员（迁移 012 的 `must_change_password` 默认 false 不会给旧管理员强加首登）。
- 模块清单/迁移通过 [compose_assets.go](../../compose_assets.go) 用 `go:embed` 编进 `deploy-init`：manifest 来自 `backend/internal/*/module.json`，迁移来自各自目录，受信服务表来自 `deploy/trusted-services.json`；不复制一份源码进镜像。BOM 的 `embeddedAssets` 记录每个文件 SHA-256 与聚合摘要，校验脚本会核对。

### 2.7 内置受管 Alertmanager（T05）

`alertmanager` 容器内置在本 compose 中，**不需要登录/编辑外部 Alertmanager 的配置文件或单独配置告警接收器**：

- T05 新增页面 **告警与事件 → Alertmanager 策略**（需在组上授予 `alert.alertmanager.read` / `configure` / `silence`，可由平台管理员在角色/授权页授予）。页面提供：运行状态与配置热加载、Prometheus 写入地址、Alertmanager 来源概况与重复环境警告、`group_by` 分组标签、`group_wait/group_interval/repeat_interval/resolve_timeout`、`inhibit_rules`（源/目标 matcher + 相同标签）增删改、Alertmanager 静默列表/新建/结束。
- 平台生成 `alertmanager/config/alertmanager.yml`（路由按环境把告警送到 T05 托管回调；receiver 使用内部令牌；`inhibit_rules` 来自页面）并调用内置 Alertmanager `POST /-/reload`；默认配置为安全的空接收器（不丢给未认证目标）。T05 每 5 秒对账配置/文件漂移，`config_hash` 与 `applied_at` 可查。
- 告警从 Alertmanager 进入 T05 的方式：Alertmanager webhook → `http://gateway/hooks/alert/alertmanager?source=<来源ID>`（内部 network）→ T05 校验自动生成的 Bearer token → 按现有规则映射为 incident/episode（支持 `firing/resolved` 与一次多告警）。**不需要在 Alertmanager 单独填 webhook URL/令牌**，也不需要手工建 `hook_keys`。来源在「外部告警接入」选择 **Alertmanager（内置受管）**，平台托管认证（`auth=managed`）；来源需启用规则并切为 `active` 后才产生正式事件（`test` 仅记录演练样本）。
- Prometheus 侧只需把 `alerting.alertmanagers` 指向页面显示的 `http://<主机>:10404`（或 `ALERTMANAGER_BIND/PORT` 的自定义值）。**Prometheus 规则/告警仍需按现有 T05 规则契约提供标签**：`aiops_environment`（须等于 Alertmanager 来源的环境，路由按它选择来源）、`aiops_target_id`、`aiops_rule_id`（等于规则 `external_id`）、可选 `aiops_dimension`；annotations 提供 `value`（数值，按规则阈值比较展示）与 `observed_at`（RFC3339，可选）。`alertname` 等其余标签用于 Alertmanager 分组/抑制。示例规则见 [Alertmanager 集成验证记录](evidence/alertmanager-integration-2026-12-27.md)。
- 静默与 T05 规则静默的区别：Alertmanager 静默在通知产生前直接阻止其到达 T05（不会创建/恢复事件）；T05 规则静默只静音该规则的平台通知但仍记录事件。页面已提示。
- 仅用于内部 `alertmanager` 网络的 T05↔Alertmanager API 是明文 HTTP（官方 Alertmanager 内置实例无 mTLS 客户端证书模式）；不对宿主之外暴露 API；Prometheus 写入地址默认只绑 `127.0.0.1`。若与外部 Alertmanager 共存，外部 Alertmanager 仍可使用既有「外部告警接入」类型 `webhook`（或自定义 hook）与本系统对接，但本页面只管理内置受管实例。

## 3. 镜像构建、发布与升级

### 3.1 从源码直接构建（默认路径）

[deploy/compose/images.Dockerfile](../../deploy/compose/images.Dockerfile) 多阶段构建（BuildKit）：

- `go-build`（`GO_IMAGE` pin）：`go mod download` 后用 `go.sum` + `-mod=readonly` 编出全部 16 个 Go 二进制（15 个应用/runner + `deploy-init`）。
- `web-build`（`NODE_IMAGE` pin）：`npm ci --registry=$NPM_REGISTRY --replace-registry-host=always`（严格按 `frontend/package-lock.json`）+ `npm run build`。
- `minio-build`（`GO_IMAGE` pin）：按 `deploy/upstream/minio.mod/.sum` 与 `mc.mod/.sum` 锁定源码；Dockerfile 校验 `go mod download -json` 的 `Sum` 等于固定 h1 摘要后，以 `-modfile -mod=readonly` 编译 `minio` 与 `mc`。不依赖外部 MinIO 镜像（当前 mirror/Quay 不可达，且源码锁更可复现）。
- `ops-worker`（`PYTHON_IMAGE` pin，与旧 Ops.Dockerfile 相同 digest）：`deploy/ops-requirements.txt` 带 sha256、`pip --require-hashes --only-binary=:all:`。
- `build-runner`（`GO_RUNNER_IMAGE` pin，go1.26.12）：复制 `/usr/local/go` 供 native 构建（协议常量 `Toolchain=go1.26.12`，与旧 `deploy/Build.Dockerfile` 语义一致）。**不会**把 Docker socket 放进 build-runner；container 模式仍依赖宿主 Docker（旧 `build-bridge` 的边界，未在 compose 中启用）。
- 应用运行镜像均 `FROM scratch`、非 root `65532:65532`；`minio` 镜像自带 `/deploy-init` 作健康探针与 `/data` 占位目录（65532 所有）。

构建命令（与 `up -d --build` 等价，可单独执行）：

```powershell
docker compose build
# 只重建核心（如仅改前端/网关）：docker compose build gateway platform init-secrets init-db
# 只重建某个业务模块：docker compose build alert
```

构建参数/外部镜像都可用环境变量覆盖（见 §6）。BOM 锁定的是**默认引用**；覆盖（例如换私有 mirror）后必须由运维记录实际 digest，`scripts/bom.py verify` 会报告 default 与 BOM 不一致，这是预期行为。

### 3.2 发布镜像（可选）

compose 同时给每个构建目标打了 `image: aiops/<name>:${AIOPS_VERSION:-1.1.0}` 标签：

```powershell
docker compose build
docker compose push        # 需要提前 docker login 到目标 registry；若未改前缀则推到 docker.io/aiops/... 不可行
# 或推到你自己的仓库：设 AIOPS_IMAGE_PREFIX=<registry>/aiops 后 build + push
```

在目标环境可用已推送镜像直接 `docker compose up -d`（compose 会优先使用本地已有镜像/按需拉取；若需强制拉取且不重建，可 `docker compose pull` 后 `up -d --no-build`）。本次交付的**默认直连路径**是从源码 `up -d --build`；仓库内没有推送到公共仓库的镜像。发布前请用 `scripts/bom.py generate` 重新生成 BOM（版本/摘要/`generatedAt`）并归档。

### 3.3 升级与回滚

1. 停写/维护窗口；按 §7 做备份（DB + 对象 + secrets）。
2. `git pull` 到目标提交；若迁移/manifest/依赖变化，`python scripts/bom.py generate` 更新 BOM 并 `verify`。
3. `docker compose build`（新镜像替换旧本地 tag；旧 tag 可先 `docker tag` 留作回滚）。
4. `docker compose up -d --wait`：`init-secrets` 复用 secrets；`init-db` 只应用 `migrations` 表里不存在的迁移（checksum 不一致会报错并整模块回滚）；`minio-init` 补齐/更新桶策略；其它服务滚动重建。
5. 验证 `docker compose ps` 与 `http://<host>:10000/`、`init-db` 日志无错误。
6. 应用回滚：把旧镜像 tag 重新打回 `aiops/<name>:<旧版本>` 后 `up -d --no-build`；**已提交的数据库迁移不会自动回滚**，如迁移不兼容必须用备份恢复。回滚前先备份升级后的状态。

旧 `scripts/upgrade.py` 仍只服务 `deploy.py`/d0 生成的 `.local/<project>/compose.json` 部署，不操作本 compose 项目；不要混用。compose 与旧 `deploy.py` 共用默认项目名 `aiops`、卷名与 `.local/aiops/secrets`：**同一台机不要同时运行两套入口**。从旧部署切换到 compose 的“原地接管”未验证；建议新机/新项目切换，或将旧数据按 §7 导出后恢复到 compose 卷。

## 4. 环境变量（`.env` / 环境 / `--env-file`）

| 变量 | 默认 | 作用 / 说明 |
| --- | --- | --- |
| `WEB_BIND` | `0.0.0.0` | gateway 宿主绑定地址；仅本机用 `127.0.0.1`（IPv6 绑定需自行加方括号/调整表达式，未验证） |
| `WEB_PORT` | `10000` | gateway 宿主端口（V1.1 D-01） |
| `WEB_CONTAINER_PORT` | `80` | gateway 容器内目标端口；启用 HTTPS 时改为 `443` |
| `AIOPS_GATEWAY_SCHEME` | `http` | 传给 gateway；`http` 监听 :80，`https` 监听 :443 并使用 `gateway/public.crt|key`（自签，需自行信任） |
| `AIOPS_SECRETS_DIR` | `./.local/aiops/secrets` | 宿主 secrets 根；所有服务 bind 与 init 挂载都以它为根。恢复项目必须指向独立目录 |
| `ADMIN_USERNAME` | `admin` | 仅空库首次 seed 使用；`^[a-z][a-z0-9_.-]{1,47}$`（trim+lower 后） |
| `ADMIN_INITIAL_PASSWORD` | 空（生成随机） | 仅首次且无 admin-password 文件时使用；12-72 字符、UTF-8 ≤72 字节、无首尾空白/换行。**不会出现在 init 日志** |
| `AIOPS_IMAGE_PREFIX` | `aiops` | 应用镜像仓库前缀（本地/自建 registry）；不参与 BOM 外部镜像校验 |
| `AIOPS_VERSION` | `1.1.0` | 应用镜像 tag，须与 `ProductVersion`/BOM 一致（`bom.py verify` 会查默认值） |
| `POSTGRES_IMAGE` | BOM 中 `docker.m.daocloud.io/library/postgres:17@sha256:00bac…` | 覆盖 PostgreSQL 镜像；默认由 mirror 提供 |
| `RABBITMQ_IMAGE` | BOM 中 `docker.m.daocloud.io/library/rabbitmq:4.1@sha256:4d1a7…` | 覆盖 RabbitMQ 镜像 |
| `ALERTMANAGER_IMAGE` | BOM 中 `docker.m.daocloud.io/prom/alertmanager:v0.28.1@sha256:27c47…` | 覆盖内置受管 Alertmanager 镜像（v0.28.1） |
| `ALERTMANAGER_BIND` | `127.0.0.1` | Alertmanager 写入端口宿主绑定；仅当 Prometheus 在受控网络/防火墙后访问时改为对应地址，**不要直接暴露公网** |
| `ALERTMANAGER_PORT` | `10404` | 宿主端口；页面显示的 Prometheus 写入地址使用它（容器端口固定 9093） |
| `GO_IMAGE` | BOM 中 `golang:1.27.5-bookworm@sha256:d545…` | 应用/MinIO 构建器（不进入运行时） |
| `GO_RUNNER_IMAGE` | BOM 中 `golang:1.26.12-bookworm@sha256:d82c…` | 仅 build-runner 的原生编译器来源（不进入其它运行时） |
| `NODE_IMAGE` | BOM 中 `node:24-bookworm-slim@sha256:5770…` | 仅前端构建（不进入运行时） |
| `PYTHON_IMAGE` | BOM 中 `python:3.12-slim-bookworm@sha256:632b…` | 仅 ops-worker 运行时 |
| `GOPROXY_ARG` | `https://goproxy.cn,direct` | 构建期 Go 模块源；在可直连环境可改 `https://proxy.golang.org,direct` 或内网代理 |
| `NPM_REGISTRY` | `https://registry.npmmirror.com` | 构建期 npm 源 |
| `PIP_INDEX_URL` | `https://pypi.org/simple` | 构建期 pip 源；受限网络改内网 PyPI 镜像 |

- Compose 只从项目目录 `.env` 或 shell/`--env-file` 读取插值；`.env.example` 是模板，**不要原样提交真实值**。`docker compose config` 会打印插值（含 admin 密码），注意分享范围。
- 没有 `env_file:` 把业务密钥塞进容器；业务配置全部在数据库。长期服务环境里只有 gateway 的 `AIOPS_GATEWAY_SCHEME`、alert 的受管 Alertmanager 地址/路径/端口（无密钥；令牌在 `/etc/alertmanager/webhook-token`）；秘密全部通过 `/run/secrets` 只读挂载。
- 默认外部镜像均带 tag + digest，当前网络可访问 `docker.m.daocloud.io`。若换回 Docker Hub 官方名或其它 mirror，请改 env 并记录 digest；`scripts/bom.py verify` 会检测默认值是否被修改（改 env 而不改仓库默认值时 verify 仍通过，但那是运维覆盖、不属于锁定基线）。
- 镜像必须在 `linux/amd64` 上构建/运行（Go 以 `GOOS=linux GOARCH=amd64` 风格交叉编译，MinIO 源码构建同理；现有 BOM 仅验证本机 amd64；ARM 未验证）。

## 5. BOM 与校验

[deploy/bom.lock.json](../../deploy/bom.lock.json)（schemaVersion 1）记录：

- `product`：AIOps `1.1.0`、compose 部署说明、生成时 git head/dirty 状态（仅供参考，不参与 verify）；
- `services`：22 个服务的角色、镜像表达式/解析值、构建 target、网络、one-shot 标记；`requiredServices` 显式列出（独立于 BOM 的硬性清单）；
- `externalImages`：PostgreSQL 17、RabbitMQ 4.1、Alertmanager v0.28.1、Go 1.27.5/1.26.12、Node 24、Python 3.12 的完整 `repo:tag@sha256`、digest、license、使用方、覆盖方式；
- `buildTools`：Go 1.27.5（go.mod）、原生 runner go1.26.12（delivery `Toolchain`）、Node/Python 版本、npm lockfile 版本、依赖锁说明；
- `dependencyLocks`：`go.mod`/`go.sum`、`frontend/package.json`/`package-lock.json`、`deploy/ops-requirements.txt`、`deploy/upstream/{minio,mc}.{mod,sum}`、`deploy/trusted-services.json`、`compose.yaml`、镜像 Dockerfile 与其 `.dockerignore`、`compose_assets.go`、`.env.example` 的 SHA-256/字节数；
- `embeddedAssets`：每个 `module.json`/迁移文件 SHA-256 + 聚合 digest；
- `volumes`/`networks`/`secrets`/`compose`：端口、绑定、项目名、卷名、默认 secrets 路径与恢复示例；
- `licenses`：主要第三方组件 license 声明 + `licenseOpenItems`（TODO）。
- `gates`：明确本 BOM 不等于 T09 生产验收。

运行：

```powershell
.\.venv\Scripts\python.exe scripts\bom.py verify     # 纯文件校验，无需 Docker
.\.venv\Scripts\python.exe scripts\bom.py generate   # 有意修改锁定输入后重新生成
docker compose config --quiet                        # Compose 语义/变量校验（需要 Docker Compose）
```

`verify` 实际检查（失败非 0 退出）：

1. `compose.yaml` 可解析；服务集合 == BOM 服务集合；22 个必需服务齐全；`init-secrets`/`init-db`/`minio-init` 无 profiles、`restart: "no"`；`init-secrets` 不在 profile 后。
2. 每个服务的 image 默认解析值 == `aiops/<target>:<ProductVersion>`（init 共用 init 标签等）；build target 在 Dockerfile 中声明且与 BOM 一致；networks 与 BOM 一致；只有 gateway 与受管 Alertmanager 有 `ports`（后者必须严格为 `${ALERTMANAGER_BIND:-127.0.0.1}:${ALERTMANAGER_PORT:-10404}:9093`）。
3. gateway 端口表达式严格为 `${WEB_BIND:-0.0.0.0}:${WEB_PORT:-10000}:${WEB_CONTAINER_PORT:-80}`，scheme 默认 http；`AIOPS_SECRETS_DIR` 默认值与卷/网络规则（仅 ingress 可非 internal、卷不写死 `name:`）。
4. 外部镜像：BOM 全部 `@sha256` pin 且 repo:tag 与 BOM 期望一致；compose 的默认值和 Dockerfile `ARG` 默认值都等于 BOM；无未 pin 的外部 `image:`；Go/runner 版本与 `go.mod`/`Toolchain` 常量一致。
5. 所有 `dependencyLocks` 重算 SHA-256/字节数一致；`embeddedAssets` 集合/摘要一致；module.json 数量为 9。
6. license 清单包含 PostgreSQL/RabbitMQ/MinIO/Go/Node.js/Python，字段齐全，且有 TODO 状态/待办项。
7. compose 文本不含 `demo`/`fixture`/`showcase` 词；`.env.example` 记录全部关键变量；本说明文件存在。

**license 说明（工程清单，不是法律意见）**：
- PostgreSQL（PostgreSQL License）、RabbitMQ（MPL-2.0）、MinIO server 与 mc（AGPL-3.0-only，源码锁；AGPL 分发义务需法务确认）、Go（BSD-3-Clause）、Node.js（MIT）/npm（Artistic-2.0）、Python（PSF-2.0）。
- Go 直接依赖：pgx MIT、minio-go Apache-2.0、amqp091-go BSD-2-Clause、prometheus Apache-2.0、otel Apache-2.0、coder/websocket ISC、pkg/sftp BSD-2-Clause、google/uuid BSD-3-Clause、x/crypto BSD-3-Clause、snappy BSD-3-Clause。
- 前端直接依赖：vue/vue-router/vite/vitest/@xterm/marked/vue-tsc/@vitejs/plugin-vue/@types/node MIT、@lucide/vue ISC、asciinema-player Apache-2.0、dompurify MPL-2.0 OR Apache-2.0、typescript Apache-2.0。
- ops-worker：ansible-core GPL-3.0-or-later、ansible-runner Apache-2.0、cryptography Apache-2.0 OR BSD-3-Clause、Jinja2/MarkupSafe/pycparser BSD-3-Clause、cffi MIT-0、packaging Apache-2.0 OR BSD-2-Clause、pexpect/resolvelib ISC、PyYAML MIT、python-daemon/lockfile/ptyprocess 等见包元数据（`deploy/ops-requirements.txt` 已 hash 锁定）；随全栈默认部署，若对外分发镜像需评估 GPL/Apache 等源码与声明义务。
- **TODO（未完成）**：完整传递依赖的 NOTICE/license bundle、AGPL/GPL 分发义务法务复核、按 release tag 固化传递依赖版本清单。BOM 只声明主要/直接组件，不替代法务。

## 6. 本地验证记录（如实）

环境：Windows + Docker Desktop；Docker 29.8.0 / Compose v5.5.1；Go 1.27.5 toolchain + Node 24；Docker Hub 直连不可用，默认走 `docker.m.daocloud.io` mirror。验证日期 2026-12-27。

隔离方式：`-p aiops-occ2`（实际卷 `aiops-occ2_database` / `_objects` / `_messages` / `_pgsocket`）；`AIOPS_SECRETS_DIR=%TEMP%\aiops-compose-test\secrets`；`WEB_BIND=127.0.0.1`、`WEB_PORT=10091`。**未使用默认端口 10000，未使用/修改 `.local/aiops`，未修改旧 `.local` 内容**。管理员初始密码用测试值经 env 首次写入，随后按 D-05 流程改密并把 `install/admin-password` 同步为改后密码（与 `tests/client.py` 行为一致）。

| 检查 | 命令 / 方式 | 真实结果 |
| --- | --- | --- |
| Compose 语法/变量 | `docker compose -f compose.yaml config --quiet`（默认 env 与隔离 env 各一次） | exit 0；`config --services` 22 个（含 `alertmanager`） |
| BOM 校验 | `.\.venv\Scripts\python.exe scripts\bom.py generate` + `verify` | `BOM verification PASSED`：22 services、7 个外部镜像 digest pin、16 个锁定文件、全部 embedded manifest/迁移文件（最终 51 个）一致；无 demo 标记 |
| 模块清单受检 | `.\.venv\Scripts\python.exe scripts/check-modules.py` | `9 manifest(s) valid` |
| Go 构建/静态检查/单测 | `go build ./...`；`go vet ./backend/cmd/deploy-init`；`go test ./backend/cmd/deploy-init -count=1` | 全部 exit 0；`ok ... 7.745s`（含 CA/SPIFFE 证书、Rabbit 定义/ACL、策略、管理员密码规则、secrets 幂等复用等测试） |
| 镜像构建（冷） | `docker compose -p aiops-occ2 -f compose.yaml build` 各 target（init、platform、gateway → 其余 9 模块、4 runner、minio、minio-init） | 全部 exit 0；18 个 `aiops/*:1.1.0` 镜像（Go 全量、Vite 前端、ops-worker ansible、go1.26.12 build-runner、MinIO+mc 从源码锁编译） |
| 单条命令起全栈 | `docker compose -p aiops-occ2 -f compose.yaml up -d --build --wait --wait-timeout 180` | exit 0（热缓存约 65s）；18 个长期服务运行中全部 `healthy`，3 个 one-shot 全部 `Exited (0)` |
| init-secrets | 日志 | `secrets ready in /secrets (certificates=18, rabbitmq users=9, minio buckets=4)`；重跑不轮换（vault_key/证书/密码/admin 文件 hash 不变） |
| postgres | `ps` + 日志 | `postgres:17@sha256:00bac…` 实际运行 PostgreSQL 17.12，`Up (healthy)`；`pg_isready -h /var/run/postgresql` 健康检查，无 hba FATAL 刷屏 |
| init-db | 日志 + 重复 up | 9 个模块 schema 迁移应用（`pkg/web` + 各模块迁移）；空库 seeded `admin`（`must_change_password=true`）；14 个服务身份、4 条 dispatch 路由、4 storage + 9 broker escrow；二次执行全部 `ON CONFLICT`/已存在 → 幂等、不重置管理员 |
| rabbitmq | `rabbitmqctl`（aiops vhost） | 9 个用户；10 个队列（`dead` classic + 6 个 `inbox.*` + 3 个 `task.*` quorum）；7 个声明 topic exchange + 默认 exchange；9 条队列级 ACL 权限与 d0/runners.py 一致（如 ops-worker 仅读 `task.ops`、alert 仅写 `alert.v1`/读 `inbox.alert`） |
| minio | `ps` + `minio-init` 日志 + 一次性 `mc` 容器 | MinIO 健康；`minio storage ready (4 buckets/users/policies)`；`app-knowledge` 自有桶 `mc ls` exit 0，访问 `aiops-bastion` 桶 `Access Denied` exit 1（HTTPS + 用户策略 + 桶隔离生效） |
| 核心 HTTP | `GET http://127.0.0.1:10091/api/v1/auth/options`、`GET /` | 200（公司/标题等 JSON）；首页 200 + CSP 头；gateway `Up (healthy)` |
| D-05 首登强制改密 | HTTP 脚本经 gateway | 初始密码登录 200 且 `must_change_password=true`；`GET /api/v1/me` 200（仅资料，flag=true）；`GET /api/v1/users` 403 `platform.request.password_change_required`；`PUT /api/v1/me/password` 成功；旧密码登录 401；新密码登录 200 且 flag=false；`/me` 与 `/users` 均 200 |
| 9 模块经网关可达 | 新密码 token GET 各模块列表接口（asset/observability/automation/delivery/alert/aiops/knowledge/itsm/bastion） | 全部 200，`total=0`，空库无演示数据 |
| DB 状态 | `psql` 计数（socket 本地信任） | `users=1`、`catalog_versions=2`（active v2）、`services=14`、live `identities=14`、`dispatch_routes=4`、`workload_secrets=13`；9 个模块 `records` 表计数全 0；`execution_nodes=0`（既有设计：worker 心跳只更新已登记节点，需管理员登记/启用） |
| 重复 `up` 幂等 | 再次 `up -d --wait`，再登录/查模块 | exit 0；18 healthy + 3 one-shot `Exited (0)`；**改密后的管理员密码仍可登录**（seed 未重置）；模块接口仍 200 |
| **Alertmanager 集成（2026-12-27 追加）** | 全新隔离项目 `aiops-am`（空 secrets，`WEB_PORT=10095`、`ALERTMANAGER_PORT=10414`），见 [Alertmanager 集成验证记录](evidence/alertmanager-integration-2026-12-27.md) | 全新安装 **22 服务：19 长期 healthy + 3 one-shot Exited(0)**；Alertmanager v0.28.1 `/-/healthy` 200、`127.0.0.1:10414→9093` 端口发布；T05 页面/API 保存分组/抑制策略→配置文件 hash 更新→`POST /-/reload` 200；真实 Alertmanager 接收到 Prometheus API 告警后经内置 webhook 在 T05 创建 incident；Alertmanager 静默阻断通知、删除静默后恢复投递；错误 Bearer 回调返回 401；浏览器 E2E 创建/结束静默与页面保存热加载通过（无页面错误/无横向溢出） |
| **自主处置 v1（2026-12-27 追加）** | 隔离全栈 `aiops-auto`（空 secrets，`WEB_PORT=10096`、`ALERTMANAGER_PORT=10415`），见 [自主处置 v1 验证记录](evidence/autonomy-v1-2026-12-27.md) | 22 服务 healthy；L2 白名单动作模板经第二人审核；策略创建人≠武装人（409 拒绝自建武装）、第二人武装/暂停/重武装；真实 Alertmanager 告警→T05 incident→`alert.remediation.opened` Rabbit 事件→派生一次性作业/run（无 reviewer/approval、authority 不下发）；AI 只读诊断建议 `available=true`（baseline/evidence=1/causes=1）；因无在线 ops 节点派发被拒并收敛 failed；真实 Chrome 页面/运行详情通过（无错误）。**真实 SSH 节点 `restart-service` 成功执行未实测** |

**未验证 / 不能从本轮结论外推的项目**：

- 只做了 HTTP 入口；`AIOPS_GATEWAY_SCHEME=https` + `WEB_CONTAINER_PORT=443` 未实测。未做浏览器逐页回归（仅首页 HTML + auth/模块 API）。
- 未跑完整 `go test ./...`（只做了 `go build ./...`、deploy-init 单测/vet、catalog 校验）；未跑旧 d0/deploy.py 的 `aiops-check` 验收（脚本本身未改）。
- 执行角色只验证了容器 healthy（各自 `/service probe`，含 broker workload 凭据解析）与 broker ACL；**没有登记/启用 execution node，因此没有真实执行巡检/构建/发布/会话任务**。native Go 构建、Docker 容器构建、外部 SSH/仓库出站未在本 compose 实测。
- 本 compose 的备份/恢复/对象归档由 `platform_backup.py` 线路验证（见 §7）；我没有在本轮亲手执行带对象的恢复演练；L0 演练与边界以 [BACKUP-RESTORE.md](BACKUP-RESTORE.md) 及其证据记录为准。
- 未验证 Linux 宿主机 bind 的 owner/mode 行为（本机是 Windows Docker Desktop，容器内 `hardenSecrets` 走了 Linux 分支但底层为 Desktop 文件共享）；未验证 ARM、高可用、长时间稳定性、证书轮换。
- `aiops-occ2` 在交付时**保留运行**（127.0.0.1:10091，临时 secrets 目录）供备份线路做带对象恢复；使用后可用 `docker compose -p aiops-occ2 -f compose.yaml down`（不加 `-v`）或按需清理临时目录。不要把它当生产。

## 7. 备份、恢复与灾难恢复注意事项

**平台级备份、校验与隔离恢复以 [scripts/platform_backup.py](../../scripts/platform_backup.py) + [BACKUP-RESTORE.md](BACKUP-RESTORE.md) 为准；本 compose 已与其布局和变量对齐。** `scripts/business_backup.py` 只适用于旧的 `business_*` 独立库，**不是**平台备份。

`platform_backup.py` 的输入与边界（详见 BACKUP-RESTORE.md）：

1. `aiops_database`：在线 `pg_dumpall` 逻辑快照 → `database.sql.gz`（不停 Platform/业务模块；数据计数进入 manifest）。
2. `AIOPS_SECRETS_DIR` 整棵目录 → `secrets.tar.gz`（`platform/vault_key`、`install/admin-password`、全部 `install/*` 凭据、`*/tls.*`、`*/ca.crt`、`db_runtime`、`minio/root-*`、`rabbitmq/*`）。
3. `aiops_objects` 卷（存在时）：短暂 `docker compose stop minio` 后归档 → `objects.tar.gz`，随后恢复 MinIO；`--skip-objects` 会得到不完整备份。
4. `compose.yaml`、`.env`（若存在）、`deploy/bom.lock.json` → `config/`；`manifest.json` + `checksums.sha256`（UTC、PG 版本、关键计数、每文件 SHA-256）。

- **不备份** `aiops_messages`（RabbitMQ 消息卷不是权威状态；未投递事件由模块 outbox 重投、等待调度由 platform 重新发布、已领取未完成任务按 unknown 由双人核验——见 BACKUP-RESTORE.md §4）；**不备份** `aiops_pgsocket`（临时 unix socket 卷，恢复项目由 compose 自动重建）。
- **隔离恢复**：
  ```powershell
  .\.venv\Scripts\python.exe scripts/platform_backup.py backup
  .\.venv\Scripts\python.exe scripts/platform_backup.py verify --from .local/backups/aiops-<UTC>
  .\.venv\Scripts\python.exe scripts/platform_backup.py restore `
    --from .local/backups/aiops-<UTC> --project aiops-restore --port 10001 --bind 127.0.0.1
  ```
  脚本拒绝覆盖源项目/已有容器或卷的目标项目/被占用端口/非空 secrets 目录；用 `AIOPS_SECRETS_DIR`、`WEB_PORT`、`WEB_BIND` 驱动本 compose（与 §4 一致）；先 `--no-deps` 起 postgres 导入 database dump，再恢复对象卷并 `docker compose up -d --wait` 让幂等 `init-*` 核对补齐；恢复后撤销全部会话/token/租约/委托、把 active 占用转 `unknown`（`unknown_reason='restore'`）、对照 manifest 计数并探测 `/api/v1/auth/options`。恢复成功输出的管理员登录应使用**备份时刻有效的密码**（可能已不是 `install/admin-password` 的初值）。
- **一致性边界**：database 是 `pg_dumpall` 在线快照；对象卷在 MinIO 停止后归档，两者不是同一原子时间点（停机窗口内的对象写入可能缺失，恢复后须抽样读回附件/文档/制品/录像）；严格 RPO/RTO 需停写窗口或 WAL 归档+对象版本化（未实现，见 BACKUP-RESTORE.md §4）。恢复会保留快照时刻的用户/角色/授权/审计与业务数据，但**不包含**备份点之后的改密/撤权。
- **敏感性与保管**：备份含 `vault_key` 与全部初始化秘密，等价高敏感数据；须存放到受控离线/异机介质，不入 Git/工单/公开日志；建议 `secrets.tar.gz` 与 `database.sql.gz` 分开保管。丢失 `vault_key` 则 `workload_secrets`（S3/AMQP 凭据）不可解，知识库/工单附件/交付等对象访问会失败；DB 角色密码与 secrets 必须成对恢复（`init-db` 会用当前 secrets 对齐已有角色密码；MinIO 用户密码不会在已存在时重置）。若备份泄露，按安全事件轮换全部凭据/密钥。
- **升级/回滚**：先 `platform_backup.py backup` + `verify`；迁移不会自动回滚，应用镜像回滚而 DB 已前滚时需按备份恢复（DB 与 secrets、对象成对，使用同版本或兼容版本）。恢复项目若在空卷上直接 `up`，`init-db` 会按“新装”seed 而不是恢复——必须走 `platform_backup.py restore` 或先恢复数据；不要手工让空 `aiops-restore` 冒充恢复。
- **禁止**用 `docker compose down -v`、`docker volume rm aiops_database`、`docker system prune --volumes` 清理生产数据（演练环境清理命令仅按 BACKUP-RESTORE.md 的明确步骤执行）；不要编辑 `.local/aiops/secrets` 内生成文件“修问题”。
- **验证状态**：`scripts/platform_backup.py` 已在 L0 与全栈 `aiops-occ2` 上完成“备份（含 MinIO 对象卷）→ verify → 恢复到全新项目 → 21 服务健康 / 管理员登录 / 会话撤销与 active 占用转 unknown”的隔离演练；详见 [BACKUP-RESTORE.md](BACKUP-RESTORE.md) 与 [生产加固验证记录](evidence/production-hardening-2026-12-27.md)。本 compose 验证（§6）证明全栈可启动与最小权限；恢复演练不覆盖真实生产数据与 WAL/PITR。`scripts/d0.py`/`deploy.py` 与 compose 的项目/秘密目录判定不同；不要让旧 `upgrade.py` 操作 compose 项目。

## 8. 运维常用命令

```powershell
docker compose ps
docker compose logs --tail 200 init-secrets init-db minio-init
docker compose logs -f platform gateway
docker compose exec platform /service probe          # 平台自身就绪探针（mTLS）
docker compose exec postgres psql -U postgres -d postgres -c '\l'   # 容器内 socket 本地信任；不要发布 5432
docker compose exec rabbitmq rabbitmq-diagnostics -q ping
docker compose exec minio /deploy-init minio-health
docker compose stop gateway                          # 只停入口（仍保留容器和卷）
docker compose down                                  # 删除容器/网络，保留命名卷和 .local secrets
docker compose build --no-cache alert                # 仅强制重建某镜像（排查构建缓存时）

# 备份/校验/隔离恢复（详见 docs/deploy/BACKUP-RESTORE.md）
.\.venv\Scripts\python.exe scripts/platform_backup.py backup
.\.venv\Scripts\python.exe scripts/platform_backup.py verify --from .local/backups/aiops-<UTC>
.\.venv\Scripts\python.exe scripts/platform_backup.py restore --from .local/backups/aiops-<UTC> --project aiops-restore --port 10001 --bind 127.0.0.1
```

- 观测/日志：docker json-file 每服务 8MB×3 轮转；平台/模块业务日志写 stdout。没有内置 Loki/Prometheus/OTel 栈（P0-4 未关闭）。
- 执行节点：worker 启动后向 platform 心跳并注册 `execution_nodes`，但**默认 `enabled=false`**；需要在系统管理中按精确节点 UUID 启用并授予容量，才会领取任务（与既有 d0 行为一致）。未启用时不会执行任何巡检/构建/发布/会话。
- 如需查看 `workload_secrets` 是否可解，只能用平台管理接口/管理员凭据，不要手工解密或把 `vault_key` 输出到终端日志。

## 9. 已知未完成项 / 诚实边界

1. **V1.1 P0 门禁未因本 compose 全部关闭**：见 [V1.1 差距评估](../V1.1-GAP-ANALYSIS.md)。**内置 Alertmanager 与 T05 策略页已集成并完成真实端到端**（分组/抑制配置热加载、静默、Alertmanager→T05 告警、浏览器 E2E；见 [证据](evidence/alertmanager-integration-2026-12-27.md)）；这补齐了 T05 的 Alertmanager 管控面，但不等于默认 OTel→Prometheus/Loki/Tempo 整套可观测链已落地。平台备份/隔离恢复已由 `scripts/platform_backup.py` + [BACKUP-RESTORE.md](BACKUP-RESTORE.md) 落地 L0 与全栈带对象演练，仍需用真实生产数据、离线介质和 RPO/RTO 做恢复演练；跨模块写占用与 unknown 双人收口已实现并通过平台 mTLS/双人复核实测（delivery/automation/bastion 接线需 T09 联验）；R18 复发窗口/R21 工单提醒实现在代码与单测通过但新增 e2e/T09 未跑；根密钥离线保管/证书轮换、WeKnora 换底、R19 独立应急通知、AI 外发治理与评测、真实生产执行/访问门禁等仍未全部关闭。本入口只是把现有真实能力用受检 compose 交付，不把“能起栈”冒充“可上生产”。
2. **本轮验证边界**：见 §6 实际执行记录（22 服务全栈含 Alertmanager、核心登录/改密/九模块 API、broker/对象最小权限、Alertmanager 真实 E2E 与浏览器页均实测；首次安装从空 secrets 目录验证，修复了 rabbitmq 单文件 bind 在全新安装时被 Compose 建为目录的问题）；另已完成全栈带对象的隔离恢复演练。仍未跑整站浏览器逐页回归、HTTPS 模式 E2E、真实执行任务、ARM、高可用；未验证项在 §6 逐条列出。
3. MinIO/mc 从源码编译的 AGPL 义务与 ops-worker 的 GPL 依赖需法务确认（§5 TODO）；完整 NOTICE bundle 未生成。
4. 证书为静态自签、无自动轮换/到期提醒；`service_identities` 的更新仍依赖部署期写库（未来 P0 加固）。`vault_key` 由 `platform_backup.py` 随 secrets 备份，但无独立离线托管/KMS/自动轮换。内置 Alertmanager 的 webhook token 自动生成并保存在 secrets；`alertmanager/` 配置/静默存储随 secrets 归档，但没有独立轮换工具。
5. `build-runner` 仅 native Go 构建可用（内置 go1.26.12 编译器）；container 构建需要宿主 Docker/build-bridge，不在 compose 内提供；`release-runner`/`ops-worker`/`session-gateway` 仍受现有隔离试点范围限制（运维只读探针、测试目录发布、受限访问），不是通用生产执行器。runner 网络 internal，无对外 Git/仓库/目标出站。
6. 默认 HTTP 10000 明文；HTTPS 可选手工切换（`AIOPS_GATEWAY_SCHEME=https` + `WEB_CONTAINER_PORT=443`），无自动证书、无 ACME；`WEB_BIND=0.0.0.0` 的暴露面必须由宿主防火墙/网络策略/受控反向代理约束。
7. 单机、无 HA；MinIO 单节点；RabbitMQ 单节点 quorum 队列；无跨节点容灾。
8. 与旧 `deploy.py`/`d0.py` 的兼容：脚本文件未改、旧验收路径仍在；但 compose 不调用它们，未验证“旧部署原地切 compose”。同一默认项目名/卷名/秘密目录意味着两套入口**不能同时运行**。
9. 其他：没有完整的 OTel/Loki/Tempo 观测栈、没有 WeKnora、没有 Loki 租户代理等；业务权限默认空，仅管理员+平台运维组；`platform` 仍强制内部 mTLS（V1.1 的可选内部 TLS 开关未实现，也没有改写身份协议）。T05↔受管 Alertmanager 的内部 API 为 HTTP（仅 `alertmanager` internal 网络）；Alertmanager 宿主端口默认只绑 loopback 且无认证，远程 Prometheus 接入必须由受控网络/防火墙约束。

## 10. 与旧验收工具的关系（不破坏）

- 未修改 [scripts/d0.py](../../scripts/d0.py)、[scripts/deploy.py](../../scripts/deploy.py)、[scripts/upgrade.py](../../scripts/upgrade.py)、[scripts/bootstrap.py](../../scripts/bootstrap.py)、[scripts/shared.py](../../scripts/shared.py)、[scripts/runners.py](../../scripts/runners.py)、[scripts/catalog.py](../../scripts/catalog.py)、[scripts/business_backup.py](../../scripts/business_backup.py)、`deploy/{Service,Build,Ops,MinIO}.Dockerfile`、根 `.dockerignore`。`tests/`、旧 `.local` 布局未动。
- 本工作新增的 Python 脚本只有 `scripts/bom.py`；`scripts/platform_backup.py` 与 `docs/deploy/BACKUP-RESTORE.md` 由备份线路并行新增，本工作未修改。`backend/cmd/deploy-init`、`compose_assets.go`、`deploy/compose/*`、`compose.yaml`、`deploy/bom.lock.json`、`.env.example`、`.gitignore`（仅加 `!.env.example` 一行）、本说明为新增/改动。
- 旧 d0 验收仍按文档用一次性项目 `aiops-check` / HTTPS 14443 / `127.0.0.1` 运行，不能指向 compose 生产项目。
