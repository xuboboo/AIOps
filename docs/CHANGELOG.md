# 更新日志

以下条目按仓库工作树与提交记录整理。

## 2026-12-28：README / 部署口径更新

- **生产部署只有一个入口**：根 `compose.yaml` + `deploy/bom.lock.json` 的单机 Docker Compose 全栈（默认 HTTP `10000`，22 个服务：19 个长期服务 + 3 个一次性引导）。`scripts/deploy.py` / `scripts/d0.py` / `scripts/upgrade.py` 只服务旧 `.local/<project>/compose.json` 验收/开发布局，不是生产入口，不得与 compose 项目同项目名/秘密目录混用。
- 同步更新 [项目 README](../README.md)、[部署文档索引](README.md)、[部署指南](deploy/README.md)、[快速上手](deploy/quickstart.md) 与 [日常运维](deploy/operations.md)：移除旧 `scripts/deploy.py`/`--scheme https` 作为生产操作指引的描述，改为 `docker compose` 启停、检查与升级；补充持续集成/OTA、自主处置、内置 Alertmanager 的现状和验证边界。

## 2026-12-27：持续集成与交付 / OTA 两步走

- **真实 Git 接入**：内置只读 Git 客户端支持公开/Token/Basic/SSH 私钥和私有 HTTP 仓库；凭据经平台凭据引用（不写库记录/日志），SSH 需 SHA256 主机指纹，HTTPS 支持自定义 CA；源码按提交打包为受限归档。
- **参数化构建**：Jenkins 风格 String / Text / Boolean / Choice 参数，默认值/必填/选项校验，入队保存 `inputs` 快照，构建包生成 `AIOpsBuildParams`。
- **多文件 Go 构建**：build-runner 在独立临时目录编译指定主包，Linux/amd64 Go 1.26.12，仅标准库或仓库 vendor；不保存编译日志。隔离镜像内 `TestNativeTree` 实测通过。
- **部署与外部制品库**：部署环境可选服务器、`delivery` 用途账号和绝对目录（不再固定测试资产/publisher/`/artifacts/`）；项目内可配置 Nexus raw / Harbor OCI，制品页手动推送（Nexus 带 SHA-256 校验头；Harbor Blob/OCI manifest 上传并回读）。
- **OTA 项目接口**：`ota_project_tokens` + 项目级自动化令牌、`GET/POST /hooks/delivery/ota-project/packages`、`POST .../transition`、`GET .../reports`；可在项目绑定代码项目限制制品来源；原生流水线开放 Webhook（push/tag）自动触发，兼容 HTTPS 与 SSH 地址比对。
- **验证**：隔离项目 `aiops-ci-verify`（`10086`）用最终镜像 18 个全部构建，19 服务 healthy/3 one-shot Exited(0)，登录首登改密、9 模块就绪、迁移生效、OTA 令牌 API/401 边界/浏览器页面通过；记录见 [本地隔离验证](deploy/evidence/ci-ota-local-verification-2026-12-27.md)。真实外部 Git/SSH 目标机/Nexus/Harbor 仍未联网实测，不是 T09 验收。

## 2026-12-27：堡垒机 SSH 交互与审计

- T10 新增 `ssh` 交互模式：PTY Shell、策略命令黑名单、独立命令记录、完整终端 asciicast 录像/回放、SFTP 列表/上传/下载（策略根目录、逐操作审计）。
- 堡垒机 SSH 可访问已登记主机证明的活动服务器（不再限 `test=true` 的隔离测试主机），新增 OpenSSH `permit-pty` 证书扩展；自动化/交付仍限隔离测试主机。
- 前端合并为「资产与配置 → 运维访问」单页（页内标签包含访问、申请、会话、审计、命令、策略），资产台账和服务器详情提供“运维访问”入口；原 6 个独立菜单删除。
- 验证见 [堡垒机 SSH 交互验证记录](deploy/evidence/bastion-ssh-2026-12-27.md)。

## 2026-12-27：生产化清理

- **移除本地演示部署**：删除 `scripts/demo.py`（本地演示启动/停止/验证/轮换入口）、演示种子脚本、演示浏览器验证、演示凭据轮换脚本、演示截图及 README/部署指南/模型文档中的演示章节。仓库不再提供演示环境、演示数据或演示凭据。
- **过渡部署工具（已被 compose 取代）**：`scripts/deploy.py` 提供 `preflight / up / status / down / logs`，是当时过渡的 `.local/<project>/compose.json` 安装器；随后由根 `compose.yaml` + BOM + 一次性引导取代为唯一生产入口，现仅保留作旧验收/L0 工具。初始管理员密码由部署人提供或随机生成并写入受保护文件；首次部署即可用、不依赖演示脚本完成初始化。
- **README/部署文档改为生产优先**：重写项目首页、部署指南、首次使用、Agent 安装说明、模型接入与专业集成文档；验收测试只面向一次性项目 `aiops-check`，与生产部署隔离。
- 移除测试夹具和前端 OTA 示例中的演示分支/演示占位值；模型验收夹具所需权重改为测试自行按摘要下载。
- **Compose 生产入口 + BOM**：新增根 `compose.yaml`（21 服务，后加内置 Alertmanager 为 22 服务，默认 HTTP 10000）、`deploy/bom.lock.json`、`scripts/bom.py`、compose 内一次性引导 `deploy-init`（secrets/数据库迁移/空库 seed/MinIO 初始化）。`docker compose up -d --build` 可启动全栈；BOM 校验、隔离项目全栈实测通过。
- **平台备份/恢复**：新增 `scripts/platform_backup.py`（backup/verify/restore）与 `docs/deploy/BACKUP-RESTORE.md`；备份 PostgreSQL 集群、secrets（含 `vault_key`）、MinIO 对象卷、BOM/元数据；恢复到全新项目/独立 secrets，并撤销会话/令牌/租约/委托、将 active 占用转 unknown。L0 与全栈带对象恢复演练通过。
- **写占用/unknown 收口**：新增平台 `occupancies`/`occupancy_scope`/`unknown_reviews`（迁移 013/014）、内部 mTLS `occupancies/acquire|renew|release`、管理 `unknown/*` API 与前端「系统管理 → 待核验」；T04 发布写占用、T03 作业读占用、T10 会话占用接入；租约过期保持 unknown，双人复核后释放。平台 mTLS/双人复核 L0 实测通过。
- **R18 告警复发窗口 W**：规则固定 W（默认 24h，可配 0），语义版本固定，窗口内复用 incident/窗口外与语义变更新建，迟到/旧恢复不关新轮；单测通过。
- **R21 工单提醒/兜底**：四类按组阈值提醒、升级、兜底转组、责任回收、分派异常、申请人/核验人失效与交接；不自动关单/审批/执行；纯函数单测通过，新增 e2e 未跑。
- **内置 Alertmanager 与 T05 策略页（2026-12-27）**：compose 新增受管 `alertmanager` v0.28.1（BOM 外部 pin 第 7 个；22 服务），`alertmanager` internal 网络 + loopback `10404` Prometheus 写入端口；`init-secrets` 初始化令牌/安全空配置/存储目录且不覆盖 T05 已生成策略；新迁移 `alert/012_alertmanager.sql` 与 `alertmanager*.go` 生成路由/分组/抑制配置并 `POST /-/reload`；新「Alertmanager 策略」页管理分组/时间/抑制规则/静默；新增 `alertmanager` 来源类型与托管回调 `/hooks/alert/alertmanager`；真实 Alertmanager 告警→T05 事件、静默阻断/解除、配置热加载、浏览器 E2E 与从空 secrets 的全新安装均已实测。修复 rabbitmq 单文件 bind 在全新安装时被 Compose 建成目录的问题（改目录挂载）。详见 [Alertmanager 集成验证记录](deploy/evidence/alertmanager-integration-2026-12-27.md)。
- **自主处置 v1（参考 itops-agent-platform，2026-12-27）**：`controlledssh` 新增有限 `restart-service` 动作词表（无自由命令），`Program.Actions` 仅限 Go SSH+L2+后置标准检查；worker 先动作后检查；`tests/sshd/inspect` 白名单助手同步。新增 `automation/012_autonomy.sql` 与 `autonomy.go`：策略创建（`automation.group.remediate`）→ 第二人武装（`automation.group.arm`，creator≠armed_by，≤24h 的 `allows_triggers` 父委托）→ T05 `alert.remediation.opened/recovered` Rabbit 事件 → 派生一次性子委托/作业（`jobs.policy_id/remediation_run_id`）→ 后置验证结果收敛/通知；暂停撤销、到期失效、失败/unknown 不重试。新增 `GET /api/aiops/v1/remediation-advice` 只读诊断建议（不写分析域/不调用模型/不写 span）与 T03 `/autonomy/advice` 代理；新增「自动化运维→自主处置」页面、告警页「AI 自主处置」入口、模板编辑器动作字段。隔离全栈 `aiops-auto` 实测 `AUTO_E2E_OK`（策略武装/暂停/重武装、真实告警→事件→run/job、AI 建议 baseline、派发拒绝收敛 failed）与浏览器页面/运行详情 E2E；**真实 SSH 动作成功路径、`AI 全自主`、自动回滚、生产主机门禁未实现**。详见 [自主处置 v1 验证记录](deploy/evidence/autonomy-v1-2026-12-27.md)。

## 2026-12-26：V1.1 对齐

- 根目录 V1.1 设计文档全部同步到 `docs/`（43 份，新增 7 份）；更新文档索引，区分 V1.0 历史实测与 V1.1 目标。
- 实现 D-01 外部入口：默认 `http://localhost:10000/`（宿主 10000→容器 80），HTTPS 可选；网关、刷新 Cookie、Origin/CSP、WebSocket 与前端幂等键适配 HTTP 环境，升级/命令行工具兼容 HTTP 与 HTTPS。
- 实现 D-05 首登强制改密：默认管理员初始化、`ADMIN_INITIAL_PASSWORD`/`ADMIN_USERNAME` 引导覆盖、改密前 API/页面限制、改密页与旧会话撤销。
- 输出 [V1.1 融合与生产接入差距评估](V1.1-GAP-ANALYSIS.md) 与 [D-01/D-05 L0 验证记录](deploy/evidence/v1.1-d01-d05-2026-12-26.md)。

## 近期功能与修复

| 提交 | 变更 |
| --- | --- |
| [80e8eb4](https://github.com/xuboboo/AIOps/commit/80e8eb4) | 业务列表改为一次授权，避免按行请求平台导致耗时随数据量增长 |
| [5288666](https://github.com/xuboboo/AIOps/commit/5288666) | 连接目标、主机证明、审计变更计数与死信重投纳入产品接口 |
| [9043da4](https://github.com/xuboboo/AIOps/commit/9043da4) | 业务组可在 AI 设置选择本机模型并请求受限解读，带额度、计量与审计 |
| [2608429](https://github.com/xuboboo/AIOps/commit/2608429) | 限定业务推理使用本地模型，升级覆盖已安装模块，支持跨模块迁移事务回滚 |
| [4a81668](https://github.com/xuboboo/AIOps/commit/4a81668) | 增加巡检风险比较、配置发布复核和隔离数据库恢复验证 |
| [5666258](https://github.com/xuboboo/AIOps/commit/5666258) | 接入受限 SigNoz、Langfuse 查询、Ansible Runner 和本机推理 |

[查看完整提交历史](https://github.com/xuboboo/AIOps/commits/main/)
