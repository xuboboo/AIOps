# D0 本地部署与首次使用

这是单机开发环境。使用独立的 Linux 容器部署各进程，只有 HTTPS 网关发布在本机回环地址。首次运行会创建本地 CA 和独立凭据。业务配置存于 PostgreSQL，各服务只挂载自己的只读引导目录，部署器禁用 Compose 自动加载 `.env`。无需设置数据库密码环境变量。

## 安装

本轮在 Windows、PowerShell、Docker Desktop 的 Linux/amd64 引擎、Go 1.27.5、Node.js 26、npm 11、Python 3.12 和 Git 上验证。需要可用的 Docker Compose v2、BuildKit 和本地 443 端口。初次构建需要下载 Go 模块、Linux 镜像和前端依赖。Go 1.27.4 可在允许下载时按 `go.mod` 自动选择 1.27.5。

构建脚本从 PATH 查找 Go，依据仓库根目录的 `go.mod` 选择工具链，沿用当前用户的 GOPATH。自定义安装请将 Go 的 bin 目录加入当前终端 PATH。可先用 `Get-Command go, npm, docker, git, python` 确认，避免依赖原开发机的盘符。

在仓库根目录执行以下 PowerShell 命令。已存在虚拟环境时跳过创建。

```powershell
python -m venv .venv
.\.venv\Scripts\python.exe -m pip install --upgrade pip
.\.venv\Scripts\python.exe -m pip install --only-binary=:all: -r scripts/requirements.txt
.\.venv\Scripts\python.exe scripts/check-modules.py
.\.venv\Scripts\python.exe scripts/d0.py up
.\.venv\Scripts\python.exe scripts/d0.py probe
.\.venv\Scripts\python.exe scripts/d0.py ps
```

1. 打开 [本机工作台](https://localhost)。浏览器首次使用时可能提示本地 CA 未受信任。核对 `.local/aiops/secrets/ca/tls.crt` 和 `.local/aiops/secrets/public/tls.crt`，只在隔离开发配置中信任本机生成的 CA。安装器不会更改操作系统信任库。不要导出 CA 私钥。
2. 用 `admin` 和 `.local/aiops/secrets/install/admin-password` 内的随机密码登录。建议首次进入后修改密码并妥善保管。不要将密码、引导目录、备份、终端日志或单次票据提交到代码仓库。密码更换后初始文件不会更新。
3. 点击 **工作台 → 开通业务入口**。选择所在组和需要开通的模块，核对权限及首次读取影响后确认。首次安装无业务数据，管理员可在左侧直接点击带锁的模块逐个开通。见[九个模块快速上手与独立演示](quickstart.md)。
4. 如需手动配置单项权限，可从 **组织管理 → 角色** 开始。以登记测试服务器为例，在 **服务范围** 核对资产服务 `asset` 可以代理的组，在 **首次读取** 中启用 `asset.server.read`。新增一个只含 `asset.server.create` 的角色，将其绑定到当前成员所在组，范围选 **组本身（用于新建）**。打开 **资产与配置** 新建一条测试记录。之后按需将更新等权限绑定到具体资源 ID。不同组的权限和范围不能拼接。
5. 部署主项目不会自动登记生产主机、审批目标、开启任意脚本或配置模型。不向业务账号下发部署凭据。目标核对、可信 Git 来源和构建驱动均需独立部署授权。

## 独立组合与维护

每个组合使用自己的项目名、端口、数据卷和证书。以下是完整命令样例，无需手写 Compose，清单由 `scripts/d0.py` 根据受信模块生成。切勿在已有完整项目上用子集覆盖目录。撤掉模块的目录发布会收回相关权限及令牌。

```powershell
$py = ".\.venv\Scripts\python.exe"
& $py scripts/d0.py up --project aiops-core --port 10443 --core
& $py scripts/d0.py up --project aiops-assets --port 11443 --modules asset
& $py scripts/d0.py up --project aiops-docs --port 12443 --modules asset knowledge
& $py scripts/d0.py up --project aiops-check --port 14443
& $py scripts/d0.py up --project aiops-check --port 14443 --rebuild knowledge gateway
& $py scripts/d0.py stop --project aiops-check
& $py scripts/d0.py start --project aiops-check
```

- `up` 默认构建全部选中服务，重复运行校验迁移校验和与清单版本。`--rebuild` 只构建点名的镜像和缺失项。修改前端需要包含 `gateway`。升级前留存项目的 `images.lock.json`，其中记录二进制摘要和本地镜像内容 ID。
- 一台开发机只保留一套常驻实例。验收到此为止时执行 `d0.py down --project aiops-check`（不带 `-v`），移除已退出的容器和网络并保留三份命名卷；演示结束用 `demo.py stop` 停止演示服务、隔离目标、Qwen 与 Git 镜像。需要演示时再 `demo.py start`。不要同时让主实例、演示和验收三套完整栈常驻。
- `.local/<项目名>/compose.json` 是机器生成的 Compose 清单。通过 `docker compose --project-name aiops -f .local/aiops/compose.json ps` 可独立核对。避免将包含敏感配置的完整检查输出粘贴到工单。
- 仅提供核心时无需 RabbitMQ 或 MinIO。知识、附件、制品、会话录像使用按业务隔离的桶。队列分业务和执行池授权。账号、服务证书、任务票据和操作权限分开校验。
- 运维检查、发布与堡垒机仅允许已登记主机证明、强制受限指令的隔离目标。在「资产与配置 → 账号关联 → 主机证明」登记并续期，或使用 [attest.py](../../scripts/attest.py)；两者走同一接口，地址、端口和区域取自服务器档案。登记前仍须在目标机上核对指纹和强制命令限制，参考 [测试主机](../../tests/sshd)。构建节点内置 Go 1.26.12 工具链。容器构建使用独立的 [宿主构建桥](../../backend/cmd/build-bridge/main.go)，默认不启动，不向业务容器挂载 Docker 套接字。该桥可调用本机 Docker，仅限可信的隔离开发机。
- 停用或切换执行节点前先冻结新任务，核对在途状态。状态未知时人工核实目标，禁止直接重试。生产升级、故障演练和外部接入需单独按 [部署明细](../00-总体架构与公共契约/deployment-details-v1.md) 验收。

## 复验

Go、Node、Git 和 Docker 需要在 PATH 中。验收脚本会在 `aiops-check` 中创建临时账号与合成对象、启动隔离目标、暂停节点并模拟故障。只在本机专用项目运行，不配置外部通知、真实执行目标或模型。浏览器测试使用已安装的 Chrome，校验项目网关的公钥指纹。

```powershell
$py = ".\.venv\Scripts\python.exe"
& $py -m pip install --only-binary=:all: -r tests/requirements.txt
go mod verify
go test ./...
go vet ./...
npm --prefix frontend ci
npm --prefix frontend test
npm --prefix frontend run build
npm --prefix frontend audit
& $py scripts/d0.py up --project aiops-check --port 14443
& $py -m unittest discover -s tests -v
& $py tests/browser.py
& $py tests/browser_bastion.py
```

`tests/browser.py --local` 只对主环境执行登录、页面读取和退出，要求初始密码仍有效。不带 `--local` 时，脚本还会在 `aiops-check` 中通过界面登记一个数据库目标、查看投递状态与审计变更，并由业务组成员登记一次主机证明。首页等待 15 秒，各模块的列表按一次授权读取，实例、监控或知识库积累到几百条时首页仍在这一时限内。截图写到对应项目的 `browser` 子目录，可能包含测试账号和审计信息，仅供本机查看。详细版本、已通过的场景和限制见 [实测记录](evidence/first-runs.md)。
