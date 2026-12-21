# 按次文本请求的零用量处理

## 部署后如何使用

部署配套前后端后，打开 **系统设置 → 网关服务 → 按次计费 · 零用量处理**，也可以搜索“零用量”。选择模式、填写可核实的结算凭据来源，点击页面底部的“保存设置”。设置通过管理员接口 `/api/v1/admin/settings` 持久化。保存后本节点新请求读取新配置，其他节点的缓存最长 30 秒。已结算的历史账单不变。

四种模式都应用于两个网关的按次文本结算，覆盖各上游和协议。仅当输入、输出和缓存等计量字段均为零，才会触发判断。按 Token、图片、音视频、搜索、另计费用的工具、缓存存储等沿用原规则。网关本身已拒绝入账的请求不额外生成收费记录。

| 后台模式 | 何时免单 | 成本风险 |
|---|---|---|
| 失败后复核账单（默认） | 保留可信零扣款免单。另对无产出的 502 复查两次消费记录，确认两次均覆盖全部尝试且均无匹配记录时免收 | 上游漏记、迟记的成本由本站承担 |
| 仅核实后免单 | 请求确认失败、没有产出、没有重试、可信回执证明净扣款为零 | 证据缺失时保留原收费 |
| 0/0 无产出免单 | 能判断没有产出，且未确认上游收费 | 账单缺失或延迟时本站可能承担费用 |
| 0/0 文本全部免单 | 符合范围的 0/0 文本请求，包括成功响应 | 上游已扣费也由本站承担 |

未保存过此设置的部署使用 `review_failed`。手动保存过的 `verified_only`、`zero_text` 和 `always_free` 保持原设置。配置损坏或读取失败时退回 `verified_only`，不允许凭缺单免收。任何模式都不会因升级重新处理已入账的历史请求。

## 失败后复核账单

规则对所有分组、模型和上游生效。网关在写出 HTTP 502 后记录实际状态和重试次数。响应开始后发生的流内错误、客户端取消或断连、成功空响应、格式不明、出现文字、思考、工具等内容、已记首字、跨账号切换都不进入缺单免收流程。实际有媒体、缓存、搜索或其他计费单位的请求沿用原规则。WebSocket 及没有完整 HTTP 观察数据的请求不按缺单免收。

- **可查询消费记录**。直接 HTTP 上游的响应带有 New API 版本和有效单号时，按实际站点、租户路径、账号凭据和代理复核。无需把站点加入可信零元回执名单。对同一账号、同一凭据、同一端点的前序 HTTP 429，最多保留 32 个重试单号。传输和网关记录的次数必须一致，任一单号缺失、重复、来源不符或重试原因不明均保留收费。
- **可信最终实扣回执**。优先使用已配置的实扣响应头。可信 New API 站点的单次失败仍可用明确零元凭证免单。重试后仅末次显示零元无法证明前面的尝试没有扣费。
- **没有可用来源**。保留原收费。上游未提供消费日志且没有可信实扣回执时，即使是单次尝试、无产出的 502，也不免收。

### 结算时序

1. 以原请求和 API Key 的幂等键写入 `usage_billing_events`，保留原报价、账号身份指纹、尝试时间和单号。凭据明文和用户请求内容不进入复核记录。复核期间尚未写入最终用量或实际扣款，页面可能稍后才显示该笔记录。
2. 后台每 75 秒领取一批，单批最多 256 笔。请求结束至少 30 秒后才可首次复核。具有相同计费身份的请求共用一次查询，不同凭据隔离。查账最多 4 路并发，每次最多 5 秒，仅读取同站点同密钥的 `GET /api/log/token`，不跟随重定向。
3. 两次读数至少相隔 60 秒，第二次必须看到更新的消费记录。两页各自都要覆盖首次尝试前 10 秒至最后结束后 10 秒。任一次查到正额消费便保留原价，出现不明确的记录也不能按缺单免单。查账失败、页面不完整、账号变更或查询中断都保留收费。该判定属于本站承担风险，不代表上游已确认预扣退清。
4. 正常约 2 至 3 分钟进入结算。6 分钟内未能完成复核时，原价进入常规持久化结算队列。服务重启后继续处理已保存记录。最终账单、个人或团队钱包、订阅、Key 额度和限额使用原有事务一次结算。因缺单而免收时保留账号成本，只有可信零元回执才能同时清零上游成本。不要把复核中的账单当作已扣款另行退款。

### 只读查看待复核请求

```sql
SELECT request_id, api_key_id, observed_at, next_attempt_at,
       result #>> '{receipt_review,state}' AS review_state,
       payload #> '{usage,ProcurementCostSnapshot,per_request_zero_usage,attempts}' AS attempts
FROM usage_billing_events
WHERE state = 'pending' AND result ? 'receipt_review'
ORDER BY staged_at DESC LIMIT 100;
```

`waiting` 等待首次查询，`checking` 正在查账，`once` 已完成一次有效查询。已得到结果的记录交由原有结算任务处理。无需新增数据库迁移。分离部署须运行负责后台任务的节点。切回严格模式只影响新请求，切换到旧版程序前应先等待待复核记录清空。

## 可信凭据来源

两种凭据来源可分别用于不同站点，每个站点只选一种。仅填写精确 HTTPS 站点，不使用通配符或查询参数。保留租户路径，移除末尾的 `/v1` 和斜杠。只有可信来源能把零元回执认定为最终净扣款证明。默认模式的两次缺单复核单独处理。

### New API

在“可信 New API 站点”中每行填写一个已确认的站点。以下时限适用于即时查账。只使用同一上游原密钥读取 `GET /api/log/token`，禁止重定向，最多同时查询 4 笔，每笔最多等待 1.5 秒。系统按直接上游返回的唯一单号核对模型、接口、时间、流式标志、钱包来源、零消费、零用量和明确的未扣费说明。查询失败、缺失、超时和冲突不能证明免单。无需额外填写密钥。

[New API 的消费日志](https://github.com/QuantumNous/new-api/blob/main/service/text_quota.go) 可能在[钱包结算](https://github.com/QuantumNous/new-api/blob/main/service/billing_session.go)出错时仍写入零消费。只有供应商确认零元回执代表最终净扣款为零、预扣已退清，才可加入名单。首次读取可继承旧的 `billing.new_api_final_receipt_sites`，后台保存的策略优先，清空并保存会覆盖文件名单。

### 其他 HTTP 上游

在“高级设置 · 其他上游的实扣响应头”中添加供应商提供的站点、唯一请求单号头名和最终钱包实扣金额头名。需要两个不同的非敏感 `X-` 头。页面占位符仅为示例，实际以供应商的书面结算规则为准。不能使用预估成本、折扣、余额、剩余配额或普通追踪字段代替实扣金额。

仅采信同一次直接 HTTPS 响应的凭证。流式零元必须来自读到 EOF 后的 HTTP Trailer，非流式需要读完响应。金额须为明确的非负十进制数，未提供、重复、冲突、初始流式零金额及回显自请求的字段均不能证明未扣款。无法提供最终凭证的站点请留空。

## 查看处理结果

在 `usage_logs.procurement_cost_snapshot.per_request_zero_usage` 查看当前请求的判定。字段 `waived` 表示是否免收用户费用。只有 `verified_no_charge` 表示确认上游未扣费。缺单复核免收记为 `missing_log_free`，与 `empty_text_free` 和 `policy_free` 均由本站承担费用风险。`review.windows` 保留用于判断缺单的查询时间和覆盖范围。

延迟复核的 `review.http_status` 记录最近一次查账接口的 HTTP 状态。它与 `attempts[].status` 中的模型调用状态分开。可以通过 `review.state` 区分查账限流（`rate_limited`）、接口失败（`lookup_failed`）、异常页面（`invalid_page`）、时间覆盖不足（`insufficient_coverage`）、页面未更新（`stale_page`）、账号身份变更（`identity_changed`）和复核期限内没有完成（`review_incomplete`）。`receipt_present` 表示查到一条记录但没有可靠的最终零元凭证。

| decision | 保留原收费的原因 |
|---|---|
| incomplete_attempts | 无法验证每次尝试的单号、次数或凭据 |
| no_receipt_source | 没有可用的消费日志或可信实扣回执 |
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
       u.audit #>> '{review,state}' AS review_state, u.audit #>> '{review,http_status}' AS lookup_status,
       u.audit -> 'attempts' AS attempts,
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
