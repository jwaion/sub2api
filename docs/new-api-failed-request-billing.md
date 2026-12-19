# 按次文本请求的零用量处理

## 部署后如何使用

部署配套前后端后，打开 **系统设置 → 网关服务 → 按次计费 · 零用量处理**，也可以搜索“零用量”。选择模式、填写可核实的结算凭据来源，点击页面底部的“保存设置”。设置通过管理员接口 `/api/v1/admin/settings` 持久化。保存后本节点新请求读取新配置，其他节点的缓存最长 30 秒。已结算的历史账单不变。

三种模式都应用于两个网关的按次文本结算，覆盖各上游和协议。仅当输入、输出和缓存等计量字段均为零，才会触发判断。按 Token、图片、音视频、搜索、另计费用的工具、缓存存储等沿用原规则。网关本身已拒绝入账的请求不额外生成收费记录。

| 后台模式 | 何时免单 | 成本风险 |
|---|---|---|
| 仅核实后免单（默认） | 请求确认失败、没有产出、没有重试、可信回执证明净扣款为零 | 证据缺失时保留原收费 |
| 0/0 无产出免单 | 能判断没有产出，且未确认上游收费 | 账单缺失或延迟时本站可能承担费用 |
| 0/0 文本全部免单 | 符合范围的 0/0 文本请求，包括成功响应 | 上游已扣费也由本站承担 |

默认模式下，单独的 HTTP 错误码、客户端断开、请求超时、零 Token 和消费记录缺失都不足以免单。网关识别直接上游的 OpenAI Chat、Responses、Claude Messages 和 Gemini 等 JSON 或 SSE 中的失败及内容信号。响应中途已经输出文字、思考或工具内容时不能作为空失败。未知格式、解析超限、重试、WebSocket 等不能取得完整证据的路径继续按原规则收费。确认免单后保留原用量记录及幂等键，用户扣费和账号成本归零。若只因宽松策略免收用户费用，账号成本仍会保留。

## 可信凭据来源

两种凭据来源可分别用于不同站点，每个站点只选一种。仅填写精确 HTTPS 站点，不使用通配符或查询参数。保留租户路径，移除末尾的 `/v1` 和斜杠。没有可信来源时默认模式不会免单。

### New API

在“可信 New API 站点”中每行填写一个已确认的站点。只使用同一上游原密钥读取 `GET /api/log/token`，禁止重定向，最多同时查询 4 笔，每笔最多等待 1.5 秒。系统按直接上游返回的唯一单号核对模型、接口、时间、流式标志、钱包来源、零消费、零用量和明确的未扣费说明。查询失败、缺失、超时和冲突不能证明免单。无需额外填写密钥。

[New API 的消费日志](https://github.com/QuantumNous/new-api/blob/main/service/text_quota.go) 可能在[钱包结算](https://github.com/QuantumNous/new-api/blob/main/service/billing_session.go)出错时仍写入零消费。只有供应商确认零元回执代表最终净扣款为零、预扣已退清，才可加入名单。首次读取可继承旧的 `billing.new_api_final_receipt_sites`，后台保存的策略优先，清空并保存会覆盖文件名单。

### 其他 HTTP 上游

在“高级设置 · 其他上游的实扣响应头”中添加供应商提供的站点、唯一请求单号头名和最终钱包实扣金额头名。需要两个不同的非敏感 `X-` 头。页面占位符仅为示例，实际以供应商的书面结算规则为准。不能使用预估成本、折扣、余额、剩余配额或普通追踪字段代替实扣金额。

仅采信同一次直接 HTTPS 响应的凭证。流式零元必须来自读到 EOF 后的 HTTP Trailer，非流式需要读完响应。金额须为明确的非负十进制数，未提供、重复、冲突、初始流式零金额及回显自请求的字段均不能证明未扣款。无法提供最终凭证的站点请留空。

## 查看处理结果

在 `usage_logs.procurement_cost_snapshot.per_request_zero_usage` 查看当前请求的判定。字段 `waived` 表示是否免收用户费用。只有 `verified_no_charge` 表示确认上游未扣费。其他免单状态 `empty_text_free` 和 `policy_free` 属于管理员选择的费用承担方式。

| decision | 保留原收费的原因 |
|---|---|
| no_confirmed_failure | 没有确认输出前失败，或客户端断开 |
| output_observed | 观察到实际产出 |
| ambiguous_response | 响应不明确或超过解析上限 |
| multiple_attempts | 重试或切换账号，最后一笔凭证不能覆盖所有尝试 |
| upstream_charged | 上游报告收费 |
| unverified | 未获得可靠凭据 |
| reported_zero_pending | 有零消费回执，但未确认能证明钱包净扣款为零 |

## 只读核账

在 psql 中设置 `user_id` 和含时区的 `since` 变量。以下查询检查个人钱包。结果中的空值表示证据不完整，旧记录或未收到相应请求头的记录可能没有快照。

```sql
WITH candidates AS (
    SELECT id, created_at, user_id, account_id, request_id, api_key_id,
           actual_cost, upstream_model,
           procurement_cost_snapshot::jsonb -> 'per_request_zero_usage' AS audit
    FROM usage_logs
    WHERE user_id = :user_id AND created_at >= :'since'::timestamptz
      AND billing_mode = 'per_request' AND input_tokens = 0 AND output_tokens = 0
)
SELECT u.id, u.created_at, u.account_id, u.upstream_model, u.request_id,
       u.audit ->> 'request_id' AS supplier_id,
       u.audit ->> 'mode' AS mode, u.audit ->> 'source' AS source,
       u.audit ->> 'receipt' AS receipt, u.audit ->> 'failure' AS failure,
       u.audit ->> 'decision' AS decision, u.audit ->> 'waived' AS waived,
       CASE WHEN q.debited_user_id = u.user_id AND q.debited_team_id IS NULL
                  AND d.request_fingerprint = q.request_fingerprint
                  AND u.actual_cost = q.canonical_actual_cost
                  AND q.canonical_actual_cost = q.wallet_debit
            THEN q.wallet_debit END AS verified_wallet_debit
FROM candidates u
LEFT JOIN usage_billing_quotes q USING (request_id, api_key_id)
LEFT JOIN usage_billing_dedup d USING (request_id, api_key_id)
ORDER BY u.id DESC;
```

历史补偿按已核实的个人钱包扣款计算。逐单向上游确认最终净扣款、预扣是否退清，并核对是否已有补偿。重试需覆盖每一次尝试。只知道时间、耗时或 HTTP 状态时保留为待核。查询不会改动余额、原用量或去重记录。
