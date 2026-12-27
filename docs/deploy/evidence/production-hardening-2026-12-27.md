# 生产加固验证记录（2026-12-27）

范围：平台备份/隔离恢复、跨模块写/读占用与 unknown 双人收口、compose+BOM 生产入口。测试都在本机隔离 Docker 项目完成，不是客户生产环境或 V1.1 T09 签收。

> 环境：Windows 11，Docker Desktop 29.8.0，临时隔离项目 `aiops-occ*` / `aiops-restore-*` / `aiops-occ2`。所有测试容器和测试数据在验证后清理；生产 `aiops` 项目/默认 `.local/aiops` 未被用于破坏性测试。

## 1. 写/读占用与 unknown 收口

### 1.1 实现

- 新迁移 `platform/migrations/013_occupancy.sql`、`014_unknown_status_default.sql`：`occupancies`、`occupancy_scope`、`unknown_reviews`。`
  - 写占用在规范化 scope 上独占（`active` 或 `unknown` 都阻止新写/读），读占用可并行，但写者与任何活动的读/写冲突。
  - 租约 30–3600 秒；续约递增 `generation`；租约过期不自动释放，后台 sweeper 将其置为 `unknown`（`lease_expired`），直到双人复核。
  - 管理员可列未知事项、提交提案；提交人不得复核自己的提案（403 `second_person_required`）；第二名管理员通过后，同一 `module + job_id` 的占用改为 `released`（`verified_closed`），对应 `dispatch` 的 `unknown` 状态改为 `verified_closed` 以释放节点容量；任务原记录不改写为成功/失败。驳回后仍保持 unknown，可重新提交提案。
- 接入模块：
  - `delivery`：发布进入 `queued` 前申请 `server:<target_server_id>` 写占用；`waiting/running/cancelling` 周期续约；正常结束释放，结果未知保持 unknown；冲突/结束状态通过现有状态机拒绝，不启动执行。新迁移 `delivery/013_occupancy.sql` 增加 `releases.occupancy_id`。
  - `automation`：作业进入等待前对全部目标申请读占用；周期续约；结束释放或转 unknown。新迁移 `automation/011_occupancy.sql` 增加 `jobs.occupancy_id`。
  - `bastion`：会话签发时对目标服务器申请读占用（readonly）或写占用（files）；TTL 跟会话有效期绑定并有上限；会话结束/中断按结果释放或转 unknown。新迁移 `bastion/011_occupancy.sql` 增加 `sessions.occupancy_id`。
- 前端「系统管理 → 待核验」页签：列出 `occupancy`/`dispatch` unknown，显示范围、进入时间、提案人和证据，支持提交核验提案、复核通过并释放、驳回；管理员界面示范两管理员流程。
- 管理 API：`GET /api/v1/unknown`、`POST /api/v1/unknown/{kind}/{id}/propose|approve|reject`、`GET /api/v1/occupancies`。
- 内部 mTLS API：`POST /internal/platform/v1/occupancies/acquire|renew|release`（只有对应模块服务身份与其委托可操作自己的任务占用）。
- 单测：`backend/internal/platform/occupancy_test.go` 覆盖 scope 规范化、通配/相对路径拒绝、TTL 边界。

### 1.2 实测结果

在隔离 L0（`aiops-occ`，10090）上通过真实 mTLS 网关服务证书调用平台内部 API，并用真实网关 HTTP 管理员会话调用管理 API。脚本输出：

```
INTERNAL_OCCUPANCY_VERIFIED write_conflict read_parallel renew unknown_blocks sweep_unknown two_person_release
OCCUPANCY_ADMIN_VERIFIED
```

覆盖的断言：

1. 写占用取得后，同 scope 的读申请返回 409 `occupancy_conflict`；不同 scope 的读可取得。
2. 读占用活动时，同 scope 的写申请返回 409；两个读占用可在同 scope 并行。
3. 释放写占用后，新任务可立即取得同 scope 写占用；已释放的同一任务不能重新申请（409 `occupancy_finished`）。
4. 续约（`occupancies/renew`）返回 `active` 且 `generation` 递增。
5. 业务显式 report unknown 后，同 scope 新写被拒；管理员 A 提交证据提案、A 自己 approve 返回 403 `second_person_required`；管理员 B approve 返回 200，occupancy 与 scope 都变 `released`，`resolve_reason=verified_closed`，`unknown` 列表不再出现该事项。
6. 将 `lease_until` 改到过去后，平台 sweeper 在约 2 秒内将占用改为 `unknown`（不是释放），新写继续被拒。
7. 审计包含 `unknown.propose`/`unknown.approve` 的 allowed 与 denied 记录（拒绝自审也留痕）；重复请求不产生重复提案（数据库唯一待审索引）。

> 本轮未执行完整的 T04 发布 / T03 作业 / T10 会话端到端业务流（需要完整模块/目标夹具）；这些接线经 `go test ./...`、`go vet ./...` 编译与现有单测覆盖，最终注入/释放/unknown 的端到端走查仍应纳入 T09-12/18/17 验收。

## 2. 平台备份与隔离恢复

### 2.1 实现

- 新工具 `scripts/platform_backup.py`：
  - `backup`：在线 `pg_dumpall` 集群备份（含 platform 与全部模块数据库/schema）；通过 root 容器归档 secrets（Linux 上 init 将服务目录限制为 uid 65532/0400，普通宿主用户无读权限）；MinIO 存在时短暂停 MinIO 并归档 `<project>_objects`；复制 `compose.yaml`、`.env`、`deploy/bom.lock.json`；生成 manifest（版本、计数、SHA-256）与 checksums。
  - `verify`：检查 manifest schema、文件大小/SHA-256、数据库归档头、secrets 必含 `platform/vault_key` / `platform/tls.crt` / `postgres/password` / `install/admin-password`、tar 路径安全、对象归档结构。
  - `restore`：默认恢复至全新项目 `aiops-restore` / 端口 10001 / `127.0.0.1`；拒绝覆盖来源项目或已有目标卷/容器；恢复 secrets 到独立 `.local/<target>/secrets`；先启动目标 `init-secrets` 复用/收紧权限、启动空 PostgreSQL，再以 `ON_ERROR_STOP=1` 恢复 `pg_dumpall`（跳过新集群已存在的 bootstrap `postgres` 角色创建）；应用恢复后安全策略；恢复对象卷；`compose up -d --wait` 运行幂等 init 补齐；对照 manifest 计数并探测入口。
  - 恢复后安全策略：撤销全部会话/Token/租约/委托，过期资源票据；将快照中 `active` 占用转 `unknown`（`unknown_reason=restore`），避免旧写锁复活。
- 文档：[BACKUP-RESTORE.md](../BACKUP-RESTORE.md)。与 [COMPOSE.md](../COMPOSE.md) 的卷/秘密布局一致（`aiops_database`、`aiops_objects`、`aiops_messages`、`aiops_pgsocket` 临时 socket 卷不备份）。

### 2.2 实测结果

| 测试 | 结果 |
| --- | --- |
| L0 备份/校验（`aiops-occ2`，1 admin、0 audit） | `BACKUP_OK`，`VERIFY_OK`（4 files；无 objects 卷，自动跳过） |
| L0 恢复到新项目 `aiops-restore-l0`（10092） | `RESTORE_OK`；11 schemas / 1 user / 1 group；`sessions_active=0`；admin 初始密码登录 200 且 `must_change_password=true` |
| 带活动会话与占用的备份→恢复（备份时 `sessions_active=3`、`occupancies_active=1`、`audit_rows=3`） | `RESTORE_OK` 后：`sessions_active=0`、`occupancies_active=0`、`unknown_cases=1`；恢复实例 admin 登录 200（强制改密）；完成改密后 `unknown` 列表含该 `delivery` 占用（scope `server:<uuid>`，状态 `unknown`）；数据库 `occupancies.state=unknown, unknown_reason=restore`，scope 为 `unknown` |
| 全栈（21 服务）带对象备份 `aiops-occ2` | `BACKUP_OK`（1 user、28 audit rows、objects=yes）；`VERIFY_OK`（5 files；DB+secrets+objects+metadata 校验通过） |
| 全栈备份恢复到新项目 `aiops-restore-full`（10094） | `RESTORE_OK`；21 个服务全部健康；`sessions_active=0`；audit=28；admin 登录 200（`must_change_password=false`，说明使用了备份时刻有效密码）；`http://127.0.0.1:10094/api/v1/auth/options` 200；MinIO 对象卷已恢复 |
| 网络/权限/安全边界 | 恢复目标与源项目独立卷、独立 secrets、独立端口；备份脚本不打印密码；源 `aiops` 项目/`.local/aiops` 在测试中未被用于恢复演练 |

**未验证/边界**：对象归档不是数据库同一原子时间点；真实 WAL/PITR、异地自动复制、保留策略/周期调度未包括；本机测试 Windows Docker Desktop，Linux 下 init 的 UID/权限逻辑仅按代码与规则校验，未在本机 Linux 实测；`aiops_messages` 队列不备份；完整恢复仅保证数据库/对象/秘密与平台入口，业务层附件下载等未逐项抽样。Rabbit 不还原的语义已在文档说明。

## 3. compose 生产入口与 BOM

> 后续（同日）：Alertmanager 也已集成到 compose 与 T05 页面，服务数由 21 增至 22；详见 [Alertmanager 集成验证记录](alertmanager-integration-2026-12-27.md)。本页 §2 的 21 服务恢复演练仍为当日里程碑记录。

详见 [COMPOSE.md](../COMPOSE.md) 与 [生产化转换记录](production-transition-2026-12-27.md) 更新；验证摘要：`docker compose config --quiet` 通过；`bom.py verify` 通过；隔离项目 `aiops-occ2` 以 `compose.yaml` 构建并启动全部 21 个服务健康，init 可重复运行；全栈恢复路径见 §2.2。最终源码变更后重新构建 18 个 `aiops/*:1.1.0` 镜像并重启 `aiops-occ2`：18 个长期服务 healthy、3 个 one-shot 成功；管理员登录成功，`/api/v1/unknown`、`/api/alert/v1/incidents`、`/api/itsm/v1/options`（返回 `policies`）、`/api/delivery/v1/releases` 均 200。**P0 未关闭项不在本轮消除**。

## 4. R18 告警复发窗口 W 与 R21 工单提醒/兜底

- **R18**：`backend/internal/alert/recurrence.go` + `recurrence_test.go` + `migrations/011_recurrence.sql` + 规则/事件接口与 `Desk.vue` 配置。单测覆盖 23h/24h 边界、W=0、负间隔/活动轮 pending、语义指纹/语义版本变更、迟到与旧恢复不改新轮。`go test ./backend/internal/alert/...` 通过；`go test ./...`、`go vet ./...` 通过。
- **R21**：`backend/internal/itsm/reminders.go` + `reminders_test.go` + `migrations/011_reminders.sql` + 路由策略/工单字段/`handover` 与 `tickets.vue`。纯函数单测覆盖默认策略、四类提醒触发/不触发、0 阈值停用、时间锚点与解析。`go test ./...`、`go vet ./...`、前端 type-check 通过。
- **限制**：两者新增的 `tests/test_alert.py`/`tests/test_itsm.py` 集成用例未在 `aiops-check` 实际运行（该旧验收夹具构建上游 `minio/mc` 时 Go 模块下载超时；已确认不重建）。因此 R18/R21 未做外部 e2e/T09 签收，不能把单测通过当作 T09 通过。迁移已由对应的一次性 Postgres 容器与 `deploy-init` 内嵌检查验证。

**最终运行态清理**：验证完成后已移除全部测试项目 `aiops-occ2`/`aiops-occ`/`aiops-restore-*` 的容器与命名卷、测试 secrets 目录、`.local` 全部测试材料和临时日志；最终 `docker ps -a` 0 容器、`aiops*` 卷 0、`aiops*` 网络 0、AIOps 端口 0、`AIOps/.local` 不存在；保留 18 个用最终源码重新构建的 `aiops/*:1.1.0` 镜像供直接 `docker compose up -d` 使用（仍需按文档生成/提供 secrets 与管理员初始密码）。

## 5. 本轮后的剩余生产门禁（概要）

- D1 受检离线 BOM、镜像发布仓库与升级/回滚演练（本轮有锁文件+BOM，但未发布至 registry/离线介质）；
- 平台备份仍为脚本/手动，不含 WAL/PITR、定时、保留与异机自动复制；根密钥离线保管、证书轮换待实施；
- 默认可观测链 OTel→Prometheus/Loki/Tempo、平台面板与强制标签代理（T02）、WeKnora（T07）；
- 真实构建/发布 Runner、生产访问三模式与录像 fail-closed；T03 快通道；
- R19 独立应急通知、R18/R21 的真实集成与 T09 证据、AI 外发治理/T09-11/T06 真实评测；
- T01 生命周期/发现/维护窗口、R24 业务时间线、R25 保留清理、R22 容量证据等。

详细见 [V1.1 差距评估](../../V1.1-GAP-ANALYSIS.md)。
