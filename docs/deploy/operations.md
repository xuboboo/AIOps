# 巡检、配置交付与 PostgreSQL 运维

## T03-13、T03-15 巡检及复查

打开自动化运维 → 工作台，选择最近 1、7、30 或 90 天。统计取当前可读且在所选窗口提交的作业，列表保留全部历史。成功率分母为成功、部分完成、失败、超时和结果未知的作业。平均耗时仅使用有起止时间的执行记录。

进入作业详情，查看“资源检查结果”。系统盘使用率达到 80% 显示警告，达到 90% 显示严重。运行时长不足 300 秒显示近期重启警告。执行失败、跳过、无读数等情况都不判定正常。这些阈值为当前版本内置规则。

- 历史对比从同组、同模板、同用途且在本次提交前已结束的最近 20 次执行中选取最新一条仍有权限的记录。按同一资产 ID 与检查项比较。基准缺失显示无可比结果，不标记已恢复。
- 可按主机、检查项、风险和变化筛选。导出 CSV 前重新读取作业，复核权限。文件包含主机标识和读数，应按内部运维数据管理。
- 复查该主机会预选该目标并按原版本全部步骤重新预检。需要有效执行权限、可用账号和独立审批。旧版本停用或授权变更时需重新选择。
- 标准作业的版本记录支持选择对比版本和复制模板。基于旧版本修改并重新提交审核，可恢复到此前的检查顺序。旧作业快照保持不变。

## T04 配置制品和版本回滚

1. 为服务建立独立配置应用和部署环境。部署环境由配置人员选择目标服务器、具备 `delivery` 用途的 SSH 账号和绝对部署目录（建议使用只对目标目录有写权限的专用非 root 账号）；同一服务器的写占用会互斥，避免覆盖其他制品/环境的版本指针。当前发布目标不再固定为 publisher 账号或 `/artifacts/`。
2. 在持续集成与交付 → 制品仓库 → 新建配置中输入名称和单层 JSON 对象。配置键以英文字母开头，最长 64 个字符，可含数字、下划线和短横线。最多 128 项，整体不超过 64 KiB。值支持布尔值、可由浏览器精确表示的整数和短字符串。
3. 例如首次将 `{"enabled":true,"limit":30}` 归档，再将 `{"limit":60,"retries":2}` 归档为第二份制品。不要写入任何凭据。字段名检查不能识别所有敏感内容。每份制品有独立 ID 和 SHA-256 摘要。
4. 从制品创建发布草稿。具备项目制品查看、下载和发布记录读取权限的成员可在发布详情核对新增、变更和移除的字段。对比已有版本需要前一条发布记录的读取权限，两份制品都须为标准配置。
5. 提交后由其他成员审批。执行器核验主机指纹、版本指针和文件摘要，写入不可变内容后切换版本指针。回滚走新的独立审批，前一版本由服务端选定。平台不自动重启服务，应用须自行支持读取此目录与版本指针。

## PostgreSQL 状态检查

使用专用低权限监控账号，先在凭据管理中录入数据库密码。管理员在「连接管理 → 登记目标」选择 PostgreSQL，填写 DNS 名称、端口、数据库名、监控账号、凭据和数据库服务证书的 CA。不要在命令行传密码。平台容器须能通过受控网络解析目标名和访问指定端口。也可以在部署目录执行下方命令，效果相同。

```powershell
.\.venv\Scripts\python.exe scripts/database_target.py --deployment-port 10000 --name orders-monitor --host db.example.org --database business_orders --user monitor_orders --credential <凭据UUID> --ca ca.pem
```

`--deployment-port` 填网关的宿主端口：根 `compose.yaml` 默认 HTTP 为 `10000`（仅本机访问时 `WEB_BIND=127.0.0.1`）；如配置 `AIOPS_GATEWAY_SCHEME=https` 或使用旧 `--scheme https` 验收实例，按实际端口和方向填写。脚本按原部署方向自动选择 HTTP/HTTPS。管理员须先在浏览器完成首次改密；旧命令行工具读取 `.local/<项目名>/secrets/install/admin-password`，首登改密不会回写该初值文件，执行前请确保其中是当前有效密码或改用浏览器管理界面。

数据库目标没有受控 HTTP 操作，连接使用 `verify-full` 校验证书与主机名。在连接管理中选此目标新建连接，点击“数据库状态”。只查询版本、是否处于恢复状态、容量、连接数、死锁计数和运行时长。结果取决于数据库账号的统计视图权限。未提供自由 SQL 输入。

## T03-14 本地业务库备份和隔离恢复

> 本节的 `business_backup.py` 只处理带 `aiops.backup.database=business_*` 标签的独立业务库，**不是 AIOps 平台备份**。平台库、全部模块 schema、secrets（含 `vault_key`）与 MinIO 对象卷请使用 [BACKUP-RESTORE.md](BACKUP-RESTORE.md) 的 `scripts/platform_backup.py`。

此功能为部署操作员命令行工具，要求本机 Docker 权限。仅处理显式添加 `aiops.backup.database=business_orders` 这类标签的 PostgreSQL 17 容器，数据库名以 `business_` 开头，源库和归档各限 128 MiB。容器内使用操作系统用户 postgres 和专用数据库角色 aiops_backup，通过本地套接字非交互登录。角色需具备目标库连接、业务 schema 使用及相关表和序列读取权限。请由数据库管理员配置专用认证，勿放宽全局认证。

```powershell
.\.venv\Scripts\python.exe scripts/business_backup.py backup orders-db
.\.venv\Scripts\python.exe scripts/business_backup.py history
.\.venv\Scripts\python.exe scripts/business_backup.py verify <备份ID>
.\.venv\Scripts\python.exe scripts/business_backup.py drill <备份ID>
.\.venv\Scripts\python.exe scripts/business_backup.py restore-isolated <备份ID>
```

- backup 使用 pg_dump 自定义归档，不复制原有对象所有者和权限。归档与元数据位于 `.local/business-backups`，独立密钥位于 `.local/business-keys`。归档使用 AES-GCM 加密并绑定清单。两者仍在同一台机器上，需独立保管并另做异地备份。密钥丢失无法恢复。
- verify 核验身份、认证标签、大小和 SHA-256。完整性通过不代表恢复演练通过。
- drill 在断网临时容器中以非超级用户执行事务恢复，核对业务表存在并全量回读，随后关闭该容器。扩展、所有权、业务规则和跨库依赖需另行核查。
- restore-isolated 使用相同检查，返回临时容器名，便于核对 recovered 数据库。可用 `docker exec -it <返回的容器名> psql -U drill_owner -d recovered` 查看数据。核对完成后执行 `docker stop <返回的容器名>` 释放临时副本。副本使用内存文件系统，停止后消失。此流程不会覆盖现有数据库。
- 本地 history 为操作日志，未接入平台集中审计、审批和定时任务。正式恢复到业务目标前仍需履行变更与灾备审批。
