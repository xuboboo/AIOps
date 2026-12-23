# AIOps 智能运维平台

[巡检、配置和备份](docs/deploy/operations.md) · [专业监控、Ansible 和本地推理](docs/deploy/professional.md) · [模型接入与回退](docs/models.md) · [九个模块快速上手](docs/deploy/quickstart.md) · [本地部署与授权](docs/deploy/README.md) · [分模块实测](docs/deploy/evidence/first-runs.md) · [开发任务与验收范围](docs/00-总体架构与公共契约/README.md)

本仓库包含 Go 服务、Vue 3 控制台、PostgreSQL 迁移、D0 部署器和验收用例。各业务模块以 v1 契约接入 Platform，可按依赖独立组合。在本地启动后使用 [HTTPS 工作台](https://localhost)，账号为 `admin`，首次密码仅保存在本机 `.local/aiops/secrets/install/admin-password`。管理员首次登录就能看到所有已安装模块。点击“开通业务入口”给所在组开通入门操作。

要直接试用已有业务数据的九个模块，按[演示安装步骤](docs/deploy/quickstart.md#无业务数据时直接试用)运行 `scripts/demo.py up`，打开[本机演示工作台](https://localhost:18443/)。旧版用户可按[原端口升级](docs/deploy/quickstart.md#已经部署过旧版本)。

当前定位为 D0 开发和隔离验证。模型调用需要管理员配置和逐次确认。未验证的专业产品页面、通用脚本及不受控终端保持关闭。生产部署和功能开放以对应专项验收记录为准。

[完整文档目录](docs/README.md)
