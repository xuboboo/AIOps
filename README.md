# AIOps

<p align="center">
  <strong>AIOps 智能运维平台</strong><br />
  在同一个工作台管理资产、查看告警、执行巡检和处理工单。
</p>

<p align="center">
  <a href="#生产部署">生产部署</a> ·
  <a href="#能做什么">功能一览</a> ·
  <a href="#运维与升级">运维与升级</a> ·
  <a href="#文档导航">文档导航</a> ·
  <a href="docs/CHANGELOG.md">更新日志</a>
</p>

**AIOps 把日常运维操作放进一个工作台。** 可以从一条告警查看资产和指标，生成分析报告，再转工单跟踪处置结果。

> **当前状态（2026-12-28）**：根目录 V1.1 重设计文档已同步到 [`docs/`](docs/README.md)；**本地 demo 部署及演示素材已移除**。生产部署入口为根 [compose.yaml](compose.yaml)：22 个服务的全栈已在隔离项目实测启动，附 BOM 校验、**内置受管 Alertmanager**（页面配置分组/抑制降噪/静默并热加载，真实告警→事件端到端）、平台备份/隔离恢复、写占用/unknown 双人收口、D-01 默认 HTTP 10000、D-05 首登强制改密、R18 告警复发窗口与 R21 工单提醒/兜底。参考 itops-agent-platform 的闭环思路，新增**自主处置 v1**：AI 只读诊断建议、经独立审核的白名单动作模板、创建人≠武装人的短期机器授权、告警事件自动派生一次性“动作+后置验证”作业、失败/未知不自动重试；见[自主处置 v1 验证记录](docs/deploy/evidence/autonomy-v1-2026-12-27.md)。持续集成开始按两步扩展：已补内置 Git（HTTP(S)/Token/SSH）、选项参数化、多文件 Go 构建、可配置生产部署目录及 Nexus raw / Harbor OCI 外部制品推送的代码与单测，第二步 OTA 项目级令牌接口与原生 Webhook 自动构建的代码/单测也已补上，并用隔离项目完成本地全栈基础验证（真实外部 Git/目标机/Nexus/Harbor 尚未联验）；见[持续集成两步走进度](docs/deploy/ci-two-step-progress-2026-12-27.md)。**仍有未关闭的 V1.1 P0 门禁（完整 OTel/Loki/Tempo 可观测链、WeKnora、完整真实执行/生产访问验收、AI 外发/评测等），不能把“能起栈/无 demo”理解为“已全面生产就绪”；详见 [V1.1 差距评估](docs/V1.1-GAP-ANALYSIS.md)。**

## 生产部署

生产部署面向一台受控的 Docker 主机，直接使用根目录 [compose.yaml](compose.yaml) 一次拉起全栈：gateway、platform、PostgreSQL、RabbitMQ、MinIO、**内置 Alertmanager**、全部 9 个业务模块、4 个执行角色和 3 个一次性引导服务；**不写入示例资产、合成告警、示例仓库、测试 SSH 主机、演示模型或任何演示凭据**。默认监听宿主 `10000`（`HTTP`，`0.0.0.0`；按 V1.1 D-01），首次启动会生成/复用内部 CA、服务证书、数据库/AMQP/S3 凭据、`vault_key` 与 Alertmanager 内部令牌；业务数据写入 PostgreSQL 命名卷。

**部署模式已统一为单台 Docker 主机的 Compose 生产栈**：根 `compose.yaml` 是唯一生产部署入口；`scripts/deploy.py`、`scripts/d0.py`、`scripts/upgrade.py` 只保留为旧 `.local/<project>/compose.json` 验收/开发工具，不再是生产入口，也不能与 `compose.yaml` 以同一项目名/秘密目录并行运行。详细拓扑、环境变量、BOM 锁定、升级和验证边界见 [COMPOSE.md](docs/deploy/COMPOSE.md)。

准备：Docker Engine + Compose v2（构建镜像所需 Go/Node/Python 都在锁定容器内，无需宿主安装）；端口 `10000` 空闲；首次构建可访问镜像源（默认 `docker.m.daocloud.io`）与 Go/npm/PyPI 源，可用 `.env` 覆盖；可选 Python 3.12 + `scripts/requirements.txt` 用于 BOM 校验与备份脚本。

```powershell
git clone https://github.com/xuboboo/AIOps.git
Set-Location AIOps

python -m venv .venv
.\.venv\Scripts\python.exe -m pip install --only-binary=:all: -r scripts/requirements.txt
.\.venv\Scripts\python.exe scripts/check-modules.py
.\.venv\Scripts\python.exe scripts/bom.py verify

# 推荐：由部署人提供初始管理员密码；不设置时 init 会生成高熵随机密码并只写入受保护文件
$env:ADMIN_INITIAL_PASSWORD = '<至少 12 位的强密码>'
# 可选：$env:ADMIN_USERNAME = 'admin'
# 可选：仅本机访问 $env:WEB_BIND = '127.0.0.1'；端口 $env:WEB_PORT = '10000'

docker compose config --quiet
docker compose up -d --build
docker compose ps
```

1. 打开 `http://<主机>:10000/`（仅本机试用先设置 `WEB_BIND=127.0.0.1` 并访问 `http://127.0.0.1:10000/`）。
2. 用 `admin` 和初始密码登录。初始密码位于 `.local/aiops/secrets/install/admin-password`，或使用你在首次部署前提供的 `ADMIN_INITIAL_PASSWORD`。**首次登录强制改密，改密前只开放改密页；初始密码改后立即失效。**
3. 在「系统管理 → 开通业务入口」为所在组授予模块权限。生产不预置业务用户、角色、资产或凭据，按组织实际需要配置。
4. 若需要 HTTPS：在受控 TLS 反向代理后发布 10000，或按 compose 说明设置 `AIOPS_GATEWAY_SCHEME=https` + `WEB_CONTAINER_PORT=443`（内部自签证书需自行信任）；不要把明文 HTTP 入口直接暴露在不可信网络。内部服务 mTLS 仍是当前默认。
5. **Alertmanager**：内置实例已随 compose 启动，无需编辑 `alertmanager.yml`。在「告警与事件 → 外部告警接入」新增 `Alertmanager（内置受管）` 来源并配置规则后，在「Alertmanager 策略」页维护分组标签/窗口、抑制降噪规则与静默；页面会显示 Prometheus 写入地址（默认 `127.0.0.1:10404`，可用 `ALERTMANAGER_BIND/PORT` 调整）。Prometheus 告警按规则契约带 `aiops_environment`/`aiops_target_id`/`aiops_rule_id` 等标签，详见 [COMPOSE.md §2.7](docs/deploy/COMPOSE.md)。

完整环境变量、镜像/BOM、升级/回滚、验证边界见 [COMPOSE.md](docs/deploy/COMPOSE.md)；备份/校验/隔离恢复见 [BACKUP-RESTORE.md](docs/deploy/BACKUP-RESTORE.md)；首次登录与业务开通见 [快速上手](docs/deploy/quickstart.md)；让 Agent 按步骤安装见 [Agent 安装说明](docs/AGENT_INSTALL.md)。

> **上线前仍需完成/验收**：平台备份与隔离恢复已有工具并完成本地演练，但真实生产数据/RPO/RTO、离线介质、根密钥独立保管与证书轮换仍需落实；默认可观测链（OTel→Prometheus/Loki/Tempo + 平台面板 + 强制标签代理）、WeKnora、独立应急通知 R19、持续集成的真实联网/T09 实测（真实 Git、多文件依赖、生产目录发布、Nexus/Harbor 写入）与生产访问门禁、AI 外发治理/T09-11/真实评测等仍未关闭，详见 [V1.1 融合与生产接入差距评估](docs/V1.1-GAP-ANALYSIS.md)。在此之前，不应把能部署到生产服务器理解为生产验收通过；Agent 不自动做这些动作。

## 能做什么

各模块的边界由代码约束，“当前范围”一列说明现在能走到哪一步。

| 模块 | 可以完成的操作 | 当前范围 |
| --- | --- | --- |
| 资产与配置 | 登记资产，按环境和业务系统组织资源，查看依赖关系，为账号登记 SSH 主机证明 | 手工登记或 CSV 导入；无自动发现/配置采集、无维护窗口 |
| 可观测性 | 绑定监控目标，查看指标趋势，登记 HTTPS 探测目标 | 适配 Prometheus/SigNoz/Langfuse；探测需手动触发；无默认 Loki/Tempo/OTel 栈 |
| 自动化运维 | 创建标准巡检模板、经审批执行；新增受审白名单动作模板（`restart-service`）、自主处置策略与运行记录 | 自主处置 v1：AI 只读诊断建议、创建人≠武装人（第二人 `arm`）签发最长 24h 短期机器授权、告警事件自动派生一次性作业、动作后必须执行标准检查验证；默认仅隔离测试主机+白名单助手，生产主机动作门禁未开放；支持暂停/过期/失败/unknown 不重试；无任意命令/Shell、无自动回滚 |
| 持续集成与交付 | 登记 HTTP(S)/SSH Git 仓库；定义 String/Text/Boolean/Choice 选项参数并构建真实多文件 Go 主包；按配置的服务器、账号、目录发布；把制品推送 Nexus raw 或 Harbor OCI；查看制品摘要与发布结果 | 内置 Git 支持公开、Token、Basic、SSH 私钥与私有 HTTP；多文件构建仅 native、离线（标准库或 vendor），不保存编译日志；发布前申请目标服务器写占用，冲突/未知不启动/需双人复核；外部制品推送为手动触发；OTA 项目有独立自动化令牌，可按绑定代码项目的制品创建/推进版本；原生流水线可用 Webhook/定时自动构建（需有效触发授权与项目令牌） |
| 告警与事件 | 接收 Webhook / Alertmanager 告警，确认、记录处置或转工单；页面管理 Alertmanager 分组/抑制/静默 | 内置受管 Alertmanager v0.28.1，页面配置路由分组/抑制降噪/静默并热加载；规则可按固定复发窗口 W（默认 24h、可配 0）关联/新建故障与轮次；迟到恢复不改新轮。Prometheus 仍需按契约带标签推送；完整默认 OTel/Loki/Tempo 观测栈与 R19 独立应急通知未实现 |
| 智能运维 | 按业务系统和环境生成规则分析报告，由组成员向本机模型请求固定格式解读；新增 `GET remediation-advice` 只读诊断建议 | 根因排序基于本地规则；`remediation-advice` 返回证据/候选原因/缺口供自主处置页面选择模板，不写分析记录/证据/不调用模型；本机模型只返回三种约定解读和证据引用；外部模型未放行；无真实留出集评测 |
| 知识库 | 检索、编辑和比较文档版本，依据授权检索结果向本地模型提问 | 仍是自建知识库，尚未按 V1.1 切换到 WeKnora；模型增强未开放 |
| 运维工单 | 领取、处理和提交解决结果，由申请人确认 | 支持按组配置未领取/无进展/超期/待确认提醒、升级、责任回收、兜底组、核验人交接；不自动关单/审批/执行；真实提醒投递待 T09 联验 |
| 运维访问与堡垒机 | 在「资产与配置 → 运维访问」申请/审批并建立 SSH 会话，执行命令、传输文件、查看命令记录与终端回放 | 已支持 SSH 交互（PTY）、命令黑名单、命令记录、完整终端 asciicast 录像与回放、SFTP 列表/上传/下载（策略根目录、逐操作审计）；保留隔离测试主机的只读检查和报告交换；RDP/VNC、数据库代理、多级审批和 MFA 未实现 |

## 运维与升级

```powershell
# 状态/日志/停止（down 保留数据卷、secrets 与 BOM 配置）
docker compose ps
docker compose logs --tail 200 init-secrets init-db platform gateway alert alertmanager
docker compose down

# 平台备份、校验、隔离恢复（恢复总是写入新项目/独立 secrets，不覆盖生产）
.\.venv\Scripts\python.exe scripts/platform_backup.py backup
.\.venv\Scripts\python.exe scripts/platform_backup.py verify --from .local/backups/aiops-<UTC>
.\.venv\Scripts\python.exe scripts/platform_backup.py restore --from .local/backups/aiops-<UTC> --project aiops-restore --port 10001 --bind 127.0.0.1

# 升级：先备份；按 COMPOSE.md §3 重建镜像并 up -d --wait（迁移不会自动回滚）
docker compose build && docker compose up -d --wait
```

- `.local/aiops/secrets/` 保存 CA、服务证书、数据库/AMQP/S3 凭据、`vault_key` 与初始管理员密码；命名卷 `aiops_database`、`aiops_objects`、`aiops_messages` 保存状态。`docker compose down` 不会删除它们；**不要提交 Git、复制到公开介质或执行 `down -v`**。
- 平台备份已覆盖 PostgreSQL 集群、secrets 与 MinIO 对象卷；恢复后撤销全部会话/令牌/租约/委托并把 active 占用转 unknown。**仍为手动脚本/单机备份**，没有 WAL 持续归档、定时异地复制或自动保留；上线前用真实数据做恢复演练。`scripts/business_backup.py` 仍是独立业务库工具，不是平台备份。
- Alertmanager 端口默认只发布 `127.0.0.1:10404`（供 Prometheus 写入），API 无认证、页面全部通过平台管理；不要把该端口直接暴露到不可信网络。Alertmanager 配置、令牌与静默存储都在 `.local/aiops/secrets/alertmanager/`，随平台备份一起保存。
- **不要混用旧部署工具**：旧 `scripts/deploy.py` / `scripts/d0.py` / `scripts/upgrade.py` 只服务旧 `.local/<project>/compose.json` 验收/开发布局，**不操作根 `compose.yaml` 生产项目**；`scripts/d0.py --project aiops-check` 仅用于一次性集成验收。升级/修改配置请走 `docker compose` 与 [COMPOSE.md](docs/deploy/COMPOSE.md)，不要按旧教程重新运行脚本初始化 `aiops`。

## 接入与扩展

- **连接管理** · 在「连接管理 → 登记目标」录入服务地址、CA 证书和托管凭据；平台按目标类型固定允许的请求，支持 Prometheus、SigNoz、Langfuse、PostgreSQL、Git 仓库、HTTPS 探测、消息中继和模型服务。
- **可观测性** · 现有适配已验证部分协议/权限场景；真实环境需登记目标与只读凭据。默认 OTel + Loki + Tempo 与平台面板尚未实现，见[专业集成](docs/deploy/professional.md)。
- **自动化** · 已用隔离 SSH/Ansible 目标验证固定只读巡检、模板审核、作业审批与结果回传；真实工程构建与生产主机执行尚未开放。
- **模型** · 支持配置 OpenAI 兼容接口和 DeepSeek，但业务调查仅允许受信本机推理地址；外部模型外发需先完成 T06-D/T09-11。见[模型接入](docs/models.md)。

## 当前范围与限制

以下是当前代码的真实边界；**不等于 V1.1 生产验收通过**。本轮已补生产 compose/BOM、内置 Alertmanager 与页面管控、备份/隔离恢复、写占用/unknown 双人收口、告警复发窗口 W 与工单提醒/兜底，以及堡垒机 SSH 交互、终端录像、命令审计和 SFTP 文件管理；持续集成按两步走已补真实 Git/参数化/多文件 Go/生产目录发布/外部制品仓库，并用隔离项目 `aiops-ci-verify` 的最终镜像完成全栈启动、登录、9 模块就绪、OTA 项目令牌 API 与页面验证（真实外部 Git/SSH 目标机/Nexus/Harbor 端点仍待联验）；自动化新增自主处置 v1（白名单动作+短期双人武装机器授权+告警事件驱动+后置验证）。完整 OTel/Loki/Tempo 默认可观测链、WeKnora、独立应急通知、真实 CI/CD T09 实测与生产访问门禁、AI 外发治理/评测仍未完成；自主处置目前只允许隔离测试主机上的白名单 `restart-service`，真实生产主机动作助手/回滚/全自主零人工阶段尚未开放，详见 [V1.1 融合与生产接入差距评估](docs/V1.1-GAP-ANALYSIS.md)、[持续集成两步走进度](docs/deploy/ci-two-step-progress-2026-12-27.md) 与[自主处置 v1 验证记录](docs/deploy/evidence/autonomy-v1-2026-12-27.md)。

- **执行对象**：自动化巡检仍只能作用于标记为“隔离测试”的服务器；堡垒机 `readonly`/`files` 模式也仍限隔离测试主机；交付发布按部署环境可配置生产服务器、账号与目录，但需要 `delivery` 用途账号、发布权限与审批，实际写权限由目标机账号决定。堡垒机 `ssh` 交互模式可访问已登记主机证明的活动服务器（含生产），但必须经过访问策略、申请审批、命令黑名单和审计。
- **远端命令**：自动化巡检仍只执行健康、运行时长、磁盘三项检查；堡垒机 `ssh` 交互模式支持任意 Shell 命令和受限 SFTP 文件传输，权限由访问策略、命令黑名单、SFTP 根目录和会话占用约束。该模式不是无限制生产高权限访问，生产准入的独立验收仍未闭合。
- **构建**：直接登记的 Git 仓库可构建多文件 Go 主包（选择主包路径，受限源码归档，离线标准库/vendor 依赖）；通过旧 `git-mirror` 适配器/连接接入的仓库仍只接受单个 `main.go` 示例。两种构建记录都不保存编译日志；容器构建仍需 `build-bridge`，默认 compose 不包含；构建产物当前通过制品页手动推送外部仓库。
- **模型**：业务调查只允许受信本机推理地址；根因排序使用本地规则；模型返回严格受限；知识库模型增强未开放。
- **告警**：规则阈值只用于展示，告警由来源端判定后推送。
- **登录与界面**：只有本地账号密码，没有 SSO、MFA 和 IP 白名单；界面语言仅简体中文。
- **部署形态**：单机 Docker Compose；高可用、多节点、异地容灾未验证。

## 文档导航

| 想了解 | 阅读 |
| --- | --- |
| 已实现/未实现对照与生产接入路线 | [V1.1 融合与生产接入差距评估](docs/V1.1-GAP-ANALYSIS.md) |
| Compose 生产部署、BOM、升级与验证边界 | [COMPOSE.md](docs/deploy/COMPOSE.md) |
| 持续集成两步走当前落地与剩余边界 | [持续集成两步走进度](docs/deploy/ci-two-step-progress-2026-12-27.md) |
| 本轮持续集成/OTA 隔离全栈验证 | [本地隔离部署验证记录](docs/deploy/evidence/ci-ota-local-verification-2026-12-27.md) |
| 平台备份、校验与隔离恢复 | [BACKUP-RESTORE.md](docs/deploy/BACKUP-RESTORE.md) |
| Alertmanager 集成验证（配置/静默/分组与真实告警） | [Alertmanager 集成验证记录](docs/deploy/evidence/alertmanager-integration-2026-12-27.md) |
| 自主处置 v1（AI 建议/白名单动作/双人武装/告警事件闭环） | [自主处置 v1 验证记录](docs/deploy/evidence/autonomy-v1-2026-12-27.md) |
| 2026-12-27 生产加固实测 | [生产加固验证记录](docs/deploy/evidence/production-hardening-2026-12-27.md) |
| 首次登录、开通权限与业务上手 | [快速上手](docs/deploy/quickstart.md) |
| 巡检、备份与恢复 | [日常运维](docs/deploy/operations.md) |
| 监控、自动化与模型配置 | [专业集成](docs/deploy/professional.md) · [模型接入](docs/models.md) |
| 历史验收记录与审计 | [分模块实测](docs/deploy/evidence/first-runs.md) · [代码审计](docs/deploy/evidence/audit-2111875.md) |
| V1.1 架构、契约与任务书 | [完整文档目录](docs/README.md) |

## 面向开发者与隔离验收

后端与模块服务在 [backend](backend/)，Vue 3 控制台在 [frontend](frontend/)，生产编排是根目录 [compose.yaml](compose.yaml)（镜像构建文件在 [deploy/compose](deploy/compose/)），部署辅助脚本与历史集成测试分别在 [scripts](scripts/) 和 [tests](tests/)。

```powershell
go test ./...
npm --prefix frontend ci
npm --prefix frontend test
npm --prefix frontend run build
```

历史集成/浏览器测试套件只作用于一次性验收实例 `aiops-check`（HTTPS/14443，旧 `scripts/d0.py` 布局），绝不能指向生产部署；它们会创建临时账号、合成数据和隔离测试容器。全栈部署/升级验证请按 [COMPOSE.md](docs/deploy/COMPOSE.md) 使用独立 Compose 项目名、独立 secrets 目录和端口（例如本轮 `aiops-ci-verify`），不要使用默认 `aiops`；验证记录见 [本地隔离部署验证记录](docs/deploy/evidence/ci-ota-local-verification-2026-12-27.md)。测试夹具不是生产发布组件；演示部署与 `demo.py` 已删除，仓库不再提供演示入口。

## 贡献者

提交作者和历史记录可在 GitHub 查看。[贡献者](https://github.com/xuboboo/AIOps/graphs/contributors)
