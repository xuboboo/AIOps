# 后台委托授权与动态资源授权契约 v1

> **V1.1 回填口径（2026-12-23）**：按[用户决策覆盖记录 V1.1](../00-总体架构与公共契约/user-decisions-v1.1.md)执行——默认 Web 端口 HTTP 直出、不强制 443/SSL；内部 mTLS 为可选生产加固（开发默认 HTTP + 服务 Token/身份头）；出站首期默认允许；执行池首期同机逻辑隔离；Langfuse 不设额外限制；T07 底座为 WeKnora。本文与上述冲突的旧表述以本口径及覆盖记录为准。

## 目标

后台任务必须保留发起用户，又必须在排队后执行前重新检查当前授权。模块服务身份只代表调用模块，不能自行扩展用户权限。

## 委托对象

Platform 为每次后台执行建立不可变委托记录，至少包含 `delegation_id`、`module`、`service_id`、`subject_user_id`、`job_id`、`permission`、`resource_type`、`resource_ids` 或受控范围、`issued_at`、`expires_at`、`request_id` 和 `revoked_at`。提交者、服务身份、权限和资源范围由认证上下文和已登记模块确定，不能由客户端自报覆盖。

接口概览（字段以下文部署契约为准）：

- `POST /internal/platform/v1/delegations` 创建委托，要求用户 Bearer 和已认证模块服务身份。
- `POST /internal/platform/v1/delegations/{delegation_id}/authorize` 执行前重新鉴权，提交真实资源 ID、权限和 job ID。
- `POST /internal/platform/v1/delegations/{delegation_id}/revoke` 撤销委托。

成功返回 `allow`、`subject`、`service_id`、`delegation_id`、`request_id` 和过期时间。每次执行都必须传真实资源 ID。Platform 检查委托仍有效、用户仍启用、服务身份仍启用、模块仍启用、权限仍存在且当前组授权仍有效。

## 动态资源规则

不允许以 `resource_id=*` 代替授权。动态资源必须先登记资源类型，调用方提交真实 ID，业务模块按自身数据复核资源存在和归属组，Platform 按授权上下文核验组权限。批量操作使用显式资源集合或受控范围，范围必须具备上限、过期时间和可审计标识。客户端不能提交归属组作为授权依据。

错误使用 401、403、404、409、503，返回统一错误结构并带 `request_id`。撤权、用户禁用、委托过期和服务身份吊销在下一次执行前立即生效。

## 验收

覆盖排队期间撤权后拒绝、过期拒绝、用户禁用拒绝、服务身份吊销拒绝、跨组资源拒绝、伪造资源归属拒绝、重复委托幂等和审计链完整性。秘密值不能进入委托记录、审计、队列或日志。

## 当前实现与部署

T00 已通过隔离 PostgreSQL 及双向 TLS 测试，尚未发布正式模块目录和证书。部署先执行 deploy/basic/p0.sql（search_path=platform），旧委托缺少 manifest，须使用新作业重新提交。授权以 manifest 为准，不使用兼容旧表的首项字段。服务账号名等于模块 ID，账号所属组须包含用户并绑定每项精确授权。服务账号允许默认组及 service_group_scope 附加组，委托只绑定一个共同授权组，原会话自然过期不撤销委托，关闭会话族后拒绝；更换签发证书需重新提交。管理员登记客户端证书 DER 的小写 SHA-256 十六进制指纹。T09 在 deploy/basic/.bootstrap 提供 job_ca、job_cert、job_key（PEM），使用 compose.yaml + compose.jobs.yaml，服务端证书 SAN 包含 platform。无 CA 不开启作业入口。旧 HTTP 8080 不再接收委托，不能以服务 Token 或指纹头代替证书。

### POST https://platform:8443/internal/platform/v1/delegations

创建使用模块 mTLS + 用户 Bearer，示例（权限须先正式发布）：

```json
{"job_id":"job-1","template_version":"v3","expires_seconds":3600,"items":[
 {"permission":"automation.template.execute","resource_type":"template","resource_id":"t1"},
 {"permission":"automation.host.execute","resource_type":"host","resource_id":"h1"},
 {"permission":"automation.host.execute","resource_type":"host","resource_id":"h2"}]}
```

最多 1000 项，TTL 默认 3600 秒，上限 86400。201 返回 delegation_id，原请求重试 200，冲突 409。后续路径相对上述地址：

- `/{id}/authorize`：原服务 mTLS，提交 job_id、template_version、完整 items，顺序不敏感。
- `/{id}/tokens`：同上并加 audience（下游服务账号名称）、target（items 中一个完整对象，permission 即用途）。返回 token、expires_at，最长 60 秒，数据库仅存摘要。每项单独申请。
- `/{id}/tokens/verify`：下游使用自身 mTLS 和收到的资源 Bearer，传 job_id、template_version、target。必须从实际操作构造 target，核对返回的 service_id 与上游认证身份，且仅在 200 且 allow=true 时放行。不可缓存。Token 在有效期内可重复在线核验，不替代业务防重。
- `/{id}/revoke`：原服务 mTLS，无请求体，204。整单及所有关联 Token 失效。成功事件写 platform_business_audit。拒绝、超时或不可用均不执行。

## T00 / T03 多资源作业约定

- 创建：沿用上述创建路径，一个 job_id 对应一个 delegation_id。请求携带 job_id、template_version 和完整 items[]；每项为 permission、resource_type、resource_id，使用正式目录和真实 ID。T03 必须提交一条模板及每台目标主机的明细，不拆 job_id。发起人和服务由认证上下文确定。T00 按当前用户权限、模块目录、服务范围和组约束逐项取交集，任一失败整单拒绝。相同主体、服务和相同内容重试返回原委托，不续期；同一作业更换版本或目标返回 409，须重新提交新作业。
- 执行：队列仅传作业、委托和追踪标识。T03 从业务记录还原版本及完整目标，复核审批、真实归属和资源状态；调用 authorize 提交 job_id、template_version、完整 items。T00 与不可变明细作集合全等比对并重新核验全部当前权限、主体、服务、模块及有效期。少报、替换、撤权、过期或鉴权不可用均不得启动。重试也必须重新鉴权。
- 供给：正式服务身份由 T00 绑定经验证的 mTLS 证书，T09 配合部署及轮换。服务认证本身不授予业务资源权限。需要下游调用时，执行器以该身份在整单复核通过后向 T00 按需申请短时资源 Token，限定 service_id、delegation_id、job_id、目标服务、用途及单个权限/类型/ID，期限不超过委托。仅经受保护连接交给执行器内存，不保存用户 Bearer，不预配每台主机长期 Token，不使用通配符。下游每次使用在线核验绑定与当前授权；撤销后拒绝，过期重新鉴权申请。T00 负责签发、吊销、审计；B07 主机登录凭据另走受控引用，不作为资源 Token 返回。
- 联验：模板加两台授权主机通过；一台无权整单拒绝；排队撤权后不启动；模板版本或目标变化拒绝；主机 A 的 Token 不可用于 B、其他作业或其他服务；委托撤销后已签发 Token 拒绝。审计关联 request_id、job_id、delegation_id，不记录秘密。

## B07 后台连接租约（V1 开发基线）

内部 mTLS：`POST /internal/platform/v1/delegations/{id}/connections/{lease|renew|use|revoke}`。使用签发委托的服务证书，不传 Authorization。创建委托时清单必须包含 `模块ID.connection.use`、类型 `connection` 和连接 UUID。每次调用通过 live_job 复核原用户、会话、服务、绑定组以及清单全部权限；凭据所属组须与委托组一致。

请求传 `connection_id` 和已登记的 `consumer`（例如 `automation/report`）；首次 lease 返回 `lease`，其余请求带回该值。租约仅存摘要，绑定服务证书、委托、用户、连接、消费引用和凭据版本。单次 60 秒，累计最多 5 分钟，不超过委托和凭据到期时间。用户租约不可混用。身份不符 401，范围不符 403，读取失败 503。

仅支持 PostgreSQL 固定读取当前数据库大小，use 返回 `database_bytes`，不接收 SQL 或 DSN，不返回密码。不是主机作业执行接口。`deploy/basic/test.ps1` 的 TestJobTLS 覆盖真实 TLS 读取、清单遗漏、用户与后台租约隔离、撤销主机权限、凭据轮换、撤销委托及按委托查询审计。
