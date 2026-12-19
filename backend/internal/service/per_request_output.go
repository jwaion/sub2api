package service

import (
	"bytes"
	"strings"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/tidwall/gjson"
)

// perRequestOutput inspects one HTTP response, independent of its token counters.
// It never keeps a caller's read buffer. Once real output is seen the response
// cannot be an empty failure, so later frames need no further inspection.
type perRequestOutput struct {
	output, failed, uncertain, complete, tool bool
	inspectTools                              bool

	buf    []byte // one incomplete SSE line, or the bounded non-streaming body
	frame  openAICompatSSEFrameParser
	size   int
	skipLF bool
}

const perRequestOutputLimit = 64 << 10

// When the administrator explicitly waives successful text responses, keep
// watching for tools emitted after the first text delta.
func (o *perRequestOutput) stop() bool {
	return o.uncertain || o.tool || (o.output && !o.inspectTools)
}

func (o *perRequestOutput) feed(p []byte, stream bool) {
	if o.stop() || len(p) == 0 {
		return
	}
	if !stream {
		if len(p) > perRequestOutputLimit-len(o.buf) {
			o.uncertain, o.buf = true, nil
			return
		}
		o.buf = append(o.buf, p...)
		return
	}

	for len(p) > 0 {
		if o.skipLF {
			o.skipLF = false
			if p[0] == '\n' {
				p = p[1:]
				continue
			}
		}
		n := bytes.IndexAny(p, "\r\n")
		if n < 0 {
			n = len(p)
		}
		if n > perRequestOutputLimit-o.size {
			o.uncertain = true
		} else if n == len(p) {
			o.size += n
			o.buf = append(o.buf, p...)
			return
		} else {
			o.skipLF = p[n] == '\r'
			o.size += n + 1
			if len(o.buf) > 0 {
				o.line(string(append(o.buf, p[:n]...)))
				o.buf = nil
			} else {
				o.line(string(p[:n]))
			}
			p = p[n+1:]
		}
		if o.stop() {
			o.buf, o.frame = nil, openAICompatSSEFrameParser{}
			return
		}
	}
}

func (o *perRequestOutput) finish(stream bool) {
	if !o.stop() {
		if !stream {
			if body := bytes.TrimSpace(o.buf); len(body) != 0 {
				o.payload(string(body), "")
			}
		} else {
			if len(o.buf) > 0 {
				o.line(string(o.buf))
			}
			o.line("")
		}
	}
	o.buf, o.frame = nil, openAICompatSSEFrameParser{}
}

func (o *perRequestOutput) line(line string) {
	if line == "" {
		o.size = 0
	} else if !strings.HasPrefix(line, ":") && !strings.HasPrefix(line, "event:") &&
		!strings.HasPrefix(line, "data:") && !strings.HasPrefix(line, "id:") && !strings.HasPrefix(line, "retry:") {
		// Some servers send a JSON error instead of SSE after opening the stream.
		o.payload(line, "")
		return
	}
	if frame, ok := o.frame.AddLine(line); ok {
		o.payload(frame.Data, frame.EventType)
	}
}

func (o *perRequestOutput) payload(data, event string) {
	data = strings.TrimSpace(data)
	// [DONE] terminates transport even on failed or truncated generations.
	if data == "" || data == "[DONE]" {
		return
	}
	if !utf8.ValidString(data) || !gjson.Valid(data) {
		o.uncertain = true
		return
	}
	root := gjson.Parse(data)
	if root.IsArray() { // Gemini REST may return an array of chunks.
		root.ForEach(func(_, chunk gjson.Result) bool {
			o.observe(chunk, event)
			return !o.stop()
		})
	} else {
		o.observe(root, event)
	}
	if o.complete && o.failed {
		o.uncertain = true
	}
}

func (o *perRequestOutput) observe(v gjson.Result, event string) {
	if !v.IsObject() || hasDuplicateJSONObjectKeys(v) {
		o.uncertain = true
		return
	}
	if typ := v.Get("type").String(); typ != "" {
		if event != "" && event != "message" && event != typ {
			o.uncertain = true
			return
		}
		event = typ
	}
	// Both Responses events and Google Code Assist wrap a response object.
	body := v
	if response := v.Get("response"); response.IsObject() {
		if hasDuplicateJSONObjectKeys(response) {
			o.uncertain = true
			return
		}
		body = response
		o.failed = o.failed || hasResponseError(response)
	}
	if event == "error" || event == "response.failed" || event == "response.error" ||
		body.Get("status").String() == "failed" || hasResponseError(v) {
		o.failed = true
	}
	switch {
	case body.Get("choices").Exists():
		choices := body.Get("choices")
		if !choices.IsArray() {
			o.uncertain = true
			return
		}
		choices.ForEach(func(_, choice gjson.Result) bool {
			if !choice.IsObject() || hasDuplicateJSONObjectKeys(choice) {
				o.uncertain = true
				return false
			}
			o.content(choice.Get("message"))
			o.content(choice.Get("delta"))
			o.content(choice.Get("text"))
			if choice.Get("finish_reason").String() != "" {
				o.complete = true
			}
			return !o.tool
		})
	case body.Get("candidates").Exists() || body.Get("promptFeedback").IsObject():
		if reason := body.Get("promptFeedback.blockReason").String(); reason != "" && reason != "BLOCKED_REASON_UNSPECIFIED" {
			o.failed = true
		}
		candidates := body.Get("candidates")
		if candidates.Exists() && !candidates.IsArray() {
			o.uncertain = true
			return
		}
		candidates.ForEach(func(_, candidate gjson.Result) bool {
			if !candidate.IsObject() || hasDuplicateJSONObjectKeys(candidate) {
				o.uncertain = true
				return false
			}
			o.content(candidate.Get("content.parts"))
			if reason := candidate.Get("finishReason").String(); isGeminiContentFilterFinishReason(reason) {
				o.failed = true
			} else if reason != "" && reason != "FINISH_REASON_UNSPECIFIED" {
				o.complete = true
			}
			return !o.tool
		})
	case event == "message_start":
		o.content(v.Get("message.content"))
	case event == "content_block_start":
		o.content(v.Get("content_block"))
	case event == "content_block_delta":
		o.content(v.Get("delta"))
	case event == "message_stop":
		o.complete = true
	case event == "ping" || event == "content_block_stop" || event == "message_delta":
		// Protocol metadata. An empty turn still needs an explicit stop event.
	case event == "message" && body.Get("content").Exists():
		o.content(body.Get("content"))
		o.complete = o.complete || body.Get("stop_reason").String() != ""
	case event == "response.output_item.added" || event == "response.output_item.done":
		o.content(v.Get("item"))
	case openAIStreamEventIsMetadata(event), event == "response.completed", event == "response.done",
		event == "response.failed", body.Get("output").Exists(), body.Get("output_text").Exists():
		o.content(body.Get("output"))
		o.content(body.Get("output_text"))
		if event == "response.completed" || event == "response.done" || body.Get("status").String() == "completed" {
			o.complete = true
		}
	case strings.HasPrefix(event, "response."):
		switch openai.ResponseContentKind([]byte(v.Raw), event) {
		case "tool_input", "media":
			o.output, o.tool = true, true
		case "visible_text", "reasoning_text":
			o.output = true
		default:
			switch event {
			case "response.output_text.delta", "response.output_text.done", "response.refusal.delta", "response.refusal.done",
				"response.reasoning_summary_text.delta", "response.reasoning_summary_text.done", "response.reasoning_text.delta", "response.reasoning_text.done",
				"response.content_part.added", "response.content_part.done", "response.reasoning_summary_part.added", "response.reasoning_summary_part.done":
				// A known content event with an empty value is not output.
			default:
				o.uncertain = !o.failed
			}
		}
	case o.failed || ((event == "" || event == "message") && (body.Get("usage").Exists() || body.Get("usageMetadata").Exists())):
		// Usage alone never proves output.
	default:
		o.uncertain = true
	}
}

func hasResponseError(v gjson.Result) bool {
	e := v.Get("error")
	return e.IsObject() || e.Type == gjson.True || (e.Type == gjson.String && e.Str != "")
}

// Only inspect output containers, never echoed input, tool definitions, IDs,
// signatures or user-provided metadata. Bound nesting on malformed responses.
func (o *perRequestOutput) content(v gjson.Result) {
	o.part(v, 0)
}

func (o *perRequestOutput) part(v gjson.Result, depth int) {
	if v.Type == gjson.Null || o.tool {
		return
	}
	if depth > 6 {
		o.uncertain = true
		return
	}
	if v.Type == gjson.String {
		o.output = o.output || v.Str != ""
		return
	}
	if v.IsArray() {
		v.ForEach(func(_, item gjson.Result) bool {
			o.part(item, depth+1)
			return !o.tool
		})
		return
	}
	if !v.IsObject() {
		o.uncertain = true
		return
	}
	switch v.Get("type").String() {
	case "function_call", "function_call_output", "custom_tool_call", "custom_tool_call_output",
		"web_search_call", "file_search_call", "computer_call", "code_interpreter_call", "mcp_call",
		"tool_use", "server_tool_use", "tool_result", "image_generation_call", "image", "audio", "video":
		o.output, o.tool = true, true
		return
	case "redacted_thinking":
		o.part(v.Get("data"), depth+1)
		return
	case "", "text", "text_delta", "thinking", "thinking_delta", "reasoning", "reasoning_text",
		"summary_text", "message", "output_text", "refusal", "input_json_delta", "signature_delta":
	default:
		o.uncertain = true
	}
	v.ForEach(func(k, value gjson.Result) bool {
		switch k.Str {
		case "content", "summary", "text", "thinking", "reasoning", "reasoning_content", "refusal", "encrypted_content":
			o.part(value, depth+1)
		case "tool_calls", "function_call", "functionCall", "functionResponse", "executableCode", "codeExecutionResult",
			"partial_json", "inlineData", "inline_data", "fileData", "file_data", "images", "image_url", "audio":
			// Empty arrays, nulls and placeholder objects carry no product.
			if value.Type == gjson.String && value.Str != "" {
				o.output, o.tool = true, true
			} else if value.IsObject() || value.IsArray() {
				value.ForEach(func(_, _ gjson.Result) bool {
					o.output, o.tool = true, true
					return false
				})
			}
		}
		return !o.tool
	})
}
