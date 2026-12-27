# B08 连接管理：接入与验收

> **V1.1 回填口径（2026-12-23）**：按[用户决策覆盖记录 V1.1](../00-总体架构与公共契约/user-decisions-v1.1.md)执行——默认 Web 端口 HTTP 直出、不强制 443/SSL；内部 mTLS 为可选生产加固（开发默认 HTTP + 服务 Token/身份头）；出站首期默认允许；执行池首期同机逻辑隔离；Langfuse 不设额外限制；T07 底座为 WeKnora。本文与上述冲突的旧表述以本口径及覆盖记录为准。

五类连接的功能边界见 [Basic V1.0 第三节](basic-v1.md)。以下为扩展验收目标，不代表全部连接器已上线。

|类别|最小联验场景|
|---|---|
|存储服务|同一对象存储分别授权 T04 制品与 T07 附件，跨空间访问拒绝；镜像连接仅展示授权仓库|
|模型服务|同一供应商下分配两个模型，单库更换引用不影响其他库；停用、撤权时拒绝调用且无备用模型外发|
|消息通知|测试发送到指定测试渠道；T04 和 T05 复用同一连接，各自规则互不影响，审计中不含机器人密钥|
|可观测服务|内置服务只登记一次；授权引用不扩大资源范围，按 [T09-14](../10-T09-全平台集成与验收/T09-integration.md) 验证|
|其他连接|先验证下述 PostgreSQL 基线。Git 服务连接不自动赋予全部代码库权限|

逐类核对凭据选择与授权就地创建、引用列表、变更影响、停用、撤权、删除保护和审计。记录未接入或未验证项，不用单一 PostgreSQL 测试代替其他产品验收。

## PostgreSQL 数据源试点

1. 在安全与审计 → 凭据管理创建 password 凭据。使用目标库专用最小权限账号，记录凭据 ID。连接管理者须具备连接管理权限并属于相应凭据授权组。
2. 部署方审核目标域名、端口、数据库、登录名和签发服务器证书的 CA。使用数据库所有者通过参数绑定执行以下模板，不接受浏览器传入的 DSN。CA 为公开 PEM 证书，不含私钥。每个目标绑定指定凭据，禁止复用平台运行账号。

```sql
INSERT INTO platform.connection_target(name,host,port,dbname,login,credential_id,ca_pem)
VALUES ($1,$2,$3,$4,$5,$6,$7);
```

3. 连接管理 → 其他连接 → PostgreSQL，选择已批准目标并新增连接。测试只执行 TLS 连接与 Ping，校验主机名和证书链，5 秒超时，不执行自定义查询。状态是上次手动测试结果，不代表持续可用。更换目标或轮换凭据后重新测试。
4. 在引用方登记模块及资源标识。PUT `/api/v1/connections/:id/references` 请求 `{"consumer":"delivery/project-1","attached":true}`。重复登记不会新增记录。停用后不能测试或新增引用；业务停止使用后可将 attached 设为 false 解除登记。存在引用时删除返回 409。登记仅记录依赖，不授予凭据权限，也不会自动发现未登记的依赖。
5. 部署方可将目标 enabled 设为 false，停止所有关联连接的新测试。删除连接不会删除目标或凭据。

复验：仓库根目录 PowerShell 7 运行 `./deploy/basic/test.ps1`。TestBasicAccess/PostgresTLS 使用独立临时库和短期回环证书，覆盖真实 TLS Ping、轮换后状态失效、停用、引用权限与删除保护。测试不会为实际实例添加目标。

## HTTPS 健康端点

对象存储、模型服务、消息渠道分别设置 provider 为 storage、model、message。部署方为 connection_target 指定 name、provider、host、port、health_path、credential_id 和 ca_pem。仅使用专用 key 类型凭据；该目标必须支持 Bearer 鉴权的只读 GET。使用可信 CA 和主机名验证，禁止重定向。只有 2xx 表示检查通过。不代表已验证对象读写、模型推理或实际消息投递。无此端点的服务需另接适配器。

## 模块按 ID 解析与探测（T00 第一阶段）

仅内部 8443：mTLS + 用户 Bearer。POST `/internal/platform/v1/connections/resolve` 或 `/internal/platform/v1/connections/probe`，JSON 示例 `{"connection_id":"c8322d8c-9980-496b-9b4f-4cb0d25a4f55","consumer":"delivery/project-1"}`。consumer 必须以实际服务模块 ID 加 `/` 开头且已精确登记。权限目录分别声明 `<module>.connection.resolve`、`<module>.connection.probe`，绑定资源 `connection` + 连接 UUID。用户、服务、精确授权必须同时属于凭据组。停用、解除引用、权限不足均为 403。

200 返回 subject、service_id、request_id、connection_id、name、provider、credential_version、healthy。resolve 不解密；healthy 为 null 表示没有当前版本的结果。probe 仅对审批目标执行健康检查，失败返回 healthy=false。两者均不返回密钥、地址或 DSN，不提供业务查询或租约。`TestJobTLS` 验证真实 PostgreSQL TLS、分权、状态失效和撤销。
