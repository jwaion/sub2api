package service

import (
	"encoding/hex"
	"strings"

	"github.com/tidwall/gjson"
)

// A failed request with several trailing user messages does not tell us
// where a continuation starts. Never record a shortened version of it.
func openAISSESuspectRecordFingerprint(body []byte) (string, int) {
	return openAISSESuspectHistoryFingerprint(body, false)
}

func openAISSESuspectFingerprint(body []byte) (fingerprint string, count int) {
	return openAISSESuspectHistoryFingerprint(body, true)
}

// Bind every request control and the entire original input. Only lookup can
// ignore additional readable user messages. JSON object order is immaterial,
// array order and numbers are exact. The caller scopes the digest to a single
// session and outbound route.
func openAISSESuspectHistoryFingerprint(body []byte, allowAppend bool) (string, int) {
	candidates, end, refusal := openAISSESuspectHistory(body)
	if refusal != "" {
		return "", 0
	}
	var request map[string]any
	if decodeOpenAIJSONUseNumber(body, &request) != nil {
		return "", 0
	}
	items, ok := request["input"].([]any)
	if !ok || end > len(items) || (!allowAppend && end != len(items)) {
		return "", 0
	}
	request["input"] = items[:end]
	sum := openAIAgentRecoveryInputValueDigest([]any{"openai-sse-suspect-v1", request})
	if sum == [32]byte{} {
		return "", 0
	}
	return hex.EncodeToString(sum[:]), len(candidates)
}

// Recheck the complete body at the edit boundary, never partially transform
// a malformed or mixed history. These item digests stay local to the edit.
func stripOpenAISSESuspectHistory(body []byte, stripReasoningID bool) ([]byte, int, error) {
	candidates, _, refusal := openAISSESuspectHistory(body)
	if refusal != "" {
		return body, 0, nil
	}
	invalid := make(map[string]struct{}, len(candidates))
	for _, candidate := range candidates {
		invalid[openAIEncryptedContentDigest(candidate.cipher)] = struct{}{}
	}
	clean, n, err := stripOpenAIInvalidEncryptedContentRaw(body, invalid, stripReasoningID)
	if err != nil || n != len(candidates) || !openAISSEUsableInput(clean) {
		return body, 0, err
	}
	return clean, n, nil
}

// A redacted/suspect rejection is too weak for the more general history
// transformer. Even completed tool pairs, agent envelopes and compactions
// are out of scope. Require explicit, readable user intent after all old
// reasoning. Never infer a task from instructions or an assistant message.
func openAISSESuspectHistory(body []byte) (candidates []openAISSEReasoningCandidate, end int, refusal string) {
	candidates, protected, refusal := openAISSEHistoryCandidates(body, false)
	if refusal != "" {
		return nil, 0, refusal
	}
	if protected {
		return nil, 0, "unsupported_history"
	}
	if len(candidates) == 0 {
		return nil, 0, "no_ciphertext"
	}
	root := gjson.ParseBytes(body)
	input := root.Get("input")
	if !input.IsArray() || (root.Get("instructions").Type != gjson.Null && root.Get("instructions").Type != gjson.String) {
		return nil, 0, "unsupported_history"
	}
	for _, field := range []string{"messages", "output", "tool_calls", "function_call", "parent_response_id", "encrypted_content"} {
		if root.Get(field).Type != gjson.Null {
			return nil, 0, "unsupported_history"
		}
	}
	for i, item := range input.Array() {
		if status := item.Get("status"); status.Exists() && status.String() != "completed" {
			return nil, 0, "unsupported_history"
		}
		if id := item.Get("id"); id.Exists() && (id.Type != gjson.String || id.String() != strings.TrimSpace(id.String())) {
			return nil, 0, "unsupported_history"
		}
		user := false
		switch item.Get("type").String() {
		case "reasoning":
			if !openAISSEOnlyFields(item, "type", "id", "status", "summary", "content", "encrypted_content") ||
				strings.TrimSpace(item.Get("encrypted_content").String()) == "" ||
				!openAISSESuspectText(item.Get("summary"), "reasoning") || !openAISSESuspectText(item.Get("content"), "reasoning") {
				return nil, 0, "unsupported_history"
			}
		case "", "message":
			role, phase := item.Get("role").String(), item.Get("phase")
			if !openAISSEOnlyFields(item, "type", "id", "status", "role", "content", "phase") ||
				(item.Get("type").Exists() && item.Get("type").String() != "message") ||
				(phase.Type != gjson.Null && (role != "assistant" || phase.Type != gjson.String)) ||
				!openAISSESuspectText(item.Get("content"), role) {
				return nil, 0, "unsupported_history"
			}
			user = role == "user"
		case "input_text":
			if !openAISSEOnlyFields(item, "type", "text") || item.Get("text").Type != gjson.String || !openAI409ReadableText(item.Get("text")) {
				return nil, 0, "unsupported_history"
			}
			user = true
		default:
			return nil, 0, "unsupported_history"
		}
		if !user {
			end = 0
		} else if end == 0 {
			end = i + 1
		}
	}
	if end == 0 {
		return nil, 0, "unsupported_history"
	}
	return candidates, end, ""
}

// A single readable part cannot vouch for the rest of a mixed task. Empty
// reasoning summaries are normal on stateless Responses requests.
func openAISSESuspectText(value gjson.Result, role string) bool {
	reasoning := role == "reasoning"
	if value.Type == gjson.String {
		return openAI409ReadableText(value)
	}
	if !value.IsArray() {
		return reasoning && value.Type == gjson.Null
	}
	parts := value.Array()
	for _, part := range parts {
		if !openAISSEOnlyFields(part, "type", "text", "annotations", "logprobs") ||
			part.Get("text").Type != gjson.String || !openAI409ReadableText(part.Get("text")) {
			return false
		}
		for _, name := range []string{"annotations", "logprobs"} {
			if v := part.Get(name); v.Type != gjson.Null && (!v.IsArray() || len(v.Array()) != 0) {
				return false
			}
		}
		switch part.Get("type").String() {
		case "text":
		case "input_text":
			if reasoning {
				return false
			}
		case "output_text":
			if role != "assistant" {
				return false
			}
		case "summary_text", "reasoning_text":
			if !reasoning {
				return false
			}
		default:
			return false
		}
	}
	return reasoning || len(parts) > 0
}

// Stateless request normalization may drop IDs, references, or reasoning
// entries. A redacted error cannot authorize edits to a different history.
func (r *openAISSERecovery) sameSuspectHistory(body []byte) bool {
	source, _, sourceErr := openAISSESuspectHistory(r.source)
	wire, _, wireErr := openAISSESuspectHistory(body)
	if sourceErr != "" || wireErr != "" || len(source) != len(wire) {
		return false
	}
	for i := range source {
		if source[i].cipher != wire[i].cipher {
			return false
		}
	}
	return true
}

// Bind both views before consuming the one-shot record. Unrelated requests
// that normalize to identical upstream JSON must leave the record intact.
func (r *openAISSERecovery) suspectFingerprint(body []byte, allowAppend bool) (string, int) {
	fingerprint := openAISSESuspectRecordFingerprint
	if allowAppend {
		fingerprint = openAISSESuspectFingerprint
	}
	original, n := fingerprint(r.source)
	if original == "" {
		return "", 0
	}
	wire, m := fingerprint(body)
	if wire == "" || n != m {
		return "", 0
	}
	sum := openAIAgentRecoveryInputValueDigest([]any{"openai-sse-suspect-v2", original, wire})
	if sum == [32]byte{} {
		return "", 0
	}
	return hex.EncodeToString(sum[:]), n
}
