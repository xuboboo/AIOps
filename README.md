# AIOps 智能运维平台

**在一个工作台管理资产、排查告警、执行巡检和跟踪工单。**

[实际效果](#看看实际效果) · [功能一览](#能做什么) · [快速开始](#快速开始) · [文档导航](#文档导航) · [开发指南](#面向开发者)

## 看看实际效果

下图来自 AIOps 本地演示环境。左侧是九个业务模块，当前页面显示通过本地 Webhook 接收的模拟商城 CPU 告警。

![AIOps 演示环境中的九个业务菜单与当前告警](docs/assets/demo-alerts.png)

## 能做什么

| 模块 | 可以完成的操作 |
| --- | --- |
| 资产与配置 | 登记资产，按环境和业务系统组织资源，查看依赖关系 |
| 可观测性 | 绑定监控目标，查看 Prometheus 指标趋势 |
| 自动化运维 | 创建巡检模板，经审批后运行健康与磁盘检查，查看执行明细 |
| 持续集成与交付 | 查看 Git 构建、制品摘要与发布结果，在受限测试目录执行发布 |
| 告警与事件 | 接收 Webhook 告警，确认、记录处置或转工单 |
| 智能运维 | 按业务系统和环境生成规则分析报告，使用本地模型辅助解读 |
| 知识库 | 检索、编辑和比较文档版本，依据授权的检索结果向本地模型提问 |
| 运维工单 | 领取、处理和提交解决结果，由申请人确认 |
| 运维访问与堡垒机 | 审批访问申请，执行策略允许的受限操作，查看会话审计 |

## 快速开始

以下步骤已在 Windows PowerShell 与 Docker Desktop 的 Linux 容器环境验证。准备 Docker Compose v2、Git、Python、Go 和 Node.js。版本要求及首次下载依赖见[安装说明](docs/deploy/README.md#安装)。

在仓库根目录启动隔离演示。首次构建需要网络和可用的本机 18443 端口。

```powershell
python -m venv .venv
.\.venv\Scripts\python.exe -m pip install --only-binary=:all: -r tests/requirements.txt
.\.venv\Scripts\python.exe scripts/demo.py up
```

打开[演示工作台](https://localhost:18443/)，使用 `admin` 登录。随机初始密码保存在 `.local/aiops-demo/secrets/install/admin-password`，证书信任及复核账号说明见[演示指南](docs/deploy/quickstart.md#无业务数据时直接试用)。

### 试一次告警排查

1. 打开「告警与事件 → 当前告警」，查看「商城计算节点 CPU 超过 90%」。
2. 在「可观测性」查看计算节点的 CPU 趋势，在「智能运维 → 记录」查看商城 CPU 的分析结果。
3. 回到告警详情，记录处置说明或转为工单。其他模块的操作路径见[九个模块快速上手](docs/deploy/quickstart.md)。

### 部署自己的实例

按 [D0 部署指南](docs/deploy/README.md)启动空白实例。默认入口为 [本机工作台](https://localhost/)。管理员登录后可看到已安装模块，在「系统管理 → 开通业务入口」为所在组授予入门权限。审批、执行和资源访问按业务范围单独授权。

## 更多用法

- **专业监控** · SigNoz 与 Langfuse 查询已通过协议及权限测试。连接实际环境需要配置服务地址、证书和只读凭据。[专业集成指南](docs/deploy/professional.md)
- **Ansible** · 已在隔离 SSH 目标验证受控只读巡检，包含模板审核、作业审批和结果回传。[Ansible Runner](docs/deploy/professional.md#t03-19-ansible-runner)
- **大模型** · 支持配置 OpenAI 兼容接口和 DeepSeek，已用本地 Qwen 验证报告解读和知识问答。Ollama、vLLM 和云服务实例需要分别联调。[模型配置与验收](docs/models.md)

## 权限与数据

业务推理限定在受信的本地模型服务，每次调用需要确认。公网模型可用固定短句测试。模型不可用时，页面保留本地规则分析或知识检索结果。当前部署和验收面向单机开发及隔离验证。[模型数据处理规则](docs/models.md#业务资料的处理范围)

## 升级

在原仓库目录按已有实例端口升级，先备份数据库与部署目录，并确认没有执行中的任务。[原端口升级步骤](docs/deploy/quickstart.md#已经部署过旧版本)

## 文档导航

| 想了解 | 阅读 |
| --- | --- |
| 安装、授权与示例操作 | [部署指南](docs/deploy/README.md) · [快速上手](docs/deploy/quickstart.md) |
| 巡检、配置、备份与恢复 | [日常运维](docs/deploy/operations.md) |
| 监控、自动化与推理配置 | [专业集成](docs/deploy/professional.md) · [模型接入](docs/models.md) |
| 实测结果与适用范围 | [分模块实测](docs/deploy/evidence/first-runs.md) · [代码审计](docs/deploy/evidence/audit-2111875.md) |
| 架构、契约与规划任务 | [完整文档目录](docs/README.md) |

## 面向开发者

后端与模块服务在 [backend](backend/)，Vue 3 控制台在 [frontend](frontend/)，容器配置在 [deploy](deploy/)，部署脚本与集成测试分别在 [scripts](scripts/) 和 [tests](tests/)。

```powershell
go test ./...
npm --prefix frontend ci
npm --prefix frontend test
npm --prefix frontend run build
```

涉及容器、数据库及真实执行节点的覆盖范围和复验命令见[审计记录](docs/deploy/evidence/audit-2111875.md)。
