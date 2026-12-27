# 堡垒机 SSH 交互、文件与审计验证记录（2026-12-27）

## 范围

在保留原有 `readonly`（viewer 三项检查）和 `files`（exchange 报告交换）模式的基础上，扩展 T10：

- 新增 `ssh` 交互模式：PTY、任意 Shell 命令、维度和空闲超时、一次性连接票据、逐次鉴权、撤权/强制中断。
- 命令审计：提交的 Shell 命令行独立写入 `commands` 表（会话、用户、命令、时间、风险等级、放行/阻断与原因）；命令黑名单为正则表达式，命中时不发送 Enter 并记录。
- 终端录像：`terminal_events` 保存每段输入/输出字节流，会话结束后合成 asciicast v2，写入对象存储；带 SHA-256 摘要，回放需权限并记录查看人。策略 `recording` 在 SSH 模式强制为 true，保留期由 `retention_days` 控制。
- SFTP 文件管理：列表、分块上传、分块下载；访问范围限定在策略 `file_root`，网关同时对符号链接做 RealPath 范围校验；每次文件操作进入 `operations` 审计并记录字节数/SHA-256。
- 生产 SSH 主机：不再限定 `test=true`/“测试”环境；必须存在主机证明（attestation）、账号用途含 `bastion`、活动服务器/账号，并通过策略、授权和审批。只读/报告交换仍限隔离测试主机。堡垒机证书新增 OpenSSH `permit-pty` 扩展。
- 界面：删除 6 个独立堡垒机菜单，合并为「资产与配置 → 运维访问」单页的页内标签；资产台账行和服务器详情增加“运维访问”入口。原 API 与权限仍独立，策略/申请/审批/审计不因菜单合并而放开。

## 验证

- `go test -p 1 ./...`：通过（串行运行，避免 Windows 上 delivery 的 Git 文件 URL 用例与其它包并发时偶发失败）。
- `npm --prefix frontend run type-check`：通过；生产 bundle 构建通过。
- `python -m unittest test_bastion -v`：7 个用例通过，含新增 `test_interactive_ssh`。
- `python browser_bastion.py`：通过。用真实浏览器从 `/asset/bastion?tab=requests` 建立只读会话、执行检查、查看回放与审计详情；确认原 `/bastion/*` 菜单已消失，统一入口可正常使用。
- `python browser_bastion_ssh.py`：通过。用真实浏览器从 `/asset/bastion?tab=requests` 建立 SSH 交互会话，输入 `echo $((6*7))` 并看到输出 `42`；结束后 `/asset/bastion?tab=commands` 显示该命令为“已放行”。
  - 使用根 `compose.yaml` 部署的隔离项目 `aiops-check`（HTTPS 14443，镜像前缀 `aiops-check`）做集成实测。
  - 新建一台 `test=false`、环境为“生产”的隔离 SSH 主机和 `operator` 账号，确认 SSH 交互模式不再受测试主机限制。
  - 一次 281,600 字节文件通过 64 KiB 分块上传、列表、下载并校验 SHA-256（网关/前端每分片 64 KiB）。
  - 运行 `echo` 命令后读取 `commands` 表可看到命令及放行结果；`touch /tmp/denied` 命中 `^touch\s+/tmp/denied` 被阻断、命令记录可查，SFTP 列表确认远端未创建该文件。
  - 使用 `exit` 结束后，`/sessions/{id}/operations` 显示上传/下载成功与摘要，`/sessions/{id}/playback` 的 asciicast 摘要校验通过且包含命令与输出，`/commands` 可查允许/阻断记录。
  - 会话结束后 `recorded=true`；原有撤权、空闲/到期、指纹不符、策略变更、只读和文件交换 6 个用例无回归。

## 边界

- `ssh` 模式使用平台签发短时 SSH 证书（账号凭据的 CA 签名），不支持密码/静态私钥登录；`root` 账号仅允许用于堡垒机模块，且仍需主机证明和策略。
- 命令记录来自 PTY 键盘行的最佳努力解析（Tab 补全、历史方向键等不会改变已记录的原始终端事件）；完整终端录像保留原始输出，命令记录只是结构化索引。
- 单文件传输上限 64 MiB，网关/前端使用 64 KiB 分块。尚不支持断点续传、目录打包、删除/重命名等文件管理动作。
- 仍无 `controlled` 独立模式、RDP/VNC、数据库代理、多级审批、MFA、录像加密与开场前可写硬门禁；生产高权 R08/R09 的独立验收仍然未完成。
- 本次验收使用隔离项目；未把该记录当作真实生产主机/生产高权门的签收。
