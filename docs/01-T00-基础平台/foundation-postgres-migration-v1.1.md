# Go 基础底座 PostgreSQL 迁移方案 V1.1

> 状态：迁移方案（未实施）。对应 [基础底座实现计划 V1.1](basic-foundation-impl-plan-v1.1.md) 中 `Store` 持久层的生产化替换；依据 [技术栈复审](../00-总体架构与公共契约/stack-review-v1.md)、[并行开发规则](../00-总体架构与公共契约/parallel-development.md)、[模块接入规范 v1](../00-总体架构与公共契约/module-contract-v1.md)、[T00 模块目录与正式授权契约 v1](basic-catalog-v1.md)、[统一业务审计接收契约 v1](basic-business-audit-v1.md) 与 [D1 最小启动落地面清单](../00-总体架构与公共契约/d1-minimal-boot-checklist-v1.md)。版本号保持 V1.1。

## 1. 目标与边界

**目标**：将 `foundation/` 当前事务型内存 `Store` 替换为 PostgreSQL 持久化，保持 Go 后台、HTTP 契约、授权与审计语义不变，使 L0 最小启动（网关 + Platform + PostgreSQL）具备可持久化、可恢复、多副本一致的生产基线。

**范围**：仅 T00 基础底座的 `platform` schema、账号、迁移脚本、Repository 实现与启动引导。

**不包含**：业务模块 schema 与表、跨模块写表/联表/外键、凭据加密托管与连接租约、后台委托与执行节点、前端与网关改造、mTLS 证书签发。

**核心约束**：
- 共用单个 PostgreSQL 实例，Platform 独占 `platform` schema；迁移账号与运行账号分离，Platform 运行账号不得写模块目录表（见 `basic-catalog-v1.md`、`DEP-19`）。
- 运行配置变量全部入库；仅首次建库与解密所需最小引导信息经只读挂载 Secret 注入，禁止 `.env` 与节点级环境变量覆盖业务配置。
- HTTP 契约与错误码不变：`/healthz`、`/readyz`、`/internal/platform/v1/authorize`、`/internal/platform/v1/resources/joint`、`/internal/platform/v1/audit/events`，401/403/404/409/503 与 `{code,message,request_id}` 不变。
- 遵循 B01：单实例、单组织、全新空库，不迁移旧数据、不兼容旧接口。

## 2. 现状与差距

| 维度 | 当前内存 `Store` | 目标 PostgreSQL | 迁移影响 |
|---|---|---|---|
| 存储形态 | `state` 的 15 个 map + `sync.RWMutex`，进程退出即丢失 | 独立持久卷 `pgdata` + `platform` schema | 需新增 DDL、迁移版本表与账号授权 |
| 事务语义 | `Update` 克隆整份 state，出错丢弃副本 | `sql.Tx` + `BEGIN/COMMIT/ROLLBACK`，`READ COMMITTED` | 业务错误与事务回滚需分离处理（如登录失败计数必须落库） |
| 查询方式 | 全量遍历 map 后应用层过滤 | 过滤下推到 SQL 并走索引 | 重写各服务的数据访问，禁止全表捞出后过滤 |
| 唯一性与幂等 | map 键天然唯一 | 主键/唯一约束 + `ON CONFLICT` | 需显式约束，冲突返回 409 |
| 并发 | 单进程互斥锁 | 多副本并发 + 行锁 `FOR UPDATE` | 目录发布、审计接收需防并发写 skew |
| 就绪探针 | 检查 schema_version 与目录版本 | 增加 `Ping`、迁移版本与目录版本核对 | 未就绪或 DB 不可用返回 503 |

**为什么不能直接替换 `Store` 底层**：现有 `View(fn func(*state))` / `Update(fn func(*state) error)` 假设全量状态在内存中；若改为每次从数据库物化整份 state，会产生全表扫描与严重并发问题。因此必须先抽出按域 Repository 接口，再由内存与 PostgreSQL 两套实现满足同一契约。

## 3. 技术选型与依赖

| 项目 | 选择 | 理由与门禁 |
|---|---|---|
| Go 驱动 | `github.com/jackc/pgx/v5/stdlib` + `pgxpool` | 纯 Go 无 cgo、连接池原生、支持 `sql.Tx` 与 `context`、适合多副本；`lib/pq` 仅作兼容备选 |
| 版本锁定 | `go.mod` 精确锁 minor/patch，BOM 与镜像摘要同步 | 私有化离线环境须把模块放入受控代理或 vendor；下载依赖前须用户确认 |
| 数据库 | `postgres:<锁定版本>`（按 BOM，宿主 `127.0.0.1:10020` → 容器 5432） | 与 D1 清单 P03 一致；不删卷，TLS 可选 |
| 迁移工具 | Go `embed.FS` 内置有序 SQL 文件 + `schema_migrations` 表 | 无外部 CLI 依赖、镜像自带迁移、版本与校验和可追溯 |
| 测试隔离 | 独立测试 DSN（由 `FOUNDATION_TEST_DSN` 指定隔离测试库） | 属于并行开发规则允许的最小例外③「隔离测试的临时 DSN」，不进入业务配置 |

## 4. Schema 与账号设计

### 4.1 账号与权限

| 账号 | 用途 | 最小权限 | 持有方 |
|---|---|---|---|
| `platform_migrator` | 执行 `migrations/*.sql` 与版本表 | `platform` schema 的 DDL；不用于运行服务 | 部署管理员 / 发布 Job |
| `platform_rw` | Platform 运行账号（配置、身份、会话、授权、审计、事件） | `platform` 运行表 `SELECT/INSERT/UPDATE/DELETE`；**无 DDL、无目录表写权** | Platform 服务 |
| `catalog_admin` | 发布模块目录快照 | `module_catalog`、`active_catalog`、`disabled_permissions` 写权 | 部署管理员随发布包 |
| `platform_ro`（可选） | 只读诊断 | `platform` 运行表 `SELECT` | 运维诊断 |

建库基线：`CREATE SCHEMA platform AUTHORIZATION platform_migrator;`；`ALTER ROLE ... SET search_path = platform`；显式 `REVOKE ALL ON SCHEMA public FROM platform_rw, platform_ro`；`GRANT USAGE ON SCHEMA platform TO platform_rw` 并按表授权。禁止跨 schema 授权与外键。

### 4.2 引导秘密与配置边界

- DSN 所需主机、端口、库名、账号、密码经只读挂载 Secret 提供（与 D1 清单 `DB_PASSWORD` 最小引导口径一致），不写入代码、镜像、`.env` 或业务配置表。
- `config_entries` 存业务运行配置（`platform.name`、`auth.session_ttl_seconds`、`maintenance.enabled` 等），版本、修改人、修改时间与回滚历史全在库内。
- 根密钥（`vault_key`）独立离线保管，不与数据库或密文同库存放。

## 5. 表结构与 DDL 基线

`migrations/0001_init.sql` 在 `platform` schema 下建立 16 张表（对应当前 `state` 的 15 个集合 + `schema_migrations`）；表名与字段如下：

| 表 | 主键 / 唯一约束 | 关键索引 | 说明 |
|---|---|---|---|
| `schema_migrations` | `version` PK | — | 版本号、SQL 校验和、应用时间 |
| `foundation_meta` | `key` PK | — | `schema_version`、`initialized_at` |
| `config_entries` | `key` PK | — | 当前配置值、版本、修改人、时间、encrypted |
| `config_history` | `(key, version)` PK | `(version)` | 差异、回滚与多副本刷新 |
| `module_catalog` | `id` PK | — | 模块清单 JSON、版本、启用状态 |
| `active_catalog` | `id` PK `CHECK (id = 1)` | — | 当前目录快照 JSON 与版本 |
| `disabled_permissions` | `permission` PK | — | 删除权限的停用记录，不自动复活 |
| `users` | `user_id` PK，`username` UNIQUE | — | 口令哈希与盐、失败计数、锁定时间、首登改密标志 |
| `sessions` | `session_id` PK，`token_hash` UNIQUE | `(user_id) WHERE revoked_at IS NULL` | 只存 Token 摘要，不存明文 |
| `service_identities` | `service_id` PK，`token_hash` UNIQUE | — | 模块服务身份与启用状态 |
| `groups` | `group_id` PK | — | 用户组与负责人 |
| `group_members` | `(group_id, user_id)` PK | `(user_id)` | 组成员关系 |
| `grants` | `grant_id` PK，`UNIQUE(group_id, permission, resource_type, resource_id)` | `(permission, resource_type, resource_id)` | 单条授权同时覆盖动作与资源范围 |
| `audit_events` | `event_id` PK | `(request_id, received_at DESC)`、`(module, actor)` | 脱敏 JSON 负载 + 查询列 |
| `event_outbox` | `event_id` PK | `(delivered, occurred_at)` | 同事务落库，提交后投递 |
| `event_consumed` | `(consumer, event_id)` PK | — | 消费端按事件去重，替代内存拼接键 |

关键 DDL 示例（节选，完整 SQL 落在 `migrations/0001_init.sql`）：

```sql
CREATE TABLE platform.users (
    user_id TEXT PRIMARY KEY,
    username TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    salt TEXT NOT NULL,
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    must_change_password BOOLEAN NOT NULL DEFAULT FALSE,
    failed_attempts INTEGER NOT NULL DEFAULT 0 CHECK (failed_attempts >= 0),
    locked_until TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE platform.grants (
    grant_id TEXT PRIMARY KEY,
    group_id TEXT NOT NULL REFERENCES platform.groups(group_id),
    permission TEXT NOT NULL,
    resource_type TEXT NOT NULL,
    resource_id TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT grants_no_wildcard CHECK (resource_id NOT LIKE '%*%'),
    CONSTRAINT grants_unique_scope UNIQUE (group_id, permission, resource_type, resource_id)
);
CREATE INDEX grants_lookup_idx ON platform.grants (permission, resource_type, resource_id);

CREATE TABLE platform.audit_events (
    event_id TEXT PRIMARY KEY,
    payload_json JSONB NOT NULL,
    request_id TEXT NOT NULL,
    actor TEXT NOT NULL,
    module TEXT NOT NULL,
    service_id TEXT NOT NULL,
    received_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX audit_request_idx ON platform.audit_events (request_id, received_at DESC);
```

> 说明：同一 `platform` schema 内可使用外键保证引用完整；跨模块一律禁止外键与联表。审计负载保留 `payload_json` 与当前查询列冗余，避免 JSON 解析全表扫描；`diff` 仍维持 256 字节与 `added/updated/removed` uint32 校验。

## 6. 代码改造清单

| 文件 | 改造内容 | 兼容要求 |
|---|---|---|
| `store.go` | 定义 `Backend` / 各域 Repository 接口与 `NewFoundationAppWithBackend`；保留 `NewFoundationApp` 使用内存实现 | HTTP 与业务行为不变 |
| `mem_store.go`（由现 `store.go` 拆分） | 现有内存 `state` 实现按域接口暴露 | 10 组测试继续全绿 |
| `pg_store.go`（新增） | `pgxpool` 初始化、`withTx(ctx, fn)`、`Ping`、`Migrate`、`Close` | 事务超时与连接池上限可配且入库 |
| `config.go` + `pg_config.go` | `ConfigStore` 依赖 `ConfigRepo`；`Set/Diff/Rollback/Refresh` 改为参数化 SQL | 版本递增、回滚写新版本 |
| `manifest.go` + `pg_manifest.go` | `Sync` 在单事务内 `SELECT ... FOR UPDATE` 锁 `active_catalog`；写入目录与停用权限 | 重复导入幂等、非法清单不覆盖、权限不复活 |
| `identity.go` + `pg_identity.go` | 用户/会话/服务身份 SQL；登录失败计数用单条原子 `UPDATE ... RETURNING` 并在失败后提交 | 首登强制改密、锁定、撤会话语义不变 |
| `authz.go` + `pg_authz.go` | 授权决策与联合授权过滤下推到 SQL，仅返回命中的 `group_id` | 不缓存 allow、禁止通配符、撤权即时生效 |
| `audit.go` + `pg_audit.go` | `INSERT ... ON CONFLICT (event_id) DO NOTHING RETURNING`，冲突行比对内容决定幂等或 409 | `actor` 由上下文覆盖、diff 校验与脱敏不变 |
| `events.go` + `pg_events.go` | outbox 写入与消费去重 SQL | 事件名、幂等与去重语义不变 |
| `server.go` | `FoundationApp` 接收注入的 `Backend`；`/readyz` 检查 `Ping` + 迁移版本 + 目录版本 | 路由、错误码、伪造身份头清除不变 |
| `cmd/foundation/main.go` | 新增 `--db-dsn-file`、`--migrate`、`--migrate-only`、`--admin-password`；启动顺序：读引导 Secret → 迁移 → 幂等引导 → 服务 | 不硬编码密码与 DSN |
| `migrations/0001_init.sql` + `embed.go` | 版本化 DDL 内嵌镜像 | 支持空库与升级复用 |
| `foundation_test.go` | 测试工厂参数化，内存与 PG 双后端运行同一套契约测试 | PG 测试仅在 `FOUNDATION_TEST_DSN` 存在时启用 |

### 关键事务语义映射

| 场景 | 内存实现 | PostgreSQL 实现 |
|---|---|---|
| 登录失败锁定 | `Update` 内改 `failed_attempts` 后返回认证错误 | 认证失败信息在事务提交后返回，避免回滚丢失失败计数；锁定时同事务撤销该用户全部会话 |
| 授权决策 | 遍历 `grants` 与 `group_members` | 单 SQL 内连接 `grants`/`group_members`/`groups` 下推过滤，命中即返回，不缓存 |
| 联合授权 | 逐项求组交集 | 逐项参数化查询求交集（≤500 项），仅同一有效组返回 allow |
| 目录发布 | 副本克隆 + 原子替换 | `SELECT ... FOR UPDATE` 锁 `active_catalog` 行，单事务写快照与停用权限；版本不匹配 409 |
| 审计接收 | map 键幂等 + JSON 比对 | `ON CONFLICT DO NOTHING RETURNING`，0 行时读取原记录比对，内容不同 409 |
| 配置回滚 | 追加新版本 | 插入新版本而非删除历史，支持差异与副本刷新 |

## 7. 迁移执行步骤

| 阶段 | 内容 | 出口验证 |
|---|---|---|
| 1 依赖与基线 | 用户确认后锁定 `pgx/v5` 版本并写入 `go.mod`/BOM；编写 `0001_init.sql`、账号授权脚本与只读 Secret 挂载 | `go mod verify` 通过；`platform_migrator` 可在空库完成迁移，`platform_rw` 无 DDL 与目录写权 |
| 2 接口抽象 | 拆分 `mem_store.go`，抽出各域 Repository 接口，业务服务改为依赖接口 | `go vet ./...`、`go test ./...` 10 组测试全绿；HTTP 冒烟 10 项 PASS |
| 3 PG 实现 | 按 `config → manifest → identity → authz → audit/events` 顺序实现 SQL 仓储，每域跑双后端契约测试 | 双后端测试全绿；`EXPLAIN` 确认授权与审计查询走索引 |
| 4 启动与隔离 | 接入 `--db-dsn-file`、`--migrate`、`/readyz` 依赖检查；目录发布账号隔离 | 断开 DB 时 `/readyz` 503；目录发布由 `catalog_admin` 执行，运行账号拒绝写目录 |
| 5 切换与演练 | 在 L0 三容器环境切换为 PG 后端，执行幂等引导与首登改密；做回滚演练 | 见第 8 节验证矩阵与第 9 节回滚 |

**首次空库切换**：内存基线无持久业务数据，按 B01 全新建设口径直接初始化 PostgreSQL 空库，不导出或迁移内存数据；启动顺序为 `aiops-postgres` → `migrate` → `aiops-platform` → `aiops-gateway`。

**已有运行实例切换**：若开发环境内存实例已有测试数据，先停机并通过一次性导出/导入脚本转换，或按「测试环境不迁移、重建空库」处理；生产不得直接切换未验证的数据源。

## 8. 验证矩阵

| 类别 | 检查项 | 通过条件 |
|---|---|---|
| 契约回归 | 10 组 Go 测试 + 10 项 HTTP 冒烟在内存与 PG 双后端运行 | 全部通过，行为一致 |
| 账号隔离 | `platform_rw` 尝试 DDL、写目录表、访问其他模块 schema | 全部拒绝，对齐 `DEP-19` |
| 目录一致性 | 重复导入、非法清单、版本冲突、删除权限后重新导入 | 幂等、不覆盖、409、权限不复活 |
| 授权实时性 | 撤权、退组、禁用用户、停用模块后原会话访问 | 下一次调用立即拒绝，无缓存命中 |
| 审计与事件 | 重复 `event_id`、不同内容同 ID、非法 diff、按 `request_id` 查询 | 幂等 / 409 / 400 / 可追踪，无敏感明文 |
| 并发 | 多副本同时发布目录、同时登录与鉴权、并发审计写入 | 无重复版本、无写 skew、无死锁 |
| 故障 | DB 不可用、事务中途失败、连接耗尽 | `/readyz` 503，事务完整回滚，不可用返回 503 |
| 性能 | 授权决策与常用查询 `EXPLAIN ANALYZE` | 授权 ≤50ms、API P95≤500ms（推荐基线，签定后生效） |
| 备份恢复 | 启用备份入口时，在隔离环境恢复后核对目录、权限与审计 | 对齐 `DEP-07`、`DEP-08` |

## 9. 回滚与演进

- **应用回滚**：保留上一兼容 Go 镜像与清单，回滚只切镜像，不自动删库或删卷；回滚前后核对 Platform 镜像摘要与容器启动时间（对齐模块接入规范验收目标）。
- **Schema 演进**：同一主版本仅新增可选字段；破坏性变更按「先扩展、后迁移、最后清理」三步走，先并行支持新旧版本，消费者迁移后再下线。
- **迁移版本**：`schema_migrations` 记录版本与 SQL 校验和，禁止手工改已应用迁移；失败迁移保持事务原子性，修复后以新版本追加。

## 10. 风险与前置门禁

| 风险 | 缓解 |
|---|---|
| 外部 Go 模块下载需联网/授权 | 下载 `pgx/v5` 前须用户确认；离线环境走受控代理或 vendor，并锁定摘要 |
| 本地无 PostgreSQL 实例导致 PG 测试无法运行 | PG 契约测试由 `FOUNDATION_TEST_DSN` 显式开启；未开启时仍运行内存后端测试 |
| 业务配置误入环境变量或 `.env` | 仅 DSN 最小引导秘密经只读 Secret 注入，CI 校验代码中无 `.env` / `os.Getenv` 业务配置读取 |
| `platform_rw` 权限过宽 | 账号授权脚本纳入部署前检查，运行时以 `platform_rw` 执行隔离用例 |
| 大表审计与 outbox 增长 | 按 `received_at`、`occurred_at` 建索引；保留策略与清理归后续 B13，不在本轮提前建独立维护中心 |
