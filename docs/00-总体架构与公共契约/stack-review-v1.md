# 全平台技术栈与开源项目选型复审（第一轮）

**结论**：保留 Go、Vue、PostgreSQL 和模块化交付路线；保留 MinIO 容器作为私有化对象存储。成熟产品提供专项能力，平台负责身份、资源授权、业务关系和操作记录。本文区分已有规划与候选建议，不代表镜像、功能或许可已通过生产验收。详见[任务总表](README.md)。

## 1. 部署边界

|使用场景|部署或引用|不强制引入|
|---|---|---|
|平台基础|沿用 Go、Vue/TypeScript、统一网关、PostgreSQL、单机 Compose；业务模块独立账号与数据空间，内部服务身份按 mTLS 契约|不为登录、组织或资产管理单独部署缓存、消息队列、搜索或工作流平台|
|文件与制品|私有化沿用 MinIO 容器，云环境可选 OSS；统一由 T00 托管连接。T03/04/07/08/10 与 Langfuse 按用途使用独立 Bucket 和受限凭据|不同模块不重复拉起对象存储；平台自用依赖不开放普通业务编辑|
|可观测|SigNoz + OpenTelemetry + ClickHouse；AI 调用追踪启用 Langfuse，并按所选版本提供其 Worker、PostgreSQL、Redis、对象存储等依赖|不同时默认安装 Grafana、VictoriaMetrics、Loki、Tempo；保留兼容接入及原 Prometheus 试点|
|构建与作业|T00 统一节点管理和 RabbitMQ 调度；T03 运维、T04 构建和发布分别隔离执行|Redis 与 RabbitMQ 不互相替代，不因一项业务依赖而要求所有部署启用|

## 2. 模块逐项判断

“保留”表示已有规划，“候选”需另行确认。未选中的整套产品仍可做外部接入，不作为核心依赖。

|模块|保留的能力与建议复用|不重复建设或需验证的边界|
|---|---|---|
|T00 基础平台|保留组织、组授权、凭据、连接与审计；LDAP/AD、OIDC 按原计划扩展|不再引入第二套授权中心。第三方登录不替代资源授权|
|T01 资产|PostgreSQL 管资源、集合、环境、业务关系与历史|不另装完整 CMDB 或图数据库。监控、自动化、堡垒机引用同一资源 ID|
|T02 可观测|SigNoz 管指标、日志、链路、运行指标；Langfuse 管 AI 调用、Token 与费用。按需 Blackbox、数据库 Exporter、DCGM；已有主机采集与 OTel 同指标择一|先验双产品权限。ClickHouse 共用技术选型，不默认共用物理集群；同一调用不重复计费。旧 Prometheus 专项不能直接当成 SigNoz 接口|
|T03 自动化|保留平台作业、审批、冻结版本与执行记录。已选 Go SSH、pkg/sftp 与 [Ansible Runner](https://github.com/ansible/ansible-runner)；Go Worker 按区域部署，不装目标端 Agent|不先部署 AWX。验证受限账号、目标范围、取消、部分失败及日志脱敏。Runner 不是安全沙箱；Runner、ansible-core 和集合分别核许可|
|T04 持续交付|保留自由组合流水线、隔离 Runner、双发布入口、[Harbor](https://github.com/goharbor/harbor)/ACR、MinIO/OSS。Go Runner 支持 Docker Engine 容器执行与指定节点原生执行，[BuildKit](https://github.com/moby/buildkit) 负责镜像构建|不强制 Jenkins 或 Kubernetes。镜像构建不接管编排、发布授权。OTA 只做项目级服务端，SDK 后排，不引入整套设备管理|
|T05 告警|复用 SigNoz 计算，已有 Alertmanager 按需接入。T05 负责事件轮次、通知与工单关联|同一规则只设一个对人通知出口。[Keep](https://github.com/keephq/keep) 待多源映射、降噪成本确实增加后再评估|
|T06 智能运维|复用 Go 服务、T00 模型和 T02/T05/T07 授权证据，保留只读调查与计量|不强制引入独立 Agent 平台、向量库或 Python 常驻服务；遥测不能成为执行通道|
|T07 知识库|保留 [SAG-Wiki](https://github.com/Zleap-AI/SAG-Wiki) 及可重建的轻量索引，MinIO/OSS 为原件权威来源|先验两个知识库权限隔离、撤权、历史版本定位、索引恢复及无模型检索；未验证前不承诺多副本|
|T08 工单|平台表单、状态流转、历史查询、T00 消息连接、MinIO 附件|不引入通用 BPM 或 ITSM 套件。工单确认不授予执行权|
|T09 集成|沿用 Compose 基线及独立组件联验，统一维护版本、镜像摘要、许可与恢复证据|上游产品按选定版本使用受支持部署路径，不强行合成一份 Compose；单模块故障不应导致平台无法登录|
|T10 堡垒机|[JumpServer](https://github.com/jumpserver/jumpserver) 仅作功能与交互参考，不作为底层或部署依赖。已选 [T10 开源组件组合](../11-T10-运维访问与堡垒机/T10-bastion.md)：xterm.js + Go SSH、pkg/sftp、Asciinema Player、Guacamole 协议组件及数据库驱动；先验证 Web SSH|不得要求重复手工维护资产或授权。须验证 T00 撤权能否中断会话、禁止操作能否在送达前阻断；不能可靠限制时仅允许可验证的只读方式，否则拒绝开放|

## 3. 上游核对与验收顺序

1. **对象存储**：保留用户确认的 MinIO 容器，不要求迁移。[上游社区仓库](https://github.com/minio/minio) 已归档；这不代表现有镜像不可部署。部署清单记录实际镜像来源、版本、摘要、维护责任及许可；验证私有仓库拉取、持久化、跨桶拒绝、备份恢复与回退。未取得具体镜像信息前不指定标签。
2. **可观测**：[SigNoz 当前部署说明](https://github.com/SigNoz/signoz/blob/main/deploy/README.md) 已将旧安装脚本和 Compose 清单标为弃用，当前 Docker 安装转向 Foundry。仅影响其自身部署路径，不要求改造平台基础部署。按目标版本验证离线安装、升级和恢复。核对 [Langfuse 部署示例](https://github.com/langfuse/langfuse/blob/main/docker-compose.yml) 是否可复用已有存储，先验 T09-14 再开放专业页面。
3. **执行与访问**：T03、T04、T10 分别用隔离测试资源验证审批范围、撤权、阻断与审计。不能用操作后录像代替执行前阻断。按 [T09-12](../10-T09-全平台集成与验收/T09-integration.md) 逐入口验收，某项失败不扩大授权或降低安全标准。
4. **版本与许可**：核查 [SigNoz](https://github.com/SigNoz/signoz/blob/main/LICENSE) 与 [Langfuse](https://github.com/langfuse/langfuse/blob/main/LICENSE) 企业目录单独许可，不能据主体 MIT 推断全部功能可免费嵌入分发。MinIO 社区仓库标识 AGPL-3.0。对内使用、修改、对外交付分别复核实际版本、构件与再分发义务。本文未代替许可证审查或安装实测。

**已确认**：T04 采用方案 A（Go Runner + Docker Engine + BuildKit）。纯原生编译节点无需安装容器组件。按 T09-19 分别验证两种执行模式。

**已确认**：T10 采用开源组件组合，逐入口按 T09-17 核验版本许可、撤权及会话安全。
