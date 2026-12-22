# Claude 流式断连计量与对账

从二开版 `v1.0.1` 起，已启用续读的请求在取得可信最终用量后按最终累计值自动结算一次。升级沿用已有设置，默认仍为关闭。开启前请向用户说明，取消请求或断开连接后，上游仍可能继续生成，这部分已确认的用量会计入费用。

## 先看一笔账

假设上游先给出输入 2、输出 1、缓存读取 85240，后续累计输出更新到 16493。

| 情况 | 本站按多少输出计费 | 后台能看到什么 |
| --- | ---: | --- |
| 客户端正常连接，完整结束 | 16493 | 普通使用记录 |
| 已读到最终用量后下游写失败 | 16493 | 断连前已有最终用量 |
| 断连时只有起始帧，续读收到最终用量 | 16493 | 断开前 1、上游观测 16493、账单输出 16493，无需人工核对 |
| 断连后达到总时限，仍只有起始帧 | 1 | 超时、最终用量未知、待核对 |
| 收到首帧前断连，续读取到完整最终用量 | 16493 | 断开前未知，按最终累计量正常计费 |
| 断开前没有有效计量，续读也未确认最终用量 | 暂不扣费 | 系统日志保留证据，在途预留保留至 TTL，不创建零费用成功单 |

这里的 1 只是示例。系统从未按 1、128000、请求时长或 `max_tokens` 估算实扣。断开前收到多条有效累计输出时取最新值。明确的最终零能覆盖起始 1。不得把字段缺失解释为零。

续读完成后只向原计费流程提交一份用量，包含已确认的输入、输出和缓存计数。最终累计量已经包含断开前的部分。例如起始输出 1、最终累计 128000，账单输出为 128000。系统按原有价格、倍率、优惠及余额或订阅规则结算一次。超时、上游报错、计数非法或缺少结束证据时，只用断开前已确认的部分，保留异常标记。

旧版 `v1.0.0` 的续读差额仅用于对账。升级不会重算旧记录或追扣历史余额。本站用户费用和供应商实际扣款仍需按各自的账单核实。

## 调用链与边界

旧代码从 `GatewayHandler.Messages` 经过调度、余额预留和并发准入，进入 `GatewayService.Forward` 的普通分支。提交 `a1e688f84` 后，上游 HTTP 请求继承下游取消。流循环也会在下游取消或写失败时返回并关闭响应体。此时 `partialStreamUsageResult` 只能交出已读计数。若只有 `message_start`，就会把初始输出送入原计费流程。首 Token 时间按语义内容记录，起始帧或心跳不能证明已向客户端生成内容。只延长普通流空闲超时无法挽回被取消的 HTTP 请求。

官方版用 `DetachUpstreamContext` 保存原始取消信号，Transport 为每次尝试设置断开后的固定预算，默认复用普通空闲配置 180 秒。二开版已有独立的 API Key 租约控制、两条透传分支、请求级计费去重和预留机制。这里把续读控制放到普通 Claude 的当前转发调用，复用二开版 HTTP 仓库的每次尝试子上下文、响应体关闭和连接计数，避免改动所有供应商的 Transport。

1. 仅当 Anthropic 平台、API Key、普通流式 Messages、映射后模型名含 `claude`、开关和账号范围都命中时分离 HTTP 传输的生命周期。请求身份、追踪、路由值和强制停止信号保留。请求构造、重试许可与原始客户端取消关联。已发送请求等待响应头期间断开也会开始计时。收到成功响应后即使上游无正文就断开，保护模式也不会因空流或读错重发。开启路径禁止 HTTP 自动跟随重定向重发 POST。
2. 正常时保留现有 SSE 转发、工具名恢复、缓存 TTL 分类、首 Token 记录、空闲检测和下游心跳。计量旁路仅保存数值和字段是否出现。关闭续读时仍标记新发生的不完整用量，断开即停止上游。
3. 遇到客户端上下文取消、正文写入失败、Flush 失败或心跳失败，停止所有下游写入。只在原调用内读取同一个响应体，接续已读的半帧和缓冲队列。不发第二个模型请求，不走同账号重试或换号。工具文本恢复已暂存的数据会交回同一读流链处理。若上游错误先发生，即使发送错误帧失败也保留原始原因。
4. `message_start` 初始输出只作已观测值。`message_delta` 的输出是累计值，覆盖前值。已知输入、有效累计输出和结束依据齐全才确认最终用量。带非空 `stop_reason` 的有效累计事件可让续读提前结束，无需等 `message_stop`。只收到累计量而未明确结束时继续等，后续 `message_stop` 可确认它。单独的 `[DONE]`、起始输出、空终止帧不足以确认。负数、分数、越界、重复字段及矛盾计数要核对。
5. 结束后关闭上游响应体并释放连接与账号并发。带计量异常的任务使用已有强制提交入口，队列满或停机时同步兜底。计费任务持有预留引用，复制本站请求标识并使用独立的限时上下文。原有定价、专属倍率、账号倍率、订阅、余额和配额处理保持原逻辑。已确认部分与审计快照一起提交，沿用请求 ID、API Key ID 和载荷指纹的幂等校验。重复任务不增加第二笔扣款，冲突不能覆盖原单。正常成功单不增加审计对象。

本次不启用或扩展[完全透传](anthropic-passthrough.md)。显式自动透传继续按原始字节交付，不补帧、不自动重放。Gateway 合成的兼容视图、OAuth、Bedrock、Vertex、Antigravity、Gemini、OpenAI Chat / Responses、WebSocket、图片与非流式接口均不套用新策略。兼容转发和 OpenAI 原生 Anthropic 适配已有自己的读取策略，不叠加第二个计时器。

## 配置和灰度

### 从管理后台配置

部署包含本次改动的前后端后，用管理员账号打开 **系统设置 → 网关服务 → Claude 流式断连续读**。可在设置搜索中输入“断连续读”，或访问本站路径 `/admin/settings?tab=gateway#settings-section-anthropic-disconnect-drain`。

1. 先选「指定账号」，输入本站的上游账号 ID，如 `101,102`。中文逗号也可以。请勿输入 API Key。空白、非正整数和格式错误的 ID 无法保存。需要全量开启时明确选「全部符合条件的账号」。
2. 设置「最长续读时间（秒）」，填 1～1800 之间的整数，建议从 180 秒开始。v1.0.6 起上限为 30 分钟，升级保留已有设置。若需回滚到上限为 900 秒的版本，请先将后台及部署配置的时限降至 900 秒以内。
3. 打开「启用断连续读」，点击**这张卡片里的保存**。页面会显示当前使用后台设置。此项独立保存，其他设置的保存按钮不会写入或清空它。
4. 关闭时只需关掉开关并在卡片内保存，时限和账号列表保留。想重新使用环境变量或 YAML 时，点击「恢复部署配置」并确认。如果部署配置原本开启，恢复后会重新开启。

**优先级从高到低为后台设置、非空环境变量、config.yaml、程序默认值。** 首次访问仅读取部署配置。手动保存后，三项作为一个整体存入现有 settings 表的 `anthropic_disconnect_drain_settings`，无需数据库迁移。后台设置生效期间只改环境变量或重启不会覆盖它。各实例的部署默认值可能不同，恢复前请先检查。

接收保存请求的节点立即对新请求生效。其他共享数据库的节点按需刷新，正常约 30 秒内生效。每个流在进入并发队列前固定一份配置，排队中、转发中和正在续读的请求都沿用原配置。缓存到期后如果配置查询失败或存储值无效，该节点暂时不启用新续读，5 秒后可重试。系统日志可查 `gateway.anthropic_drain_settings_unavailable`。服务关停、租约失效及账号强制停用仍可中止已有续读。

管理员接口为 `GET /api/v1/admin/settings/anthropic-disconnect-drain` 和同路径的 `PUT`。保存需同时提交三个字段，例如 `{"enabled":true,"timeout_seconds":180,"account_ids":[101,102]}`。仅显式空数组代表所有符合条件的账号。恢复部署配置单独提交 `{"reset":true}`。响应字段 `overridden` 表示当前是否使用后台保存的值。

### 部署默认值

在现有 config.yaml 的 gateway 节点下合并以下三项。示例 ID 123 请替换为真实灰度账号。不要重复声明 gateway。

```yaml
gateway:
  anthropic_disconnect_drain_enabled: true
  anthropic_disconnect_drain_timeout_seconds: 180
  anthropic_disconnect_drain_account_ids: [123]
```

| 配置 | 默认 | 说明 |
| --- | --- | --- |
| `anthropic_disconnect_drain_enabled` | `false` | 关闭时立即中止，仍记录异常 |
| `anthropic_disconnect_drain_timeout_seconds` | `180` | 整数 1～1800 秒，超范围拒绝启动 |
| `anthropic_disconnect_drain_account_ids` | `[]` | 正整数账号 ID 列表。空列表允许全部符合条件的账号。所有命中账号共用一个时限 |

同等环境变量如下，多账号可写 `123,456`。未设置后台覆盖时，非空环境变量优先于文件配置。修改部署默认值需重启应用或重建容器。仅在页面调整无需重启。

```dotenv
GATEWAY_ANTHROPIC_DISCONNECT_DRAIN_ENABLED=true
GATEWAY_ANTHROPIC_DISCONNECT_DRAIN_TIMEOUT_SECONDS=180
GATEWAY_ANTHROPIC_DISCONNECT_DRAIN_ACCOUNT_IDS=123
```

- 客户端在线时，`gateway.stream_data_interval_timeout` 仍负责上游空闲检测，默认 180 秒，0 关闭，正值 30～300 秒。`gateway.stream_keepalive_interval` 仍用于下游保活。续读配置不会限制在线总时长。
- 客户端离开后，等待剩余数据只受固定总预算和资源保护约束。不会再被普通 180 秒空闲计时器截断。静默、持续 ping、持续内容都会耗用同一份预算。连接建立、TLS、响应头超时等底层限制仍然有效，代理或供应商也可能提前关闭。
- 先用一个明确按上游实际生成量结算的账号试 180 秒，观察最终用量取得率、超时率、在途金额、并发占用、采购单价与真实扣款。再根据上游记录决定是否只对灰度账号试 540 或 600 秒。不要仅凭耗时差扩大预算。不要同时变更 Cloudflare、Caddy、价格或重试次数，以便判断效果。
- 单进程最多同时续读 128 条，满额立即停止新续读。用户、账号及 API Key 原有并发限制仍适用。多副本要按副本数评估总量。断开后的长时间继续生成可能增加采购费并推迟余额释放。在线 SSE 保持原上限，断开后单行和单帧额外限制为 1 MiB，超限以 frame_limit 结束。读队列有界，不收集完整生成内容。长流会继续占用原协程、连接、请求上下文、解析缓冲和租约检查资源。
- 已登记的用户和账号槽按原 TTL 的三分之一、最长 30 秒检查续租。Redis 仅更新仍存在的成员，区域实现核实持有关系。API Key 有独立租约看门狗。已开启的余额预留续期失败可停止上游。断开时开始每 5 秒检查账号是否仍启用、可调度且未删除，单次查询预算 2 秒，查询失败保守终止。服务开始退出会中止续读。并发、预留相关原配置仍需正确设置，续读不能替代这些准入限制。

## Compose 构建、部署和回滚

仓库四份 Compose 模板已透传上述环境变量。自定义 Compose 需在已有 `services.sub2api.environment` 下增加这三个变量。只修改主机 .env 而没有传给容器不会生效。也可挂载持久化配置到 `/app/data/config.yaml`。普通模板使用远端镜像，需明确选中本次源码构建的版本。

以下为部署示例，使用现有项目名称、原本的 compose 文件和同一套卷。先记录当前镜像 ID 和配置，确认构建目录里的其他本地改动也适合上线。不要另起一套生产数据库。

```sh
# 在仓库根目录构建
docker build -t sub2api-local:claude-drain .
```

在原 Compose 文件旁添加 `compose.claude.yaml` 覆盖文件。若原服务名不同，按实际服务名调整。

```yaml
services:
  sub2api:
    image: sub2api-local:claude-drain
    environment:
      GATEWAY_ANTHROPIC_DISCONNECT_DRAIN_ENABLED: "${GATEWAY_ANTHROPIC_DISCONNECT_DRAIN_ENABLED:-}"
      GATEWAY_ANTHROPIC_DISCONNECT_DRAIN_TIMEOUT_SECONDS: "${GATEWAY_ANTHROPIC_DISCONNECT_DRAIN_TIMEOUT_SECONDS:-}"
      GATEWAY_ANTHROPIC_DISCONNECT_DRAIN_ACCOUNT_IDS: "${GATEWAY_ANTHROPIC_DISCONNECT_DRAIN_ACCOUNT_IDS:-}"
```

```sh
# 在原部署目录执行，将 docker-compose.yml 换成正在使用的文件名
docker compose -f docker-compose.yml -f compose.claude.yaml config --quiet
docker compose -f docker-compose.yml -f compose.claude.yaml up -d --no-deps --force-recreate --pull never sub2api
docker compose -f docker-compose.yml -f compose.claude.yaml logs --since 15m sub2api
```

从二开版 `v1.0.12` 起，蓝绿热重载时，旧进程停止接收新请求后仍会等待已接收的 Claude 续读完成。续读本身的超时、账号范围和租约检查继续生效。旧进程还受 `server.graceful_reload_timeout_seconds` 限制，默认 600 秒。如果续读上限较长，计划升级前应先撤流并等待计费完成。整机停机或强制退出仍会中止续读。

快速关闭时在后台关闭开关并保存。需要改用环境变量时，先设置 `GATEWAY_ANTHROPIC_DISCONNECT_DRAIN_ENABLED=false` 并用同样的 up 命令只重建应用，再从页面恢复部署配置。计划维护前先撤出流量，停机将终止在读请求。完整回滚时还原先前镜像和配置并重建应用。无新增表、列、索引或数据回填，不需要运行数据库迁移或清理 JSONB。旧程序可忽略新增字段。

## 后台排查和对账

在管理员「使用记录」按时间、账号和「Claude 流式计量」筛选。类型列显示标记，Token 详情列出断开前、上游观测和本站计费输出，费用详情提示成本口径，Excel 导出带上对账字段。「账单请求 ID」精确匹配 `usage_logs.request_id`，只限制明细和导出，常见格式为 `client:<客户端请求 ID>`。状态条件同时作用于明细、统计、趋势和模型/分组图表。使用窄时间窗口，JSONB 状态没有新建索引。普通用户和观察员不显示这份新增证据。

| 筛选值 `anthropic_stream_status` | 含义 |
| --- | --- |
| `needs_review` | 未拿到最终用量或断开后出现差异等，优先用这个筛选 |
| `any_disconnect` | 有下游断开原因，含写失败和超时 |
| `recovered` | 续读确认了最终用量。自 v1.0.1 起正常结算时不标记待核对，旧账单按原记录展示 |
| `disconnected` | 断开时已确认最终量 |
| `partial` | 断连或收到终止帧，但用量不完整，超时另列 |
| `timeout` | 断开后的固定预算耗尽 |
| `interrupted` | 上游提前结束、读错误、空闲超时或其他流异常，完整性看 final |

普通完整请求、历史记录和其他路径可能没有审计对象。若没有可信的最终用量且断开前也没有可计费的数量，或数据库写入失败，请同时查系统日志。

在「运维监控 → 系统日志」按组件 `gateway.billing.audit`、本站 `request_id` 或 `client_request_id` 查询。按以下事件名搜索也可以。建议灰度期间使用 info 级别，检查日志队列丢弃量和写入失败数。日志采样、级别、保留时长、故障和进程硬退出均会影响可见性，日志不能代替结算凭据。

| 事件 | 核对重点 |
| --- | --- |
| `gateway.client_disconnected` | `disconnected_at`、`disconnect_reason`、`before_disconnect` |
| `gateway.disconnect_drain_started` | 已转入只读 SSE 阶段。只有响应头等待而没有进入 SSE 时，直接看结束事件 |
| `gateway.disconnect_drain_completed` | 续读循环退出。以 `final_usage`、`end_reason` 和 `observed_usage` 判断证据是否完整 |
| `gateway.disconnect_drain_timeout` | `timed_out=true`，查看 `drain_ms` 与配置 |
| `gateway.disconnect_usage_partial` | 只有部分有效字段或计量异常，查看 `invalid` 与各字段的 known 标记 |
| `gateway.disconnect_usage_unsettled` | 仍需核对，可能与已知部分入账同时出现 |
| `gateway.upstream_usage_unsettled` | handler 跳过不安全的结算，保留在途预留至 TTL |
| `gateway.disconnect_billing_completed` | 标准计费流程已接受这次新入账。看 `billing_request_id`、`billable_usage`、`quoted_cost`，再查钱包或订阅凭据 |
| `gateway.disconnect_billing_not_applied` | 本次没有新增扣款，可能已去重，按原单核对 |
| `gateway.record_usage_failed` | 记录或计费失败，核查数据库后再判断，禁止直接重复扣款 |

断开原因包括 `client_context`、`write_error`、`flush_error`、`heartbeat_write_error` 和 `heartbeat_flush_error`。客户端上下文取消只说明网关观察到请求取消，无法区分最终用户、Cloudflare、Caddy 或其他网络环节。终止原因包括 `disabled`、`final_usage`、`message_stop`、`upstream_eof`、`upstream_error`、`upstream_header_error`、`upstream_read_error`、`upstream_idle_timeout`、`protocol_error`、`frame_limit`、`drain_timeout`、`shutdown`、`capacity`、`account_disabled`、`lease_lost` 和 `api_key_lease_lost`。上游先空闲超时、发送错误帧又失败时，同时看 end_reason 与 disconnect_reason。

### 只读查询

以下 PostgreSQL 示例默认查最近 24 小时。在只读连接上执行，先按账号或缩短时段控制查询量。日志和账单使用不同的请求标识，优先用计费完成事件中的 billing_request_id 关联使用记录。

```sql
SELECT created_at, request_id, client_request_id, account_id, model, message,
       extra->>'billing_request_id' AS billing_id,
       extra->>'upstream_request_id' AS upstream_trace,
       extra->>'upstream_usage_id' AS provider_usage_id,
       extra->>'disconnect_reason' AS disconnected_by,
       extra->>'end_reason' AS ended_by,
       extra->>'drain_ms' AS drain_ms,
       extra->>'final_usage' AS has_final,
       extra->>'billing_success' AS applied,
       extra->>'needs_review' AS needs_review
FROM ops_system_logs
WHERE created_at >= now() - interval '24 hours'
  AND component = 'gateway.billing.audit'
ORDER BY created_at DESC, id DESC
LIMIT 200;
```

查待核对时保留下方 needs_review 条件。查超时、部分用量或成功续读时将它换成 `AND a->>'status' = 'timeout'`、`'partial'` 或 `'recovered'` 对应的条件。查询确认已入账的断流请求时，检查是否存在对应使用记录和计费完成事件。个人钱包实扣只认关联用户匹配且大于零的凭据，订阅、团队、赠送和待合并结算另核。空值不能直接解释为零扣款。

```sql
WITH evidence AS (
  SELECT u.*, u.procurement_cost_snapshot->'anthropic_stream' AS a
  FROM usage_logs u
  WHERE u.created_at >= now() - interval '24 hours'
    AND u.procurement_cost_snapshot ? 'anthropic_stream'
)
SELECT e.created_at, e.request_id, e.upstream_request_id, e.account_id, e.model,
       a->>'upstream_request_id' AS upstream_trace,
       a->>'status' AS meter_status, a->>'end_reason' AS ended_by,
       a#>>'{observed,final}' AS has_final,
       CASE WHEN a#>>'{before_disconnect,output_known}'='true'
            THEN a#>>'{before_disconnect,usage,output_tokens}' END AS before_output,
       CASE WHEN a#>>'{observed,output_known}'='true'
            THEN a#>>'{observed,usage,output_tokens}' END AS observed_output,
       e.output_tokens AS billing_output, e.actual_cost AS billed_cost,
       CASE WHEN q.wallet_debit > 0 THEN q.wallet_debit END AS confirmed_wallet_debit
FROM evidence e
LEFT JOIN usage_billing_quotes q ON q.api_key_id=e.api_key_id
   AND q.request_id=e.request_id AND q.debited_user_id=e.user_id
WHERE a->>'needs_review'='true'
ORDER BY e.created_at DESC
LIMIT 200;
```

### 与上游核对

- 普通 `X-Request-ID` 作为链路 ID 保存在异常快照的 `upstream_request_id`。数据库列 `usage_logs.upstream_request_id` 沿用账号指定的 `upstream_request_id_header` 优先规则。未绑定或绑定 Sub2API 的 API Key 默认接受可信的单个 `X-Sub2api-Usage-Id`，不会随意拿追踪 ID 当供应商账单号。日志中 `upstream_usage_id` 对应账单关联标识。ID 本身不能证明实际扣款。
- 仓库的 `/v1/usage/records` 是本站按 Key 和时间分页的用量接口。旧供应商同步依赖后台会话、时间范围和费用关联，利润运维中还有汇总统计。未确认当前供应商有可按请求 ID 查询最终 Token 与实扣的可信接口，本功能不登录上游后台，也不猜测接口。
- 人工对账优先使用供应商可核验的唯一 ID 和扣款凭据。缺 ID 时可用映射模型、推理强度、输入、缓存、反推开始时间做候选匹配，不能据此自动追扣。若供应商以后提供签名或可验证的查单结果，可按账号、供应商账单 ID 与本站原单关联独立核对，差额处理需要独立的授权、版本及唯一幂等凭据。当前不会重写首次账单或自动处理补扣回调。
- 2026 年 12 月 13 日样本按近邻关联得到 2593 笔输出一致、20 笔异常。异常组本站输出合计 20，上游 1750636，费用相差 39.58372528。另有本站 5 笔、上游 6 笔未匹配。18 笔首 Token 时间为空，14 笔约 125 秒、6 笔约 180 秒结束。短差组 8 笔约 3～139 秒，长差组 12 笔约 461～485 秒且输出均为 128000。只有原 HTTP 流仍可读、计量帧真实到达且在预算内时才可能恢复。若把这些时间差用作模拟延迟，180 秒能覆盖短差组，540 或 600 秒亦能覆盖长差组。记账差无法确定帧到达时间、取消方或是否恶意，不能推导一定能追回多少金额。上游即使收到连接关闭也可能继续处理，需供应商确认取消、生成上限和结算政策。

## 文件索引

下表中后端相对路径从 `backend/internal/` 起算，前端相对路径从 `frontend/src/` 起算。

| 文件 | 作用 |
| --- | --- |
| `service/setting_anthropic_disconnect_drain.go`、`setting_service.go`、`domain_constants.go` | 设置读写、校验、恢复部署配置和进程缓存 |
| `handler/admin/setting_handler_anthropic_disconnect_drain.go`、`server/routes/admin.go`、`server/routes/testdata/admin-route-policy.tsv` | 管理员接口、权限和路由清单 |
| `views/admin/SettingsView.vue`、`components/settings/AnthropicDisconnectDrainSettings.vue`、`api/admin/settings.ts`、`utils/settingsSearch.ts`、`i18n/locales/{zh,en}/admin/settings.ts` | 配置卡片、保存和恢复、设置搜索及双语提示 |
| `config/config.go` | 注册开关、独立时限、账号范围和校验 |
| `service/gateway_forward.go` | 普通 Claude HTTP 传输接线，取消后禁止重发，保留上游响应头 |
| `service/gateway_upstream_response.go` | 识别断开来源、保留半帧、停止写入、区分异常与计量终态 |
| `service/gateway_anthropic_disconnect.go` | 固定预算、旁路读取、审计结构、关联 ID 和日志 |
| `service/gateway_anthropic_stream_meter.go` | 精确解析字段、校验缓存计数、确认最终累计用量 |
| `service/claude_tool_recovery_stream.go` | 在可选工具恢复暂存阶段移交原始前缀和同一响应体 |
| `service/gateway_service.go`、`service/procurement_cost_snapshot.go` | 在 ForwardResult 与现有采购快照里传递独立证据 |
| `service/gateway_usage_billing.go` | 把证据随原始账务保存，区分首次入账、未新增和失败 |
| `handler/gateway_handler.go`、`handler/gateway_helper.go` | 调度期间保留并发所有权，断连后不补写错误帧，计费任务强制提交 |
| `service/gateway_anthropic_drain_resources.go` | 持有原并发槽、限制同时续读数、处理强制停止和账号状态 |
| `service/concurrency_service.go`、`service/billing_inflight_reservation.go` | 登记需续租成员，预留失效时通知上游 |
| `repository/concurrency_cache.go`、`repository/regional_concurrency_cache.go` | Redis 原子检查与续租，区域节点核验原持有者 |
| `repository/account_repo.go`、`server/http.go` | 查询停用状态，接入进程退出信号 |
| `pkg/usagestats/usage_log_types.go`、`repository/usage_log_repo.go` | 声明筛选字段和 JSONB 查询条件 |
| `repository/usage_log_repo_query.go`、`usage_log_repo_stats.go`、`usage_log_repo_trend.go` | 使用记录列表、总计、趋势和分布使用相同条件 |
| `handler/admin/usage_handler.go`、`usage_query_cache.go` | 校验管理员权限和状态，隔离统计缓存 |
| `handler/admin/dashboard_handler.go`、`dashboard_snapshot_v2_handler.go`、`dashboard_query_cache.go` | 图表及快照查询传递状态、隔离缓存 |
| `handler/usage_handler.go` | 观察员视图剔除新增采购证据 |
| `api/admin/usage.ts`、`api/admin/dashboard.ts`、`types/index.ts` | 前端请求参数和审计快照类型 |
| `components/admin/usage/UsageFilters.vue`、`UsageTable.vue` | 管理员筛选、状态和 Token 详情 |
| `views/admin/UsageView.vue` | 联动查询与导出，阻止筛选条件不受清理接口支持时误清理 |
| `views/admin/ops/components/OpsSystemLogTable.vue` | 在系统日志显示受限字段，区分未知与零 |
| `i18n/locales/zh/admin/resources.ts`、`i18n/locales/en/admin/resources.ts` | 中英文文案 |
| 根目录 `deploy/config.example.yaml`、`deploy/.env.example` | 两种配置示例 |
| `deploy/docker-compose.yml`、`docker-compose.local.yml`、`docker-compose.dev.yml`、`docker-compose.standalone.yml` | 显式将三个变量注入应用 |
| 根目录 `.gitignore`、`docs/anthropic-disconnect-drain.md` | 允许跟踪此操作说明 |

## 回归验证

二开版使用 backend/go.mod 指定的 Go 1.27.5。以下命令从仓库根目录开始，仅针对本地测试，测试账号和上游均为模拟对象。

```sh
sh deploy/tests/docker-compose-gateway-env-test.sh
git diff --check
cd backend
go build -o /tmp/sub2api-claude-check ./cmd/server
GOMAXPROCS=4 go test -p 1 -tags unit -race -count=1 \
  ./internal/config ./internal/service ./internal/handler ./internal/repository \
  ./internal/server ./internal/server/routes ./internal/handler/admin \
  -run 'Test(AdminRoutePolicy|AnthropicDisconnect|AnthropicDrain|AnthropicStreamMeter|MessagesAnthropicDisconnectDrainHTTP|ClaudeClientCancel|ClaudeToolRecovery|MessageStartOutputTokens|HandleStreamingResponse|AnthropicTruePassthroughHTTP|AnthropicPayload|AnthropicCompatStream|UsageLogAnthropicStream|.*AnthropicStreamFilter|AdminDashboardAnthropicStreamCaches|ObserverUsageScopeAndProjection|ObserverProcurementSnapshotFollowsExistingAccountCostScope|WrapReleaseOnDone|InflightReservation_|ProvideHTTPServerAppliesIngressLimits)'
cd ../frontend
COREPACK_ENABLE_AUTO_PIN=0 pnpm run typecheck
COREPACK_ENABLE_AUTO_PIN=0 pnpm exec vitest run --minWorkers=1 --maxWorkers=1 \
  src/components/settings/AnthropicDisconnectDrainSettings.spec.ts \
  src/utils/__tests__/settingsSearch.spec.ts \
  src/views/admin/__tests__/SettingsView.spec.ts \
  src/components/admin/usage/__tests__/UsageFilters.spec.ts \
  src/components/admin/usage/__tests__/UsageTable.spec.ts \
  src/views/admin/__tests__/UsageView.spec.ts \
  src/views/admin/__tests__/UsageView.platform.spec.ts \
  src/views/admin/ops/components/__tests__/OpsSystemLogTable.spec.ts \
  src/i18n/__tests__/localeKeyCompleteness.spec.ts
```

| 测试文件 | 覆盖重点 |
| --- | --- |
| `service/setting_anthropic_disconnect_drain_test.go`、`handler/admin/setting_handler_anthropic_disconnect_drain_test.go`、`server/routes/admin_route_policy_test.go` | 运行时覆盖、旧读取不能覆盖新保存、恢复、错误与权限校验 |
| `components/settings/AnthropicDisconnectDrainSettings.spec.ts` | 开关、灰度范围、保存、恢复、失败重试与全量警告 |
| `config/anthropic_disconnect_drain_test.go` | 默认关闭、YAML、环境变量优先级、灰度、非法值和 1～1800 秒边界 |
| `service/gateway_anthropic_stream_meter_test.go` | 多次累计、明确零、无用量、别名、TTL、重复和非法计数 |
| `service/gateway_anthropic_disconnect_test.go` | 可控时钟模拟 125/180 秒断开，覆盖 970 秒后到达的 128000 个输出 Token、1799 秒内成功与 1801 秒超时，以及持续心跳、正文/Flush 失败、EOF、错误原因、同一时刻终止、工具前缀、超大帧和响应头等待 |
| `service/gateway_anthropic_disconnect_billing_test.go` | 0.9/1.1/1.3 用户倍率、0.8 账号倍率、缓存、余额和订阅、重复任务、冲突及未知用量 |
| `service/gateway_anthropic_drain_resources_test.go`、`repository/concurrency_anthropic_drain_test.go` | 租约丢失、关停、账号停用、续读容量、预留释放和失效成员不能重抢 |
| `handler/gateway_anthropic_disconnect_drain_test.go` | 两端本地 HTTP 服务及真实客户端断连。验证响应头前取消、1 到 128000 的累计输出、超时回退、单次结算和预留清理 |
| `handler/usage_observer_test.go`、`handler/admin/usage_handler_anthropic_stream_test.go` | 角色隔离、参数校验、列表与图表查询缓存 |
| `repository/usage_log_anthropic_stream_test.go`、`usage_log_anthropic_stream_integration_test.go` | 筛选 SQL、历史空字段、采购快照和 PostgreSQL 实际读回 |
| 使用记录、系统日志与设置页面相关测试 | 筛选、提示、状态联动、导出与系统日志。另运行既有语言键完整性测试 |

数据库集成测试须使用独立测试实例。按 `repository/integration_harness_test.go` 配置隔离的 `SUB2API_TEST_POSTGRES_DSN` 与 `SUB2API_TEST_REDIS_URL` 后，在 backend 执行以下命令。测试入口会运行迁移，切勿指向生产环境。

```sh
go test -p 1 -tags integration -count=1 ./internal/repository \
  -run 'Test(UsageLogAnthropicStreamSnapshotQueries|UsageLogAnthropicStreamRecoverySettlesOnce|UsagePlatformHistoricalQuery|ProcurementSnapshotAllInsertPathsAndImmutability|UsageLogAnthropicStreamFilter|ApplyUsageSettlesOnceWithoutStaging|UsageBillingDeliveryCrashBeforeExecutionAndTwoWriters|UsageBillingDeliveryArchiveClaimNeverBackChargesHistory)'
```

### 历史验证结果（v1.0.0 及之前的计费规则）

2026 年 12 月 13 日至 14 日，在二开版现有工作区执行。没有提交、推送、部署或修改任何历史账务。

- 最终 Go 定向竞态回归覆盖 service、handler、repository、server、handler/admin、config 六个包，204 个顶层测试通过，加上子测试共 771 个通过项。并发断开与最终帧竞争、容量、租约、双 HTTP 服务和观察员投影另外连续运行 5 次通过。
- 上述命令是核心用例的复跑方法。最终检查还包含协议兼容、原样透传、取消旧行为、计费及日志相关回归。16 种虚拟时钟组合通过。180 秒预算接收 6 和 139 秒延迟，拒绝超出时限的 465 和 485 秒延迟。600 秒预算全部接收。超过被动帧上限、上游无响应等情况按终止原因退出。
- 独立的本地 PostgreSQL 16.9 和 miniredis 测试验证了原生迁移、入库读回、历史记录兼容、筛选与统计、重复提交、归档防追扣。额外的本地临时 SQL 测试验证了同一请求提交两次、一次实扣及保留计费输出 1 和观测输出 16493。未接入生产数据库。
- 服务端 Go 编译、前端类型检查、上述 6 个前端测试文件共 178 项、Vite 临时目录生产构建、Compose 环境变量脚本、gofmt 和 git diff 检查均通过。Vite 有大包和浏览器数据陈旧等非阻断提示。
- 未跑全仓所有测试、线上压测、真实供应商或真实代理链。当前主机没有 Docker 命令，未实际构建或运行容器。真实续读成功率和额外采购成本仍须按灰度账单核对。

### 后台配置的本地验证结果

2026 年 12 月 14 日，新增配置功能后，后端五个包定向竞态测试通过 116 个顶层测试，含子测试共 470 个通过项。双 HTTP 测试增加了部署关闭、管理端开启，以及部署开启、管理端关闭的场景，验证管理端设置实际作用于转发、计费和资源释放。另验证了设置持久化、恢复配置、缓存更新、并发读取和管理员权限。

前端四个相关测试文件共 124 项通过，类型检查、Vite 生产构建、后端 Go 编译和 Compose 环境变量检查通过。本地 Chrome 使用模拟数据，验证了配置入口、指定账号不能为空、中文逗号、重复 ID 去重、保存后刷新与确认恢复。未改动线上配置或部署。
