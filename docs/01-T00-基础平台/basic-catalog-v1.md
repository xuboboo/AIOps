# T00 模块目录与正式授权契约 v1

> **V1.1 回填口径（2026-12-23）**：按[用户决策覆盖记录 V1.1](../00-总体架构与公共契约/user-decisions-v1.1.md)执行——默认 Web 端口 HTTP 直出、不强制 443/SSL；内部 mTLS 为可选生产加固（开发默认 HTTP + 服务 Token/身份头）；出站首期默认允许；执行池首期同机逻辑隔离；Langfuse 不设额外限制；T07 底座为 WeKnora。本文与上述冲突的旧表述以本口径及覆盖记录为准。

## 目录版本

Platform 使用 PostgreSQL `module_catalog` 保存完整模块快照，`active_module_catalog` 提供当前版本，`active_permission` 提供基础权限和当前清单权限。部署管理员在发布包中运行：

```powershell
python deploy/basic/publish-catalog.py deploy/basic/catalog/modules.json --expected 1 --allow-empty --check
```

真正发布时去掉 `--check`。脚本先按 `scripts/check-modules.py` 校验所有清单，再调用数据库发布函数。版本不匹配返回失败，非法清单不覆盖旧版本。重复快照不生成新版本。删除的权限会从自定义角色中移除，已有对应 Token 吊销，重新导入不会恢复旧授权。Platform 运行账号不能写目录表。

当前接口 `GET /api/v1/permissions`、角色编辑、用户授权决策、Token 授权均读取数据库目录。网关不再发布 `/modules.json`，管理页面从 `GET /api/v1/module-catalog` 读取版本快照。

## 正式授权路径

业务模块通过 `POST https://platform:8443/internal/platform/v1/authorize`，携带 mTLS 客户端证书和用户 Bearer。权限命名为 module.type.action。服务与用户必须在同一有效组具备目标权限。

当前代码已完成 Token 和资源三元组校验。生产正式接入还需要在内部网络代理层绑定服务身份 mTLS，并将 mTLS 身份映射到服务账号。Platform 当前不会相信客户端自报的服务名或资源归属。

## 归属组有效性

`POST https://platform:8443/internal/platform/v1/groups/validate` 携带 mTLS 客户端证书、用户 Bearer 和 `{"group_id":"..."}`。服务范围与用户成员资格同时满足返回 200，否则 404。业务归属由资源模块复核。

## 创建者立即可读

当前 Platform 没有服务器创建接口，服务器表和资源归属属于 Asset 模块。因此这条行为由 Asset 的创建事务实现，Platform 提供校验和授权决策。验收条件如下：

1. 创建请求的主体必须是当前用户，不能使用客户端传入的其他用户作为创建者。
2. 创建事务确定 `group_id`，并校验该组存在。
3. 资源写入时绑定这一组；必须能由有效组角色在授权范围内覆盖新资源的 `asset.server.read`。归属本身不授予读权。
4. 创建者须已是该组成员并有建档权限。不满足条件或无法保证首次读取时拒绝创建；不得自动入组、给个人补权或以创建者身份绕过授权。
5. 创建成功后的首次读取使用同一用户、同一资源 ID 通过 Platform 授权，立即返回允许。其他组没有该资源授权时仍拒绝。

这意味着“新建服务器后，创建者立即可读”是规范要求，但在 Asset 尚未交付服务器创建接口前，T00 只能提供公共校验和授权契约，不能宣称已完成 Asset 行为验收。

## 资源接口（第一阶段开发版）

同一 mTLS 入口，POST `/internal/platform/v1/resources/{op}`，需要用户 Bearer。不得从外部网关转发证书指纹。旧 8080 内部路径已撤下。

- prepare、confirm、cancel、retire：`{"resource_type":"server","resource_id":"资源 UUID","group_id":"组 UUID"}`。prepare 前需给组本身绑定 `asset.server.create`，管理员预置权限仅为 `asset.server.read` 的角色 `initial:asset.server.read`。15 分钟内由原用户经原服务确认，确认事务内建立读取绑定。取消或删除后 ID 不可复用。删除要求该资源的 `asset.server.delete`。业务模块必须在确认后才对外宣告创建成功。
- joint、batch：`{"items":[{"permission":"asset.server.read","resource_type":"server","resource_id":"资源 UUID"}]}`，1–500 项。joint 只在存在共同授权组时返回 200 + allow；batch 按顺序返回 decisions，不能代替联合授权。
- `service_group_scope` 由部署管理员维护附加范围；账号默认组仍有效。服务资格不授予用户权限。当前需显式预置策略，自动移交和超时回收尚未验收。

## 资源移交与超时回收

`POST /internal/platform/v1/resources/transfer`（8443 mTLS + 用户 Bearer）：传 `resource_type`、`resource_id`、`group_id`（原组）、`target_group_id`（目标组）。仅登记服务可移交 active 资源。用户与服务均须属于两组；原组须有该资源的 `<module>.<type>.transfer`，目标组须有该组的 `<module>.<type>.create`。事务内撤销原组对本资源的全部绑定、保留其他组独立绑定、为目标组添加预置单项读取角色并变更归属。200 返回 state=active；权限或原组不匹配 403，状态冲突或目标组与原组相同 409。不是跨组联合使用授权。

pending 超过 15 分钟不可确认。巡检每 5 秒按批次最多处理 100 条，跳过其他副本已锁记录，转为 retired 并记录 resource.expire。ID 不复用。机器令牌保留主组范围，和用户一样排除 pending、retired 资源。

## 初始读取策略与附加组（管理员）

升级先由库所有者在 platform schema 执行 `deploy/basic/p0.sql`。管理界面：服务账号与 Token → 附加组 / 资源初始读取策略。

- `GET /api/v1/initial-policies` 列出目录同时声明 create 与 read 的资源（读取权限键最长 72 字符）。`PUT /api/v1/initial-policies` 示例 `{"permission":"asset.server.read","enabled":true}`。启用后确认、移交会给归属组绑定单项读取角色。停用后新确认和移交返回 403，不删除历史绑定。`initial:` 前缀由平台管理，禁止普通角色编辑接口修改。
- `GET /api/v1/services` 返回主组 group_id 和附加组 extra_groups。`PUT /api/v1/services/:id/groups/:group` 提交 `{"attached":true}` 添加或 false 移除，重复操作 204；不能修改主组，停用服务只能解绑。仅改变 mTLS 服务的组范围，不授予用户资源权限、不扩大机器 Token 主组范围。移除后下一次组校验即生效。
- 验证：`deploy/basic/test.ps1` 的 TestBasicAccess 与 TestJobTLS。运行账号可查询附加组，仅可通过受控函数变更。
