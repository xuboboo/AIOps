# 基础底座实现计划 V1.1

> 状态：实施计划（对应 [Basic V1.0 实施计划](basic-v1-plan.md) 的公共底座部分）。依据 [用户决策覆盖记录 V1.1](../00-总体架构与公共契约/user-decisions-v1.1.md)、[模块接入规范 v1](../00-总体架构与公共契约/module-contract-v1.md)、[统一业务审计接收契约 v1](basic-business-audit-v1.md) 与 [T00 模块目录与正式授权契约 v1](basic-catalog-v1.md)。

## 1. 实现范围

### 1.1 纳入范围

支撑后续功能的基础结构与公共能力：契约与统一错误模型、运行配置入库与版本、模块清单校验与目录快照、本地身份/会话与服务身份、按组授权决策与联合授权、审计接收与事件 outbox、内部 HTTP 入口与健康探针、离线验证套件。

### 1.2 排除范围

T01–T10 上层业务功能与页面；AD/LDAP/OIDC/CAS 外部身份源；mTLS 证书签发与轮换（只预留可选生产加固接口）；凭据加密托管与连接租约；后台任务、执行节点与备份恢复；统一前端与 Compose 部署编排。

### 1.3 运行基线

- 遵循 V1.1 D-01：开发默认 HTTP 直出，服务身份走 HTTP + 服务 Token/身份头，mTLS 为可选生产加固。
- 遵循配置集中管理：运行配置变量全部入库，禁止 `.env` 与节点级环境变量覆盖；仅首次建库与解密所需最小引导信息由调用方显式传入。
- 遵循 B01：单实例、单组织、多用户组、多角色、细粒度资源授权；空库可重复初始化，不迁移旧数据、不兼容旧接口。
- 遵循 [技术栈复审](../00-总体架构与公共契约/stack-review-v1.md)：平台后台使用 **Go**；本地运行基线仅用 Go 标准库 + 内存事务型 `Store`，持久化接口收口，生产替换为 PostgreSQL。

## 2. 模块划分与职责

| 模块 | 文件 | 职责 | 关键接口 / 数据结构 |
|---|---|---|---|
| 契约模型 | `foundation/contracts.py` | 冻结数据结构与 JSON 序列化 | `ResourceRef`、`Grant`、`User`、`Session`、`ServiceIdentity`、`ModuleManifest`、`ConfigEntry`、`AuthzRequest`、`AuthzDecision`、`AuditEvent`、`EventEnvelope` |
| 统一错误 | `foundation/errors.py` | 状态码与统一错误响应 | `FoundationError(status, code, message, request_id)` → `{code,message,request_id}`；400/401/403/404/409/503 |
| 持久化基线 | `foundation/store.go` | 事务型内存 `Store`（逻辑对应 `platform` schema），生产替换 PostgreSQL | `Store.View`、`Store.Update`、`NewStore` |
| 配置中心 | `foundation/config.go` | 配置全量入库、版本递增、差异与回滚、幂等默认写入 | `ConfigStore.BootstrapDefaults/Set/Get/Diff/Rollback/Refresh`；`ConfigEntry` |
| 模块目录 | `foundation/manifest.go` | `module.json` 校验、按 `id` 幂等同步、冲突拒绝、原子快照发布 | `ManifestCatalog.Validate/Sync/Snapshot/PermissionExists`；`Manifest` |
| 身份服务 | `foundation/identity.go` | 初始管理员与首登强制改密、PBKDF2 口令、失败限制、会话签发/吊销、服务身份 Token | `IdentityService.BootstrapAdmin/Login/ChangePassword/CreateUser/DisableUser/AuthenticateSession/IssueServiceToken/AuthenticateService` |
| 授权决策 | `foundation/authz.go` | 仅按组授权；单条授权同时覆盖动作与资源范围；联合授权同组覆盖全部 items；不缓存允许结果 | `AuthorizationService.CreateGroup/AddMember/Grant/Revoke/Authorize/JointAuthorize/BatchAuthorize`；`AuthzRequest`/`AuthzDecision` |
| 审计接收 | `foundation/audit.go` | `event_id` 幂等、冲突 409、`actor`/`module`/`service_id`/`request_id` 由受信上下文覆盖、`diff` 严格校验与脱敏、按 `request_id` 查询 | `AuditService.Ingest/Query`；`AuditEvent` |
| 事件总线 | `foundation/events.go` | `<id>.<资源>.<动作>.v1` 信封、outbox 落库、按 `event_id` 消费去重 | `EventBus.Publish/Consume`；`EventEnvelope` |
| HTTP 入口 | `foundation/server.go`、`foundation/cmd/foundation/main.go` | 网关式清除伪造身份头、生成/透传 `request_id`、暴露内部 API 与探针及 CLI 入口 | `GET /healthz`、`GET /readyz`、`POST /internal/platform/v1/authorize`、`POST /internal/platform/v1/resources/joint`、`POST /internal/platform/v1/audit/events`、`GET /internal/platform/v1/audit/events?request_id=` |
| 验证套件 | `foundation/foundation_test.go` | 契约与验收场景回归 | `go test ./...` |

## 3. 关键接口与数据结构

### 3.1 清单与目录

`module.json` 必含 `contractVersion`、`id`、`service`、`port`、`permissions`、`menu`、`dependencies`；`service` 必须等于 `id`，`id` 为稳定小写标识。由 `id` 派生 API 前缀 `/api/<id>/v1/`、页面前缀 `/<id>/`、权限 `<id>.<资源>.<动作>` 与数据库 schema。按 `id` 幂等同步，未知版本/重复键/跨模块覆盖整批拒绝且保留上一版快照；删除的权限停用且不随重新导入复活。

### 3.2 授权决策

`POST /internal/platform/v1/authorize` 请求 `{"permission":"delivery.release.read","resource":{"type":"release","id":"r1"}}`，返回 `{"allow":true,"subject":"u1","request_id":"r1"}`。普通用户仅通过组获得权限，禁止个人直授；同一条授权必须同时允许该操作并覆盖目标资源；禁止 `resource_id=*`；资源归属由业务模块复核。撤权后原会话立即失效，不缓存允许结果。

`POST /internal/platform/v1/resources/joint` 请求 `{"items":[{"permission":"...","resource_type":"...","resource_id":"..."}]}`（1–500 项），仅当存在同一有效组同时覆盖全部权限与资源时返回 `allow=true`；`batch` 按顺序返回逐项决策，不代替联合授权。

### 3.3 审计接收

`POST /internal/platform/v1/audit/events` 提交 `event_id`、`action`、`result`、`resource`、`occurred_at`、`diff`；`module`、`service_id`、`actor`、`delegation_id`、`request_id` 由 Platform 从认证上下文生成或校验，不信任请求体自报。`diff` 缺省 `{}`，至多 256 字节 JSON 对象，仅允许 `added`/`updated`/`removed` 三个无符号 32 位整数字段。相同 `event_id` 重复提交幂等，内容不同返回 409；敏感字段脱敏后落库。

### 3.4 错误与探针

统一错误 `{"code":"<module>.<resource>.<reason>","message":"...","request_id":"..."}`；缺少或无效身份 401，权限不足 403，不可见资源 404，版本冲突 409，授权服务不可用 503，参数非法 400。`GET /healthz` 表示进程存活，`GET /readyz` 检查必需依赖与迁移版本，未就绪 503。

## 4. 依赖关系

```
contracts / errors
        │
      store
        │
 ┌──────┼────────┐
config  manifest identity
                │   │
                └───┼──> authz
                    └──> audit
                    events
                       │
                     server
                       │
                     tests
```

`authz` 依赖 `identity`（主体启用、会话有效）与 `manifest`（权限存在、模块启用）；`audit` 依赖 `identity`（服务身份）与 `manifest`（模块归属）；`server` 聚合所有服务。无循环依赖，业务模块不反向进入 foundation。

## 5. 实现顺序与验证

| 批次 | 内容 | 验证 |
|---|---|---|
| 1 | `contracts.go`、`errors.go`、`store.go` | `go build ./...` 通过、空库幂等初始化 |
| 2 | `config.go`、`manifest.go` | 配置版本与回滚、清单幂等与非法拒绝 |
| 3 | `identity.go`、`authz.go` | 首登强制改密、失败限制、撤权即时生效、联合授权 |
| 4 | `audit.go`、`events.go`、`server.go`、`foundation_test.go` | 单元测试、启动冒烟、文档包校验 |

全量验证命令：

```
go build ./...
go test ./...
go run ./cmd/foundation --smoke
python .workbuddy/update_sums.py
python .workbuddy/verify_docs.py
```
