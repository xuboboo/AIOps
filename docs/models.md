# 模型接入

在「连接管理 → 我的推理模型 → 添加模型」选择服务，填写配置名、Base URL、API Key、模型名、超时和输出上限。每位管理员拥有独立配置和默认项。编辑同名配置时需要重新输入密钥。测试会向实际服务发送一条短消息，可能产生费用。

通过 OpenAI Chat Completions 协议请求，根地址自动补全 /v1/chat/completions。支持 OpenAI、DeepSeek 和兼容该协议的服务。Docker Desktop 本机 Ollama 与 vLLM 使用 host.docker.internal 的 11434 和 8000 端口。远程地址仅支持公网 HTTPS 443。外部模型服务需自行部署或开通。不要向不可信服务发送密钥或业务信息。

部署默认关闭外网。在隔离开发机确认允许平台服务访问外部网络后，可以运行下面的命令临时连接项目出口网络。它允许平台容器访问外网，不能替代生产环境的出站防火墙。演示项目请将 aiops 换成 aiops-demo。重建容器后需要重新配置。

```powershell
docker network connect aiops_ingress aiops-platform-1
```

在智能运维报告展开「模型辅助解读」，或在知识搜索结果展开「依据搜索结果提问」。先核对将发送的摘要或前四条命中文档片段，再确认推理。结果仅显示在当前页面。网络、认证、内容过滤或格式异常时保留本地规则结论和检索结果。默认模型不会自动发送资料。规则过滤不能识别所有敏感数据。

停用临时出口可运行 `docker network disconnect aiops_ingress aiops-platform-1`。

## 隔离演示模型

执行 `.\.venv\Scripts\python.exe scripts/local_inference.py` 可为本机演示项目接入独立的 Qwen 0.5B 推理服务。该服务使用容器网络专用地址 `http://aiops-inference:8000/v1`。见[启动与验证步骤](deploy/professional.md)。

## 验收边界

「模型与价格版本」用于登记计价资料，登记后不会自动成为推理配置。测试通过的标准为收到非空模型回答。连接失败时先检查出站网络和服务监听地址，再检查鉴权、模型标识和协议路径。不要把密钥写入 URL。

本地验证覆盖五类配置保存、默认项唯一性、密钥不回显和删除。Go TLS 测试服务检查请求路径、认证头、输出上限、正常回答和 503 响应。另在 Chrome 中用本地 Qwen 权重实测了连接测试、知识检索问答和运维报告解读。云服务、Ollama 与 vLLM 实例需要独立联调。
