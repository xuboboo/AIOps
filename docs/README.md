# AIOps 智能运维平台

[代码审计与复验](deploy/evidence/audit-2111875.md) · [巡检、配置和备份](deploy/operations.md) · [专业监控、Ansible 和本地推理](deploy/professional.md) · [模型接入与回退](models.md) · [九个模块快速上手](deploy/quickstart.md) · [本地部署与授权](deploy/README.md) · [分模块实测](deploy/evidence/first-runs.md) · [开发任务与验收范围](00-总体架构与公共契约/README.md)

本仓库包含 Go 服务、Vue 3 控制台、PostgreSQL 迁移、D0 部署器和验收用例。各业务模块以 v1 契约接入 Platform，可按依赖独立组合。在本地启动后使用 [HTTPS 工作台](https://localhost)，账号为 `admin`，首次密码仅保存在本机 `.local/aiops/secrets/install/admin-password`。管理员首次登录就能看到所有已安装模块。点击“开通业务入口”给所在组开通入门操作。

要直接试用已有业务数据的九个模块，按[演示安装步骤](deploy/quickstart.md#无业务数据时直接试用)运行 `scripts/demo.py up`，打开[本机演示工作台](https://localhost:18443/)。旧版用户可按[原端口升级](deploy/quickstart.md#已经部署过旧版本)。

当前定位为 D0 开发和隔离验证。模型调用需要管理员配置和逐次确认。未验证的专业产品页面、通用脚本及不受控终端保持关闭。生产部署和功能开放以对应专项验收记录为准。

## 规划文档包 V1

本目录按公共规划与 T00～T10 模块重新组织现有规划、契约和任务书，供按模块查阅与分发。文档内容沿用当前工作区版本；本包是整理后的副本，不修改原始规划目录。复制时已把文档内的相对链接改写为本包目录结构，因此可直接在解压后的文件夹内跳转。

## 目录结构

| 目录 | 内容 | 文档数 |
|---|---|---:|
| [`00-总体架构与公共契约`](00-总体架构与公共契约/) | 跨模块架构、部署、接入契约、职责边界、任务总表与原快照说明 | 10 |
| [`01-T00-基础平台`](01-T00-基础平台/) | 统一身份、授权、凭据、连接、配置、模块目录、审计、节点与公共调度 | 10 |
| [`02-T01-资产与配置管理`](02-T01-资产与配置管理/) | 资源唯一主记录、集合、环境、业务系统、账号关联与业务关联 | 1 |
| [`03-T02-可观测性与监控`](03-T02-可观测性与监控/) | SigNoz、Langfuse、OpenTelemetry、ClickHouse 接入与统一监控管理 | 2 |
| [`04-T03-自动化运维`](04-T03-自动化运维/) | Go SSH、Ansible Runner、脚本、作业、巡检、备份与执行安全 | 1 |
| [`05-T04-持续集成与交付`](05-T04-持续集成与交付/) | 流水线、制品、发布、回滚、OTA 与构建/发布执行隔离 | 2 |
| [`06-T05-告警与事件管理`](06-T05-告警与事件管理/) | 故障事件、轮次、处置、值班、通知路由与恢复闭环 | 1 |
| [`07-T06-智能运维`](07-T06-智能运维/) | 只读调查、证据与故障轮次、模型外发安全、效果评估 | 5 |
| [`08-T07-知识库管理`](08-T07-知识库管理/) | 知识库、版本、检索、权限与 SAG-Wiki 验证边界 | 1 |
| [`09-T08-运维工单中心`](09-T08-运维工单中心/) | 日常申请、流转、通知、历史工单与故障关联 | 1 |
| [`10-T09-全平台集成与验收`](10-T09-全平台集成与验收/) | 组合部署、跨模块验收场景与证据要求 | 1 |
| [`11-T10-运维访问与堡垒机`](11-T10-运维访问与堡垒机/) | 人工访问控制、审批、会话、命令、文件、录像与审计 | 1 |

## 文档索引

### 00-总体架构与公共契约

跨模块架构、部署、接入契约、职责边界、任务总表与原快照说明

- [deployment-architecture-v1.md](00-总体架构与公共契约/deployment-architecture-v1.md) — 全平台部署架构规划 V1（已确认基线）
- [deployment-details-v1.md](00-总体架构与公共契约/deployment-details-v1.md) — 部署明细与验收清单 V1：组件、端口、顺序、验收
- [module-boundaries-v1.md](00-总体架构与公共契约/module-boundaries-v1.md) — 功能去重、模块职责边界与数据关联检查表
- [module-contract-v1.md](00-总体架构与公共契约/module-contract-v1.md) — 平台模块接入规范 v1
- [parallel-development.md](00-总体架构与公共契约/parallel-development.md) — 并行开发规则与配置集中管理
- [platform-architecture-v1.md](00-总体架构与公共契约/platform-architecture-v1.md) — 全平台总体架构规划 V1（已确认基线）
- [stack-review-v1.md](00-总体架构与公共契约/stack-review-v1.md) — 全平台技术栈与开源项目选型复审
- [README-文档包说明.md（来源说明）](00-总体架构与公共契约/README-文档包说明.md) — 文档包来源说明（原始快照口径）
- [README.md（任务总表）](00-总体架构与公共契约/README.md) — 并行任务总表
- [versions.json（原始快照）](00-总体架构与公共契约/versions.json) — 原始文档快照校验信息（非当前发布清单）

### 01-T00-基础平台

统一身份、授权、凭据、连接、配置、模块目录、审计、节点与公共调度

- [T00-platform.md](01-T00-基础平台/T00-platform.md) — T00 基础平台交接与公共调度任务
- [T00-v1-review.md](01-T00-基础平台/T00-v1-review.md) — T00 Platform V1.0 收敛评审与交付台账
- [basic-business-audit-v1.md](01-T00-基础平台/basic-business-audit-v1.md) — 统一业务审计接收契约 v1
- [basic-catalog-v1.md](01-T00-基础平台/basic-catalog-v1.md) — 模块目录与正式授权契约 v1
- [basic-connections-v1.md](01-T00-基础平台/basic-connections-v1.md) — B08 连接管理：接入与验收
- [basic-delegation-v1.md](01-T00-基础平台/basic-delegation-v1.md) — 后台委托授权与动态资源授权契约 v1
- [basic-identity-v1.md](01-T00-基础平台/basic-identity-v1.md) — Platform 服务身份与凭据引用 v1
- [basic-service-identity-v1.md](01-T00-基础平台/basic-service-identity-v1.md) — 服务身份与 mTLS 契约 v1
- [basic-v1-plan.md](01-T00-基础平台/basic-v1-plan.md) — Basic V1.0 实施计划
- [basic-v1.md](01-T00-基础平台/basic-v1.md) — Basic V1.0 基础平台功能范围

### 02-T01-资产与配置管理

资源唯一主记录、集合、环境、业务系统、账号关联与业务关联

- [T01-asset.md](02-T01-资产与配置管理/T01-asset.md) — T01 资产与配置管理

### 03-T02-可观测性与监控

SigNoz、Langfuse、OpenTelemetry、ClickHouse 接入与统一监控管理

- [T02-observability.md](03-T02-可观测性与监控/T02-observability.md) — T02 可观测性与监控
- [basic-observability-contract-v1.md](03-T02-可观测性与监控/basic-observability-contract-v1.md) — Observability 公共接入契约 v1（T00/T02 联调）

### 04-T03-自动化运维

Go SSH、Ansible Runner、脚本、作业、巡检、备份与执行安全

- [T03-automation.md](04-T03-自动化运维/T03-automation.md) — T03 自动化运维

### 05-T04-持续集成与交付

流水线、制品、发布、回滚、OTA 与构建/发布执行隔离

- [T04-delivery.md](05-T04-持续集成与交付/T04-delivery.md) — T04 持续集成与交付
- [delivery-design-v1.md](05-T04-持续集成与交付/delivery-design-v1.md) — 交付中心设计记录：项目、构建与触发

### 06-T05-告警与事件管理

故障事件、轮次、处置、值班、通知路由与恢复闭环

- [T05-alert.md](06-T05-告警与事件管理/T05-alert.md) — T05 告警与事件管理

### 07-T06-智能运维

只读调查、证据与故障轮次、模型外发安全、效果评估

- [T06-D-data-security.md](07-T06-智能运维/T06-D-data-security.md) — T06-D · AI 数据脱敏与模型外发控制
- [T06-aiops.md](07-T06-智能运维/T06-aiops.md) — T06 智能运维任务书
- [aiops-data-contract-v1.md](07-T06-智能运维/aiops-data-contract-v1.md) — AI 证据与故障轮次契约（提案）
- [aiops-evaluation-v1.md](07-T06-智能运维/aiops-evaluation-v1.md) — AI 效果评估与工具验证
- [aiops-intelligent-analysis-v1.md](07-T06-智能运维/aiops-intelligent-analysis-v1.md) — 从告警到可核验的智能分析

### 08-T07-知识库管理

知识库、版本、检索、权限与 SAG-Wiki 验证边界

- [T07-knowledge.md](08-T07-知识库管理/T07-knowledge.md) — T07 知识库管理

### 09-T08-运维工单中心

日常申请、流转、通知、历史工单与故障关联

- [T08-itsm.md](09-T08-运维工单中心/T08-itsm.md) — T08 运维工单中心

### 10-T09-全平台集成与验收

组合部署、跨模块验收场景与证据要求

- [T09-integration.md](10-T09-全平台集成与验收/T09-integration.md) — T09 全平台集成与验收

### 11-T10-运维访问与堡垒机

人工访问控制、审批、会话、命令、文件、录像与审计

- [T10-bastion.md](11-T10-运维访问与堡垒机/T10-bastion.md) — T10 运维访问与堡垒机

## 使用说明

- **先读总体：** 从 `00-总体架构与公共契约` 的总体架构、部署架构和部署明细开始，再进入具体模块。
- **任务与契约配套看：** 各模块目录同时放任务书及主要专属契约；`basic-observability-contract-v1.md` 放在 T02，T06 的专项设计与任务书放在 T06。
- **公共依赖入口：** 任务总表和并行开发规则放在 `00-总体架构与公共契约`；各任务书的相对链接已指向该目录。
- **状态口径：** 架构基线已确认，部署验收清单待实测；其余功能规划、提案、任务状态以文档自身说明为准。
- **原始快照：** `README-文档包说明.md` 与 `versions.json` 保留原始压缩包来源口径，并非本包自动生成的发布清单。
