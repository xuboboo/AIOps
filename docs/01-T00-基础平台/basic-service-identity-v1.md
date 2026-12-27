# 服务身份与 mTLS 契约 v1

> **V1.1 回填口径（2026-12-23）**：按[用户决策覆盖记录 V1.1](../00-总体架构与公共契约/user-decisions-v1.1.md)执行——默认 Web 端口 HTTP 直出、不强制 443/SSL；内部 mTLS 为可选生产加固（开发默认 HTTP + 服务 Token/身份头）；出站首期默认允许；执行池首期同机逻辑隔离；Langfuse 不设额外限制；T07 底座为 WeKnora。本文与上述冲突的旧表述以本口径及覆盖记录为准。

## 身份类型

- 用户身份：Platform 登录会话和 Bearer 访问令牌。
- 模块服务身份：模块到 Platform 的服务调用身份，绑定稳定 `service_id`、模块命名空间和权限目录。
- 非用户采集身份：Prometheus Remote Write、服务发现等机器身份，独立于用户和模块服务身份，绑定用途、资源范围、过期时间和轮换策略。

## mTLS 绑定

正式环境要求双向 TLS。Platform 根据受信 CA、证书有效期、吊销状态和 SAN/URI 映射得到 `service_id`，拒绝客户端自报服务身份头。证书轮换不改变稳定 service_id，吊销和模块停用必须即时拒绝新请求。网关向内部服务传递受信认证上下文，并移除外部同名头。

接口：`GET /internal/platform/v1/service-identities/{service_id}` 查询非秘密元数据，`POST /internal/platform/v1/service-identities/{service_id}/credentials/rotate` 轮换绑定凭据，具体证书签发由部署和 T09 负责。

## 验收

覆盖合法证书、错误 SAN、未知 CA、过期证书、吊销证书、停用模块、伪造身份头、用户 Bearer 与服务 mTLS 同时存在时的主体绑定。服务身份不能读取用户或其他模块的凭据明文。

## 当前实现边界

内部 API 统一直连 https://platform:8443，绑定经 CA 验证的客户端证书 DER SHA-256 小写指纹，绝不接受客户端自报指纹。管理员通过 /api/v1/service-identities 管理绑定。客户端证书必须且只能有一个 URI SAN `spiffe://aiops.local/module/<模块ID>`，与登记指纹对应的服务名完全一致；旧证书须先换发。轮换使用下述管理员接口。T09 配置 compose.jobs.yaml 证书和外部 HTTPS。


## 管理员操作（当前实现）

- `GET /api/v1/service-identities` 查询当前绑定。首次 `PUT /api/v1/service-identities/:id` 提交 `cert_fingerprint`（证书 DER 的 SHA-256 小写 64 位十六进制）、`expires_at`（必填 RFC3339），可选 `cert_subject`、`not_before`。仅启用的服务可登记，证书须已生效。不要上传私钥。
- 同路径 PUT 轮换，另传 `previous_fingerprint`，必须与当前 `active` 指纹一致。同一 `service_id` 允许 `active + pending` 两个指纹并存：新证书先登记为 `pending` 并预分发到全部副本、Worker 与 Runner，核验各节点均可用后切换为 `active`，旧证书进入 `grace_until` 重叠窗口；窗口到期自动失效，窗口内不得再次轮换。重叠期上限由部署管理员按服务签署并入库（默认 30 分钟，超时需显式审批），与 [T00 收敛评审台账](T00-v1-review.md)「证书轮换可重叠」口径一致。已使用过的指纹不得重新绑定。历史从本次迁移时存量绑定开始记录。
- 轮换期间的在途委托与短时票据：旧证书绑定的新委托不再签发；已签发委托、资源 Token 与连接租约按原到期时间自然失效，不得静默重放，业务方须在切换完成后按 [委托契约](basic-delegation-v1.md) 重新提交。轮换事件写审计，记录服务、旧新指纹、切换时间与重叠窗口。
- `DELETE /api/v1/service-identities/:id?previous_fingerprint=<当前指纹>` 吊销。重新启用须携带被吊销指纹并换新证书。成功 204；旧版本冲突或指纹已占用 409。吊销后旧证书立即失效；重叠窗口结束后旧证书立即失效，旧签发证书绑定的委托和旧目标证书绑定的票据失效，业务方应重新鉴权，不要自动重复执行。
- 升级先应用 `deploy/basic/p0.sql`，再部署新服务。测试：`deploy/basic/test.ps1` 的 TestBasicAccess、TestJobTLS。
