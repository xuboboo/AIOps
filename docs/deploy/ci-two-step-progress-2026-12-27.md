# 持续集成两步走：当前落地记录（2026-12-27）

范围：第一步「登记真实 Git 仓库 → 选项参数化构建 → 按配置的服务器/账号/目录部署 → 推送外部制品仓库」与第二步「OTA 项目接口与自动化构建」的代码和单测已在本轮落地；真实 Docker 全栈联验尚未执行。

## 已完成（代码与单测层）

- **真实 Git 接入**：代码仓库可直接登记 HTTP(S) / SSH 地址；公开仓库、Token、用户名密码、SSH 私钥四种认证，私有 HTTP 仓库也可登记。凭据经平台 `credentials/reference` 绑定、`credentials/reveal` 按服务和引用读取，不进入仓库记录或日志。SSH 需要 SHA256 主机指纹；HTTPS 支持额外 CA。
  - `backend/internal/delivery/gitdirect.go`、`repositories.go`、`backend/internal/platform/vault.go`
  - `directRefs` 读取分支/Tag/提交；`directSource` 把单个提交的树打包为受限源码归档（上限 3000 文件 / 24 MiB 原文 / 5 MiB 归档）。当前每次读取在内存中克隆，无持久镜像/缓存，超大历史仓库尚未验收。
- **选项参数化构建**：流水线可定义 Jenkins 风格 String / Text / Boolean / Choice 参数（默认值、必填、选项、帮助）。手动构建填写并校验，构建入队保存 `inputs` 快照，重跑沿用；构建包生成 `AIOpsBuildParams map[string]string` 供代码读取。新增迁移 `delivery/014_real_source.sql`。
  - `backend/internal/delivery/protocol/recipe.go`、`builds.go`、`backend/cmd/build-runner/tree.go`
- **多文件 Go 构建**：内置 Git 来源的构建包进入 build-runner 的独立临时目录，使用 Linux/amd64 Go 1.26.12 编译指定主包（`target`），只允许标准库/仓库 vendor，不联网下载依赖；不保存编译日志。旧单文件仓库/适配器路径保留。
- **生产部署配置**：交付模块不再强制测试资产与 `publisher` 用户名；环境（部署环境）由配置人员选择服务器、拥有 `delivery` 用途的部署账号和绝对目录。流水线发布快照包含部署目录；SFTP 发布按所选目录写入 blobs 与指针并回读；保留权限、审批、写占用、回滚。实际写权限由目标机账号决定。
  - `backend/internal/delivery/releases.go`、`publish.go`、`pkg/controlledssh/publish.go`、`pkg/targetv1/target.go`
  - 目录默认值仍为 `/artifacts`（兼容旧环境）；禁止根目录与相对路径/`..`。
- **外部制品仓库**：项目内可配置 Nexus raw 或 Harbor OCI，使用平台托管凭据；制品页可「推送外部」。
  - Nexus raw：PUT 到 `<endpoint>/<target>/<prefix>/<artifact name>`，Basic 认证，带 `X-Checksum-SHA256`。
  - Harbor OCI：Registry v2 Bearer token 挑战、Blob 上传/回读、OCI image manifest（artifact type `application/vnd.aiops.artifact.v1`）写入/HEAD 回读。
  - 当前为**手动**从制品页触发推送，不随构建结束自动推送。
  - `backend/internal/delivery/artifact_repos.go`、`artifact_repos_test.go`
- **界面**：代码仓库表单可直接登记 URL/认证/CA/SSH 指纹；流水线编辑器可编辑选项参数与主包路径，手工构建表单渲染参数；项目与应用新增「部署环境」目录；制品页新增「外部制品仓库」配置和「推送外部」；发布表单显示环境目录与目录回读。
- **部署**：`compose.yaml` 的 delivery 服务增加 egress 网络以访问真实 Git/外部仓库；未改其它模块出站。

## 第二步（代码与单测层）

- **OTA 项目接口令牌**：项目内可创建/列出/吊销项目级自动化令牌（`ota.manage`），数据库只存哈希，明文只在创建响应中出现一次；支持 1–365 天有效期。新增迁移 `delivery/015_ota_project_api.sql`。
- **项目接口约定**：回调地址（经网关，`Authorization: Bearer <项目令牌>`，并带 `?project=<OTA 项目>`）：
  - `GET /hooks/delivery/ota-project/packages`：读取本项目版本与清单摘要；
  - `POST /hooks/delivery/ota-project/packages`：用已归档制品创建草稿版本；
  - `POST /hooks/delivery/ota-project/transition`：按 `package_id`、`digest`、`state` 推进 `verifying/frozen/published/stopped`；
  - `GET /hooks/delivery/ota-project/reports`：读取更新台账。
  令牌绑定 OTA 项目；跨项目返回相同 404/401，停用项目拒绝。创建 OTA 项目时可绑定一个代码项目，外部接口只能使用该代码项目的制品。
- **OTA 项目管理 API/UI**：`/api/delivery/v1/ota/{id}/tokens` GET/POST、`/ota/{id}/tokens/{token}` DELETE；OTA 页面「接口管理」新增自动化接口说明、令牌创建（只显示一次）与吊销。
- **自动化构建入口**：原生流水线现在也可配置 Webhook（push/tag）；移除 webhook 只允许 container 的限制，改用已验证的触发授权、HMAC 校验、重复事件幂等与项目范围检查。GitHub clone URL 与已登记的 HTTPS/SSH URL 用主机+仓库路径规范化比对。仍需给流水线启用「触发授权」并配置平台凭据引用。定时构建沿用既有机制。
- 网关路由：`backend/internal/delivery/module.json` 的 callbacks 增加三个 ota-project 回调路径。

## 本轮验证

- `go test ./... -count=1` 全部通过（含新增参数校验、真实 Git 读取/归档、Nexus raw/Harbor OCI 模拟服务推送测试、目录校验）。
- `go vet`（本轮涉及 Go 包）通过。
- `npm --prefix frontend run build`（`vue-tsc --noEmit` + vite build）通过。
- 在既有 `aiops/build-runner:1.1.0` 镜像（Linux / go1.26.12）中运行交叉编译的 build-runner 测试二进制，`TestNativeTree` 通过：多文件 Go 源码 + go.mod + 生成的参数 map 真实编译为 ELF。该测试发现并修复了 Go 会忽略 `os.TempDir` 根目录 go.mod 的问题（Go 自身的 TMPDIR 改为构建目录的子目录）。
- 已在本机隔离项目 `aiops-ci-verify` 用最新源码重建 18 个镜像并启动全栈：19 个长期服务 healthy、3 个 one-shot Exited(0)；真实 HTTP API 验证了首登改密、9 个模块 ready、OTA 项目令牌创建/使用/401/吊销，以及新迁移 014/015 生效；Chrome 打开 OTA「接口管理」新令牌界面并通过。发现并修复 OTA 项目令牌列表前端解析包错（接口返回 `{items}`，改为读取 `.items`）。详证见 [持续集成/OTA 本地隔离部署验证](evidence/ci-ota-local-verification-2026-12-27.md)。
- T09 全量验收与真实外部端点联验仍未完成。

## 尚未完成 / 后续

1. 第二步的 OTA 项目接口/令牌与原生自动触发已实现，并在隔离栈验证了令牌/项目接口；整套外部回调/Webhook 自动触发与原生构建联验、CI 构建成功后自动调用 OTA 项目接口仍未接线（可由 CI 脚本调用已提供的接口）。
2. 构建自动推外部仓库尚未接线；当前需在制品页手动选择外部仓库推送。
3. 构建日志仍不保存；外部依赖仅 vendor；容器构建仍需 BuildKit/bridge，compose 未提供。
4. 真实 Git 抓取 / SSH / HTTP 私有仓 / Harbor / Nexus 尚未做联网实测；需提供真实端点或在隔离环境搭建后验收。
5. 生产部署的资产授权、账号用途与目标机账号权限需要现场配置；本次只完成代码能力，不等于生产签收。
