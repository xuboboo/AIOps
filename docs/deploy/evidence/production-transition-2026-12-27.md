# 生产化转换记录：移除 demo 与新增生产部署入口（2026-12-27）

> **后续更新（同日）**：生产入口已升级为根 `compose.yaml` + BOM；本页的 `scripts/deploy.py` 为过渡方案，保留作旧验收/L0 工具。平台备份/恢复、写占用/unknown、R18、R21 及全栈验证见 [生产加固验证记录](production-hardening-2026-12-27.md) 与 [COMPOSE.md](../COMPOSE.md)。

- 仓库：`AIOps`（工作树，未提交 commit）
- 范围：清理 demo 部署及演示资产；新增 `scripts/deploy.py` 生产入口；本地 L0 验证；不改变执行/堡垒机/交付的隔离安全边界，不宣称完成 V1.1 全部 P0

## 1. 清点：demo 运行态不存在

清理前检查结果：

| 检查 | 结果 |
|---|---|
| `docker ps -a` | 无任何容器 |
| `docker compose ls -a` | 无任何 Compose 项目 |
| `docker network ls` | 仅内置 `bridge`、`host`、`none`，无 AIOps 网络 |
| `docker images` | 无 demo/Qwen/llama/合成 Prometheus/Git 镜像；只有通用 `aiops-local/platform`、`aiops-local/gateway`、`postgres:17` 及既有的可观测/向量镜像 |
| `docker volume ls` | 仅一个匿名卷 `1be6db5f…`，创建于 `2026-09-19T05:09:52Z`，无 AIOps 标签，与本项目无关，未删除 |
| 端口 | `10000/10010/10020/18443/14443/10443` 等无 AIOps 监听 |
| 本地部署目录 | `AIOps/.local` 不存在 |
| 相关进程 | 无 AIOps/python demo/llama/qwen 进程；Chrome 为桌面既有进程，未干预 |

结论：**没有运行中或已退出的 demo 容器、demo 卷、demo 网络、demo 镜像或 `.local/aiops-demo`**。残留的只是仓库中的 demo 启动器、演示种子/轮换/浏览器脚本、演示截图和文档。

## 2. 已删除或改写的 demo 入口/素材

删除：

- `scripts/demo.py`：demo 的 `up/seed/start/stop/refresh/verify/rotate` 启动入口与 18443 实例编排
- `scripts/local_inference.py`：仅用于 demo 的 Qwen llama.cpp 启动脚本
- `tests/showcase.py`：演示数据/场景种子（商城、合成告警、示例作业/工单等）
- `tests/browser_demo.py`：演示页面巡检
- `tests/demo_rotate.py`：演示凭据轮换/合成 Prometheus 重建
- `docs/assets/demo-alerts.png` 与空的 `docs/assets/`
- 清理后遗留的 `.v11-core-up.log`、Python `__pycache__`

测试夹具改写为只允许一次性验收项目 `aiops-check`：

- `tests/client.py`：移除 `aiops-demo` 的 fixture 选项与错误分支
- `tests/git_fixture.py` / `prom_fixture.py` / `ssh_fixture.py`：只允许 `aiops-check`，移除 demo 前缀判断；示例提交/输出不再用 demo 字样
- `tests/model_fixture.py`：不再调用 `local_inference.py`；测试所需 Qwen 权重按原 SHA-256 自行下载到 `.local/llm/`，仅用于隔离验收
- `tests/test_knowledge.py`：示例附件名改为普通样本名
- 前端 OTA 请求示例中的 `customer:'demo'` 改为占位符 `<客户标识>`

文档改写（生产优先，不再提供 demo 操作路径）：

- `README.md`：移除演示截图、演示快速开始、演示验证与 demo 停止章节；改为生产部署、运维升级、真实现状
- `docs/deploy/README.md`：生产部署指南（`deploy.py`）；验收工具 `d0.py` 与生产隔离
- `docs/deploy/quickstart.md`：首次登录/业务开通（无演示资产、无演示账号）
- `docs/AGENT_INSTALL.md`：让 Agent 安装生产实例，不再启动 demo
- `docs/models.md`、`docs/deploy/professional.md`、`docs/deploy/operations.md`：去掉演示模型/演示章节，指向组织自建模型服务
- `docs/README.md`、`docs/CHANGELOG.md`、`docs/V1.1-GAP-ANALYSIS.md`：同步生产入口与已移除 demo 的事实
- `docs/deploy/evidence/first-runs.md`、`audit-2111875.md`：顶部标注为 V1.0 历史档案，demo 章节不可复现
- V1.1 设计文档中关于 D0（开发/验收/演示）的原始设计表述保留，属于规划口径，不代表现存 demo 部署

删除后对代码/脚本/夹具的检索：仅 `scripts/deploy.py` 以“拒绝 demo 项目名/不创建 demo”的防护文本出现 `demo`；产品代码与 `scripts/`（除该防护）无 demo 入口，`tests/` 无 `aiops-demo` 分支或 demo 模块导入；仓库中无 demo 命名文件。

## 3. 新增生产部署入口

`scripts/deploy.py` 提供：

- `preflight`：检查 Docker/Go/Git/npm、项目名、端口占用，提示 HTTP 仅在受信网络/反向代理后使用；项目名含 `demo` 直接拒绝。
- `up`：首次部署使用 `aiops` 项目、`HTTP :10000`、`0.0.0.0`、全部已支持业务模块（可 `--core` 或 `--modules ...`）；复用 `d0.Deployment.initialize` 的镜像构建、迁移、角色/种子/目录发布实现；**不启动任何 fixture/demo**。
- 初始管理员：`ADMIN_INITIAL_PASSWORD`（可选 `ADMIN_USERNAME`）仅空库首次生效；未提供时生成高熵随机密码，只写入 `.local/<project>/secrets/install/admin-password` 并只打印路径；不会使用公开示例密码。D-05 首登强制改密照常生效。
- 已有部署再次 `up`：校验端口/协议/绑定与现有清单一致，仅启动/恢复原镜像与数据卷，不覆盖配置；升级走 `upgrade.py --port`。
- `status` / `logs`：状态与就绪探测；`down`：只移除容器与网络，保留命名卷与 `.local` 秘密材料。

## 4. 本地验证（L0，核心三容器）

环境：Windows 11、Docker Desktop 29.8.0、Python 3.12.5、Go 1.27.5、Node 24.21.0。

| 步骤 | 结果 |
|---|---|
| `python scripts/deploy.py preflight --bind 127.0.0.1` | 通过；Docker 29.8.0；端口 10000 空闲；提示初始密码文件路径 |
| `python scripts/deploy.py preflight --project aiops-demo` | 退出码 1，拒绝含 demo 的项目名 |
| 首次 `deploy.py up`（本地临时 harness 覆盖 `d0.POSTGRES='postgres:17'` 与设置 `ADMIN_INITIAL_PASSWORD`，项目 `aiops-v11`，`--core`，`--port 10000 --scheme http --bind 127.0.0.1`） | 退出码 0；构建 platform/gateway 镜像，启动 gateway/platform/postgres 三容器并健康；未创建 demo/示例数据 |
| `POST /api/v1/auth/login`（管理员初始密码，HTTP Origin） | 200，`must_change_password=true`，`Set-Cookie: aiops-renew=…`（非 Secure）；证明生产入口生成的初始密码被正确写入并使用 |
| `deploy.py status --project aiops-v11` | 三容器 healthy；`Healthy: http://localhost:10000/` |
| 再次 `deploy.py up`（已有部署分支） | 退出码 0，复用原卷/镜像启动，就绪探测通过 |
| `deploy.py down --project aiops-v11` | 退出码 0，容器/网络移除；命名数据卷与 `.local` 保留；随后清理测试用的 `.local`、测试卷、测试构建的 `aiops-local` 镜像；最终无 AIOps 容器/端口/卷/网络/镜像 |

**限制**：本机 Docker 网络无法拉取 `postgres@sha256:8496…`，L0 验证只在被忽略的临时 harness 中将生成的 Postgres 镜像替换为本机已有 `postgres:17`（17.11），仓库 pin 未改。这不算完整 D1 pin/BOM 验证；未做全 9 模块容器启动（需要 RabbitMQ/MinIO 等固定镜像源），未做 `deploy.py up` 全模块端到端。生产部署前的 P0 门禁仍以 [V1.1 差距评估](../../V1.1-GAP-ANALYSIS.md) 为准。

## 5. 生产门禁未因此关闭

本次只完成 demo 清理与生产部署入口搭建；以下仍必须补齐后才能宣称全面生产就绪：

1. D1 受检 Compose/BOM/离线交付包、固定 digest 镜像验证；
2. 平台库/审计/凭据密文/`vault_key` 备份与恢复演练（`business_backup.py` 不覆盖平台）；
3. 跨模块写占用/写域互斥、unknown 双人核验解除、维护窗口；
4. 真实构建/发布 Runner、生产访问三模式与录像 fail-closed；
5. OTel + Prometheus + Loki + Tempo 默认链、平台面板与授权标签代理；
6. WeKnora 形态 A、T05 复发窗口 W、T08 提醒/兜底/责任回收、R19 独立应急通知、T06 真实评测/外部模型治理等。

完整优先级与验收条件见 [V1.1 融合与生产接入差距评估](../../V1.1-GAP-ANALYSIS.md)。
