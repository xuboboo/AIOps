# 对象存储构建清单

本目录固定第三方进程的 Go 构建依赖。平台通过 S3 协议访问单独的 MinIO 进程。客户端 mc 只在临时安装容器中运行。两者均从指定源代码构建，无预编译文件纳入本仓库。

| 组件 | 源码与许可 | 依赖锁 |
|---|---|---|
| MinIO | [7aac2a2](https://github.com/minio/minio/tree/7aac2a2c5b7c882e68c1ce017d8256be2feea27f) · [AGPL-3.0](https://github.com/minio/minio/blob/7aac2a2c5b7c882e68c1ce017d8256be2feea27f/LICENSE) | [minio.mod](../../../deploy/upstream/minio.mod) · [minio.sum](../../../deploy/upstream/minio.sum) |
| mc | [7394ce0](https://github.com/minio/mc/tree/7394ce0dd2a80935aded936b09fa12cbb3cb8096) · [AGPL-3.0](https://github.com/minio/mc/blob/7394ce0dd2a80935aded936b09fa12cbb3cb8096/LICENSE) | [mc.mod](../../../deploy/upstream/mc.mod) · [mc.sum](../../../deploy/upstream/mc.sum) |

2026-12-23 的 D0 构建在上述提交的 Go 模块文件基础上更新了依赖，涉及 x/net、x/crypto、压缩、gRPC、SFTP、AMQP、OpenTelemetry 等。保留上游程序源码。`scripts/shared.py` 核对模块版本与内容摘要，然后在原模块目录用 Go 1.27.5、`-modfile` 和 `-mod=readonly` 编译 Linux/amd64 二进制。依赖文件摘要、工具链或源码版本改变后必须重建。第三方服务仍需独立维护，现有 D0 组合仅用于开发和验收。

复核时使用 `go version -m .local/tools/minio`、`govulncheck -mode binary .local/tools/minio` 及同样的 mc 检查，再运行 `tests/test_shared.py` 和知识库、工单、制品、堡垒机用例。工具报告与检查时间、数据库版本、编译目标和调用范围相关，发布前须重新检查。
