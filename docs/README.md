# AIOps 文档

> **当前口径（2026-12-28）**：`docs/00-…` 至 `docs/11-…` 已同步根目录 V1.1 重设计全部 43 份文件；代码实现进度、已实现/未实现判断与生产接入路线见 **[V1.1 融合与生产接入差距评估](V1.1-GAP-ANALYSIS.md)**。**本地 demo 部署入口、演示种子/轮换脚本、演示截图与演示说明已删除；生产部署入口是根 [compose.yaml](../compose.yaml) + [deploy/bom.lock.json](../deploy/bom.lock.json) 的单机 Docker Compose 全栈（唯一生产入口），见 [部署指南](deploy/README.md) 与 [COMPOSE.md](deploy/COMPOSE.md)。旧 `scripts/deploy.py` / `scripts/d0.py` 只保留作旧布局验收工具，不再是生产部署入口。** V1.1 设计文档描述目标，不代表代码已通过 V1.1/T09 验收；旧 `first-runs.md` 是 V1.0 范围的实测历史记录，其中的演示章节随 demo 入口移除，不能再按原文复现。

## 代码交付与实测

| 阅读目标 | 文档 |
| --- | --- |
| 项目能力边界、生产安装与启动 | [项目首页](../README.md) · [部署文档](deploy/README.md) · [Compose 生产入口](deploy/COMPOSE.md) · [快速上手](deploy/quickstart.md) |
| V1.1 融合、已实现/缺口、生产接入 | [融合与生产接入差距评估](V1.1-GAP-ANALYSIS.md) |
| 平台备份、校验与隔离恢复 | [备份与恢复](deploy/BACKUP-RESTORE.md) |
| 巡检、备份与恢复 | [日常运维](deploy/operations.md) |
| 监控、自动化与推理配置 | [专业集成](deploy/professional.md) · [模型接入](models.md) |
| 2026-12-27 demo 移除与生产部署入口验证 | [生产化转换记录](deploy/evidence/production-transition-2026-12-27.md) |
| 2026-12-27 生产加固（备份恢复/占用收口/R18/R21） | [生产加固验证记录](deploy/evidence/production-hardening-2026-12-27.md) |
| 2026-12-27 内置 Alertmanager 集成（页面/静默/分组/抑制/真实告警） | [Alertmanager 集成验证记录](deploy/evidence/alertmanager-integration-2026-12-27.md) |
| 2026-12-27 自主处置 v1（AI 建议/白名单动作/双人武装/告警事件闭环） | [自主处置 v1 验证记录](deploy/evidence/autonomy-v1-2026-12-27.md) |
| 持续集成两步走（Git/参数化构建/部署/外部制品/OTA 项目接口） | [持续集成两步走进度](deploy/ci-two-step-progress-2026-12-27.md) · [本地隔离全栈验证](deploy/evidence/ci-ota-local-verification-2026-12-27.md) |
| 核对旧版功能交付与测试覆盖 | [分模块实测](deploy/evidence/first-runs.md) · [代码审计与复验](deploy/evidence/audit-2111875.md) |
| 让 Agent 安装生产实例 | [Agent 安装说明](AGENT_INSTALL.md) |

## V1.1 设计文档（最高权威优先）

文档权威顺序：① [用户决策覆盖记录 V1.1](00-总体架构与公共契约/user-decisions-v1.1.md)；② [跨模块规则](00-总体架构与公共契约/module-boundaries-v1.md) 与 [设计修订 R01～R26](00-总体架构与公共契约/design-review-v1.1.md)；③ 各模块任务书的 V1.1 当前约束；④ 任务书其余正文。设计修订与验收条件仍需实测，模拟不计通过。

### 00-总体架构与公共契约

- [用户决策覆盖记录 V1.1（最高优先级）](00-总体架构与公共契约/user-decisions-v1.1.md)
- [团队按模块开发开工指南 V1.1](00-总体架构与公共契约/team-development-guide-v1.md)
- [D1 最小启动落地面清单 V1.1](00-总体架构与公共契约/d1-minimal-boot-checklist-v1.md)
- [全平台部署架构规划 V1](00-总体架构与公共契约/deployment-architecture-v1.md)
- [全平台部署明细与验收清单 V1](00-总体架构与公共契约/deployment-details-v1.md)
- [全平台模块设计修订与验收索引 V1.1](00-总体架构与公共契约/design-review-v1.1.md)
- [全平台功能去重、模块职责与数据关联检查表](00-总体架构与公共契约/module-boundaries-v1.md)
- [平台模块接入规范 v1](00-总体架构与公共契约/module-contract-v1.md)
- [并行开发规则](00-总体架构与公共契约/parallel-development.md)
- [全平台总体架构规划 V1](00-总体架构与公共契约/platform-architecture-v1.md)
- [AIOps 平台规划与任务书文档包说明](00-总体架构与公共契约/README-文档包说明.md)
- [并行任务总表](00-总体架构与公共契约/README.md)
- [全平台技术栈与开源项目选型复审](00-总体架构与公共契约/stack-review-v1.md)
- [versions.json（历史来源快照，非当前状态）](00-总体架构与公共契约/versions.json)

### 01-T00-基础平台

- [基础底座实现计划 V1.1](01-T00-基础平台/basic-foundation-impl-plan-v1.1.md)
- [Go 基础底座 PostgreSQL 迁移方案 V1.1（方案，未实施）](01-T00-基础平台/foundation-postgres-migration-v1.1.md)
- [统一业务审计接收契约 v1](01-T00-基础平台/basic-business-audit-v1.md)
- [T00 模块目录与正式授权契约 v1](01-T00-基础平台/basic-catalog-v1.md)
- [B08 连接管理：接入与验收](01-T00-基础平台/basic-connections-v1.md)
- [后台委托授权与动态资源授权契约 v1](01-T00-基础平台/basic-delegation-v1.md)
- [Platform 服务身份与凭据引用 v1](01-T00-基础平台/basic-identity-v1.md)
- [服务身份与 mTLS 契约 v1](01-T00-基础平台/basic-service-identity-v1.md)
- [Platform · Basic V1.0 实施计划](01-T00-基础平台/basic-v1-plan.md)
- [AIOps 平台基础能力建设 · Basic V1.0](01-T00-基础平台/basic-v1.md)
- [T00 基础平台交接（原任务）](01-T00-基础平台/T00-platform.md)
- [T00 Platform V1.0 收敛评审与交付台账（历史记录）](01-T00-基础平台/T00-v1-review.md)

### 02-T01-资产与配置管理

- [T01 资产与配置管理](02-T01-资产与配置管理/T01-asset.md)

### 03-T02-可观测性与监控

- [Observability 公共接入契约 v1](03-T02-可观测性与监控/basic-observability-contract-v1.md)
- [T02 可观测性与监控](03-T02-可观测性与监控/T02-observability.md)

### 04-T03-自动化运维

- [T03 自动化运维](04-T03-自动化运维/T03-automation.md)
- [T03 受控快通道方案 V1（设计已签收，代码未实现）](04-T03-自动化运维/T03-fastlane-v1.md)

### 05-T04-持续集成与交付

- [交付中心设计记录：项目、构建与触发](05-T04-持续集成与交付/delivery-design-v1.md)
- [T04 持续集成与交付](05-T04-持续集成与交付/T04-delivery.md)

### 06-T05-告警与事件管理

- [T05 告警与事件管理](06-T05-告警与事件管理/T05-alert.md)

### 07-T06-智能运维

- [智能运维 V1 · 证据与故障轮次契约（设计已签收）](07-T06-智能运维/aiops-data-contract-v1.md)
- [智能运维 V1 · AI 效果评估与工具验证](07-T06-智能运维/aiops-evaluation-v1.md)
- [智能运维 V1 · 从告警到可核验的分析](07-T06-智能运维/aiops-intelligent-analysis-v1.md)
- [T06 智能运维](07-T06-智能运维/T06-aiops.md)
- [T06-D · AI 数据脱敏与模型外发控制任务书](07-T06-智能运维/T06-D-data-security.md)

### 08-T07-知识库管理

- [T07 知识库管理（V1.1 改用 WeKnora）](08-T07-知识库管理/T07-knowledge.md)

### 09-T08-运维工单中心

- [T08 运维工单中心](09-T08-运维工单中心/T08-itsm.md)

### 10-T09-全平台集成与验收

- [T09 全平台集成与验收](10-T09-全平台集成与验收/T09-integration.md)

### 11-T10-运维访问与堡垒机

- [T10 运维访问与堡垒机](11-T10-运维访问与堡垒机/T10-bastion.md)

## 使用说明

- **先读结论**：先看 [V1.1 融合与生产接入差距评估](V1.1-GAP-ANALYSIS.md)，确认哪些是已实现的代码能力、哪些是目标设计。
- **生产接入**：当前 D0 安装器只用于隔离/验收；不要凭旧 D0 实测或文档校对宣称 V1.1/T09 通过。先完成差距评估中的生产硬门禁。
- **接口与契约边界**：当前仓库已实现的模块由 `backend/internal/*/module.json` 与 `scripts/catalog.py` 定义；V1.1 文档中的 `menu/dependencies` 字段、独立 Compose 片段与回滚包仍未对齐，见差距评估。
- **状态口径**：架构基线已确认，部署验收清单仍待实测；T01～T10 的 V1.1 任务状态以实际代码和 T09 证据为准，不以本目录存在文档判定完成。
- **历史材料**：`deploy/evidence/`、T00 V1.0 收敛评审和 `versions.json` 保留历史快照口径，不是 V1.1 的运行验收报告。
