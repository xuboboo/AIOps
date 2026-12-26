# 九个业务模块怎么用

## 第一次使用

在[工作台](https://localhost/)用管理员登录。左侧显示本机已安装的所有模块。锁形图标表示需要开通，服务就绪表示进程可以提供服务。普通成员只看到当前获得授权的页面。

1. 点击任意带锁模块可单独开通。要一起开通，点击[开通业务入口](https://localhost/system?open=all)，选择自己所在的组和所需模块。全新安装只有“平台运维组”。
2. 核对组成员、入门角色和首次读取策略。组内所有成员会获得所选权限。首次读取策略是全平台设置，也影响已有新建权限的组今后创建的同类型资源。已有资源的权限不变。
3. 点击“确认开通”。整批变更同时生效或同时回滚。点击弹窗中的业务名称进入第一步。以后从左侧菜单或“系统管理 → 进入模块”打开。各业务页都有可展开的使用说明。
4. 先在“资产与配置 → 登记资产”新建一台测试服务器。示例可填写“测试机”、`demo.example.test`、端口 22、环境“测试”。创建后所在组可以读取该记录。编辑和远程操作独立授权。

在资产台账或知识库点击“授权”，也可以在任一业务页面点击“设置操作权限”，按名称选择实际对象和动作，例如只为新建服务器添加“编辑”。确认后权限会立即生效。名称不可见时可按编号核对。仅能快捷授权给自己所在且在服务范围内的组。

如需使用自定义角色，在“组织管理 → 角色”新建只包含所需动作的角色。在“组授权 → 添加授权”选择组、角色和指定资源。管理已有资源应选择相应的资源类型和编号。新建资源和组级操作选“组本身”。如果组不在模块的服务范围内，先在“服务范围”核对组和服务。审批、执行、连接凭据、发布和存量数据访问均需要单独授权。可在组授权中撤销入门角色。首次读取策略可在“首次读取”中单独调整。

## 已经部署过旧版本

在原部署的仓库目录执行以下命令，用原端口替换示例中的 10443。要求原 D0 实例正在运行。升级脚本按已有 Compose 配置更新网关、平台、已安装业务服务和执行器。不会引入未安装的模块或重置已有授权。升级前检查 CA、平台密钥和各服务数据库配置文件，缺失时应从原部署备份恢复。数据库迁移在同一事务内执行，任一模块失败时撤销该事务。若之后容器启动或健康检查失败，脚本尝试恢复原镜像和配置，但不会撤销已提交的数据库变更。升级前请另行备份数据库和原部署目录。请在没有执行中任务时操作。

```powershell
git pull --ff-only
.\.venv\Scripts\python.exe scripts/upgrade.py --port 10443
```

打开 [10443 的业务开通页](https://localhost:10443/system?open=all) 并刷新。若找不到实例，请核对运行目录下的 `.local/aiops*/compose.json`。升级脚本不会在空目录创建一个替代站点。

## 无业务数据时直接试用

以下命令在隔离开发机执行，需要[安装说明](README.md)里的工具和可用的 18443 端口。无需先安装 443 主实例。下载构建依赖需要网络。演示环境内只有本机回环 HTTPS 入口，示例仓库、监测服务和测试 SSH 目标只加入该部署的内部网络。

```powershell
python -m venv .venv
.\.venv\Scripts\python.exe -m pip install --only-binary=:all: -r tests/requirements.txt
.\.venv\Scripts\python.exe scripts/demo.py up
```

已创建虚拟环境时跳过第一条。在[演示工作台](https://localhost:18443/)用 `admin` 登录。管理员和复核员的随机密码分别在 `.local/aiops-demo/secrets/install/admin-password` 和 `.local/aiops-demo/secrets/install/reviewer-password`。在另一个浏览器配置或隐私窗口使用 `reviewer` 复核。不要上传这两个文件。此环境只用于练习，不要放入真实凭据、生产主机或客户数据。

| 进入模块 | 能实际操作的示例 |
|---|---|
| [资产与配置](https://localhost:18443/asset/inventory) | 搜索“商城”，查看计算节点、应用、数据库和缓存。到“业务系统”展开岚桥商城的依赖关系。 |
| [可观测性](https://localhost:18443/observability/infrastructure) | 查看绑定的计算节点及 CPU 趋势。指标来自写入本地 Prometheus 的合成样本。 |
| [自动化运维](https://localhost:18443/automation/jobs) | 打开“健康与磁盘巡检”详情核对两个检查结果。再次发起时需要另一账号审批。 |
| [持续集成与交付](https://localhost:18443/delivery/builds) | 查看示例 Git 提交、构建步骤、制品摘要、发布结果和 OTA 版本草稿。仅在受限测试目录发布。 |
| [告警与事件](https://localhost:18443/alert/incidents) | 打开“商城计算节点 CPU 超过 90%”，确认告警、补充处置说明或转工单。样例通过本地 Webhook 实际接收。 |
| [智能运维](https://localhost:18443/aiops/records) | 查看已完成的商城 CPU 分析。也可以在助手选择“岚桥商城”和“测试”重新分析。使用本地规则和授权证据，不调用外部模型。 |
| [知识库](https://localhost:18443/knowledge/home) | 搜索 CPU，打开排障文档，查看两个版本的差异，编辑后保存。 |
| [运维工单](https://localhost:18443/itsm/tickets) | 在“待我处理”领取资源水位工单，提交处理结果。用 `reviewer` 在“我的申请”确认解决。也有一张已关闭的历史工单。 |
| [运维访问与堡垒机](https://localhost:18443/bastion/audit) | 查看已结束的只读会话和审计。申请新的访问时使用独立账号审批，只支持策略允许的受限命令。 |

```powershell
.\.venv\Scripts\python.exe scripts/demo.py verify
.\.venv\Scripts\python.exe scripts/demo.py refresh
.\.venv\Scripts\python.exe scripts/demo.py rotate
.\.venv\Scripts\python.exe scripts/demo.py stop
.\.venv\Scripts\python.exe scripts/demo.py start
```

- `verify` 使用本机 Chrome 逐页检查 37 个菜单和知识搜索，截图存放在 `.local/aiops-demo/browser`。只在演示环境中使用。
- `refresh` 补充当前时段的合成指标并新建一次离线分析。图表时间窗滚动后可以用它补充样本。`start` 恢复已停止的演示实例和 Qwen，并刷新指标；如果合成 Prometheus 在停止后无法用 `docker start` 恢复，`start` 会按原参数重建它。
- `rotate` 通过产品接口把全部演示凭据登记为同名新版本（有效期 1 天），同步更新合成 Prometheus、Git 镜像和三个 SSH 目标，重新登记主机证明，续期堡垒机策略时段，按新的证明重建交付环境并重新演练告警来源；不改动已有审批、分析和审计。请在无执行中任务时运行。
- `stop` 停止演示服务、隔离目标、本地 Qwen 推理容器和 Git 镜像，保留命名卷和场景进度。`seed` 可继续因网络等原因中断的初始化，已记录的步骤会跳过。不要把状态文件复制到其他部署。
- 受控目标和演示连接的短期授权约一天后过期，不自动延长。审批和历史记录保留在库内，监控样本使用临时存储。过期后运行 `demo.py rotate` 轮换全部演示凭据并重新核验目标，再执行 `demo.py refresh` 补充样本；凭据过期期间 `verify` 会报告监控趋势接口异常。合成 Prometheus 不能用 `docker restart` 或 `docker stop` / `docker start` 恢复：内存数据目录的权限不会恢复，容器启动失败，`start` 和 `rotate` 都会按原参数重建它，之后由 `refresh` 补充样本。轮换 SSH CA 会递增主机证明代数，交付环境保存的是创建时的端点快照；`rotate` 会用同一主机和账号新建交付环境，已有环境不再用于新的发布。
