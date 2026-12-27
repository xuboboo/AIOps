# 持续集成 / OTA 改动本地隔离部署验证（2026-12-27）

范围：用当前工作树的最新代码重新构建全部 AIOps 镜像，在隔离项目中启动完整栈，验证部署、迁移、登录与第二步 OTA 项目令牌接口/页面。**这不是 T09 全量验收，也不是外部 Git/目标机/Nexus/Harbor 的联网联验。**

## 环境

- 项目：`aiops-ci-verify`；Web `http://127.0.0.1:10086`；Alertmanager `127.0.0.1:10414`。
- 镜像：`aiops-ci-verify/<service>:1.1.0`；secrets 在 `.local/aiops-ci-verify/secrets`（测试后清理）。
- 源码基线：本轮工作树（含 `014_real_source.sql`、`015_ota_project_api.sql`）。

## 结果

- `docker compose -p aiops-ci-verify -f compose.yaml build`：18 个自研镜像全部构建成功。
- `docker compose ... up -d --wait --wait-timeout 300`：退出 0；**19 个长期服务 healthy，3 个 one-shot 容器 Exited (0)**。
- 数据库确认：`delivery.migrations` 含 `014_real_source.sql`、`015_ota_project_api.sql`；`delivery.builds` 有 `source_kind`、`inputs` 列；`delivery.ota_project_tokens` 表存在。
- API 冒烟（真实 HTTP + 数据库）：
  - `/api/v1/auth/options` 200；admin 初始密码首登改密后重新登录成功；
  - `/api/v1/status` 返回 9 个启用模块，状态无 unavailable；
  - 创建 OTA 项目、项目令牌（明文仅返回一次）、令牌列表；
  - 带 `Authorization: Bearer <项目令牌>` 的 `GET /hooks/delivery/ota-project/packages?project=<项目>` 返回 200 与空 `items`；
  - 无令牌 401；令牌 + 错误项目 401；空创建请求 409；吊销后原令牌 401。
- 页面（本机 Chrome，Playwright）：
  - 登录后 `/delivery/ota` 可打开，OTA 项目出现；
  - 「接口管理」显示「自动化项目接口」「项目接口令牌」与接口说明，吊销后的 `ci-smoke` 令牌行可见，页面无 page error。
  - 该步发现并修复了一个前端缺陷：令牌列表接口返回 `{items}`，初版把它当数组使用；已改为读取 `.items` 后重新构建 gateway 并复测。
- 截图：[ci-ota-tokens-2026-12-27.png](ci-ota-tokens-2026-12-27.png)。

## 仍待独立实测

- 真实 Git 远程拉取（公开 HTTPS / Token / SSH / 私有 HTTP），特别是交付容器的 egress 连通性；
- 真实 SSH 目标服务器的非 `publisher` 账号、自定义目录部署与回读；
- 真实 Nexus raw、Harbor OCI 推送（本轮只有模拟协议测试）；
- Webhook/tag 自动触发、由构建自动调用 OTA 项目接口创建版本；
- 全量 T09 验收、真实生产数据备份恢复与生产访问门禁。
