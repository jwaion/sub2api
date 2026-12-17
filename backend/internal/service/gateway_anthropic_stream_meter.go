package service

import (
	"math"
	"strings"

	"github.com/tidwall/gjson"
)

// AnthropicStreamSnapshot 保存一个时刻已确认的计数。缺失字段在 Usage 中也会
// 表示为 0，必须结合 Known 标志判断。只保留数值，不保留 SSE 或生成内容。
type AnthropicStreamSnapshot struct {
	Usage                ClaudeUsage `json:"usage"`
	InputKnown           bool        `json:"input_known"`
	OutputKnown          bool        `json:"output_known"`
	CacheReadKnown       bool        `json:"cache_read_known"`
	CacheCreationKnown   bool        `json:"cache_creation_known"`
	CacheCreation5mKnown bool        `json:"cache_creation_5m_known"`
	CacheCreation1hKnown bool        `json:"cache_creation_1h_known"`
	Any                  bool        `json:"any"`
	DeltaOutput          bool        `json:"delta_output"`
	Final                bool        `json:"final"`
	Invalid              bool        `json:"invalid"`
}

type anthropicStreamMeter struct {
	observed   AnthropicStreamSnapshot
	stopReason bool
	terminal   bool
}

func (m *anthropicStreamMeter) snapshot() AnthropicStreamSnapshot {
	s := m.observed
	s.Final = !s.Invalid && s.InputKnown && s.DeltaOutput && m.terminal
	return s
}

// observe 只接收已组装的单帧原始 JSON，先于模型、缓存 TTL 等下游改写。
// message_start 的输出即使非零也只是初始读数。兼容上游可能多次报告累计值，
// 只有 stop_reason 同帧或之后的计量才可提前结束续读，否则等待 message_stop。
func (m *anthropicStreamMeter) observe(event, data string) {
	if event != "" && event != "message" && event != "message_start" && event != "message_delta" && event != "message_stop" {
		return
	}
	if strings.TrimSpace(data) == "[DONE]" {
		return // Anthropic 协议不将单独的 [DONE] 视为 message_stop。
	}
	root := gjson.Parse(data)
	kind := m.field(root, "type").String()
	if (event == "" || event == "message") && kind != "message_start" && kind != "message_delta" && kind != "message_stop" {
		return
	}
	if !gjson.Valid(data) || !root.IsObject() || (event != "" && event != "message" && event != kind) {
		m.observed.Invalid = true
		return
	}
	if kind == "message_stop" {
		m.terminal = true
		return
	}
	if kind == "message_start" {
		root = m.field(root, "message")
	} else if delta := m.field(root, "delta"); delta.Exists() {
		reason := m.field(delta, "stop_reason")
		if reason.Exists() && reason.Type != gjson.Null && reason.Type != gjson.String {
			m.observed.Invalid = true
		} else if strings.TrimSpace(reason.Str) != "" {
			m.stopReason = true
		}
	}
	u := m.field(root, "usage")
	if !u.Exists() {
		return
	}
	m.merge(kind, u)
}

// 只检查需要的字段，不为不受信任的扩展字段创建索引。重复字段没有
// 唯一取值，不得覆盖旧计数；同一帧内其它有效字段仍然可以保留。
func (m *anthropicStreamMeter) field(object gjson.Result, name string) (value gjson.Result) {
	if !object.Exists() {
		return
	}
	if !object.IsObject() {
		m.observed.Invalid = true
		return
	}
	object.ForEach(func(key, item gjson.Result) bool {
		if key.Str != name {
			return true
		}
		if value.Exists() {
			m.observed.Invalid = true
			value = gjson.Result{}
			return false
		}
		value = item
		return true
	})
	return
}

func (m *anthropicStreamMeter) counter(value gjson.Result) (int, bool) {
	if !value.Exists() {
		return 0, false
	}
	// usage_logs 每个 Token 字段为 PostgreSQL INTEGER。不要让非法计数
	// 覆盖先前合法值，也不能用 float64 舍入后再验证。
	n, ok := nativeAnthropicCounter(value)
	if !ok || n > math.MaxInt32 {
		m.observed.Invalid = true
		return 0, false
	}
	return n, true
}

// The drain reads raw frames after the live relay has stopped. Keep the same
// authoritative iteration snapshot for pricing and expose its aggregate to
// the audit log. RecordUsage consumes the preserved per-step counters only once.
func (m *anthropicStreamMeter) mergeCompaction(u gjson.Result) bool {
	s := &m.observed
	usage := s.Usage
	iterations := m.field(u, "iterations")
	if !iterations.Exists() {
		return usage.compaction != nil
	}
	snapshot, valid := usage.observeCompactionUsage(u)
	if !snapshot {
		return usage.compaction != nil
	}
	// An omitted top-level counter is not an explicit zero. Never combine
	// a pre-compaction message_start with a different pricing step.
	if !valid || !m.validCompactionCounters(u) {
		s.Invalid = true
		return true
	}
	iterations.ForEach(func(_, step gjson.Result) bool {
		if m.field(step, "type").String() == "compaction" && !m.validCompactionCounters(step) {
			s.Invalid = true
		}
		return !s.Invalid
	})
	if s.Invalid {
		return true
	}
	totals := usage.compactionBillingTotals()
	usage.setBillingTokenBuckets(totals)
	*s = AnthropicStreamSnapshot{
		Usage: usage, Any: true, InputKnown: true, OutputKnown: true, DeltaOutput: true,
		CacheReadKnown:       totals.CacheReadTokens != 0 || u.Get("cache_read_input_tokens").Exists(),
		CacheCreationKnown:   totals.CacheCreationTokens != 0 || u.Get("cache_creation_input_tokens").Exists(),
		CacheCreation5mKnown: totals.CacheCreation5mTokens != 0 || u.Get("cache_creation.ephemeral_5m_input_tokens").Exists(),
		CacheCreation1hKnown: totals.CacheCreation1hTokens != 0 || u.Get("cache_creation.ephemeral_1h_input_tokens").Exists(),
	}
	m.terminal = m.stopReason
	return true
}

// Use the ordinary meter's duplicate-field and integer checks even when
// an iteration snapshot replaces the previous buckets.
func (m *anthropicStreamMeter) validCompactionCounters(node gjson.Result) bool {
	_, input := m.counter(m.field(node, "input_tokens"))
	_, output := m.counter(m.field(node, "output_tokens"))
	m.counter(m.field(node, "cache_read_input_tokens"))
	total, known := m.counter(m.field(node, "cache_creation_input_tokens"))
	cache := m.field(node, "cache_creation")
	five, hasFive := m.counter(m.field(cache, "ephemeral_5m_input_tokens"))
	hour, hasHour := m.counter(m.field(cache, "ephemeral_1h_input_tokens"))
	if known && hasFive && hasHour && five+hour != total {
		return false
	}
	return input && output && !m.observed.Invalid
}

func (m *anthropicStreamMeter) merge(kind string, u gjson.Result) {
	if kind == "message_delta" && m.mergeCompaction(u) {
		return
	}
	s := &m.observed
	var p sseUsagePatch
	p.inputTokens, p.hasInputTokens = m.counter(m.field(u, "input_tokens"))
	p.outputTokens, p.hasOutputTokens = m.counter(m.field(u, "output_tokens"))
	p.cacheCreationInputTokens, p.hasCacheCreationInput = m.counter(m.field(u, "cache_creation_input_tokens"))
	cache := m.field(u, "cache_creation")
	p.cacheCreation5mTokens, p.hasCacheCreation5m = m.counter(m.field(cache, "ephemeral_5m_input_tokens"))
	p.cacheCreation1hTokens, p.hasCacheCreation1h = m.counter(m.field(cache, "ephemeral_1h_input_tokens"))

	// 与普通转发保持相同的兼容字段优先级。缓存总量、TTL 分项和 prompt
	// 的合并规则仍由 mergeSSEUsagePatch 统一处理。
	details := m.field(u, "prompt_tokens_details")
	for _, field := range []gjson.Result{
		m.field(u, "cache_read_input_tokens"), m.field(u, "cached_tokens"),
		m.field(details, "cached_tokens"), m.field(u, "prompt_cache_hit_tokens"),
	} {
		if n, ok := m.counter(field); ok && p.cacheReadInputTokens == 0 {
			p.cacheReadInputTokens, p.hasCacheReadInput = n, true
		}
	}
	prompt, hasPrompt := m.counter(m.field(u, "prompt_tokens"))
	p.promptTokens = prompt
	if miss, ok := m.counter(m.field(u, "prompt_cache_miss_tokens")); ok {
		p.promptCacheMissTokens = &miss
	}
	s.InputKnown = s.InputKnown || p.hasInputTokens || hasPrompt || p.promptCacheMissTokens != nil
	s.OutputKnown = s.OutputKnown || p.hasOutputTokens
	s.CacheReadKnown = s.CacheReadKnown || p.hasCacheReadInput
	// TTL 桶可跨帧更新。先验证将要合并的总计，避免错误桶在缺少显式
	// 总量时使整条 usage_logs 记录无法入库。
	five, hour := s.Usage.CacheCreation5mTokens, s.Usage.CacheCreation1hTokens
	if p.hasCacheCreation5m {
		five = p.cacheCreation5mTokens
	}
	if p.hasCacheCreation1h {
		hour = p.cacheCreation1hTokens
	}
	if five > math.MaxInt32-hour {
		s.Invalid = true
		p.hasCacheCreation5m, p.hasCacheCreation1h = false, false
	} else if p.hasCacheCreationInput && (p.cacheCreation5mTokens+p.cacheCreation1hTokens > p.cacheCreationInputTokens ||
		(p.hasCacheCreation5m && p.hasCacheCreation1h && five+hour != p.cacheCreationInputTokens)) {
		// Do not charge either side of a contradiction. Keep prior evidence
		// and the independent input, output and cache-read measurements.
		s.Invalid = true
		p.hasCacheCreationInput, p.hasCacheCreation5m, p.hasCacheCreation1h = false, false, false
	}
	s.CacheCreationKnown = s.CacheCreationKnown || p.hasCacheCreationInput
	s.CacheCreation5mKnown = s.CacheCreation5mKnown || p.hasCacheCreation5m
	s.CacheCreation1hKnown = s.CacheCreation1hKnown || p.hasCacheCreation1h
	s.Any = s.InputKnown || s.OutputKnown || s.CacheReadKnown || s.CacheCreationKnown || s.CacheCreation5mKnown || s.CacheCreation1hKnown
	if kind == "message_delta" {
		// 兼容上游会在末帧填 0。首条累计输出可以把 message_start 的初始值
		// 修正为 0，但后续占位 0 不能抹去已观测的正累计值，也不能提前结束续读。
		p.hasInputTokens = p.hasInputTokens && p.inputTokens > 0
		if s.DeltaOutput && s.Usage.OutputTokens > 0 && p.outputTokens == 0 {
			p.hasOutputTokens = false
		}
		if p.hasOutputTokens {
			s.DeltaOutput = true
			m.terminal = m.stopReason
		}
	}
	merged := s.Usage
	mergeSSEUsagePatch(&merged, &p)
	if merged.CacheCreation5mTokens+merged.CacheCreation1hTokens > merged.CacheCreationInputTokens {
		s.Invalid = true
		p.hasCacheCreationInput, p.hasCacheCreation5m, p.hasCacheCreation1h = false, false, false
		mergeSSEUsagePatch(&s.Usage, &p)
	} else {
		s.Usage = merged
	}
}
