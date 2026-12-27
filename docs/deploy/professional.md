# 专业监控、受控巡检与模型接入

## T02-12、T02-14、T09-14 专业监控

部署管理员应先确认数据隔离和使用许可。每个后端需要只读凭据、已批准的 HTTPS 地址和可校验的服务证书。平台容器需要通过受控网络解析并连接该地址。默认隔离部署没有公网出口。原生 UI、原始日志和 Prompt 明细仍不开放。

1. 在平台中登记本组 API 凭据。SigNoz 使用 API Key，Langfuse 使用项目 Secret Key。记录凭据 ID。不要把密钥放进命令行。
2. 在「连接管理 → 登记目标」选择 SigNoz 或 Langfuse，填写 DNS 名称、端口、凭据和公开的 CA 证书；Langfuse 的登录名填项目公钥，自托管 v3 勾选使用 `/api/public/metrics`。请求路径由平台按类型固定，不能自定义。主机名须为 DNS 名称，平台按该名称和 CA 校验证书。也可以在部署目录执行下方命令，效果相同。
3. 在连接管理选择目标，新建可观测服务连接，测试并关联 `observability/<组 ID>`。为使用者授予对应组的连接使用、实例创建、监控创建与目标读取权限。
4. 从可观测性 → 监控管理登记实例，进入基础设施绑定已授权资产。对监控对象授予读取权限。使用以下标识配置采集。撤销目标读取后应无法再查询。

```powershell
.\.venv\Scripts\python.exe scripts/monitor_target.py signoz --deployment-port 10000 --name ops-signoz --host signoz.example.org --ca ca.pem --credential <凭据UUID>
.\.venv\Scripts\python.exe scripts/monitor_target.py langfuse --deployment-port 10000 --name ops-langfuse --host langfuse.example.org --ca ca.pem --credential <凭据UUID> --public-key <项目公钥>
```

命令行以部署目录中的管理员账号调用同一接口：`--deployment-port` 填网关宿主端口（V1.1 默认 HTTP `10000`；旧 HTTPS 实例填实际端口），脚本自动按部署选择 HTTP/HTTPS。管理员须先在浏览器完成首次改密；命令行工具读取 `.local/<项目名>/secrets/install/admin-password` 初值文件，改密不会回写该文件，执行前请确保其中是当前有效密码或改用浏览器界面。重名目标会被拒绝。同一后端的服务证书只能被一个监控实例认领。

SigNoz 目标需提供 `/api/v1/health` 和 [v5 查询接口](https://signoz.io/docs/metrics-management/query-range-api/)。采集侧为信号设置 `aiops_target_id` 和 `aiops_monitor_id` 两个属性，填写完整资产和监控 ID。指标名称与 `backend/internal/observability/write.go` 对应。趋势页的日志量及链路跨度数量按时间桶统计，不返回原始记录。混合标签和越权数据将被拒绝。采样桶最小 60 秒。

Langfuse 目标需提供 `/api/public/health` 和 [Metrics API](https://langfuse.com/docs/metrics/features/metrics-api)。默认走 `/api/public/v2/metrics`，自托管 v3 在登记目标时选择 v3 指标，指向 `/api/public/metrics`。调用与费用页面显示埋点所需的观测名称 `aiops-<监控UUID>`。对需要计数的模型生成记录设置这个名称。每条匹配观测计一次，统计最近一小时的输入输出 Token、调用数和已上报费用。无数据时不会估算。请在单个项目内隔离数据来源，避免非授权采集器写入相同标签。

本轮使用固定响应的独立 TLS 服务验证两种协议、权限与撤权。没有完成真实产品部署、许可、各版本兼容性、深链和租户隔离的专项验收。

## T03-19 Ansible Runner

进入自动化运维 → 作业模板，创建版本时选择 Ansible Runner 受控巡检 v1，选择健康、运行时长或磁盘检查。由其他账号审核版本，再发起作业、预检测试主机和账号，提交审批。审批后查看作业详情的批次、每步结果和耗时。

执行节点使用 `deploy/Ops.Dockerfile` 和哈希锁定的 Linux amd64 依赖。每个步骤在临时目录生成只读 Playbook。Runner 的本地 URI 任务经过专用 Unix 套接字调用已经校验主机指纹的 Go SSH 会话。目标凭据不会写入 Playbook。Ansible 启动时间计入单步超时，默认 30 秒。首次构建需要访问 Python 镜像和依赖源。

已确认失败或部分失败的作业可由申请人重新预检和申请。操作会新建作业，权限、版本和目标再次核验，需重新审批。未知状态禁止直接重试。未开放用户上传任意 YAML、远程软件安装和配置写入。

## T06、T07 本机模型接入

仓库**不随生产部署分发模型权重，也不提供任何演示推理容器或演示账号**。生产环境请按组织制度在独立受控主机/网络中部署贵方的本机推理服务，再按[模型接入](../models.md)登记到平台：

1. 在「连接管理 → 连接目标」登记本机模型地址（只接受 `aiops-inference:8000`、`host.docker.internal:8000/11434` 作为受信本机入口），配置平台托管的凭据并测试连接。
2. 建立模型连接、登记模型版本，并在「引用管理」授权给业务组。
3. 有「AI 设置」权限的管理员在「智能运维 → AI 设置」选择该模型、设定解读额度；组内成员在分析记录中核对代号化事实清单后再发起解读。

业务资料仅可发送给上述受信本机模型；外部模型当前只支持配置保存与固定短句测试，**V1.1 允许按配置外发之前必须先完成 T06-D 与 T09-11 的安全验收**。模型不可用时应保留本地规则结论；不要把不可信模型当作生产数据出口。

## 本机验收记录

| 路径 | 检查结果 | 边界 |
|---|---|---|
| T02、T09-14 | 在 aiops-check 通过独立 HTTPS 测试服务分别检查 SigNoz v5 与 Langfuse Metrics v1、v2，回收资产权限后各查询返回 404 | 仅协议、范围与权限测试 |
| T03-19 | 从模板审核到作业审批、执行、回传成功，测试 SSH 目标按序接收健康与磁盘检查。执行器镜像独立测试验证失败不自动重试、新调用和取消 | 受控只读步骤 |
| T06、T07 | 一次性验收环境使用测试模型与记录代理，核对知识问答和运维报告解读的发送内容、引用校验与降级 | 仅验证调用链与安全边界，未对正确率评分 |
| 回归 | 原集成套件加 Runner 共 42 项通过，专业监控测试 1 项单独通过。浏览器检查 37 个业务页面，376 次 API 响应未发现错误 | 未对所有规划条目逐项进行生产验收 |

代码检查覆盖 Go 测试、go vet、前端类型和构建、npm audit、变更脚本的 Ruff 检查。部署默认不开放公网出站。外发仍需另行落实 T06-D 的字段白名单和策略验收。不要对敏感数据启用外部推理。
