# 原生 Responses 流式恢复

在「系统设置 → 网关服务 → 请求转发行为」中分别控制「流式加密历史自动恢复（SSE）」和「账号准入异常自动恢复」。保存后当前节点的新请求生效，其他节点最多缓存旧配置 5 秒。正在处理的请求使用同一份配置快照。读取设置失败时两种恢复都停用。旧版管理端未提交的字段会保留，这两项恢复的配置和诊断沿用已有存储，无需为它们单独迁移。

| 管理 API 字段 | 默认值 | 作用 |
| --- | --- | --- |
| `openai_sse_recovery_enabled` | 开 | 加密恢复总开关。关闭后保留子项偏好，停止使用这条路径的下一轮记录 |
| `openai_sse_recovery_precise_enabled` | 开 | 仅移除一个符合条件的旧推理密文，在同一账号重试 |
| `openai_sse_recovery_redacted_enabled` | 开 | 识别明确错误码、已知脱敏提示和相符的失败结构 |
| `openai_sse_recovery_lossy_enabled` | 关 | 多个候选项无法准确定位时尝试用可读旧历史继续，可能丢失上下文 |
| `openai_sse_recovery_next_turn_enabled` | 开 | 记录已确认的失效推理项，下一轮只过滤仍满足条件的项 |
| `openai_sse_recovery_cross_thread_enabled` | 开 | 仅允许强证据确认的失效项跨会话共享，仍受账号、用户、API Key、分组、模型和实际线路隔离 |
| `openai_sse_recovery_ttl_hours` | 24 | 明确失效项的保存时长，1 至 168 小时 |
| `openai_sse_recovery_suspect_enabled` | 关 | 已脱敏的拒绝只在原会话对相同历史尝试一次，依赖脱敏识别和下一轮恢复 |
| `openai_sse_recovery_suspect_ttl_minutes` | 10 | 疑似记录保存 1 至 30 分钟 |
| `openai_admission_recovery_enabled` | 关 | 独立控制账号准入恢复 |
| `openai_admission_recovery_same_account_enabled` | 开 | 允许在原账号、原线路按原请求最多再试一次 |
| `openai_admission_recovery_delay_ms` | 500 | 同账号重试等待 0 至 3000 毫秒，客户端取消会中断等待 |
| `openai_admission_recovery_failover_enabled` | 开 | 对不依赖原账号的请求，允许调度器选择一次备用账号 |
| `openai_sse_recovery_enhanced_output_enabled` | 开 | 两种恢复共用。按完整帧识别安全心跳，保留不确定内容的重放保护 |

## 哪些请求能重试

范围是原生 OpenAI HTTP Responses 流。WebSocket、透传、协议桥接、压缩端点、旧版兼容模式和受控实验不增加此恢复路径。两种恢复共用一次客户端请求的发送计数，含首发最多 3 次，内部历史重建不会重置计数。原有调度、授权、路由和更严格的重试上限仍有效。如果检测到首发已切换代理或回退直连，跳过本轮恢复和记录。同线路重试或过滤历史后的请求不会因主代理失效自动改走备用线路。

网关区分响应头提交、合法心跳和实际输出。初始化帧可暂存。完整且内容符合白名单的 ping、pong、heartbeat 和 keepalive 可以先发送，随后仍能在原连接中恢复。夹带正文、工具、用量或存在字段冲突的帧不能获得心跳豁免。已经输出正文、存在执行风险、上游已计量或客户端已断开时不重放。单独的 error 可能被后续完成或失败事件取代，不能据此提前发出第二次请求。

### 加密历史

- 明确定位的失效项使用独立摘要缓存。通用拒绝只处理可单独识别的推理项。条目 ID 错配、目标冲突和服务端状态指针不提供安全的删除依据。保留可读摘要、原任务和工具配对。过滤后没有有效输入时保留原请求。
- 上游仅返回固定脱敏提示时，还必须满足 `response.failed`、`response.status=failed`、`invalid_encrypted_content` 和相符的状态、错误类型等条件。网关分别验证原始请求和发往上游的请求，要求两者的旧推理密文顺序一致且后续任务可读。前后错误帧的目标冲突时跳过恢复。单候选受精准开关控制，多候选必须显式开启有损恢复。此类推断永不进入跨会话明确失效缓存。
- 可选的疑似记录只存作用域和历史指纹，要求显式会话标识。下一轮同时核对原始历史和上游实际收到的历史，只接受相同历史和控制参数，可以在原任务后追加可读用户消息。更换会话、账号或认证线路，存在工具、代理任务、压缩项或新的推理项时不套用。Redis 原子消费一次，消费后锁定至原过期时间。共享缓存不可用时跳过，不让多个节点各自重放。
- 已输出时保留本轮实际结果和失败。下一轮需要客户端重新提交相关历史，网关无法还原没有带回的历史。普通 [HTTP 400](encrypted-history-400-beta.md) 和 [发送前 409 历史重建](encrypted-history-409-beta.md) 仍有各自的策略。

### 账号准入

仅消费符合条件的 503 准入拒绝。普通服务器错误和只有相似文案的错误不能触发这条策略。首发前本地明确的账号资格变动可按原调度重选，数据库读取失败或策略禁止不按此处理。上游拒绝时先核对完整上下文，按开关同号重试或选择备用账号。带密文不跨账号，依赖上游状态或涉及工具结果的请求不自动移交。不会因准入错误删除推理历史。

实际输出后不重放。若允许备用调度，且有显式会话和完整、可独立转发的上下文，网关可保留一分钟的单次提示，下一轮让调度器重新评估粘性偏好。调度结果仍可能是原账号。不会清空其他会话的绑定或绕过资格复核。

## 如何核验

在「错误详情 → 上游事件」查看 `sse_recovery`。重点区分首次事件、输出判定原因、本轮决策、历史定位、下一轮记录和最终结果。只有 `outcome=recovered` 代表网关已收到并成功交付恢复后的终态。`retry_scheduled` 和 `next_turn_recorded` 分别描述已安排重试或已保存记录，不能单独证明恢复成功。网关日志也可搜索 `openai.sse_recovery`。诊断只保存固定枚举、计数和布尔值，不保存提示词、密文和工具结果。

建议先保持有损和疑似历史恢复关闭，用受控请求观察，再按需分开启用。关闭开关不会清空未过期记录，重新启用后仍可命中。多层中转底层的账号切换仍需供应商保证会话粘性。

在 backend 目录执行回归。跨节点测试使用临时 Unix 套接字，需在 PATH 中提供 redis-server。

```sh
go test -p 1 -tags=unit -count=1 ./internal/service ./internal/handler ./internal/handler/admin ./internal/repository ./internal/server -run 'Test(.*SSERecovery|OpenAISSE|LocateOpenAISSE|OpenAIQueueHeartbeat|ForwardEncryptedContentSSERetry|EncryptedSSERetry|Issue494|OpenAI400|OpenAI409|APIContracts)'
```
