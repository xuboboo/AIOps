# 团队按模块开发开工指南 V1（V1.1 口径，2026-12-23）

用途：团队按模块拆分开发时的**唯一入口**。回答四件事：读什么、谁做什么、先做什么、做到什么算完。

> **最先对齐的三条现状**
> 1. 本工作区是**规划文档包，不含产品代码**；各模块任务状态以任务书子任务表为准（T01～T10 目前均为「待分配」；T00 的 D1–D7 上次记录为「开发中/待验证」，以 T00 负责人当前代码与实测为准）。
> 2. **T00 是硬前置**：`D1–D7`、五个接口（`authorize`、`delegations`、`audit/events`、`service-identities`、`module-catalog`）及节点管理与公共调度签收前，其他模块只能**契约并行**（接口样例、本地模拟、单测、独立组件验证），不得开展真实联调、不得把模拟结果计入验收。
> 3. **当前有效口径优先级**：`user-decisions-v1.1.md`（用户决策覆盖记录）＞ `module-boundaries-v1.md` 与 `design-review-v1.1.md`（R01～R26）＞ 各任务书内「V1.1 接入约束」小节 ＞ 其余正文。各文档中与决策覆盖记录冲突的措辞，一律以决策覆盖记录 V1.1 为准。

## 1. 必读文档（按角色）

| 角色 | 必读（按顺序） | 按需查阅 |
|---|---|---|
| 全员 | [开工指南](team-development-guide-v1.md) → [用户决策覆盖 V1.1](user-decisions-v1.1.md) → [总体架构](platform-architecture-v1.md) → [模块边界](module-boundaries-v1.md) → [模块接入规范](module-contract-v1.md) → [并行开发规则](parallel-development.md) | [端口与最小启动](d1-minimal-boot-checklist-v1.md) |
| T00 平台组 | 以上 + [T00-platform](../01-T00-基础平台/T00-platform.md) + [basic-v1-plan](../01-T00-基础平台/basic-v1-plan.md) + 全部 `basic-*.md` 契约 | [T00-v1-review](../01-T00-基础平台/T00-v1-review.md)、[设计修订](design-review-v1.1.md) |
| 业务模块组 | 以上全员项 + 本模块任务书 + 本模块依赖的 `basic-*` 契约（见第 4 节开工卡） | [技术栈复审](stack-review-v1.md)、[部署明细](deployment-details-v1.md) |
| 测试 / 验收组 | [设计修订 R01～R26](design-review-v1.1.md) → [T09 验收](../10-T09-全平台集成与验收/T09-integration.md) → [部署明细 DEP-01～40](deployment-details-v1.md) | 各模块任务书的「首轮验收」节 |
| 部署 / 运维 | [部署架构](deployment-architecture-v1.md) → [部署明细](deployment-details-v1.md) → [D1 最小启动与端口](d1-minimal-boot-checklist-v1.md) → [V1.1 决策](user-decisions-v1.1.md) | [并行开发规则](parallel-development.md) 配置集中管理节 |

## 2. 模块分工总表

| 模块 | 建议负责组 | 主文档 | 任务范围 | 首轮目标（一句话） | 最早开工方式 | 真实联调前置 | 宿主端口 |
|---|---|---|---|---|---|---|---|
| **T00 基础平台** | 平台核心组 | [T00-platform](../01-T00-基础平台/T00-platform.md)、[basic-v1-plan](../01-T00-基础平台/basic-v1-plan.md) | B01–B13；D1–D7；五个接口；节点调度；写占用 | 登录、组/资源授权、凭据引用、模块目录、审计、调度基线可用 | **立即开工，最高优先级** | 无 | 10000 / 10010 / 10020 |
| **T01 资产与配置** | 资产组 | [T01-asset](../02-T01-资产与配置管理/T01-asset.md) | T01-01～14 | 统一资源 ID、唯一归属组、环境/业务系统与账号关联 | 先交资源模型、唯一键与 API 样例；T01-12/13/14 优先给 T06 | T00 D1/D2/D4/D5/D6/D7 | 10201 |
| **T02 可观测性与监控** | 观测组 | [T02-observability](../03-T02-可观测性与监控/T02-observability.md)、[接入契约](../03-T02-可观测性与监控/basic-observability-contract-v1.md) | T02-01～15 | Prometheus+Loki+Tempo+Alertmanager 接入、平台自建面板、代理强制标签注入 | 立即可搭 L3 隔离栈验证上游与代理原型 | T00 D3/D4/D5/D6/D7；T01 资源 ID | 10202（上游 104xx） |
| **T03 自动化运维** | 自动化组 | [T03-automation](../04-T03-自动化运维/T03-automation.md)、[快通道](../04-T03-自动化运维/T03-fastlane-v1.md) | T03-01～24 | Go Worker + SSH/Ansible 受控作业、审批、取消与危险命令隔离 | 控制面/Worker 骨架 + mock 调度 + 契约单测；T03-20～24 为快通道扩展 | T00 D1–D7 + 节点调度 + 写占用；T01 目标/账号 | 10203（Worker 无入站） |
| **T04 持续集成与交付** | 交付组 | [T04-delivery](../05-T04-持续集成与交付/T04-delivery.md)、[交付设计](../05-T04-持续集成与交付/delivery-design-v1.md) | T04-01～17 | 项目/流水线版本、构建 Runner(BuildKit)、发布/回滚、OTA 服务端 | Docker/BuildKit 本地试验 + Runner 协议样例 | T00 D1–D7 + 节点调度 + 写占用；T01 环境/目标 | 10204 |
| **T05 告警与事件管理** | 告警组 | [T05-alert](../06-T05-告警与事件管理/T05-alert.md) | T05-01～13 | Prometheus 规则 + Alertmanager 接入、事件/轮次、通知与转单 | 用合成 Webhook 先做事件状态机 | T00 渠道/凭据/审计；T02 规则与来源 | 10205 |
| **T06 智能运维** | AIOps 组（A 根因 / B 追踪 / C 评测 / D 脱敏） | [T06-aiops](../07-T06-智能运维/T06-aiops.md)、[T06-D](../07-T06-智能运维/T06-D-data-security.md) 及 3 份 `aiops-*` 文档 | T06-01～27（含 T06-14～22 脱敏专项） | 只读调查、证据/故障轮次、脱敏与统一模型出口、评测 | 先冻样例与授权查询接口；离线评测与脱敏可立即做 | T00 模型/凭据/审计；T01-13/14；T02-10/11；T05；T07 | 10206 |
| **T07 知识库管理** | 知识库组 | [T07-knowledge](../08-T07-知识库管理/T07-knowledge.md)、WeKnora 上游 Compose | T07-01～14 | WeKnora 原生页面跑通（形态 A）+ 平台侧数据/检索/交接要求 | **立即可部署 WeKnora 试用**，先交 T07-10 验证报告 | T00（身份对接后置）；C02 对象存储；T06 模型出口 | 10300–10304 |
| **T08 运维工单中心** | 工单组 | [T08-itsm](../09-T08-运维工单中心/T08-itsm.md) | T08-01～11 | 工单表单、流转、评论/附件/时间线、故障关联与通知 | 按 T00 API 样例先做数据模型与状态机 | T00 用户目录/渠道/模块目录；T05 `incident_id`（可选） | 10207 |
| **T09 全平台集成与验收** | QA / 集成组（验证方，不写业务代码） | [T09-integration](../10-T09-全平台集成与验收/T09-integration.md)、[设计修订](design-review-v1.1.md) | T09-01～23 + R01～R26 | L0 开发门禁 → L1 生产最小集 → L2 高权限入口逐批放行 | 立即搭 L0 隔离环境与验收用例库 | 各模块交付；不纳开发前置 | — |
| **T10 运维访问与堡垒机** | 访问安全组 | [T10-bastion](../11-T10-运维访问与堡垒机/T10-bastion.md) | P0 基础访问 / P1 完整审计 / P2 高级控制 | Web SSH（xterm.js+Go SSH）、审批、会话录像与文件能力 | Web SSH 原型与协议验证先行；权限模型按 T01 账号引用设计 | T00 D1–D7 + 写占用；T01 资源与账号 | 10208（E05 无入站） |

## 3. 开工节奏（按依赖分波，不是工期承诺）

| 波次 | 进入条件 | 主攻 | 各组可并行交付 | 出口 |
|---|---|---|---|---|
| **W0 立即** | 本指南发布 | T00 冲 D1–D7；各组做契约与独立组件验证 | T07 部署 WeKnora；T02 搭可观测隔离栈；T03/T04 做 Runner/Worker 骨架与 mock 调度；T01 交模型与样例；T06 做评测/脱敏离线样例；T09 建 L0 用例；Ops 起 D1 三容器 | T00 五个接口 + D1–D7 + 模块目录可导入；L0 门禁通过 |
| **W1** | T00 D7 + 节点调度/写占用签收 | T01/T02/T03/T04/T07 首轮真实联调 | T05/T08/T06 继续契约并行与模拟；T10 Web SSH 原型 | 各模块首轮验收 + T09 对应项证据；首批入口按 T09-12/14/18/19 放行 |
| **W2** | W1 来源就位（T01-13/14、T02-10/11、T05、T07） | T05、T06、T08、T10 真实联调与开放 | 各模块扩展项（OTA、快通道、问题闭环） | 告警轮次、AI 只读调查、工单、会话访问各自首轮验收 |
| **W3** | W2 后按需 | 扩展与生产加固 | 可选 HTTPS/mTLS、出站白名单、独立执行主机、备份恢复、容量基线 | 按 T09-21～23 与 DEP 实测签收；未签收不开放生产写入口 |

> 生产写入口（T03/T04/T10 及发布/回滚）另受「持久化范围占用」与危险命令隔离门禁约束；T06 首期只读，不得调用 T03/T04/T10 执行接口。

## 4. 各模块开工卡

### T00 基础平台（平台核心组）
- **范围**：B01 新建单组织基线（清旧租户代码与迁移）、B02 部署/网关、B03 本地身份、B04 组与资源授权、B05 首版验收、B06 通用设置、B07 服务身份与凭据、B08 连接管理、B09 状态与模块管理、B10 独立模块验证；D1 委托与执行前重鉴权、D2 动态资源授权、D3 凭据闭环、D4 审计接收、D5 服务身份、D6 清单与权限联调、D7 可复现基线；另含执行节点与公共调度、持久化范围占用（写入口开放前）。
- **先交五个接口**：`authorize`、`delegations`、`audit/events`、`service-identities`、`module-catalog` + `resources/joint`；真实证据以隔离库回归为准。
- **V1.1 调整**：默认 HTTP（网关宿主 10000）、服务身份用服务 Token/身份头（mTLS 可选加固）、业务配置入库禁 `.env`、管理员 `admin` 初始密码首登强制改密。
- **边界**：不存业务资产/编排/告警状态，不执行运维命令与构建；不按模块 ID 写分支。

### T01 资产与配置（资产组）
- 先读 [T01-asset](../02-T01-资产与配置管理/T01-asset.md)。首轮：T01-01/02/05/06/09 + T01-12（账号关联，前置）+ T01-13/14（T06 首期前置，优先交）。
- 可立即做：资源类型/唯一键/环境模型、资源 API 样例、归属组与共享授权校验、批量导入去重。
- 依赖：T00 D1/D2/D4/D5/D6/D7；不存密码，凭据只存引用（T00 托管）。
- 边界：监控/作业/访问/构建能力状态由使用模块提供，不在 T01 复制。

### T02 可观测性与监控（观测组）
- 先读 [T02-observability](../03-T02-可观测性与监控/T02-observability.md)、[接入契约](../03-T02-可观测性与监控/basic-observability-contract-v1.md)、[技术栈复审](stack-review-v1.md)。
- 默认链（已定）：OTel Collector → Prometheus + Loki + Tempo + Alertmanager；平台自建自定义监控面板；所有查询经 T02 代理强制标签注入与 Loki `X-Scope-OrgID`；Grafana 仅可选只读；无 SigNoz。
- 首轮：T02-01～03/05/06/08/09；T02-10/11 为 T06 前置优先；T02-12 联合授权在各专业入口开放前必过。
- 可立即做：隔离栈（宿主 104xx）验证 Prometheus/Loki/Tempo/Alertmanager、强制标签注入代理原型、面板查询模板。
- 边界：不建第二套时序/日志/链路存储与查询引擎；不改上游源码、不直连内部表。

### T03 自动化运维（自动化组）
- 先读 [T03-automation](../04-T03-自动化运维/T03-automation.md)、[T03-fastlane](../04-T03-自动化运维/T03-fastlane-v1.md)。首轮：T03-01～04/08/09/17/18；T03-19 Ansible Runner；T03-20～24 快通道按方案签收后实施。
- 栈：Go Worker（独立容器/账号/队列/凭据/目录，首期可同机逻辑隔离）、Go SSH、pkg/sftp、Ansible Runner；目标不装 Agent。
- 危险命令隔离按 T03 三层防线（平台侧收敛 → 复用受限账号 → 预检与执行期核权）；禁止项整单拒绝，文本黑名单不作放行依据。
- 依赖：T00 D1–D7 + 节点调度（首次执行前）+ 写占用；T01 目标与账号。不与 T04/T10 共用队列、凭据或工作目录。

### T04 持续集成与交付（交付组）
- 先读 [T04-delivery](../05-T04-持续集成与交付/T04-delivery.md)、[交付设计](../05-T04-持续集成与交付/delivery-design-v1.md)。首轮：T04-01～09；T04-10～14 制品/OTA；T04-15～17 统一调度、Docker+BuildKit、原生构建。
- 执行角色：Go Runner 容器构建（Docker Engine + BuildKit）与可选原生节点；构建池/发布池各自独立容器与凭据（首期可同机逻辑隔离）。
- 可立即做：流水线版本/冻结快照模型、Runner 协议、本地 BuildKit 试验、合成仓库。
- 依赖：T00 D1–D7 + 节点调度 + 写占用；T01 环境与目标；镜像仓库 Harbor/ACR 为外部资源。

### T05 告警与事件管理（告警组）
- 先读 [T05-alert](../06-T05-告警与事件管理/T05-alert.md)。首轮：T05-01/02/04/05/06/08/10/11。
- 复用 T02 规则计算与 Alertmanager 路由；自身只维护事件、轮次（`episode_id`）、处置、通知结果；同一告警只有一个对人通知出口。
- 可立即做：事件状态机、去重/恢复/迟到处理、合成 Webhook 单测。
- 依赖：T00 渠道/凭据/审计；T02 规则与来源（来源未就绪时先用合成长样例）。普通构建/作业失败不进 T05，显式升级才入。

### T06 智能运维（AIOps 组，四小组并行）
- 先读 [T06-aiops](../07-T06-智能运维/T06-aiops.md)、[T06-D](../07-T06-智能运维/T06-D-data-security.md)、[证据契约](../07-T06-智能运维/aiops-data-contract-v1.md)、[分析与追踪](../07-T06-智能运维/aiops-intelligent-analysis-v1.md)、[评测](../07-T06-智能运维/aiops-evaluation-v1.md)。
- 首轮：T06-01/02/05/06/07/09/10/11/12/14～20/23～25/27；A 根因、B 追踪/反馈、C 评测、D 脱敏与出口可并行，输入输出样例冻结后联调。
- 红线：**只读调查**，不调用 T03/T04/T10 执行接口；外部模型首期按配置启用（V1.1 允许出站），但脱敏/统一出口/输出检查与计量仍需实现；无告警也要能调查，缺口显式标注。
- 依赖：T00 模型/凭据/审计；T01-13/14、T02-10/11、T05、T07 证据来源；T09-10/11。

### T07 知识库管理（知识库组）
- 先读 [T07-knowledge](../08-T07-知识库管理/T07-knowledge.md)。**形态 A**：首期直接用 WeKnora 原生页面与自带多用户/workspace RBAC，不重做前端、不对接 T00 身份（后置）。
- 首轮：T07-10（WeKnora 部署/验证）优先；其余首轮 T07-01～03/05～09/11～14 按 WeKnora 能力适配与补齐。
- 最小部署：WeKnora 默认 compose 6 服务（frontend 宿主 10300、app 10301、docreader 10302、docreader-auth-init 一次性、postgres 10303、redis 10304），首期本地存储，不启用其他 profile。
- 保留平台职责：数据归属、原件在 MinIO/OSS、与 T06 证据交接、按版本定位与降级；敏感文档不得进入模型或日志。

### T08 运维工单中心（工单组）
- 先读 [T08-itsm](../09-T08-运维工单中心/T08-itsm.md)。首轮：T08-01～04/07/08/10/11。
- 可立即做：通用表单、工单状态机（领取/分派/转派/确认/退回/关闭/撤回）、评论/附件/时间线、`incident_id` 幂等建单与关单复发提醒。
- 依赖：T00 用户目录/消息渠道/模块目录；T05 事件（可选）；工单权限不传递到关联业务资源。

### T09 全平台集成与验收（QA/集成组）
- 先读 [T09-integration](../10-T09-全平台集成与验收/T09-integration.md)、[设计修订](design-review-v1.1.md)、[部署明细](deployment-details-v1.md)。
- 分层门禁：L0 开发门禁（合成目标、不进真实联调）→ L1 生产最小集 → L2 高权限入口逐项放行；T09-01～23 与 R01～R26 逐项留证，模拟不计通过。
- 首轮：建 L0 隔离环境（3 容器 + 可选 WeKnora）、验收用例、阻断与失败样例库；不写业务代码，不替模块实现。
- V1.1 验收调整：端口规划（宿主 10000/10300，不占 80/8080）、HTTP 默认、出站默认允许、执行池逻辑隔离、默认管理员首登改密。

### T10 运维访问与堡垒机（访问安全组）
- 先读 [T10-bastion](../11-T10-运维访问与堡垒机/T10-bastion.md)、[技术栈复审](stack-review-v1.md) T10 行。分期：P0 基础访问（Web SSH）→ P1 完整审计（录像、文件）→ P2 高级控制。
- 组件：xterm.js + Go SSH + pkg/sftp + Asciinema Player + Guacamole（协议）、数据库驱动；不部署 JumpServer，不做目标端 Agent。
- 依赖：T00 D1–D7 + 写占用；T01 资源与账号；不允许与 T03/T04 共用会话或凭据；撤权/到期/阻断必须在命令送达前生效。

## 5. 全员统一契约速查

**接入与命名**
- 每个模块交 `module.json`、固定镜像摘要的 Compose 片段、独立迁移、API 契约、回滚说明；清单由部署管理员导入，不开放自注册。
- 派生：API 前缀 `/api/<id>/v1/`、页面 `/<id>/`、权限 `<id>.<资源>.<动作>`、数据库 schema `<id>`；`service` 与 `id` 相同，端口为内网端口（容器内示例 8080，不映射宿主 8080）。
- 健康：内网 `GET /healthz`（存活）、`GET /readyz`（依赖与迁移就绪，未就绪 503）；健康探针不走网关外网路径。

**请求与授权**
- 网关按完整路径转发并保留 URI，清客户端伪造身份头，生成/传 `request_id`。
- 授权：`POST /internal/platform/v1/authorize`（HTTP；服务身份用服务 Token/身份头，mTLS 可选）传用户 Bearer + 资源/权限；需要跨资源联合时走 `/internal/platform/v1/resources/joint`，不得跨组拼权。
- 错误码：缺/无效身份 401、权限不足 403、不可见 404、冲突 409、授权服务不可用 503；错误体 `{ "code", "message", "request_id" }`。
- 写入接口要求 `Idempotency-Key`，同主体+操作+键去重，同键不同体 409。

**数据、事件与审计**
- 各模块独立 schema、迁移账号与最小权限运行账号；禁止跨模块读写、联表、外键。
- 业务配置持久化 PostgreSQL；`.env` 只放最小引导秘密（DB 连接、解密密钥），不写业务配置。
- 事件名 `<id>.<资源>.<动作>.v1`；信封必含 `event_id`、`type`、`occurred_at`(UTC)、`actor`、`request_id`、`resource_id`、`data`；生产者在业务事务内写 outbox，消费者按 `event_id` 去重，失败进死信。
- 重要变更、拒绝与失败按[统一业务审计契约](../01-T00-基础平台/basic-business-audit-v1.md)交 T00 审计摘要；日志/队列/审计不含明文秘密。
- 对象存储按模块/用途独立桶或前缀与凭据；凭据只存引用（T00 托管），不存明文、不写队列。
- 队列与 vhost 按模块隔离；执行池（运维/构建/发布/会话）独立容器或账号、队列、凭据引用、工作目录（首期可同机逻辑隔离）。

**V1.1 特别口径**
- 宿主端口：按[端口规划](d1-minimal-boot-checklist-v1.md)统一 10000–10699，**不占用宿主 80/8080**；网关 10000，模块 10201～10208，WeKnora 10300～10304，可观测 104xx；容器内端口保持原生不变。
- 默认 HTTP、不强制 443/SSL；出站默认允许；Langfuse 不设额外限制（OSS 可用）；T07 用 WeKnora 原生页面；初始管理员 `admin` / `RFAPDz6U*!7gtvlsImvCdA`，首次登录强制改密。

## 6. 单模块交付 Definition of Done（每个模块逐项打勾）

- [ ] `module.json` 通过 T00 清单校验；`id`、API 前缀、菜单、权限前缀、schema 与端口符合派生规则
- [ ] 独立迁移可空库幂等执行，回滚/前向修复方案明确；模块可独立升级、回滚，不重启或改 Platform 镜像
- [ ] 所有接口与后台动作按真实记录复核归属并实时调 T00 核权；401/403/404/409/503 语义正确；无客户端自报身份可绕过
- [ ] 写接口实现 `Idempotency-Key`；事件按 outbox→消费去重→死信实现；重要操作与拒绝/失败接入统一审计
- [ ] 业务配置全部入库；镜像/日志/队列/前端包无明文秘密；凭据只以引用流转
- [ ] `/healthz`、`/readyz` 语义正确；依赖失败不伪装成功、不显示零值；模块停机不影响登录与无关模块
- [ ] 宿主端口按规划唯一（如 10201～10208），未占用宿主 80/8080；容器内端口不改动已发布契约
- [ ] 单元测试 + 契约测试 + 越权负例 + 停机冒烟通过；关键验收项有可复现命令/证据
- [ ] 子任务表状态更新（待分配→进行中→待验收→已完成）；改动的文档同步更新 `SHA256SUMS.txt`

## 7. 协作方式建议（非文档强制）

- **代码归属**：按模块独立目录/仓库与独立发布边界；每组只改自己模块与迁移；T00 独占平台核心、网关、公共契约；跨模块语义变更先提 T00 评审并升版本，不私下改契约。
- **接口冻结**：先冻结 `module.json` 与 API 契约样例（请求/响应/权限点/错误码），再并行实现；变更走版本化兼容（先加后删）。
- **共享环境**：D1 单机起步，按[最小启动清单](d1-minimal-boot-checklist-v1.md)起 3 个核心容器；各模块按档位叠加，不一次全起；端口以规划表为准，冲突只改宿主端口变量并回写表格。
- **状态同步**：周会前各模块更新任务书状态/阻塞项；阻塞统一写「依赖方 + 编号（如 T00 D2 / T09-12）+ 需要什么证据」。

## 8. 文档地图

| 类别 | 文档 |
|---|---|
| 入口与决策 | 根 [README](../README.md)、[本节开工指南](team-development-guide-v1.md)、[用户决策覆盖 V1.1](user-decisions-v1.1.md)、[D1 最小启动与端口](d1-minimal-boot-checklist-v1.md) |
| 总体与边界 | [总体架构](platform-architecture-v1.md)、[模块边界](module-boundaries-v1.md)、[技术栈复审](stack-review-v1.md)、[模块接入规范](module-contract-v1.md)、[并行开发规则](parallel-development.md)、[设计修订 R01～R26](design-review-v1.1.md)、[并行任务总表](README.md) |
| 部署与验收 | [部署架构](deployment-architecture-v1.md)、[部署明细 DEP-01～40](deployment-details-v1.md)、[T09 验收](../10-T09-全平台集成与验收/T09-integration.md) |
| T00 契约 | [basic-v1](../01-T00-基础平台/basic-v1.md)、[basic-v1-plan](../01-T00-基础平台/basic-v1-plan.md)、[basic-business-audit](../01-T00-基础平台/basic-business-audit-v1.md)、[basic-catalog](../01-T00-基础平台/basic-catalog-v1.md)、[basic-connections](../01-T00-基础平台/basic-connections-v1.md)、[basic-delegation](../01-T00-基础平台/basic-delegation-v1.md)、[basic-identity](../01-T00-基础平台/basic-identity-v1.md)、[basic-service-identity](../01-T00-基础平台/basic-service-identity-v1.md)、[basic-observability-contract](../03-T02-可观测性与监控/basic-observability-contract-v1.md)、[T00-platform](../01-T00-基础平台/T00-platform.md)、[T00-v1-review](../01-T00-基础平台/T00-v1-review.md) |
| 业务模块 | [T01](../02-T01-资产与配置管理/T01-asset.md)、[T02](../03-T02-可观测性与监控/T02-observability.md)、[T03](../04-T03-自动化运维/T03-automation.md) + [快通道](../04-T03-自动化运维/T03-fastlane-v1.md)、[T04](../05-T04-持续集成与交付/T04-delivery.md) + [交付设计](../05-T04-持续集成与交付/delivery-design-v1.md)、[T05](../06-T05-告警与事件管理/T05-alert.md)、[T06](../07-T06-智能运维/T06-aiops.md) + [T06-D](../07-T06-智能运维/T06-D-data-security.md) + [证据契约](../07-T06-智能运维/aiops-data-contract-v1.md) + [分析](../07-T06-智能运维/aiops-intelligent-analysis-v1.md) + [评测](../07-T06-智能运维/aiops-evaluation-v1.md)、[T07](../08-T07-知识库管理/T07-knowledge.md)、[T08](../09-T08-运维工单中心/T08-itsm.md)、[T10](../11-T10-运维访问与堡垒机/T10-bastion.md) |
| 历史快照 | [文档包说明](README-文档包说明.md)、[versions.json](versions.json)（原始打包记录，非当前状态） |

## 9. 立刻可派发的第一批行动

1. **T00 组**：按 D1–D7 关账；优先交付五个接口 + 节点管理与公共调度 + 持久化范围占用；同时产出 L0 三容器启动文件。
2. **T07 组**：立即部署 WeKnora 默认 6 服务（宿主 10300～10304），完成 T07-10 报告（多用户/workspace RBAC、解析与检索、许可、降级）。
3. **T02 组**：在 L3 隔离栈验证 Prometheus/Loki/Tempo/Alertmanager 与代理强制标签注入原型。
4. **T03 / T04 组**：交 `module.json` 与 API 契约样例、Worker/Runner 骨架、mock 调度与本地 BuildKit 试验。
5. **T01 组**：冻结资源类型/唯一键/环境/归属模型；优先交 T01-12/13/14 给 T06。
6. **T06 组**：冻结证据/脱敏输入输出样例，完成离线评测与脱敏样例；不接真实来源。
7. **T09 / 部署**：按检查清单搭 L0 环境、写验收用例、跑通 `admin` 首登改密与端口核对。
