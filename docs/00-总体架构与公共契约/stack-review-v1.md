# 全平台技术栈与开源项目选型复审（第一轮）

**结论**：保留 Go、Vue、PostgreSQL 和模块化交付路线；保留 MinIO 容器作为私有化对象存储。成熟产品提供专项能力，平台负责身份、资源授权、业务关系和操作记录。本文区分已有规划与候选建议，不代表镜像、功能或许可已通过生产验收。详见[任务总表](README.md)。

## 1. 部署边界

|使用场景|部署或引用|不强制引入|
|---|---|---|
|平台基础|沿用 Go、Vue/TypeScript、统一网关、PostgreSQL、单机 Compose；业务模块独立账号与数据空间，内部服务身份按服务 Token/身份头（mTLS 可选）|不为登录、组织或资产管理单独部署缓存、消息队列、搜索或工作流平台|
|文件与制品|私有化沿用 MinIO 容器，云环境可选 OSS；统一由 T00 托管连接。T03/04/07/08/10 与 Langfuse 按用途使用独立 Bucket 和受限凭据|不同模块不重复拉起对象存储；平台自用依赖不开放普通业务编辑|
|可观测|Prometheus + Loki + Tempo + OpenTelemetry Collector，规则计算与路由复用 Alertmanager；平台自建自定义监控面板；AI 调用追踪启用 Langfuse OSS 及其依赖|不默认安装 SigNoz、VictoriaMetrics、Grafana（仅作可选只读外部查看入口）；SigNoz 等既有产品仅作外部兼容来源接入|
|构建与作业|T00 统一节点管理和 RabbitMQ 调度；T03 运维、T04 构建和发布分别隔离执行|Redis 与 RabbitMQ 不互相替代，不因一项业务依赖而要求所有部署启用|

## 2. 模块逐项判断

“保留”表示已有规划，“候选”需另行确认。未选中的整套产品仍可做外部接入，不作为核心依赖。

|模块|保留的能力与建议复用|不重复建设或需验证的边界|
|---|---|---|
|T00 基础平台|保留组织、组授权、凭据、连接与审计；LDAP/AD、OIDC 按原计划扩展|不再引入第二套授权中心。第三方登录不替代资源授权|
|T01 资产|PostgreSQL 管资源、集合、环境、业务关系与历史|不另装完整 CMDB 或图数据库。监控、自动化、堡垒机引用同一资源 ID|
|T02 可观测|Prometheus 管指标与规则计算，Loki 管日志，Tempo 管链路（仅依赖对象存储），OTel Collector 统一采集；平台自建自定义监控面板统一查询展示；Langfuse OSS 管 AI 调用、Token 与费用。按需 Blackbox、数据库 Exporter、DCGM；已有主机采集与 OTel 同指标择一|授权靠 T02 平台代理在到达后端前强制注入授权标签与 Loki X-Scope-OrgID 租户头，TraceQL 按 Trace ID 查询同样强制标签过滤；页面规则与配置在平台内经受支持 API 修改（不改源码、不直连内部表）；撤权即时生效由平台代理实时核权保证。Loki 跨租户查询默认关闭；同一调用不重复计费；SigNoz 仅作兼容来源|
|T03 自动化|保留平台作业、审批、冻结版本与执行记录。已选 Go SSH、pkg/sftp 与 [Ansible Runner](https://github.com/ansible/ansible-runner)；Go Worker 按区域部署，不装目标端 Agent|不先部署 AWX。验证受限账号、目标范围、取消、部分失败及日志脱敏。Runner 不是安全沙箱；Runner、ansible-core 和集合分别核许可|
|T04 持续交付|保留自由组合流水线、隔离 Runner、双发布入口、[Harbor](https://github.com/goharbor/harbor)/ACR、MinIO/OSS。Go Runner 支持 Docker Engine 容器执行与指定节点原生执行，[BuildKit](https://github.com/moby/buildkit) 负责镜像构建|不强制 Jenkins 或 Kubernetes。镜像构建不接管编排、发布授权。OTA 只做项目级服务端，SDK 后排，不引入整套设备管理|
|T05 告警|复用 Prometheus 规则计算与 Alertmanager 路由/分组/静默，已有 SigNoz 等来源按需接入。T05 负责事件轮次、通知与工单关联|同一规则只设一个对人通知出口。[Keep](https://github.com/keephq/keep) 待多源映射、降噪成本确实增加后再评估|
|T06 智能运维|复用 Go 服务、T00 模型和 T02/T05/T07 授权证据，保留只读调查与计量|不强制引入独立 Agent 平台、向量库或 Python 常驻服务；遥测不能成为执行通道|
|T07 知识库|采用 [Tencent/WeKnora](https://github.com/Tencent/WeKnora) 作为底座：Go 后端、Docker Compose、Web 80 / API 8080，原生多 workspace 与四角色 RBAC（Owner/Admin/Contributor/Viewer）、每库归属与 workspace 审计，向量库与对象存储可替换，可选 minio/neo4j/langfuse profile；MinIO/OSS 为原件权威来源|MIT 许可；首期直接用 WeKnora 原生页面与自带多用户/workspace 权限跑通（形态 A），与 T00 统一身份/按组授权对接后置；不再采用 SAG-Wiki 与单一系统用户模式，原 T07-10 硬门禁废止，改为 WeKnora 接入验证|
|T08 工单|平台表单、状态流转、历史查询、T00 消息连接、MinIO 附件|不引入通用 BPM 或 ITSM 套件。工单确认不授予执行权|
|T09 集成|沿用 Compose 基线及独立组件联验，统一维护版本、镜像摘要、许可与恢复证据|上游产品按选定版本使用受支持部署路径，不强行合成一份 Compose；单模块故障不应导致平台无法登录|
|T10 堡垒机|[JumpServer](https://github.com/jumpserver/jumpserver) 仅作功能与交互参考，不作为底层或部署依赖。已选 [T10 开源组件组合](../11-T10-运维访问与堡垒机/T10-bastion.md)：xterm.js + Go SSH、pkg/sftp、Asciinema Player、Guacamole 协议组件及数据库驱动；先验证 Web SSH|不得要求重复手工维护资产或授权。须验证 T00 撤权能否中断会话、禁止操作能否在送达前阻断；不能可靠限制时仅允许可验证的只读方式，否则拒绝开放|

## 3. 上游核对与验收顺序

1. **对象存储（2026-12 已定版）**：采用 `alpine/minio:RELEASE.2025-10-15T17-29-55Z`。[上游社区仓库](https://github.com/minio/minio) 已于 2026-04-25 归档、2025-10 停止提供社区二进制与镜像，且 2026-09 Docker Hub 已删除 `minio/minio` 与 `minio/mc`，**不得依赖 Docker Hub 拉取官方标签**。部署清单须锁定该镜像摘要并预置到私有仓库以支持离线安装，记录第三方 Alpine 构建来源、维护责任与 AGPL-3.0 许可；验收私有仓库拉取、S3 API、版本、持久化、跨桶拒绝、备份恢复与回退。MinIO 社区版无上游安全补丁，对外交付须单列许可与维护风险。
2. **可观测（2026-12 已定版：否掉 SigNoz，改用 Prometheus + Loki + Tempo + OTel + 平台自建面板）**：SigNoz 社区版细粒度 RBAC 与审计日志属企业功能，无法按 T00 授权逐入口隔离原生页面，故不作为默认安装，仅保留既有环境的外部兼容来源。默认链为 Prometheus（TSDB + 规则计算）+ Loki（日志）+ Tempo（链路，AGPLv3，仅依赖对象存储）+ Alertmanager（分组/静默/路由）+ OTel Collector（统一采集）；**平台自建自定义监控面板，所有页面查询必经 T02 平台代理，在到达后端前强制注入授权标签**，撤权即时生效靠平台代理实时核权；不依赖上游社区版 RBAC，也不依赖 Grafana 会话。Loki 原生多租户 `X-Scope-OrgID`，日志体独立 Bucket 存 MinIO/OSS，平台代理在写入与查询时均注入租户头并强制 LogQL 标签过滤，跨租户查询默认关闭；Tempo 链路体独立前缀存对象存储，TraceQL 即便按 Trace ID 查询也强制授权标签过滤。系统页面规则与配置（采集、告警、面板、租户/标签映射、保留与采样）在平台内经上游受支持 API 或受控配置生成修改，受 T00 授权、版本与审计约束，不改上游源码、不直连或读写内部表；Grafana 不作为默认安装，仅在需要独立只读查看器时按需启用并按 org/folder 受控。[Langfuse](https://langfuse.com/self-hosting/license-key) 核心 MIT 且无使用限制，项目级角色、审计日志、数据保留策略、服务端脱敏属 EE 许可功能；**只用 OSS，不启用 EE 服务端脱敏，进入 Langfuse 的载荷一律由 T06 出口脱敏门禁负责（见 [T06-D](../07-T06-智能运维/T06-D-data-security.md)）**，OSS 下以实例或项目隔离为主。按目标版本验证离线安装、升级和恢复，核对 [Langfuse 部署示例](https://github.com/langfuse/langfuse/blob/main/docker-compose.yml) 是否可复用已有存储，先验 T09-14 再开放专业页面。
3. **执行与访问**：T03、T04、T10 分别用隔离测试资源验证审批范围、撤权、阻断与审计。不能用操作后录像代替执行前阻断。按 [T09-12](../10-T09-全平台集成与验收/T09-integration.md) 逐入口验收，某项失败不扩大授权或降低安全标准。
4. **版本与许可**：[Langfuse](https://github.com/langfuse/langfuse/blob/main/LICENSE) 默认使用 OSS 版即可，EE 功能按需另行评估许可，不设额外限制；Prometheus（Apache-2.0）、Loki（AGPL-3.0）、Tempo（AGPL-3.0）、Alertmanager（Apache-2.0）、Grafana OSS（AGPL-3.0，可选）按实际版本与再分发方式复核。MinIO 社区仓库标识 AGPL-3.0。对内使用、修改、对外交付分别复核实际版本、构件与再分发义务。本文未代替许可证审查或安装实测。

**已确认**：T04 采用方案 A（Go Runner + Docker Engine + BuildKit）。纯原生编译节点无需安装容器组件。按 T09-19 分别验证两种执行模式。

**已确认**：T10 采用开源组件组合，逐入口按 T09-17 核验版本许可、撤权及会话安全。
