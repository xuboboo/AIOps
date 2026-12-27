# Alertmanager 集成验证记录（2026-12-27）

范围：把 Alertmanager 内置到 AIOps 生产 compose，并打通「页面配置分组/抑制降噪/静默 → 配置生成与热加载 → Alertmanager 接收告警 → T05 事件」的闭环，使用户无需单独编辑 Alertmanager 配置。验证环境：Windows 11 Docker Desktop 29.8.0、临时隔离项目 `aiops-am`、空 secrets 目录 `%TEMP%\aiops-am-test\secrets`、`WEB_PORT=10095`、`ALERTMANAGER_PORT=10414`（默认生产为 loopback:10404）；测试完成后隔离项目/临时 secrets/临时脚本均已清理。

## 1. 实现

| 层 | 变更 |
| --- | --- |
| compose | 新增 `alertmanager` 服务（`docker.m.daocloud.io/prom/alertmanager:v0.28.1@sha256:27c475db5fb156cab31d5c18a4251ac7ed567746a2483ff264516437a39b15ba`），uid 65532、只读 rootfs、无 gossip、`wget /-/healthy`；新增 internal 网络 `alertmanager`（`alert`、`gateway`、`alertmanager`）；`alertmanager` 另接 `ingress` 以便宿主发布；端口默认 `127.0.0.1:10404→9093`；`alert` 挂载 `${AIOPS_SECRETS_DIR}/alertmanager:/etc/alertmanager:rw` 并注入内部地址/路径 env；`gateway` 加入 `alertmanager` 网络转发回调。 |
| 初始化 | `deploy-init secrets` 新增 `alertmanager/webhook-token`（32 字节随机）、安全默认空接收器 `alertmanager/config/alertmanager.yml`、`alertmanager/data/`；权限收紧为 uid 65532、目录 0700/文件 0600；重跑/恢复复用已有令牌与 T05 已生成配置，**不覆盖、不轮换**。 |
| 数据库 | `alert/012_alertmanager.sql`：单行 `alertmanager_settings`（`group_by`、`group_wait_seconds`、`group_interval_seconds`、`repeat_interval_seconds`、`resolve_timeout_seconds`、`inhibit_rules`、`config_hash`、`applied_at`、`apply_error`、`revision`），租户全局策略。 |
| 后端 | `alertmanager.go`：校验/规范化、按环境规划来源路由（active 优先于 test；重复环境警告）、YAML 配置生成（route/receivers/inhibit_rules/global）、原子写配置、`POST /-/reload`、5 秒对账、Alertmanager status/client。`alertmanager_http.go`：`GET/PUT /api/alert/v1/alertmanager`、`POST /alertmanager/apply`、`GET/POST /alertmanager/silences`、`DELETE /alertmanager/silences/{id}`、回调 `POST /hooks/alert/alertmanager`（常量时间 Bearer 校验）。`config.go`：新增来源类型 `alertmanager`（平台托管、无需 hook 凭据、跳过逐规则触发/恢复演练但要求活跃规则）、源状态变更同步路由。`ingest.go` 抽取共享 `ingestPayload`，沿用多告警/规则映射/恢复/复发逻辑。权限：`alert.alertmanager.read/configure/silence`（组作用域全局能力，平台 `access.go` 精确白名单 + `organization.go` navigation 可见）。 |
| 前端 | 新菜单「Alertmanager 策略」(`/alert/alertmanager`)：运行状态/版本/配置哈希/已应用时间/重新应用，Prometheus 写入地址和标签契约，来源/重复环境告警，分组标签+四个时间参数+抑制规则编辑器，静默列表/新建/二次确认结束；只读/仅配置/仅静默权限矩阵。见 [Alertmanager 页面截图](alertmanager-ui.png) 与 [静默创建截图](alertmanager-ui-silence.png)。 |

## 2. 真实端到端结果（`aiops-am`）

### 2.1 全新安装（从空 secrets 目录）

`docker compose -p aiops-am up -d --wait` exit 0：**22 个服务 = 19 个长期服务全部 healthy + 3 个 one-shot `Exited (0)`**。`alertmanager` `/-/healthy` 200、版本 `0.28.1`、`127.0.0.1:10414→9093` 映射生效，初始配置正常加载，T05 启动后对账把 `alertmanager.yml` 热加载为默认策略（日志 `Completed loading of configuration file` 两次）。

> 该测试同时发现并修复一个全新安装缺陷：旧 compose 把 `rabbitmq/rabbitmq.conf` 作为单文件 bind，Compose 在 `init-secrets` 运行前创建容器时把缺失文件路径建成了目录 → `deploy-init` 报 `is a directory`。现改为挂载整个 `${AIOPS_SECRETS_DIR}/rabbitmq:/etc/rabbitmq` 目录（目录内文件由 init 写），从**完全空的 secrets 目录**复测成功。

### 2.2 API/真实 Alertmanager E2E（脚本输出：`AM_E2E_OK servers=3 rules=3 incidents=2 silence_created+deleted=1`）

1. 以平台管理员创建组/用户/角色：组作用域 `alert.alertmanager.read/configure/silence`、`alert.source.create/manage`、`alert.rule.create/manage`、`asset.server.create` 等；创建 3 台 `测试` 环境资产、1 个 `Alertmanager` 来源（平台托管，初始 `test`）与 3 条规则（`disk_full_1/2/3`）。
2. `GET /api/alert/v1/alertmanager` 返回 `status.reachable=true`、`version=0.28.1`；来源 `route_active=true`。
3. `PUT /api/alert/v1/sources/{id}` 切为 `active`（托管来源按规则+自动令牌校验，无需 hook 配置）。
4. `PUT /api/alert/v1/alertmanager` 保存：`group_by=[alertname,aiops_environment,aiops_target_id]`、`group_wait=1s`、`group_interval=5s`、`repeat=60s`、`resolve_timeout=10s`、一条抑制规则（`severity="critical"` 抑制 `severity=~"warning|info"`，same `alertname/aiops_environment/aiops_target_id`）。返回值 revision 递增、`applied_at` 非空；**磁盘配置**断言含 `group_wait: 1s`、`group_interval: 5s`、`inhibit_rules:`、`severity="critical"`、来源 receiver 名、受管 Bearer token 与 `aiops_environment="测试"`；Alertmanager `-/reload` 返回 200。
5. 以错误 Bearer 令牌 POST `http://127.0.0.1:10095/hooks/alert/alertmanager?source=...` → **401**。
6. **真实 Alertmanager 告警入口**：向 `http://127.0.0.1:10414/api/v2/alerts` POST Prometheus/Alertmanager 格式告警（labels：`alertname=DiskFull, aiops_environment=测试, aiops_target_id=<server1>, aiops_rule_id=disk_full_1, severity=warning`；annotation `value=95, observed_at=...`；`startsAt=now`）→ Alertmanager 按 `group_wait=1s` 分组后调用内置 webhook 回调 → T05 创建 `DiskFull rule 1` incident，state `unacknowledged`、value `95`（真实跨服务、跨网络闭环）。
7. **静默生效/解除**：`POST /api/alert/v1/alertmanager/silences`（matcher `aiops_rule_id = disk_full_2`, 10 分钟, 中文 comment）→ 201；列表显示 `state=active`；向 Alertmanager POST 第二条告警 → 等待 6 秒 **T05 无该目标事件**（被静默阻断）；`DELETE /api/alert/v1/alertmanager/silences/{id}` → 204；列表不再含该静默；随后同告警重新投递在 T05 创建第二个 incident。
8. `POST /api/alert/v1/alertmanager/apply` 再次成功（`reachable=true`、`applied_at` 更新）。

### 2.3 浏览器 E2E（Playwright + 本机 Chrome，无 mock）

使用组作用域权限用户登录真实 `aiops-am`：
- 页面 `/alert/alertmanager` 正常加载（标题/版本 0.28.1/状态、右上方「保存配置」与「重新应用配置」），1440 宽度 `scrollWidth-clientWidth=0`，控制台/页面错误 0。
- 点击「新建静默」→ 填 `aiops_rule_id = ui_silence_e2e`、`instance =~ web-[0-9]+` 与中文原因 → 保存后列表出现该静默与「生效中」、原因/创建人/时间（见 [截图](alertmanager-ui-silence.png)）。
- 行内「结束静默」→ 二次确认「确认结束」→ 列表刷新后该静默消失。
- 修改 `group_wait` 1→2 秒 → 点击页首「保存配置」→ `PUT /api/alert/v1/alertmanager` 200、返回 `group_wait_seconds=2`、`status.reachable=true`；页面配置版本 **V3→V4**、revision 递增（真实后端 + 真实 Alertmanager 热加载）。
- 结果：`AM_UI_E2E_OK`。

### 2.4 自动化测试与 BOM

- `go test -count=1 ./backend/internal/alert/...`、`./backend/cmd/deploy-init/...`、`./backend/internal/platform/...` 通过（新增 `alertmanager_test.go` 覆盖配置生成/来源规划/校验、`alertmanager_init_test.go` 覆盖初始化幂等/不覆盖 T05 配置、`global_access_test.go` 覆盖全局权限白名单）；`go vet ./...` 通过。
- 前端 `npm run type-check`、`npm run build` 通过（含新页面 chunk）。
- `bom.py generate/verify`：**22 services、7 个外部 digest pin、16 个锁定文件、48 个内嵌 manifest/迁移**，PASS；`docker compose config --quiet` exit 0。

## 3. 未验证/边界

- 未内置 Prometheus/OTel/Loki/Tempo；Prometheus 规则仍由外部提供并按上述标签契约标注；本轮以 Alertmanager v2 API 直接注入告警，等价于 Prometheus Alertmanager 写入端，未接真实 Prometheus 规则计算。
- 本轮真实 E2E 断言了 firing→事件、静默阻断/解除与配置热加载；`resolved`→恢复沿用既有 `ingestPayload`（未在本次 Alertmanager E2E 单独断言）；抑制规则已成功写入并 reload（AM 接受配置），未发 critical/warning 对照样例断言实际抑制行为。
- T05↔Alertmanager 内部 API 为明文 HTTP（仅 internal 网络）；Alertmanager 宿主 API 默认 loopback 且无认证，远程 Prometheus 必须通过受控网络/防火墙；未做 Alertmanager 自身高可用/gossip 集群。
- R18/R21 的 `aiops-check` 集成用例与 T09 验收仍未跑（原因见 [生产加固验证记录](production-hardening-2026-12-27.md)）；本轮 Alertmanager E2E 不改变该结论。
- 测试完成后 `aiops-am` 容器/卷/网络、临时 secrets 与浏览器脚本均清理；保留源码、文档与本证据截图。
