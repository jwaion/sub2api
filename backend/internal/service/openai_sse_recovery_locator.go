package service

import (
	"regexp"
	"slices"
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

// Only SSE opts into a relay's exact redaction marker. In particular this must
// not affect the HTTP 400 path or make a missing/mismatched rs_* ID generic.
func locateOpenAISSERejectionWithPolicy(body, rejection []byte, allowRedacted bool) (digest string, shareable bool, reason string) {
	if len(rejection) > 65536 {
		return "", false, "invalid_rejection"
	}
	event := gjson.ParseBytes(rejection)
	if event.Get("response.error.message").String() != openAIEncryptedErrorRedacted {
		return locateOpenAISSERejection(body, rejection)
	}
	if !utf8.Valid(rejection) || !openAIEncryptedJSONUnambiguous(rejection) || !openAISSERedactedFailure(event) {
		return "", false, "invalid_rejection"
	}
	if !allowRedacted {
		return "", false, "redacted_disabled"
	}
	candidates, _, refusal := openAISSESuspectHistory(body)
	if refusal != "" {
		return "", false, refusal
	}
	if len(candidates) > 1 {
		return "", false, "redacted_ambiguous"
	}
	return openAIEncryptedContentDigest(candidates[0].cipher), false, "redacted_single"
}

// Unrecognized targets or competing diagnostics anywhere in the envelope
// defeat attribution. Response IDs and relay request IDs aren't item IDs.
func openAISSERedactedFailure(event gjson.Result) bool {
	const code = "invalid_encrypted_content"
	response := event.Get("response")
	e := response.Get("error")
	if event.Get("type").String() != "response.failed" || response.Get("status").String() != "failed" ||
		(response.Get("object").Exists() && response.Get("object").String() != "response") ||
		e.Get("code").String() != code || (e.Get("type").String() != "invalid_request_error" && e.Get("type").String() != code) {
		return false
	}
	if !openAISSEOnlyFields(event, "type", "response", "sequence_number", "event_id", "request_id", "upstream_request_id",
		"status", "status_code", "upstream_code", "param", "usage", "tool_usage", "output") ||
		!openAISSEOnlyFields(response, "id", "object", "model", "created_at", "completed_at", "error", "request_id", "upstream_request_id",
			"status", "status_code", "upstream_code", "param", "usage", "tool_usage", "output") ||
		!openAISSEOnlyFields(e, "code", "type", "message", "status", "status_code", "upstream_code", "param", "request_id", "upstream_request_id") {
		return false
	}
	for _, obj := range []gjson.Result{event, response, e} {
		for _, field := range []string{"id", "event_id", "request_id", "upstream_request_id"} {
			if id := obj.Get(field); id.Type != gjson.Null && (id.Type != gjson.String || strings.HasPrefix(id.String(), "rs_")) {
				return false
			}
		}
		if param := obj.Get("param"); param.Type != gjson.Null && param.String() != "input" {
			return false
		}
		if upstream := obj.Get("upstream_code"); upstream.Exists() && upstream.String() != code {
			return false
		}
		if !openAISSEBadRequestOrAbsent(obj.Get("status_code")) {
			return false
		}
	}
	return openAISSEBadRequestOrAbsent(event.Get("status")) && openAISSEBadRequestOrAbsent(e.Get("status"))
}

func openAISSEBadRequestOrAbsent(status gjson.Result) bool {
	return !status.Exists() || status.Raw == "400" || (status.Type == gjson.String && status.String() == "400")
}

func openAISSEOnlyFields(obj gjson.Result, allowed ...string) bool {
	if !obj.IsObject() {
		return false
	}
	ok := true
	obj.ForEach(func(k, _ gjson.Result) bool {
		ok = slices.Contains(allowed, k.String())
		return ok
	})
	return ok
}

// A terminal may refine a generic error. It cannot erase a conflicting
// diagnosis, change the target or widen a precise rejection to several items.
// This check can only veto recovery; the final frame still needs validation.
func openAISSEConflictingRejections(body, provisional, final []byte) bool {
	if len(provisional) == 0 {
		return false
	}
	firstAdmission, firstValid := openAISSEAdmissionRejection(provisional, "error")
	lastAdmission, lastValid := openAISSEAdmissionRejection(final, "response.failed")
	if firstAdmission || lastAdmission {
		return !firstValid || !lastValid
	}
	firstEncrypted := isOpenAIInvalidEncryptedContentSSE(provisional, "error")
	lastEncrypted := isOpenAIInvalidEncryptedContentSSE(final, "response.failed")
	if !firstEncrypted || !lastEncrypted {
		return firstEncrypted != lastEncrypted
	}
	previous, _, reason := inspectOpenAISSERejection(body, provisional, true)
	switch reason {
	case "ambiguous_history", "single_reasoning":
		return false
	case "item_id", "locator":
		current, _, _ := locateOpenAISSERejectionWithPolicy(body, final, true)
		return previous != current
	default:
		return true
	}
}

// locateOpenAISSERejection returns only a digest, sharing eligibility and a
// fixed diagnostic. "ambiguous_history" authorizes inspection by the opt-in
// history recovery policy; it never authorizes removing items on its own.
func locateOpenAISSERejection(body, rejection []byte) (digest string, shareable bool, reason string) {
	return inspectOpenAISSERejection(body, rejection, false)
}

func inspectOpenAISSERejection(body, rejection []byte, provisional bool) (digest string, shareable bool, reason string) {
	e := openAIEncryptedRejectionObject(rejection)
	message := e.Get("message").String()
	if !isOpenAIInvalidEncryptedContentError(e.Get("code").String(), message) || !utf8.Valid(rejection) {
		return "", false, "invalid_rejection"
	}
	event := gjson.ParseBytes(rejection)
	response := event.Get("response")
	itemID := openAISSERejectedItem.FindStringSubmatch(message)
	// A relay may repeat diagnostics outside the selected error object.
	// Conflicting targets or HTTP statuses must veto both retry and caching.
	diagnostics := []gjson.Result{event, response, e}
	for _, wrapper := range []gjson.Result{event.Get("error"), response.Get("error")} {
		if wrapper.IsObject() && wrapper.Get("code").Type == gjson.Null && wrapper.Get("type").String() == "invalid_request_error" {
			// The decoder has already unwrapped one JSON error in message.
			diagnostics = append(diagnostics, wrapper, gjson.Parse(wrapper.Get("message").String()))
		}
	}
	for _, obj := range diagnostics {
		if code := obj.Get("upstream_code"); code.Type != gjson.Null && !strings.EqualFold(code.String(), e.Get("code").String()) {
			return "", false, "invalid_rejection"
		}
		for _, field := range []string{"item_id", "target_item_id"} {
			if id := obj.Get(field); id.Type != gjson.Null && (itemID == nil || id.String() != itemID[2]) {
				return "", false, "invalid_rejection"
			}
		}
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
	locator := openAIEncryptedLocator.FindStringSubmatch(message)
	// A bare redaction is never a recovery signal on its own. In a pair it
	// carries no target and may be clarified by an authoritative failure.
	bareRedaction := provisional && message == openAIEncryptedErrorRedacted && e.Get("code").String() == "invalid_encrypted_content"
	if (itemID != nil && itemID[1] != itemID[3]) || (itemID == nil && locator == nil && !openAISSEGenericRejection(message) && !bareRedaction) {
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
