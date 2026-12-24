# AIOps

<p align="center">
  <strong>AIOps 智能运维平台</strong><br />
  在同一个工作台管理资产、查看告警、执行巡检和处理工单。
</p>

<p align="center">
  <a href="#看看实际效果">查看演示</a> ·
  <a href="#快速开始">开始使用 AIOps</a>
</p>

<p align="center">
  <a href="#能做什么">功能一览</a> ·
  <a href="#更多用法">更多用法</a> ·
  <a href="#文档导航">文档导航</a> ·
  <a href="docs/CHANGELOG.md">更新日志</a>
</p>

**AIOps 把日常运维操作放进一个工作台。** 可以从一条告警查看资产和指标，生成分析报告，再转工单跟踪处置结果。

## 看看实际效果

<details>
<summary><strong>展开演示 · 九个业务模块与 CPU 告警</strong></summary>

![AIOps 本地演示环境的当前告警页面](docs/assets/demo-alerts.png)

演示中的商城 CPU 告警通过本地 Webhook 接收。可沿着告警、监控指标、分析报告和工单体验排障流程。

</details>

## 选择使用方式

| 使用方式 | 适用场景 | 入口 |
| --- | --- | --- |
| 隔离演示 | 用预置资产、告警和工单体验九个模块 | [快速开始](#快速开始) |
| D0 空白实例 | 登记自己的测试资产并配置业务权限 | [部署指南](docs/deploy/README.md) |
| 已运行的实例 | 保留部署端口和已有业务配置进行升级 | [升级](#升级) |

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

### 让 Agent 帮你安装

把这段指令发给能够运行本地命令的 Agent。

> 请阅读 AIOps 仓库的 docs/AGENT_INSTALL.md，按其中步骤启动隔离演示，确认服务可用后告诉我登录入口。

<details>
<summary><strong>手动安装步骤</strong></summary>

#### 1. 获取代码

```powershell
git clone https://github.com/xuboboo/AIOps.git
Set-Location AIOps
```

#### 2. 安装依赖并启动演示

首次构建需要网络和可用的本机 18443 端口。

```powershell
python -m venv .venv
.\.venv\Scripts\python.exe -m pip install --only-binary=:all: -r tests/requirements.txt
.\.venv\Scripts\python.exe scripts/demo.py up
```

#### 3. 登录工作台

打开[演示工作台](https://localhost:18443/)，使用 `admin` 登录。随机初始密码保存在 `.local/aiops-demo/secrets/install/admin-password`，证书信任及复核账号说明见[演示指南](docs/deploy/quickstart.md#无业务数据时直接试用)。

#### 4. 验证演示

```powershell
.\.venv\Scripts\python.exe scripts/demo.py verify
```

验证使用本机 Chrome 逐页检查菜单和知识搜索，结果见[演示验证说明](docs/deploy/quickstart.md#无业务数据时直接试用)。

</details>

### 试一个任务

1. 打开「告警与事件 → 当前告警」，查看「商城计算节点 CPU 超过 90%」。
2. 在「可观测性」查看计算节点的 CPU 趋势，在「智能运维 → 记录」查看商城 CPU 的分析结果。
3. 回到告警详情，记录处置说明或转为工单。其他模块的操作路径见[九个模块快速上手](docs/deploy/quickstart.md)。

### 停止闲置的演示实例

运行 `python scripts/demo.py stop` 前先激活演示使用的虚拟环境。停止后保留演示进度，可运行 `python scripts/demo.py start` 恢复。

## 部署自己的实例

按 [D0 部署指南](docs/deploy/README.md)启动空白实例。默认入口为 [本机工作台](https://localhost/)。管理员登录后可看到已安装模块，在「系统管理 → 开通业务入口」为所在组授予入门权限。审批、执行和资源访问按业务范围单独授权。

## 更多用法

- **专业监控** · SigNoz 与 Langfuse 查询已通过协议及权限测试。连接实际环境需要配置服务地址、证书和只读凭据。[专业集成指南](docs/deploy/professional.md)
- **Ansible** · 已在隔离 SSH 目标验证受控只读巡检，包含模板审核、作业审批和结果回传。[Ansible Runner](docs/deploy/professional.md#t03-19-ansible-runner)
- **大模型** · 支持配置 OpenAI 兼容接口和 DeepSeek，已用本地 Qwen 验证报告解读和知识问答。Ollama、vLLM 和云服务实例需要分别联调。[模型配置与验收](docs/models.md)

## 访问控制与数据

业务推理限定在受信的本地模型服务，每次调用需要确认。公网模型可用固定短句测试。模型不可用时，页面保留本地规则分析或知识检索结果。当前部署和验收面向单机开发及隔离验证。[模型数据处理规则](docs/models.md#业务资料的处理范围)

## 升级

在原仓库目录按已有实例端口升级，先备份数据库与部署目录，并确认没有执行中的任务。[原端口升级步骤](docs/deploy/quickstart.md#已经部署过旧版本)

<details>
<summary><strong>自定义端口与部署目录</strong></summary>

升级时传入已有 HTTPS 端口，例如 `python scripts/upgrade.py --port 10443`。在原部署目录执行，详见[原端口升级步骤](docs/deploy/quickstart.md#已经部署过旧版本)。

</details>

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

## 贡献者

提交作者和历史记录可在 GitHub 查看。[贡献者](https://github.com/xuboboo/AIOps/graphs/contributors)
