# 专业监控、受控巡检和本地推理

## T02-12、T02-14、T09-14 专业监控

部署管理员应先确认数据隔离和使用许可。每个后端需要只读凭据、已批准的 HTTPS 地址和可校验的服务证书。平台容器需要通过受控网络解析并连接该地址。默认隔离部署没有公网出口。原生 UI、原始日志和 Prompt 明细仍不开放。

1. 在平台中登记本组 API 凭据。SigNoz 使用 API Key，Langfuse 使用项目 Secret Key。记录凭据 ID。不要把密钥放进命令行。
2. 在「连接管理 → 登记目标」选择 SigNoz 或 Langfuse，填写 DNS 名称、端口、凭据和公开的 CA 证书；Langfuse 的登录名填项目公钥，自托管 v3 勾选使用 `/api/public/metrics`。请求路径由平台按类型固定，不能自定义。主机名须为 DNS 名称，平台按该名称和 CA 校验证书。也可以在部署目录执行下方命令，效果相同。
3. 在连接管理选择目标，新建可观测服务连接，测试并关联 `observability/<组 ID>`。为使用者授予对应组的连接使用、实例创建、监控创建与目标读取权限。
4. 从可观测性 → 监控管理登记实例，进入基础设施绑定已授权资产。对监控对象授予读取权限。使用以下标识配置采集。撤销目标读取后应无法再查询。

```powershell
.\.venv\Scripts\python.exe scripts/monitor_target.py signoz --deployment-port 443 --name ops-signoz --host signoz.example.org --ca ca.pem --credential <凭据UUID>
.\.venv\Scripts\python.exe scripts/monitor_target.py langfuse --deployment-port 443 --name ops-langfuse --host langfuse.example.org --ca ca.pem --credential <凭据UUID> --public-key <项目公钥>
```

命令行以部署目录中的初始管理员账号调用同一接口。重名目标会被拒绝。同一后端的服务证书只能被一个监控实例认领。

SigNoz 目标需提供 `/api/v1/health` 和 [v5 查询接口](https://signoz.io/docs/metrics-management/query-range-api/)。采集侧为信号设置 `aiops_target_id` 和 `aiops_monitor_id` 两个属性，填写完整资产和监控 ID。指标名称与 `backend/internal/observability/write.go` 对应。趋势页的日志量及链路跨度数量按时间桶统计，不返回原始记录。混合标签和越权数据将被拒绝。采样桶最小 60 秒。

Langfuse 目标需提供 `/api/public/health` 和 [Metrics API](https://langfuse.com/docs/metrics/features/metrics-api)。默认走 `/api/public/v2/metrics`，自托管 v3 在登记目标时选择 v3 指标，指向 `/api/public/metrics`。调用与费用页面显示埋点所需的观测名称 `aiops-<监控UUID>`。对需要计数的模型生成记录设置这个名称。每条匹配观测计一次，统计最近一小时的输入输出 Token、调用数和已上报费用。无数据时不会估算。请在单个项目内隔离数据来源，避免非授权采集器写入相同标签。

本轮使用固定响应的独立 TLS 服务验证两种协议、权限与撤权。没有完成真实产品部署、许可、各版本兼容性、深链和租户隔离的专项验收。

## T03-19 Ansible Runner

进入自动化运维 → 作业模板，创建版本时选择 Ansible Runner 受控巡检 v1，选择健康、运行时长或磁盘检查。由其他账号审核版本，再发起作业、预检测试主机和账号，提交审批。审批后查看作业详情的批次、每步结果和耗时。

执行节点使用 `deploy/Ops.Dockerfile` 和哈希锁定的 Linux amd64 依赖。每个步骤在临时目录生成只读 Playbook。Runner 的本地 URI 任务经过专用 Unix 套接字调用已经校验主机指纹的 Go SSH 会话。目标凭据不会写入 Playbook。Ansible 启动时间计入单步超时，默认 30 秒。首次构建需要访问 Python 镜像和依赖源。

已确认失败或部分失败的作业可由申请人重新预检和申请。操作会新建作业，权限、版本和目标再次核验，需重新审批。未知状态禁止直接重试。未开放用户上传任意 YAML、远程软件安装和配置写入。

## T06、T07 本机模型

仅用于本机隔离演示。先按[快速上手](quickstart.md)启动演示项目，再执行下面的命令。

```powershell
.\.venv\Scripts\python.exe scripts/local_inference.py
```

首次下载 [Qwen2.5 0.5B Instruct GGUF](https://huggingface.co/Qwen/Qwen2.5-0.5B-Instruct-GGUF) 并校验 SHA-256。脚本使用固定摘要的 llama.cpp 容器，通过独立内部网络 `10.238.177.0/28` 与演示平台通信，不发布主机端口。若该网段冲突应先分配独立网段。升级重建平台容器后重新运行命令。已有默认模型时不会切换默认选项。

打开[连接管理](https://localhost:18443/connections)测试「本地 Qwen 0.5B」。在知识库搜索 CPU 后展开「依据搜索结果提问」，或在智能运维记录点击复查，展开「模型辅助解读」。这两处使用管理员自己的推理配置。业务组要让自己的成员请求解读，按[模型配置](../models.md)把本机模型登记为连接后，在「AI 设置」选择它；记录页随之显示「本机模型辅助解读」，发送的是代号化的事实清单。核对发送内容再确认。小模型用于验证调用链和界面，不保证诊断正确性。可执行 `docker stop aiops-demo-qwen` 释放内存并验证离线回退。其他接入方式见[模型配置](../models.md)。

## 本机验收记录

| 路径 | 检查结果 | 边界 |
|---|---|---|
| T02、T09-14 | 在 aiops-check 通过独立 HTTPS 测试服务分别检查 SigNoz v5 与 Langfuse Metrics v1、v2，回收资产权限后各查询返回 404 | 仅协议、范围与权限测试 |
| T03-19 | 从模板审核到作业审批、执行、回传成功，测试 SSH 目标按序接收健康与磁盘检查。执行器镜像独立测试验证失败不自动重试、新调用和取消 | 受控只读步骤 |
| T06、T07 | 演示环境浏览器实际点击知识问答和运维报告推理，两个界面均显示本机模型回答 | 验证调用链，未对正确率评分 |
| 回归 | 原集成套件加 Runner 共 42 项通过，专业监控测试 1 项单独通过。浏览器检查 37 个业务页面，376 次 API 响应未发现错误 | 未对所有规划条目逐项进行生产验收 |

代码检查覆盖 Go 测试、go vet、前端类型和构建、npm audit、变更脚本的 Ruff 检查。部署默认不开放公网出站。外发仍需另行落实 T06-D 的字段白名单和策略验收。不要对敏感数据启用外部推理。
