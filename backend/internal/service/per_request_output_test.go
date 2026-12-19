package service

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPerRequestOutputRecognizesSemanticContent(t *testing.T) {
	for _, tc := range []struct {
		name, body                                        string
		stream, output, tool, failed, complete, uncertain bool
	}{
		{"chat response", `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`, false, true, false, false, true, false},
		{"chat no content", `{"choices":[{"message":{"content":null,"tool_calls":[]},"finish_reason":"stop"}]}`, false, false, false, false, true, false},
		{"chat role and usage", "data: {\"choices\":[{\"delta\":{\"role\":\"assistant\",\"content\":\"\"}}]}\n\ndata: {\"usage\":{\"total_tokens\":0}}\n\ndata: [DONE]\n\n", true, false, false, false, false, false},
		{"chat thoughts", `data: {"choices":[{"delta":{"reasoning_content":"想"}}]}`, true, true, false, false, false, false},
		{"chat second choice", `data: {"choices":[{"delta":{"role":"assistant"}},{"delta":{"tool_calls":[{"function":{"name":"read"}}]}}]}`, true, true, true, false, false, false},
		{"chat refusal", `{"choices":[{"message":{"refusal":"no"}}]}`, false, true, false, false, false, false},
		{"only DONE", ": heartbeat\n\ndata:[DONE]\n\n", true, false, false, false, false, false},
		{"responses no product", "event: response.created\r\ndata: {\"response\":{\"id\":\"r\"}}\r\n\r\ndata:{\"type\":\"response.completed\",\"response\":{\"output\":[]}}\r\n\r\n", true, false, false, false, true, false},
		{"responses terminal summary", `{"status":"completed","output":[{"type":"reasoning","summary":[{"type":"summary_text","text":"why"}]}]}`, false, true, false, false, true, false},
		{"responses function", `data: {"type":"response.output_item.done","item":{"type":"function_call","name":"lookup","arguments":"{}"}}`, true, true, true, false, false, false},
		{"responses delta", "event: response.output_text.delta\ndata: {\"delta\":\ndata: \"hi\"}\n\n", true, true, false, false, false, false},
		{"responses empty delta", `data: {"type":"response.output_text.delta","delta":""}`, true, false, false, false, false, false},
		{"responses failed", "event: response.failed\rdata: {\"response\":{\"status\":\"failed\",\"error\":{\"message\":\"busy\"}}}\r\rdata: [DONE]\r\r", true, false, false, true, false, false},
		{"responses failed after output", `data: {"type":"response.failed","response":{"output":[{"type":"message","content":[{"type":"output_text","text":"partial"}]}]}}`, true, true, false, true, false, false},
		{"responses image", `{"output":[{"type":"image_generation_call","result":"base64"}]}`, false, true, true, false, false, false},
		{"claude empty stream", "event: message_start\ndata: {\"message\":{\"content\":[]}}\n\ndata: {\"type\":\"content_block_start\",\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\ndata: {\"type\":\"message_stop\"}", true, false, false, false, true, false},
		{"claude thinking", `data: {"type":"content_block_delta","delta":{"type":"thinking_delta","thinking":"thought"}}`, true, true, false, false, false, false},
		{"claude tool", `{"type":"message","stop_reason":"tool_use","content":[{"type":"tool_use","name":"read","input":{}}]}`, false, true, true, false, true, false},
		{"claude error", `data: {"type":"error","error":{"type":"overloaded_error","message":"busy"}}`, true, false, false, true, false, false},
		{"gemini response", `{"candidates":[{"content":{"parts":[{"text":"answer"}]},"finishReason":"STOP"}]}`, false, true, false, false, true, false},
		{"gemini array", `[{"candidates":[{"content":{"role":"model","parts":[{"text":""}]}}]},{"candidates":[{"finishReason":"STOP"}]}]`, false, false, false, false, true, false},
		{"gemini tool", `data: {"response":{"candidates":[{"content":{"parts":[{"functionCall":{"name":"read"}}]}}]}}`, true, true, true, false, false, false},
		{"gemini image", `data: {"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"img"}}]}}]}`, true, true, true, false, false, false},
		{"gemini wrapped error", `data: {"response":{"error":{"code":429,"message":"busy"}}}`, true, false, false, true, false, false},
		{"gemini prompt blocked", `{"promptFeedback":{"blockReason":"SAFETY"}}`, false, false, false, true, false, false},
		{"unknown", `data: {"type":"vendor.blob","payload":"?"}`, true, false, false, false, false, true},
		{"malformed choices", `{"choices":"??","usage":{}}`, false, false, false, false, false, true},
		{"conflicting response", `{"response":{"output":[]},"response":{"output":[{"type":"message","content":"a"}]}}`, false, false, false, false, false, true},
		{"conflicting choice", `{"choices":[{"delta":{},"delta":{"content":"text"}}]}`, false, false, false, false, false, true},
		{"conflicting terminal", "data: {\"type\":\"response.completed\"}\n\ndata: {\"type\":\"response.failed\"}", true, false, false, true, true, true},
		{"malformed", `data: {"type":`, true, false, false, false, false, true},
		{"invalid json", "bad", false, false, false, false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Exercise both a single read and arbitrary splits, including CRLF
			// and multibyte text. The transport reuses its input buffer.
			for _, size := range []int{1, len(tc.body)} {
				var got perRequestOutput
				buf := make([]byte, size)
				for src := tc.body; len(src) > 0; {
					n := copy(buf, src)
					got.feed(buf[:n], tc.stream)
					clear(buf)
					src = src[n:]
				}
				got.finish(tc.stream)
				require.Equal(t, tc.output, got.output, "output")
				require.Equal(t, tc.tool, got.tool, "tool")
				require.Equal(t, tc.failed, got.failed, "failed")
				require.Equal(t, tc.complete, got.complete, "complete")
				require.Equal(t, tc.uncertain, got.uncertain, "uncertain")
				require.Nil(t, got.buf)
				require.Zero(t, got.frame)
			}
		})
	}
}

func TestPerRequestOutputBounds(t *testing.T) {
	for _, stream := range []bool{true, false} {
		var got perRequestOutput
		line := []byte(strings.Repeat("x", perRequestOutputLimit))
		got.feed(line, stream)
		got.feed(line, stream)
		require.True(t, got.uncertain)
		require.Nil(t, got.buf)
		require.Zero(t, got.frame)
	}
	var multi perRequestOutput
	multi.feed([]byte(strings.Repeat("data:x\n", perRequestOutputLimit/7+1)), true)
	require.True(t, multi.uncertain)
	require.Zero(t, multi.frame)
}
