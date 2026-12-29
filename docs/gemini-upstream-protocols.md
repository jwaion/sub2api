# Gemini 账号的上游协议

Gemini 平台 API Key 账号可选择 `gemini`（默认）、`chat_completions`、`responses`、`anthropic` 或 `adaptive`。采用与 DeepSeek 平台相同的 `credentials.api_protocol` 和 `credentials.api_base_urls` 配置方式，保留原账号 ID、Gemini 分组、模型映射、代理、并发和计费归属。OAuth、Vertex Service Account 继续使用原生协议。

需要按客户接口或模型分别设置，或者自定义地址和认证方式时，使用[接口格式转换](features/api-format-conversion.md)。命中规则的请求以规则为准。

固定协议使用 `base_url`。OpenAI 兼容端点使用 Bearer 认证，Messages 使用对应的 Anthropic 请求和认证。地址保留租户路径前缀，不能把完整生成端点当作 base URL。

```json
{
  "api_protocol": "adaptive",
  "api_base_urls": {
    "gemini": "https://native.example.com",
    "chat_completions": "https://chat.example.com/tenant",
    "responses": "https://responses.example.com/tenant",
    "anthropic": "https://messages.example.com/tenant"
  }
}
```

自动模式仅启用已填写的地址。优先选择入站协议对应的端点，否则依次选择 Chat Completions、Responses、Messages、Gemini 的首个已配置端点。此顺序是请求前的协议选择，不在上游拒绝后自动轮流尝试不同协议。三个通用协议使用既有转发服务；原生 Gemini 入口先转换为 Chat Completions，再按上游配置转发，响应转换回 Gemini JSON 或 SSE。

只支持 OpenAI 协议的 Gemini 供应商可在 Gemini 平台添加 API Key 账号，选择 Chat Completions，填写该供应商地址和模型映射，再绑定 Gemini 分组。不能从账号名称或模型名称推断上游协议。已有 OpenAI 账号的迁移、绑定和价格调整属于独立配置操作，本功能不会自动迁移。

## 原生 API Key 自动透传

在新建或编辑 Gemini API Key 账号时，选择「Gemini GenerateContent」，再开启「自动透传（仅替换认证）」。设置保存在 `extra.gemini_passthrough`，默认关闭。已有账号不需要迁移。切换到其他上游协议并保存后，开关会关闭。

- 适用于 Gemini 原生 `generateContent`、`streamGenerateContent`、`countTokens` 和 `/v1beta/interactions`。模型目录、显式缓存管理及其他入站协议仍按原逻辑处理。
- 客户端可以直接传入自定义请求头，例如 `X-Vendor-Option: enabled`，也可以多次传入同名头。上游使用账号认证。客户端密钥、Cookie、代理身份、连接控制头、可能隐藏计量字段的参数等不会转发。网关请求上游使用 `Accept-Encoding: identity`。响应头沿用网关安全过滤规则。
- 客户端须使用上游真实模型名。账号模型清单仍参与选号，映射目标不改写本次请求。需要渠道改名、转换上游协议或替换显式缓存 ID 时会在发送前拒绝。需要这些能力时关闭透传。
- 上游请求体、响应体和 HTTP 状态保持原样，包括函数调用签名、SSE 和错误正文。透传请求不自动重放或跟随重定向。启用前请确认上游错误正文适合直接展示给客户端。
- 网关保留权限、并发、审计和计费。成功响应从 JSON 或 SSE 读取用量，错误状态不计成功消费。解析上限不截断原始响应，无法读取用量且没有可计费图片或搜索时不生成虚构的用量账单。

## 能力与限制

- 支持文本、内联图片输入、函数调用及结果、结构化输出，以及流式/非流式响应。缓存命中和思考 Token 字段按上游实际返回映射；Chat Completions 的工具 ID 与 `extra_content.google.thought_signature` 会与 Gemini 的 `functionCall.id` / `thoughtSignature` 双向透传；未提供签名时不伪造，Responses / Messages 不保证承载这些供应商扩展。
- 转换路径上的 `countTokens` 使用已有本地文本估算，不是供应商 Tokenizer 结果，不用于推理扣费；模型同步使用选定协议的模型列表。管理后台连接测试检查一个解析后的端点，不遍历所有已填协议。
- Gemini 原生显式缓存仅对固定原生协议账号开放。转换路径拒绝 `cachedContent`、显式 `safetySettings`、Google 托管工具、Files 引用、代码执行内容以及生成图片/音视频；内联媒体仅支持图片。自动模式选中原生端点时保留原生能力，显式缓存的账号绑定仍要求固定原生协议。
- 协议转换不能恢复供应商没有返回的原生元数据。普通函数工具不等于 Google Search、代码执行等托管工具。兼容分支的 Responses 请求要求客户端提供完整历史，不支持 `previous_response_id` / `conversation` 续链；自动模式选中原生 Gemini 时仍使用原有续链。切换协议后应开始新会话。
- 默认不变，无数据库迁移。回退到不支持本功能的旧二进制前，须把使用兼容协议的 Gemini 账号停用或恢复原生上游，不能直接带着兼容地址回滚。

## 实现与参考

复用本仓库 `apicompat/gemini_chat_bridge.go`、`GeminiChatResponseWriter` 和 OpenAI 多协议转发服务，新增协议选择和管理界面。未引入额外代理服务或外部代码依赖。

调研参考：[CLIProxyAPI 的 Gemini → OpenAI 转换注册](https://github.com/router-for-me/CLIProxyAPI/blob/8aaf875c8dddf577d47f57b01206bdffa255ddbb/internal/translator/openai/gemini/init.go)、[model_proxy_v3 的协议矩阵](https://github.com/qidu/model_proxy_v3)。外部实现的功能声明不作为本项目测试结果。

回归包括四种入站 × 三种兼容上游 × 流式/非流式、固定/自动分流、旧账号默认、模型映射、认证、计费字段、模型目录、发送前拒绝不兼容能力、配置回读和新功能标签持久性。真实供应商与生产推理不属于这些离线用例的验证范围。
