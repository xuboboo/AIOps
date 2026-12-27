# AIOps 平台规划与任务书文档包

> **历史快照说明（2026-12-23）**：本文记录原始 V1 压缩包来源与打包状态（35 份 Markdown），不代表当前文档数量与状态。当前入口见根 [README](../README.md)、[团队开发开工指南](team-development-guide-v1.md)与[用户决策覆盖记录 V1.1](user-decisions-v1.1.md)。

本压缩包仅包含 AIOps 平台重构相关的规划、公共契约与任务书，不含任何代码、数据库迁移、接口定义、前端文件、部署脚本或历史实现文档。

- 文档来源：`basic` 工作树当前内容（分支 `basic`，提交 `35bd7ff0e95db32528b019780e63b7383e026e57`，包含该工作树内尚未提交的规划与任务书修改）
- 当前工作区：`docs/` 下 35 份 Markdown 文档（20 份规划/契约、15 份任务书，另有本说明）；新增[技术栈复审](stack-review-v1.md)、[职责与数据关联检查表](module-boundaries-v1.md)、[全平台总体架构规划](platform-architecture-v1.md)、[部署架构规划](deployment-architecture-v1.md)及[部署明细与验收清单](deployment-details-v1.md)。下列压缩包信息、来源状态和 `versions.json` 为原始快照，非当前发布清单。
- 原压缩包文件条目：31 个（另含本说明和 `versions.json`）
- 原始文档大小：126.17 KiB
- 目录结构：保留 `docs/` 与 `docs/tasks/` 的原始相对位置，文档间链接可直接使用

## 平台规划与公共契约

| 文档 | 内容 | 来源状态 |
|---|---|---|
| [design-review-v1.1.md](design-review-v1.1.md) | 全平台模块设计修订与验收索引（R01～R26） | 设计已修订，待实测 |
| [basic-v1-plan.md](../01-T00-基础平台/basic-v1-plan.md) | Platform · Basic V1.0 实施计划 | 含未提交修改 |
| [basic-v1.md](../01-T00-基础平台/basic-v1.md) | AIOps 平台基础能力建设 · Basic V1.0 | 已提交且无改动 |
| [module-contract-v1.md](module-contract-v1.md) | 平台模块接入规范 v1 | 已提交且无改动 |
| [basic-business-audit-v1.md](../01-T00-基础平台/basic-business-audit-v1.md) | 统一业务审计接收契约 v1 | 已提交且无改动 |
| [basic-catalog-v1.md](../01-T00-基础平台/basic-catalog-v1.md) | T00 模块目录与正式授权契约 v1 | 已提交且无改动 |
| [basic-connections-v1.md](../01-T00-基础平台/basic-connections-v1.md) | B08 连接管理：接入与验收 | 已提交且无改动 |
| [basic-delegation-v1.md](../01-T00-基础平台/basic-delegation-v1.md) | 后台委托授权与动态资源授权契约 v1 | 已提交且无改动 |
| [basic-identity-v1.md](../01-T00-基础平台/basic-identity-v1.md) | Platform 服务身份与凭据引用 v1 | 已提交且无改动 |
| [basic-observability-contract-v1.md](../03-T02-可观测性与监控/basic-observability-contract-v1.md) | Observability 公共接入契约 v1 | 已提交且无改动 |
| [basic-service-identity-v1.md](../01-T00-基础平台/basic-service-identity-v1.md) | 服务身份与 mTLS 契约 v1 | 已提交且无改动 |
| [aiops-data-contract-v1.md](../07-T06-智能运维/aiops-data-contract-v1.md) | 智能运维 V1 · 证据与故障轮次契约（设计已签收） | 未提交新文档 |
| [aiops-intelligent-analysis-v1.md](../07-T06-智能运维/aiops-intelligent-analysis-v1.md) | 智能运维 V1 · 从告警到可核验的分析 | 未提交新文档 |
| [aiops-evaluation-v1.md](../07-T06-智能运维/aiops-evaluation-v1.md) | 智能运维 V1 · AI 效果评估与工具验证 | 未提交新文档 |
| [delivery-design-v1.md](../05-T04-持续集成与交付/delivery-design-v1.md) | 交付中心设计记录：项目、构建与触发 | 未提交新文档 |
| [stack-review-v1.md](stack-review-v1.md) | 全平台技术栈与开源项目选型复审（第一轮） | 本轮新增 |
| [module-boundaries-v1.md](module-boundaries-v1.md) | 全平台功能去重、模块职责与数据关联检查表 | 本轮新增 |
| [platform-architecture-v1.md](platform-architecture-v1.md) | 全平台总体架构规划 V1 | 基线已确认 |
| [deployment-architecture-v1.md](deployment-architecture-v1.md) | 全平台部署架构规划 V1 | 基线已确认 |
| [deployment-details-v1.md](deployment-details-v1.md) | 全平台部署明细与验收清单 V1（组件、端口、顺序、验收） | 细化基线，待实测 |

## 任务书

| 文档 | 内容 | 来源状态 |
|---|---|---|
| [README.md](README.md) | 并行任务总表 | 未提交新文档 |
| [T00-platform.md](../01-T00-基础平台/T00-platform.md) | T00 基础平台交接（原任务） | 已提交且无改动 |
| [T00-v1-review.md](../01-T00-基础平台/T00-v1-review.md) | T00 Platform V1.0 收敛评审与交付台账（待决策，不是发布公告） | 已提交且无改动 |
| [T01-asset.md](../02-T01-资产与配置管理/T01-asset.md) | T01 资产与配置管理 | 含未提交修改 |
| [T02-observability.md](../03-T02-可观测性与监控/T02-observability.md) | T02 可观测性与监控 | 未提交新文档 |
| [T03-automation.md](../04-T03-自动化运维/T03-automation.md) | T03 自动化运维 | 未提交新文档 |
| [T04-delivery.md](../05-T04-持续集成与交付/T04-delivery.md) | T04 持续集成与交付 | 未提交新文档 |
| [T05-alert.md](../06-T05-告警与事件管理/T05-alert.md) | T05 告警与事件管理 | 未提交新文档 |
| [T06-D-data-security.md](../07-T06-智能运维/T06-D-data-security.md) | T06-D · AI 数据脱敏与模型外发控制任务书 | 未提交新文档 |
| [T06-aiops.md](../07-T06-智能运维/T06-aiops.md) | T06 智能运维 | 未提交新文档 |
| [T07-knowledge.md](../08-T07-知识库管理/T07-knowledge.md) | T07 知识库管理 | 未提交新文档 |
| [T08-itsm.md](../09-T08-运维工单中心/T08-itsm.md) | T08 运维工单中心 | 未提交新文档 |
| [T09-integration.md](../10-T09-全平台集成与验收/T09-integration.md) | T09 全平台集成与验收 | 未提交新文档 |
| [T10-bastion.md](../11-T10-运维访问与堡垒机/T10-bastion.md) | T10 运维访问与堡垒机 | 未提交新文档 |
| [parallel-development.md](parallel-development.md) | 并行开发规则 | 未提交新文档 |

## 单组织口径检查

本包已执行内容门禁：

- 未出现 `tenant_id`、`tenantctx`、`TenantID`、`X-Tenant-ID`、`multi-tenant` 等旧多租户实现标识。
- 中文“租户”仅出现在明确否定或清理旧依赖的语句中，共 5 处，全部列在 `versions.json` 的 `tenant_term_review` 中。
- 不包含旧 `docs/multi-tenant-isolation.md`、旧架构设计、历史变更记录、历史验收记录，也不包含仍引用旧租户假设的 T06 评审草稿。

## 当前状态说明

- `basic-v1-plan.md` 已确定单实例、单组织、多用户组方向，并列出 B01“新建基线：清理旧租户代码、文件及旧迁移依赖”。
- `T00-platform.md` 中 B01 仍未勾选完成；本包是规划与任务依据，不代表单组织新基线已经实现或代码已经清理完成。
- 后续代码交付必须先完成 B01 与模块基线重建，再重新执行单组织内容门禁后打包。

## 校验信息

- 完整文件清单、SHA-256、来源状态与门禁结果见 `versions.json`。
- 本包不含 Git 历史；如需追溯修改，请结合原仓库对应分支和提交。

