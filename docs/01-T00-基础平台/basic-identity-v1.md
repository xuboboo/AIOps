# Platform 服务身份与凭据引用 v1

> **V1.1 回填口径（2026-12-23）**：按[用户决策覆盖记录 V1.1](../00-总体架构与公共契约/user-decisions-v1.1.md)执行——默认 Web 端口 HTTP 直出、不强制 443/SSL；内部 mTLS 为可选生产加固（开发默认 HTTP + 服务 Token/身份头）；出站首期默认允许；执行池首期同机逻辑隔离；Langfuse 不设额外限制；T07 底座为 WeKnora。本文与上述冲突的旧表述以本口径及覆盖记录为准。

基线 `4b665d0` 上的 basic 工作树增量。路径相对 `/api/v1`，请求 JSON。生产必须使用 TLS。除 `/tokens/authorize` 外均要求用户登录会话。

- 管理员 POST `/services` 提交 name、group UUID；GET `/services` 查 ID。PUT `/services/:id` 设置 enabled，停用吊销现有 Token，重新启用不恢复。
- GET `/services/:id/access` 或个人 GET `/access` 查询已有授权。POST `/tokens` 提交 name、service（个人省略）、permission、type、id、days（1–365）。201 返回 id、token，明文仅展示一次，禁止写入 URL、日志或持久化到浏览器。
- GET `/tokens` 查元数据，POST `/tokens/:id/rotate` 轮换但不延期，DELETE `/tokens/:id` 吊销，GET `/tokens/:id/usage` 查最近 100 次有效身份的授权判断。
- API Token 作为 Bearer 调用 POST `/tokens/authorize`，请求 `{"permission":"platform.group.read","resource":{"type":"group","id":"资源 ID"}}`。模块按实际操作确定资源，仅 200 且 allow=true 放行，记录 subject 和 request_id。401 身份无效，403 范围不符或撤权；超时或异常拒绝。每次复核，不缓存允许结果。
- 管理员 POST `/credentials` 提交 name、group、kind（password/key/certificate）、secret、days（1–3650）。同名同组同类型为轮换。GET `/credentials` 只返回元数据。组成员用会话 POST `/credentials/:id/reference`，仅返回 reference；退组或过期拒绝。引用不是可转交的授权，使用时必须重新检查。业务表只保存引用，禁止跨 schema 查询。

复验：`./deploy/basic/test.ps1` 隔离库验证轮换、过期、撤权、加密、恢复和错误密钥；`npm --prefix frontend run type-check`；`./deploy/basic/local.ps1`；`./deploy/basic/smoke.ps1 -Password (Read-Host -AsSecureString)`。上述 B07 本地测试已通过，未覆盖跨模块联调。单独备份 `.bootstrap/vault_key`，不得随数据库或源码分发。

## 受控连接凭据租约
内部 mTLS + 用户 Bearer，POST `/internal/platform/v1/connections/{lease,renew,use,revoke}`，传 connection_id 和 consumer，除首次签发外另传 lease。须具备 `<module>.connection.use` 精确连接权限及有效引用。租约仅返回一次，数据库保存摘要，60 秒有效，续期上限为首次签发后 5 分钟。每次重新核验用户、服务、证书、凭据版本和组授权。use 仅执行已审批目标的 TLS 健康操作，不提供登录密码或主机执行能力。无权、失效或过期返回 403。
