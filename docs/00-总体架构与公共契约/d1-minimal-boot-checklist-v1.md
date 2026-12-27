# D1 最小启动落地面清单 V1.1（端口规划修订）

状态：落地操作清单，供装机与启动使用，不是实测验收报告。依据[部署明细](deployment-details-v1.md)、[总体架构](platform-architecture-v1.md)与[用户决策覆盖记录 V1.1](user-decisions-v1.1.md)。

口径（V1.1，已生效）：
- 默认访问入口直接用 Web 端口（**宿主 10000 → 容器 80**，可用 `WEB_PORT` 覆盖），**不强制 443 / SSL**；HTTPS/WSS 与内部 mTLS 为可选生产加固。
- 出站首期默认允许（拉镜像、装依赖、Git、镜像仓库、模型、通知）。
- 执行池允许同机部署，但必须逻辑隔离（独立容器或账号、独立队列/vhost、独立凭据引用、独立工作目录）。
- T07 以 WeKnora 为底座，首期直接用其原生页面与自带多用户/workspace RBAC；Langfuse 可选 OSS，不设额外限制。
- 默认管理员 `admin` / 初始密码 `RFAPDz6U*!7gtvlsImvCdA`，**首次登录强制改密**，改密后初始密码失效。

## 0. 端口规划总则（避开 80 / 8080）

宿主上 80、8080、443、3000、5432、6379、9000、9090 等常用端口容易被本机已有服务占用。本规划统一改为使用 **10000～10699 的 5 位宿主端口段**，全部唯一分配，**不在宿主占用 80 与 8080**：

| 宿主端口段 | 归属 | 说明 |
|---|---|---|
| 10000–10099 | 接入与核心 | 网关、Platform、PostgreSQL |
| 10100–10199 | 共享能力 | RabbitMQ、MinIO、Redis |
| 10200–10299 | 业务模块 API | 每模块 1 个宿主端口，容器内仍统一 8080 |
| 10300–10399 | T07 WeKnora 栈 | 原生页面、app、docreader、依赖与可选 profile |
| 10400–10499 | 可观测与 AI 追踪 | Prometheus/Loki/Tempo/Alertmanager/OTel/Langfuse |
| 10500–10599 | 执行角色调试（预留） | 默认不发布，仅本机调试 |
| 10600–10699 | 预留新组件 | 新增前不得复用已分配端口 |

约定：**容器内端口保持上游/模块默认值不变**（例如 WeKnora 容器内仍是 80/8080），冲突只发生在宿主机映射，因此每个组件在宿主上分配唯一端口即可；表中「默认绑定」为 `0.0.0.0` 的才可被其他主机访问，`127.0.0.1` 仅本机，`不映射` 则完全不出容器网络。

## 1. 启动档位：最小只需 3 个容器

| 档位 | 目标 | 启动容器 | 宿主端口 |
|---|---|---|---|
| **L0 核心启动（最小必须）** | 平台登录、组织/授权、配置可用 | `aiops-gateway`、`aiops-platform`、`aiops-postgres` | 10000（必开）；10010、10020（仅本机调试） |
| L1 知识库（T07，可选） | WeKnora 原生页面可用 | `weknora-frontend`、`weknora-app`、`weknora-docreader`、`weknora-docreader-auth-init`（一次性）、`weknora-postgres`、`weknora-redis` | 10300（必开）；10301～10304（仅本机） |
| L2 自动化/交付（可选） | T03/T04 可执行 | 加 `rabbitmq`、`minio`；`automation`、`automation-worker`；`delivery`、`build-runner`、`release-executor` | 10100/10110/10203/10204（本机）；10101/10102/10111 可选 |
| L3 观测（可选） | 平台自定义监控面板 | 加 `otel-collector`、`prometheus`、`loki`、`tempo`、`alertmanager`、`t02-observability`；可选 `langfuse` | 104xx（本机）；T02 面板走网关 10000 |
| L4 其余业务模块（按需） | T01/T02/T05/T06/T08/T10 | 各自模块容器；T10 另起 `bastion-session` | 10201/10202/10205～10208（本机） |

> 结论：**最小启动 = P01 网关/前端 + P02 Platform + P03 PostgreSQL 共 3 个容器**，宿主对外只开 **10000**。需要知识库时再叠加 WeKnora 默认 6 个服务（`docreader-auth-init` 为一次性，退出即完成），宿主对外再加 **10300**。

## 2. 容器清单（D1 最小生产起步，单主机）

镜像版本/摘要全部在 BOM 锁定；除 WeKnora/PostgreSQL/Redis 外均为自研镜像。

### 2.1 核心必需（L0）

| 编号 | 建议容器名 | 镜像（示例） | 容器端口 | 宿主端口（默认绑定） | 持久卷 | 说明 |
|---|---|---|---|---|---|---|
| P01 | `aiops-gateway` | `aiops/gateway:<ver>` | 80 | **10000**（`0.0.0.0`，`WEB_PORT` 可配） | 无 | 统一网关 + 公共前端壳 |
| P02 | `aiops-platform` | `aiops/platform:<ver>` | 8443 | 10010（`127.0.0.1`） | 无 | T00 单核心服务；配置在库 |
| P03 | `aiops-postgres` | `postgres:<锁定版本>` | 5432 | 10020（`127.0.0.1`） | `pgdata` | 平台主库；迁移/运行账号分离 |

### 2.2 知识库 T07（L1，按需）

WeKnora 官方 Compose 默认 profile：`frontend`/`app`/`docreader`/`docreader-auth-init`/`postgres`/`redis`（2026-12 main 清单）。

| 编号 | 建议容器名 | 上游服务名 | 镜像（示例） | 容器端口 | 宿主端口（默认绑定） |
|---|---|---|---|---|---|
| M07-1 | `weknora-frontend` | `frontend` | `wechatopenai/weknora-ui:<WEKNORA_VERSION>` | 80 | **10300**（`0.0.0.0`，启用 T07 时） |
| M07-2 | `weknora-app` | `app` | `wechatopenai/weknora-app:<WEKNORA_VERSION>` | 8080 | 10301（`127.0.0.1`） |
| M07-3 | `weknora-docreader` | `docreader` | `wechatopenai/weknora-docreader:<WEKNORA_VERSION>` | 50051 | 10302（`127.0.0.1`，可选） |
| M07-4 | `weknora-docreader-auth-init` | `docreader-auth-init` | 同上 | 无 | 不映射（一次性） |
| M07-5 | `weknora-postgres` | `postgres` | `paradedb/paradedb:v0.25.11-pg17` | 5432 | 10303（`127.0.0.1`） |
| M07-6 | `weknora-redis` | `redis` | `redis:7.0-alpine` | 6379 | 10304（`127.0.0.1`） |

说明：不启用 `minio`/`neo4j`/`qdrant`/`milvus`/`weaviate`/`doris`/`searxng`/`dex`/`langfuse`/`sandbox`/`mcp` 等 profile；首期对象存储用 WeKnora 本地存储（`STORAGE_TYPE=local`）；账号与权限用 WeKnora 自带多用户/workspace RBAC。宿主映射通过 `FRONTEND_PORT=10300`、`APP_PORT=10301` 等变量设置，不改容器内端口。

### 2.3 共享能力（按 L2 启用）

| 编号 | 建议容器名 | 镜像（示例） | 容器端口 | 宿主端口（默认绑定） | 何时启动 |
|---|---|---|---|---|---|
| C01 | `aiops-rabbitmq` | `rabbitmq:<锁定版本>` | 5672 / 5671（TLS 可选）/ 15672 | 10100 / 10101 / 10102（`127.0.0.1`，管理台默认关） | 启用 T03/T04 调度时 |
| C02 | `aiops-minio` | `alpine/minio:RELEASE.2025-10-15T17-29-55Z` | 9000 / 9001 | 10110 / 10111（`127.0.0.1`，Console 默认关） | 启用对象能力时 |
| C03 | 平台 Redis | 不单独起通用缓存 | 6379 | 10120（`127.0.0.1`） | 仅所属组件声明依赖时 |

### 2.4 执行角色与业务模块（L2/L4，按需）

| 编号 | 建议容器名 | 容器端口 | 宿主端口（默认绑定） | 部署约束 |
|---|---|---|---|---|
| M03 | `automation` | 8080 | 10203（`127.0.0.1`） | T03 控制 API |
| E01 | `automation-worker` | 无入站 | 不映射 | 独立容器/账号、队列、凭据引用、工作目录 |
| M04 | `delivery` | 8080 | 10204（`127.0.0.1`） | T04 控制 API |
| E02/E03 | `build-runner` | 无入站 | 不映射 | Docker Engine/BuildKit 或原生工具链 |
| E04 | `release-executor` | 无入站 | 不映射 | 不与构建池共享凭据/缓存 |
| M01 | `asset` | 8080 | 10201（`127.0.0.1`） | T01 |
| M02 | `observability` | 8080 | 10202（`127.0.0.1`） | T02 适配 API |
| M05 | `alert` | 8080 | 10205（`127.0.0.1`） | T05 |
| M06 | `aiops` | 8080 | 10206（`127.0.0.1`） | T06 |
| M08 | `itsm` | 8080 | 10207（`127.0.0.1`） | T08 |
| M10 | `bastion` | 8080 | 10208（`127.0.0.1`） | T10 管理 API |
| E05 | `bastion-session` | 无入站业务端口 | 不映射 | 独立容器/账号；不经 RabbitMQ |

### 2.5 可观测（L3，按需）

| 编号 | 建议容器名 | 容器端口 | 宿主端口（`127.0.0.1`） | 说明 |
|---|---|---|---|---|
| O01 | `otel-collector` | 4317 / 4318 | 10417 / 10418 | 遥测接入；跨机采集时再按来源放通 |
| O02 | `prometheus` | 9090 | 10401 | 仅 T02 代理访问；本机调试 |
| O02 | `loki` | 3100 | 10402 | 同上 |
| O02 | `tempo` | 3200 | 10403 | 同上 |
| O02 | `alertmanager` | 9093 | 10404 | 仅 T05/T02 使用 |
| O02 | `grafana`（可选只读） | 3000 | 10405 | 不默认安装 |
| O03 | 合并于 `t02-observability`（M02） | 8080 | 10202 | 自定义面板经网关 `10000` 访问，不另开宿主端口 |
| O04 | `langfuse-web`（可选） | 3000 | 10420 | OSS 版；其 PG/ClickHouse/Redis/MinIO 不映射 |

### 2.6 执行角色调试端口（预留，默认不发布）

| 宿主端口（`127.0.0.1`） | 角色 | 说明 |
|---|---|---|
| 10501 | E01 `automation-worker` | 健康/指标本机调试（若实现）；正常无入站 |
| 10502 | E02/E03 `build-runner` | 同上 |
| 10503 | E04 `release-executor` | 同上 |
| 10504 | E05 `bastion-session` | 同上 |

## 3. 启动顺序（含就绪判据）

| 步骤 | 启动对象 | 依赖 | 就绪判据 | 失败处理 |
|---|---|---|---|---|
| 0 | 预检：创建网络 `aiops-net`、卷 `pgdata`；检查宿主 10000/10010/10020 未被占用；准备引导秘密 | — | 目录/卷可写；`.env` 仅含引导秘密，不含业务配置 | 端口被占先改宿主端口变量，不改容器内端口 |
| 1 | `docker compose up -d aiops-postgres` | 持久卷 | 宿主 `127.0.0.1:10020` 可连；`pg_isready` 通过 | 不删卷；查日志与权限 |
| 2 | `docker compose up -d aiops-platform` | P03 就绪 | `127.0.0.1:10010/healthz`、`/readyz` 返回 200；管理员 `admin` 已按初始密码写入 | 不就绪查迁移与依赖 |
| 3 | `docker compose up -d aiops-gateway` | P02 就绪 | `http://<host>:10000/` 返回登录页；登录后**强制改密**，改密成功才放行其他页面；初始密码再登录失败 | 路由/上游不通不回退放行 |
| 4（可选 L1） | WeKnora 栈：`docreader-auth-init` → `weknora-postgres`、`weknora-redis` → `weknora-docreader` → `weknora-app` → `weknora-frontend` | 独立网络；宿主 10300 未被占用 | `http://<host>:10300/` 可注册/登录；上传文档并检索成功 | `app`/DB/Redis 只绑 `127.0.0.1`；init 失败先看 init 日志 |
| 5（可选 L2） | `rabbitmq`、`minio` → `automation`、`automation-worker` → `delivery`、`build-runner`、`release-executor` | L0 正常；C01/C02 健康 | 各池独立账号/队列/目录；作业可领取；构建与发布互不越池 | 池未就绪不接真实目标；不跨池兜底 |
| 6（可选 L3） | `otel-collector` → `prometheus`/`loki`/`tempo`/`alertmanager` → `observability`；可选 `langfuse` | 可观测资源 | 面板可查；断采显示数据缺口；撤权即时生效 | 观测故障不阻塞登录与已运行模块 |
| 7（可选 L4） | 其余业务模块容器与 `bastion-session` | 各模块自身依赖 | 清单导入成功、权限默认无人获得、按组授权后可用 | 缺依赖保持未就绪，不拖垮核心 |

停止顺序与启动相反：先关网关/入口与任务领取，排空在途任务，再停业务模块与执行角色，最后停可观测与数据组件；不自动删卷。`docker compose down` 不带 `-v`。

## 4. 端口矩阵（D1 最小生产，同机起步）

### 4.1 宿主端口分配表（全部唯一）

| 宿主端口 | 组件 / 容器 | 容器内端口 | 协议 | 默认绑定 | 用途 |
|---|---|---|---|---|---|
| **10000** | P01 `aiops-gateway` | 80 | HTTP | `0.0.0.0` | 主入口：登录、Web、API、Webhook、T10 终端路由；`WEB_PORT` 可配 |
| 10001 | P01 `aiops-gateway`（可选 HTTPS） | 443 | HTTPS/WSS | `0.0.0.0`（仅启用时） | 生产加固或客户要求时启用；不默认开启 |
| 10010 | P02 `aiops-platform` | 8443 | HTTP（mTLS 可选） | `127.0.0.1` | 内部 API：授权、委托、凭据、配置、审计接收 |
| 10020 | P03 `aiops-postgres` | 5432 | PostgreSQL | `127.0.0.1` | 平台主库 |
| 10100 | C01 `aiops-rabbitmq` | 5672 | AMQP | `127.0.0.1` | 事件与调度 |
| 10101 | C01（可选 TLS） | 5671 | AMQPS | `127.0.0.1`（仅启用时） | 启用 TLS 时 |
| 10102 | C01 管理台 | 15672 | HTTP | `127.0.0.1`（默认关闭） | 运维调试 |
| 10110 | C02 `aiops-minio` | 9000 | HTTP/S3 | `127.0.0.1` | 对象存储 S3 API |
| 10111 | C02 Console | 9001 | HTTP | `127.0.0.1`（默认关闭） | MinIO 控制台 |
| 10120 | C03 Redis（条件） | 6379 | Redis | `127.0.0.1` | 仅声明依赖的组件 |
| 10201 | M01 T01 `asset` | 8080 | HTTP | `127.0.0.1` | 模块 API 调试；主访问经网关 10000 |
| 10202 | M02 T02 `observability` | 8080 | HTTP | `127.0.0.1` | T02 适配 API / 自定义面板后端 |
| 10203 | M03 T03 `automation` | 8080 | HTTP | `127.0.0.1` | T03 控制 API |
| 10204 | M04 T04 `delivery` | 8080 | HTTP | `127.0.0.1` | T04 控制 API |
| 10205 | M05 T05 `alert` | 8080 | HTTP | `127.0.0.1` | T05 |
| 10206 | M06 T06 `aiops` | 8080 | HTTP | `127.0.0.1` | T06 |
| 10207 | M08 T08 `itsm` | 8080 | HTTP | `127.0.0.1` | T08 |
| 10208 | M10 T10 `bastion` | 8080 | HTTP | `127.0.0.1` | T10 管理 API |
| 10209–10219 | 预留新模块 | 8080 | HTTP | `127.0.0.1` | 新模块按序占用，先更新本表 |
| **10300** | M07 `weknora-frontend` | 80 | HTTP | `0.0.0.0`（启用 T07 时） | WeKnora 原生页面；`FRONTEND_PORT=10300` |
| 10301 | M07 `weknora-app` | 8080 | HTTP | `127.0.0.1` | WeKnora API；`APP_PORT=10301` |
| 10302 | M07 `weknora-docreader` | 50051 | gRPC | `127.0.0.1`（可选） | 文档解析调试 |
| 10303 | M07 `weknora-postgres` | 5432 | PostgreSQL | `127.0.0.1` | WeKnora 自有库 |
| 10304 | M07 `weknora-redis` | 6379 | Redis | `127.0.0.1` | WeKnora 队列/缓存 |
| 10305–10306 | M07 `minio` profile（可选） | 9000 / 9001 | HTTP/S3 | `127.0.0.1` | 启用 WeKnora 独立对象存储时 |
| 10307–10308 | M07 `neo4j` profile（可选） | 7474 / 7687 | HTTP / Bolt | `127.0.0.1` | 知识图谱 |
| 10309–10310 | M07 `qdrant` profile（可选） | 6333 / 6334 | HTTP / gRPC | `127.0.0.1` | 向量库 |
| 10311–10312 | M07 `milvus` profile（可选） | 19530 / 9091 | gRPC / HTTP | `127.0.0.1` | 向量库 |
| 10313 | M07 `weaviate` profile（可选） | 8080 | HTTP | `127.0.0.1` | 向量库 |
| 10314–10315 | M07 `doris` profile（可选） | 8030 / 9030 | HTTP / MySQL | `127.0.0.1` | 分析库 |
| 10316 | M07 `searxng` profile（可选） | 8080 | HTTP | `127.0.0.1` | 联网搜索 |
| 10317 | M07 `dex` profile（可选） | 5556 | HTTP | `127.0.0.1` | 身份对接调试 |
| 10320 | M07 `langfuse` profile / O04 Langfuse | 3000 | HTTP | `127.0.0.1` | Langfuse Web（OSS 可选） |
| 10321–10324 | M07 `langfuse` 依赖 | 9000/9001/8123/9000 | S3/HTTP | 不映射 | Langfuse 内部 MinIO / ClickHouse |
| 10328 | M07 `mcp` profile（可选） | 8000 | HTTP/SSE | `127.0.0.1` | MCP 服务 |
| 10329 | M07 `odl-hybrid` profile（可选） | 5002 | HTTP | `127.0.0.1` | 文档解析增强 |
| 10401 | O02 `prometheus` | 9090 | HTTP | `127.0.0.1` | 指标与规则计算 |
| 10402 | O02 `loki` | 3100 | HTTP | `127.0.0.1` | 日志 |
| 10403 | O02 `tempo` | 3200 | HTTP | `127.0.0.1` | 链路 |
| 10404 | O02 `alertmanager` | 9093 | HTTP | `127.0.0.1` | 告警路由 |
| 10405 | O02 `grafana`（可选只读） | 3000 | HTTP | `127.0.0.1` | 不默认安装 |
| 10417 | O01 `otel-collector` gRPC | 4317 | OTLP gRPC | `127.0.0.1`（或采集网） | 遥测接入 |
| 10418 | O01 `otel-collector` HTTP | 4318 | OTLP HTTP | `127.0.0.1`（或采集网） | 遥测接入 |
| 10420 | O04 平台侧 `langfuse-web`（可选） | 3000 | HTTP | `127.0.0.1` | 与关联依赖配套；依赖端口不映射 |
| 10501–10504 | E01 / E02·E03 / E04 / E05 调试 | 按各角色 | HTTP | `127.0.0.1`（默认不发布） | 仅健康/指标调试；角色无入站业务端口 |
| 10600–10699 | 预留 | — | — | — | 新增组件前先登记，不临时占用 |

### 4.2 执行角色与外部出站端口（默认允许，不是宿主监听）

| 来源 | 目的 | 协议/端口 | 说明 |
|---|---|---|---|
| E01 运维 Worker | 受管目标 | SSH/SFTP 22；数据库原生端口（3306/5432/1433/6379 等） | 按区域/目标范围 |
| E02/E03 构建 Runner | Git、镜像仓库、包源、对象存储 | HTTPS 443；Git SSH 22；MinIO 9000/OSS 443 | 拉源码/基础镜像/依赖，推送制品 |
| E04 发布执行器 | 批准制品源、部署目标 | 制品源同构建；SSH 22、容器平台 API 443 或原生部署端口 | 仅短期委托/凭据 |
| E05 会话角色 | 人工访问目标、录像存储 | SSH/SFTP 22；后续 RDP 3389、VNC 5900、DB 原生端口；对象存储 9000/443 | 先验证 Web SSH |
| M06 统一模型出口 | 外部模型/本地模型 | HTTPS 443 / 私网端口 | 默认允许，经统一出口 |
| T00 渠道 | 邮件/IM/Webhook | SMTP 25/465/587；HTTPS 443 | 通知出站 |
| 所有容器 | DNS / NTP | 53 / UDP 123 | 时钟与解析 |

### 4.3 容器内端口复用与冲突处理

- 各模块容器内均监听 8080 **不会冲突**：每个容器有独立网络命名空间，服务名不同；网关按容器名转发。宿主上它们分别是 10201～10208，互不相同。
- WeKnora 容器内仍用 80/8080/50051/5432/6379，宿主统一改映射为 10300～10304；不要用上游默认的 `FRONTEND_PORT=80`、`APP_PORT=8080`。
- 若本机 10000～10699 中某个端口仍被占用：只改 **宿主端口环境变量**（如 `WEB_PORT`、`PLATFORM_PORT`、`POSTGRES_HOST_PORT`、`WEKNORA_FRONTEND_PORT`、`WEKNORA_APP_PORT`、`RABBITMQ_PORT`、`MINIO_PORT`、`PROMETHEUS_PORT` 等），**不要改容器内端口**，并把新端口登记回本表。
- 上线前用 `ss -ltnp` 或 `netstat -ano` 核对宿主监听清单：应只看到 10000（及启用 T07 时的 10300）；其余 10010～10504 仅绑 `127.0.0.1`。
- 端口与镜像/迁移/配置模板一起纳入 BOM 版本化，改端口同步更新健康检查与部署清单。

## 5. 最小引导配置与验证

- 引导环境变量（仅启动必需）：`WEB_PORT=10000`、`PLATFORM_PORT=10010`、`POSTGRES_HOST_PORT=10020`、`DB_PASSWORD`、根密钥（只读注入，不进业务库）、`ADMIN_USERNAME=admin`、`ADMIN_INITIAL_PASSWORD=RFAPDz6U*!7gtvlsImvCdA`；WeKnora 用 `FRONTEND_PORT=10300`、`APP_PORT=10301`。其余业务配置初始化后写数据库。
- 最小自检：
  1. `docker ps` 仅 `aiops-gateway`、`aiops-platform`、`aiops-postgres` 三个核心容器为 healthy。
  2. `curl -i http://127.0.0.1:10000/` 返回登录页；`curl -s http://127.0.0.1:10010/readyz` 返回就绪；`127.0.0.1:10020` 可连。
  3. 用 `admin` / 初始密码登录 → 被强制改密 → 改密成功后进入平台；再用初始密码登录失败。
  4. `ss -ltn` 核对宿主未占用 80/8080，且对外仅见 10000（启用 T07 时另见 10300）；127.0.0.1 的调试端口不算对外。
  5. 停掉 T07/其他模块/可观测容器，核心登录与授权仍可用。

## 6. 最小启动明确不启动

T01、T02 专业数据面、T05、T06、T08、T10、E01～E05、RabbitMQ、MinIO、Langfuse、Grafana、Neo4j、Qdrant、Milvus、Weaviate、Doris、SearXNG、Sandbox、MCP、OTA 终端侧能力、Kubernetes/Jenkins/AWX/JumpServer 等。需要时按上表档位逐项加装，不一次全起。
