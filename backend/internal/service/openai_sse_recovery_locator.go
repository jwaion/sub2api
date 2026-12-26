package service

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/tidwall/gjson"
)

// Match the entire provider diagnostic, never an ID embedded in unrelated
// text. RE2 has no backreferences, so the two quotes are compared separately.
// Exclude item_id mismatches: the same ciphertext can be valid with its
// original ID, and the rejection cache only tracks ciphertext digests.
var openAISSERejectedItem = regexp.MustCompile(`^The encrypted content for item (['"]?)(rs_[a-zA-Z0-9_-]{1,128})(['"]?) could not be verified(?:\.(?: Reason: Encrypted content could not be decrypted or parsed\.)?)?$`)

// Generic diagnostics can identify one isolated reasoning item in this
// session. A tool/agent rejection must never select an unrelated reasoning
// item, even when it has the same invalid_encrypted_content code.
func openAISSEGenericRejection(message string) bool {
	switch message {
	case "", "rejected", "Encrypted reasoning rejected", "Invalid encrypted content",
		"bad encrypted content", "invalid_encrypted_content",
		"The encrypted content could not be verified", "The encrypted content could not be verified.",
		"The encrypted content could not be verified. Reason: Encrypted content could not be decrypted or parsed.":
		return true
	}
	return false
}

// locateOpenAISSERejection returns only a digest, sharing eligibility and a
// fixed diagnostic. "ambiguous_history" authorizes inspection by the opt-in
// history recovery policy; it never authorizes removing items on its own.
func locateOpenAISSERejection(body, rejection []byte) (digest string, shareable bool, reason string) {
	e := openAIEncryptedRejectionObject(rejection)
	message := e.Get("message").String()
	if !isOpenAIInvalidEncryptedContentError(e.Get("code").String(), message) || !utf8.Valid(rejection) {
		return "", false, "invalid_rejection"
	}
	event := gjson.ParseBytes(rejection)
	response := event.Get("response")
	// A relay may repeat diagnostics outside the selected error object.
	// Conflicting targets or HTTP statuses must veto both retry and caching.
	for _, obj := range []gjson.Result{event, response, e} {
		if param := obj.Get("param"); param.Type != gjson.Null && param.String() != "input" {
			return "", false, "invalid_rejection"
		}
		if code := obj.Get("status_code"); code.Type != gjson.Null && code.String() != "400" {
			return "", false, "invalid_rejection"
		}
	}
	if response.Get("code").Type != gjson.Null || response.Get("message").Type != gjson.Null {
		return "", false, "invalid_rejection"
	}
	// An error decoded from a relay's message is outside the raw status paths.
	if status := e.Get("status"); status.Type != gjson.Null && status.String() != "400" && e.Raw != event.Raw {
		return "", false, "invalid_rejection"
	}
	for _, field := range openAIStreamErrorStatusPaths {
		status := gjson.GetBytes(rejection, field)
		if status.Type != gjson.Null && status.String() != "400" && (field != "status" || status.String() != "failed") {
			return "", false, "invalid_rejection"
		}
	}
	if kind := e.Get("type").String(); kind != "" && kind != "error" && kind != "invalid_request_error" && kind != "invalid_encrypted_content" {
		return "", false, "invalid_rejection"
	}
	switch event.Get("type").String() {
	case "", "error":
	case "response.failed":
		if !event.Get("response.error").IsObject() {
			return "", false, "invalid_rejection"
		}
	default:
		return "", false, "invalid_rejection"
	}
	if status := event.Get("response.status"); status.Exists() && status.String() != "failed" {
		return "", false, "invalid_rejection"
	}
	itemID := openAISSERejectedItem.FindStringSubmatch(message)
	locator := openAIEncryptedLocator.FindStringSubmatch(message)
	if (itemID != nil && itemID[1] != itemID[3]) || (itemID == nil && locator == nil && !openAISSEGenericRejection(message)) {
		return "", false, "invalid_rejection"
	}
	candidates, protected, refusal := openAISSEHistoryCandidates(body, false)
	if refusal != "" {
		return "", false, refusal
	}
	if itemID == nil && locator == nil {
		if protected || len(candidates) > 1 {
			return "", false, "ambiguous_history"
		}
		if len(candidates) == 0 {
			return "", false, "no_ciphertext"
		}
		return openAIEncryptedContentDigest(candidates[0].cipher), false, "single_reasoning"
	}
	if protected {
		return "", false, "unsupported_history"
	}
	var match string
	for _, candidate := range candidates {
		if itemID != nil && itemID[2] != candidate.id {
			continue
		}
		if locator != nil && (len(candidate.cipher) <= 8 || !strings.HasPrefix(candidate.cipher, locator[1]) || !strings.HasSuffix(candidate.cipher, locator[2])) {
			continue
		}
		if match != "" {
			return "", false, "locator_mismatch"
		}
		match = candidate.cipher
	}
	if match == "" {
		return "", false, "locator_mismatch"
	}
	if itemID != nil {
		return openAIEncryptedContentDigest(match), true, "item_id"
	}
	return openAIEncryptedContentDigest(match), true, "locator"
}

// A digest confirmed in an earlier turn may occur in a different kind of
// item now. Re-check the request and limit edits to old reasoning items.
func openAISSEEligibleCachedDigests(body []byte, invalid map[string]struct{}) map[string]struct{} {
	if len(invalid) == 0 {
		return nil
	}
	candidates, _, refusal := openAISSEHistoryCandidates(body, true)
	if refusal != "" {
		return nil
	}
	var eligible map[string]struct{}
	for _, candidate := range candidates {
		digest := openAIEncryptedContentDigest(candidate.cipher)
		if _, hit := invalid[digest]; hit {
			if eligible == nil {
				eligible = make(map[string]struct{})
			}
			eligible[digest] = struct{}{}
		}
	}
	return eligible
}

type openAISSEReasoningCandidate struct {
	id, cipher string
}

// A current task may contain reasoning items that were never part of the
// rejected history. Never edit those when reading a cached rejection, and
// never treat them as evidence against a different historical item.
func openAISSEHistoryCandidates(body []byte, cached bool) (candidates []openAISSEReasoningCandidate, protected bool, refusal string) {
	if !utf8.Valid(body) || !openAIEncryptedJSONUnambiguous(body) {
		return nil, false, "invalid_input"
	}
	root := gjson.ParseBytes(body)
	for _, field := range []string{"previous_response_id", "conversation", "conversation_id", "thread_id"} {
		if v := root.Get(field); v.Type != gjson.Null && (v.Type != gjson.String || v.String() != "") {
			return nil, false, "provider_pointer"
		}
	}
	input := root.Get("input")
	if !input.IsArray() && !input.IsObject() {
		return nil, false, "no_ciphertext"
	}
	ids, ciphers := map[string]bool{}, map[string]bool{}
	beforeTask := -1
	protectedTail := false
	items := input.Array()
	for _, item := range items {
		if !item.IsObject() {
			return nil, false, "invalid_input"
		}
		id := item.Get("id")
		if id.Type != gjson.Null {
			if id.Type != gjson.String || id.String() == "" || ids[id.String()] {
				return nil, false, "invalid_input"
			}
			ids[id.String()] = true
		}
		encrypted := item.Get("encrypted_content")
		if encrypted.Type != gjson.Null {
			if encrypted.Type != gjson.String || encrypted.String() == "" || ciphers[encrypted.String()] {
				return nil, false, "invalid_input"
			}
			ciphers[encrypted.String()] = true
		}
		kind := item.Get("type").String()
		switch kind {
		case "item_reference":
			return nil, false, "provider_pointer"
		case "", "message":
			switch item.Get("role").String() {
			case "user":
				beforeTask, protectedTail = len(candidates), false
			case "assistant", "developer", "system":
			default:
				return nil, false, "unsupported_history"
			}
		case "input_text":
			beforeTask, protectedTail = len(candidates), false
		case "agent_message", "compaction", "compaction_summary":
			protected, protectedTail = true, true
			continue
		case "reasoning", "function_call", "custom_tool_call", "function_call_output", "custom_tool_call_output", "tool_search_call", "tool_search_output":
		default:
			return nil, false, "unsupported_history"
		}
		if openAISSEHasNestedCiphertext(item, 0) {
			return nil, false, "unsupported_history"
		}
		if encrypted.Type == gjson.Null {
			continue
		}
		if kind != "reasoning" {
			return nil, false, "unsupported_history"
		}
		candidates = append(candidates, openAISSEReasoningCandidate{id: id.String(), cipher: encrypted.String()})
	}
	if protectedTail {
		return nil, false, "unsupported_history"
	}
	if _, reason := inspectOpenAIWSCompletedToolInput(items); reason != "" {
		return nil, false, "unsupported_history"
	}
	if beforeTask >= 0 && beforeTask < len(candidates) {
		if !cached {
			return nil, false, "unsupported_history"
		}
		candidates = candidates[:beforeTask]
	}
	return candidates, protected, ""
}

// Check the structured item, not the strings in user text or tool JSON.
func openAISSEHasNestedCiphertext(v gjson.Result, depth int) bool {
	if depth > 64 {
		return true
	}
	if !v.IsObject() && !v.IsArray() {
		return false
	}
	found := false
	v.ForEach(func(k, child gjson.Result) bool {
		key := k.String()
		if depth == 0 && key == "encrypted_content" {
			return true
		}
		found = strings.HasPrefix(key, "encrypted_") ||
			(key == "type" && child.String() == "encrypted_content") ||
			openAISSEHasNestedCiphertext(child, depth+1)
		return !found
	})
	return found
}
