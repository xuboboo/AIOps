# 统一业务审计接收契约 v1

> **V1.1 回填口径（2026-12-23）**：按[用户决策覆盖记录 V1.1](../00-总体架构与公共契约/user-decisions-v1.1.md)执行——默认 Web 端口 HTTP 直出、不强制 443/SSL；内部 mTLS 为可选生产加固（开发默认 HTTP + 服务 Token/身份头）；出站首期默认允许；执行池首期同机逻辑隔离；Langfuse 不设额外限制；T07 底座为 WeKnora。本文与上述冲突的旧表述以本口径及覆盖记录为准。

## 入口与身份

Platform 提供 `POST /internal/platform/v1/audit/events`。调用必须使用模块服务身份。开发和正式环境均通过 8443 mTLS 绑定 `service_id`，不接受服务令牌代替。网关清除客户端伪造的身份头，`module`、`service_id`、`request_id` 和委托主体从认证上下文或受信请求上下文取得。

模块提交的事件至少包含 `action`、`result`、`resource`、`occurred_at`、`event_id` 和脱敏 `diff`。`actor` 由 Platform 生成或校验为认证用户、委托用户或服务主体，不能仅信任请求体中的 actor。

## 事件格式

```json
{
  "event_id": "uuid",
  "action": "server.read",
  "result": "allowed",
  "resource": {"type": "server", "id": "s1"},
  "occurred_at": "2026-12-18T00:00:00Z",
  "diff": {}
}
```

Platform 持久化 `module`、`service_id`、`actor`、`delegation_id`、`request_id` 和接收时间。相同 `event_id` 重复提交必须幂等，不同内容复用同一 ID 返回 409。秘密、访问令牌和完整凭据禁止进入审计。

## 验收

验证成功、拒绝、失败三类结果，按 `request_id` 查询，服务身份与模块绑定，委托主体一致性，重复事件幂等，冲突事件 409，非法身份 401/403，敏感字段脱敏，服务停用后拒绝接收。

## 当前实现

Platform 已提供 `POST /internal/platform/v1/audit/events`。服务身份仅由内部 8443 mTLS 受信证书指纹映射确认，模块名按服务账号校验，actor 由 Platform 生成，event_id 重复提交幂等。模块 outbox、拒绝和失败事件的业务事务接入仍由各模块完成。

`diff` 缺省为 `{}`，只接受至多 256 字节的 JSON 对象，字段限 `added`、`updated`、`removed` 三项可选的无符号 32 位整数计数。明细、自由文本、null 和未知字段返回 400，不占用事件 ID。相同事件 ID 的计数变化返回 409。
