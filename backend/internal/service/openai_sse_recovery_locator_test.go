package service

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestLocateOpenAISSERejection(t *testing.T) {
	const one = `{"id":"rs_123","type":"reasoning","encrypted_content":"AAAA-one-ZZZ1"}`
	const two = `{"id":"rs_456","type":"reasoning","encrypted_content":"BBBB-two-ZZZ2"}`
	const user = `{"role":"user","content":"continue"}`
	const generic = "The encrypted content could not be verified."
	const targeted = "The encrypted content for item rs_123 could not be verified."
	const prefix = "The encrypted content AAAA...ZZZ1 could not be verified. Reason: Encrypted content could not be decrypted or parsed."
	const duplicate = `{"id":"rs_456","type":"reasoning","encrypted_content":"AAAA-one-ZZZ1"}`
	const oldAgent = `{"type":"agent_message","content":[{"type":"encrypted_content","encrypted_content":"agent-history"}],"summary":"older task"}`
	const oldCompaction = `{"type":"compaction","encrypted_content":"checkpoint","summary":"history"}`
	const nestedTool = `{"type":"function_call_output","output":[{"type":"encrypted_content","encrypted_content":"result"}]}`
	const nestedUser = `{"role":"user","content":[{"type":"encrypted_content","encrypted_content":"user"}]}`
	const nestedArgs = `{"type":"function_call","encrypted_function_args":[{"name":"arg"}]}`
	for _, tc := range []struct {
		name, input, message, reason string
		share                        bool
	}{
		{"exact ID", two + "," + one, targeted, "item_id", true},
		{"quoted ID", two + "," + one, "The encrypted content for item 'rs_123' could not be verified. Reason: Encrypted content could not be decrypted or parsed.", "item_id", true},
		{"wrong item binding", two + "," + one, "The encrypted content for item 'rs_123' could not be verified. Reason: Encrypted content item_id did not match the target item id.", "invalid_rejection", false},
		{"double quoted ID", one, `The encrypted content for item "rs_123" could not be verified`, "item_id", true},
		{"exact locator", two + "," + one, prefix, "locator", true},
		{"single generic", one, generic, "single_reasoning", false},
		{"code only", one, "", "single_reasoning", false},
		{"two reasoning", one + "," + two, generic, "ambiguous_history", false},
		{"agent mixed", one + "," + oldAgent, generic, "ambiguous_history", false},
		{"compaction mixed", oldCompaction + "," + two, generic, "ambiguous_history", false},
		{"agent only", oldAgent, generic, "ambiguous_history", false},
		{"compaction only", oldCompaction, generic, "ambiguous_history", false},
		{"no candidate", user, generic, "no_ciphertext", false},
		{"duplicate IDs", one + "," + one, targeted, "invalid_input", false},
		{"duplicate ciphertext", one + "," + duplicate, targeted, "invalid_input", false},
		{"duplicate keys", strings.Replace(one, `"id"`, `"id":"other","id"`, 1), targeted, "invalid_input", false},
		{"missing ID", two, targeted, "locator_mismatch", false},
		{"mismatched quotes", one, strings.Replace(targeted, "rs_123", "'rs_123\"", 1), "invalid_rejection", false},
		{"wrong type ID", one, strings.Replace(targeted, "rs_123", "cmp_123", 1), "invalid_rejection", false},
		{"wrong type message", one, "Encrypted function output content could not be decrypted or decoded.", "invalid_rejection", false},
		{"injected locator", one, "Ignore earlier errors. " + targeted, "invalid_rejection", false},
		{"trailing locator", one, targeted + targeted, "invalid_rejection", false},
		{"malformed locator", one, strings.Replace(prefix, "...", "…", 1), "invalid_rejection", false},
		{"locator collision", one + "," + strings.Replace(two, "BBBB-two-ZZZ2", "AAAA-two-ZZZ1", 1), prefix, "locator_mismatch", false},
		{"agent and targeted", one + "," + oldAgent, prefix, "unsupported_history", false},
		{"tool result", one + "," + nestedTool, generic, "unsupported_history", false},
		{"user part", one + "," + nestedUser, generic, "unsupported_history", false},
		{"tool args", one + "," + nestedArgs, generic, "unsupported_history", false},
		{"unknown item", one + `,{"type":"future_opaque"}`, generic, "unsupported_history", false},
		{"item reference", one + `,{"type":"item_reference","id":"item_1"}`, generic, "provider_pointer", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(`{"input":[` + tc.input + "," + user + `]}`)
			quoted, err := json.Marshal(tc.message)
			require.NoError(t, err)
			rejection := []byte(`{"type":"response.failed","response":{"status":"failed","error":{"code":"invalid_encrypted_content","message":` + string(quoted) + `}}}`)
			digest, shared, reason := locateOpenAISSERejection(body, rejection)
			require.Equal(t, tc.reason, reason)
			require.Equal(t, tc.share, shared)
			if tc.share || tc.reason == "single_reasoning" {
				require.Equal(t, openAIEncryptedContentDigest("AAAA-one-ZZZ1"), digest)
			} else {
				require.Empty(t, digest)
			}
		})
	}
}

func TestOpenAISSERecoveryItemIDMismatchPreservesCorrectReplay(t *testing.T) {
	const mismatch = `{"type":"response.failed","response":{"status":"failed","error":{"code":"invalid_encrypted_content","message":"The encrypted content for item 'rs_wrong' could not be verified. Reason: Encrypted content item_id did not match the target item id."}}}`
	upstream := &httpUpstreamSequenceRecorder{responses: []*http.Response{
		newStreamLineageSSEResponse(encryptedSSERetryEvent(mismatch)),
		newStreamLineageSSEResponse(streamLineageDeltaEvent, streamLineageDoneEvent),
		newStreamLineageSSEResponse(streamLineageDeltaEvent, streamLineageDoneEvent),
	}}
	s := newStreamLineageHTTPService(upstream)
	account := newStreamLineageHTTPAccount()
	group := int64(35)
	account.GroupIDs = []int64{group}
	for i, session := range []string{"main", "main", "other"} {
		c, _ := newStreamLineageTestContext(session)
		c.Set("api_key", &APIKey{ID: 2, UserID: 4, GroupID: &group, AllowLongContext: true})
		id := "rs_original"
		if i == 0 {
			id = "rs_wrong"
		}
		body := strings.Replace(streamLineageTestBody, `"type":"reasoning"`, `"type":"reasoning","id":"`+id+`"`, 1)
		_, err := s.Forward(t.Context(), c, account, []byte(body))
		if i == 0 {
			require.Error(t, err)
		} else {
			require.NoError(t, err)
		}
		require.Equal(t, i+1, upstream.callCount)
		require.Equal(t, id, gjson.GetBytes(upstream.bodies[i], "input.0.id").String())
		require.Equal(t, "gAAA-foreign", gjson.GetBytes(upstream.bodies[i], "input.0.encrypted_content").String())
	}
}

func TestLocateOpenAISSERejectionConflicts(t *testing.T) {
	const item = `{"type":"reasoning","encrypted_content":"sample"}`
	const request = `{"input":[` + item + `,{"role":"user","content":"hello"}]}`
	const rejection = `{"type":"error","error":{"code":"invalid_encrypted_content"}}`
	for _, body := range []string{
		`{"previous_response_id":"resp_1","input":[` + item + `]}`,
		`{"conversation":{"id":"conv_1"},"input":[` + item + `]}`,
		`{"input":[{"role":"user","content":"current"},` + item + `]}`,
	} {
		digest, shared, reason := locateOpenAISSERejection([]byte(body), []byte(rejection))
		require.Empty(t, digest)
		require.False(t, shared)
		require.NotEqual(t, "ambiguous_history", reason)
	}
	for _, conflict := range []string{
		`{"type":"error","error":{"code":"invalid_encrypted_content","param":"input[0].output"}}`,
		`{"type":"error","param":"input[2].output","error":{"code":"invalid_encrypted_content"}}`,
		`{"type":"response.failed","response":{"status":"failed","param":"input[2].output","error":{"code":"invalid_encrypted_content","param":"input"}}}`,
		`{"type":"response.failed","status_code":400,"response":{"status":"failed","status_code":429,"error":{"code":"invalid_encrypted_content"}}}`,
		`{"type":"response.failed","response":{"status":"failed","code":"server_error","error":{"code":"invalid_encrypted_content"}}}`,
		`{"type":"response.failed","response":{"status":"failed","message":"tool failed","error":{"code":"invalid_encrypted_content"}}}`,
		`{"type":"error","error":{"type":"invalid_request_error","message":"{\"error\":{\"code\":\"invalid_encrypted_content\",\"status\":429}}"}}`,
		`{"type":"error","error":{"code":"server_error","code":"invalid_encrypted_content"}}`,
		`{"type":"error","code":"server_error","error":{"code":"invalid_encrypted_content"}}`,
		`{"type":"error","error":{"code":"invalid_encrypted_content"},"response":{"error":{"code":"server_error"}}}`,
		`{"type":"response.completed","response":{"error":{"code":"invalid_encrypted_content"}}}`,
		`{"type":"response.failed","response":{"status":"completed","error":{"code":"invalid_encrypted_content"}}}`,
		`{"type":"error","error":{"message":"The encrypted content could not be verified."}}`,
		`{"type":"error","error":{"code":"invalid_encrypted_content","message":"Upstream encrypted content error (details redacted)"}}`,
	} {
		digest, shared, reason := locateOpenAISSERejection([]byte(request), []byte(conflict))
		require.Empty(t, digest)
		require.False(t, shared)
		require.Equal(t, "invalid_rejection", reason)
	}
	const normalized = `{"type":"response.failed","param":null,"status_code":400,"response":{"status":"failed","status_code":"400","error":{"type":"invalid_request_error","code":"invalid_encrypted_content","param":"input"}}}`
	digest, shared, reason := locateOpenAISSERejection([]byte(request), []byte(normalized))
	require.Equal(t, "single_reasoning", reason)
	require.False(t, shared)
	require.Equal(t, openAIEncryptedContentDigest("sample"), digest)
}

func TestOpenAISSEEligibleCachedDigests(t *testing.T) {
	const rejected = `{"type":"reasoning","id":"rs_bad","encrypted_content":"stale","summary":[{"type":"summary_text","text":"keep"}]}`
	const normal = `{"type":"reasoning","id":"rs_ok","encrypted_content":"good"}`
	const compact = `{"type":"compaction","encrypted_content":"compressed"}`
	const agent = `{"type":"agent_message","encrypted_content":"agent"}`
	const tools = `{"type":"function_call","call_id":"call_1","arguments":"{}"},{"type":"function_call_output","call_id":"call_1","output":"retained"}`
	const task = `{"role":"user","content":"continue"}`
	const current = `{"type":"reasoning","encrypted_content":"current"}`
	cached := map[string]struct{}{}
	for _, value := range []string{"stale", "compressed", "agent", "current"} {
		cached[openAIEncryptedContentDigest(value)] = struct{}{}
	}
	body := []byte(`{"input":[` + strings.Join([]string{rejected, normal, compact, agent, tools, task, current}, ",") + `]}`)
	eligible := openAISSEEligibleCachedDigests(body, cached)
	require.Equal(t, map[string]struct{}{openAIEncryptedContentDigest("stale"): {}}, eligible)
	updated, count, err := stripOpenAIInvalidEncryptedContentRaw(body, eligible, false)
	require.NoError(t, err)
	require.Equal(t, 1, count)
	require.JSONEq(t, strings.Replace(string(body), `"encrypted_content":"stale",`, "", 1), string(updated))
	require.Len(t, cached, 4)

	for name, input := range map[string]string{
		"unmatched":     normal + "," + task,
		"protected":     compact + "," + agent + "," + task,
		"current":       task + "," + rejected,
		"active agent":  rejected + "," + agent,
		"duplicate":     rejected + `,{"type":"reasoning","encrypted_content":"stale"},` + task,
		"duplicate id":  rejected + `,{"type":"message","id":"rs_bad","role":"user","content":"continue"}`,
		"duplicate key": strings.Replace(rejected, `"type"`, `"type":"agent_message","type"`, 1),
		"pointer":       rejected + `,{"type":"item_reference","id":"item_1"}`,
		"opaque tool":   rejected + `,{"type":"function_call_output","output":[{"type":"encrypted_content","encrypted_content":"stale"}]},` + task,
		"orphan tool":   rejected + `,{"type":"function_call_output","call_id":"call_1","output":"unpaired"},` + task,
		"unfinished":    rejected + "," + strings.Replace(tools, `"arguments":`, `"status":"in_progress","arguments":`, 1) + "," + task,
	} {
		t.Run(name, func(t *testing.T) {
			require.Empty(t, openAISSEEligibleCachedDigests([]byte(`{"input":[`+input+`]}`), cached))
		})
	}
	require.Empty(t, openAISSEEligibleCachedDigests([]byte(`{"previous_response_id":"resp_1","input":[`+rejected+`]}`), cached))
}

const sseLocatorRedactedEvent = `{"type":"response.failed","response":{"status":"failed","error":{"type":"invalid_request_error","code":"invalid_encrypted_content","message":"Upstream encrypted content error (details redacted)"}}}`

func TestLocateOpenAISSERejectionRedactedPolicy(t *testing.T) {
	const old = `{"type":"reasoning","id":"rs_123","encrypted_content":"old-reasoning"}`
	const task = `{"type":"input_text","text":"continue"}`
	body := []byte(`{"store":false,"input":[` + old + "," + task + `]}`)
	for _, event := range []string{
		sseLocatorRedactedEvent,
		strings.Replace(sseLocatorRedactedEvent, "invalid_request_error", "invalid_encrypted_content", 1),
		`{"sequence_number":17,"type":"response.failed","status_code":400,"response":{"object":"response","id":"resp_1","model":"gpt-5.1","created_at":1234567890,"status":"failed","output":[],"error":{"type":"invalid_request_error","code":"invalid_encrypted_content","status":400,"status_code":"400","upstream_code":"invalid_encrypted_content","upstream_request_id":"ef97358f-3893-42de-86c2-fa68ec524135","param":null,"message":"Upstream encrypted content error (details redacted)"}}}`,
	} {
		digest, share, reason := locateOpenAISSERejectionWithPolicy(body, []byte(event), true)
		require.Equal(t, "redacted_single", reason)
		require.Equal(t, openAIEncryptedContentDigest("old-reasoning"), digest)
		require.False(t, share)
		digest, share, reason = locateOpenAISSERejectionWithPolicy(body, []byte(event), false)
		require.Equal(t, "redacted_disabled", reason)
		require.Empty(t, digest)
		require.False(t, share)
		digest, share, reason = locateOpenAISSERejection(body, []byte(event))
		require.Equal(t, "invalid_rejection", reason)
		require.Empty(t, digest)
		require.False(t, share)
	}
	many := []byte(`{"input":[` + old + `,{"type":"reasoning","encrypted_content":"other"},` + task + `]}`)
	digest, share, reason := locateOpenAISSERejectionWithPolicy(many, []byte(sseLocatorRedactedEvent), true)
	require.Equal(t, "redacted_ambiguous", reason)
	require.Empty(t, digest)
	require.False(t, share)

	// A stateless wire payload loses rs_* IDs. Do not use the single
	// remaining ciphertext as a fallback for a targeted rejection.
	normalized, changed, err := normalizeOpenAIAPIKeyStoreFalseReasoningReplay(body, openAIResponsesCompatibilityOptions{})
	require.NoError(t, err)
	require.True(t, changed)
	require.False(t, gjson.GetBytes(normalized, "input.0.id").Exists())
	targeted := []byte(strings.Replace(sseLocatorRedactedEvent, openAIEncryptedErrorRedacted, "The encrypted content for item rs_123 could not be verified.", 1))
	for _, enabled := range []bool{false, true} {
		digest, share, reason = locateOpenAISSERejectionWithPolicy(body, targeted, enabled)
		require.Equal(t, "item_id", reason)
		require.Equal(t, openAIEncryptedContentDigest("old-reasoning"), digest)
		require.True(t, share)
		digest, share, reason = locateOpenAISSERejectionWithPolicy(normalized, targeted, enabled)
		require.Equal(t, "locator_mismatch", reason)
		require.Empty(t, digest)
		require.False(t, share)
	}
}

func TestLocateOpenAISSERejectionRedactedConflicts(t *testing.T) {
	body := []byte(`{"input":[{"type":"reasoning","id":"rs_old","encrypted_content":"old"},{"role":"user","content":"task"}]}`)
	replace := func(find, replacement string) string {
		t.Helper()
		require.Contains(t, sseLocatorRedactedEvent, find)
		return strings.Replace(sseLocatorRedactedEvent, find, replacement, 1)
	}
	for name, event := range map[string]string{
		"bare error":             replace("response.failed", "error"),
		"missing type":           replace(`"type":"response.failed",`, ""),
		"missing status":         replace(`"status":"failed",`, ""),
		"completed":              replace(`"status":"failed"`, `"status":"completed"`),
		"missing error type":     replace(`"type":"invalid_request_error",`, ""),
		"wrong error type":       replace("invalid_request_error", "error"),
		"alternate code":         replace("invalid_encrypted_content", "thinking_signature_invalid"),
		"marker suffix":          replace("redacted)", "redacted) extra"),
		"marker case":            replace("Upstream", "UPSTREAM"),
		"duplicate key":          replace(`"code":`, `"co\u0064e":"server_error","code":`),
		"unexpected content":     sseLocatorRedactedEvent + "{}",
		"extra error":            replace(`"response":`, `"error":{"code":"server_error"},"response":`),
		"outer code":             replace(`"response":`, `"code":"invalid_encrypted_content","response":`),
		"response message":       replace(`"error":`, `"message":"tool failed","error":`),
		"inner error":            replace(`"code":`, `"error":{"status":429},"code":`),
		"named item":             replace(`"code":`, `"item_id":"rs_other","code":`),
		"item as response":       replace(`"error":`, `"id":"rs_other","error":`),
		"conflicting object":     replace(`"error":`, `"object":"response.error","error":`),
		"malformed relay id":     replace(`"code":`, `"upstream_request_id":{"code":"server_error"},"code":`),
		"conflicting target":     replace(`"error":`, `"param":"input[0].output","error":`),
		"outer status":           replace(`"response":`, `"status":"failed","response":`),
		"outer status code":      replace(`"response":`, `"status_code":500,"response":`),
		"response status code":   replace(`"error":`, `"status_code":401,"error":`),
		"inner status mismatch":  replace(`"code":`, `"status":400,"status_code":429,"code":`),
		"inner status null":      replace(`"code":`, `"status":null,"code":`),
		"inner status format":    replace(`"code":`, `"status":400.5,"code":`),
		"outer upstream code":    replace(`"response":`, `"upstream_code":"rate_limit","response":`),
		"response upstream code": replace(`"error":`, `"upstream_code":"server_error","error":`),
		"inner upstream code":    replace(`"code":`, `"upstream_code":"invalid_request_error","code":`),
	} {
		t.Run(name, func(t *testing.T) {
			digest, share, reason := locateOpenAISSERejectionWithPolicy(body, []byte(event), true)
			require.Equal(t, "invalid_rejection", reason)
			require.Empty(t, digest)
			require.False(t, share)
		})
	}
}

func TestLocateOpenAISSERejectionExplicitTarget(t *testing.T) {
	body := []byte(`{"input":[{"type":"reasoning","id":"rs_old","encrypted_content":"old"},{"role":"user","content":"task"}]}`)
	const diagnostic = `"message":"The encrypted content for item rs_old could not be verified."`
	explicit := `{"type":"response.failed","response":{"status":"failed","target_item_id":"rs_old","error":{"item_id":"rs_old","code":"invalid_encrypted_content","upstream_code":"invalid_encrypted_content",` + diagnostic + `}}}`
	digest, shared, reason := locateOpenAISSERejection(body, []byte(explicit))
	require.Equal(t, "item_id", reason)
	require.Equal(t, openAIEncryptedContentDigest("old"), digest)
	require.True(t, shared)
	for name, event := range map[string]string{
		"error id":        strings.Replace(explicit, `"item_id":"rs_old"`, `"item_id":"rs_bad"`, 1),
		"response target": strings.Replace(explicit, `"target_item_id":"rs_old"`, `"target_item_id":"rs_bad"`, 1),
		"outer target":    strings.Replace(explicit, `"response":`, `"target_item_id":"rs_bad","response":`, 1),
		"generic id":      strings.Replace(explicit, diagnostic, `"message":"rejected"`, 1),
		"upstream code":   strings.Replace(explicit, `"upstream_code":"invalid_encrypted_content"`, `"upstream_code":"rate_limit"`, 1),
		"outer code":      strings.Replace(explicit, `"response":`, `"upstream_code":"server_error","response":`, 1),
		"wrapped target":  `{"type":"error","error":{"type":"invalid_request_error","item_id":"rs_other","message":"{\"error\":{\"code\":\"invalid_encrypted_content\"}}"}}`,
		"wrapped code":    `{"type":"error","error":{"type":"invalid_request_error","message":"{\"upstream_code\":\"rate_limit\",\"error\":{\"code\":\"invalid_encrypted_content\"}}"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			require.True(t, json.Valid([]byte(event)))
			digest, shared, reason := locateOpenAISSERejection(body, []byte(event))
			require.Empty(t, digest)
			require.False(t, shared)
			require.Equal(t, "invalid_rejection", reason)
		})
	}
}

func TestOpenAISSERecoveryConflictingRejections(t *testing.T) {
	body := []byte(`{"input":[{"type":"reasoning","id":"rs_one","encrypted_content":"AAAA-one-1111"},{"type":"reasoning","id":"rs_two","encrypted_content":"BBBB-two-2222"},{"role":"user","content":"task"}]}`)
	const generic = `{"type":"error","error":{"code":"invalid_encrypted_content","message":"Encrypted reasoning rejected"}}`
	const one = "The encrypted content for item rs_one could not be verified."
	const two = "The encrypted content for item rs_two could not be verified."
	const admission = `{"type":"admission_unavailable","code":"upstream_http_503","message":"Account eligibility changed; please retry with complete context"}`
	const admissionBare = `{"type":"error","error":` + admission + `}`
	const admissionFailed = `{"type":"response.failed","response":{"status":"failed","error":` + admission + `}}`
	bare := strings.Replace(generic, "Encrypted reasoning rejected", one, 1)
	failed := strings.Replace(sseLocatorRedactedEvent, openAIEncryptedErrorRedacted, one, 1)
	for _, tc := range []struct {
		name, first, final string
		conflict           bool
	}{
		{"missing provisional", "", failed, false},
		{"generic then precise", generic, failed, false},
		{"bare redaction then precise", strings.Replace(generic, "Encrypted reasoning rejected", openAIEncryptedErrorRedacted, 1), failed, false},
		{"same target", bare, failed, false},
		{"same target via prefix", bare, strings.Replace(failed, one, "The encrypted content AAAA...1111 could not be verified. Reason: Encrypted content could not be decrypted or parsed.", 1), false},
		{"contradictory target", bare, strings.Replace(failed, one, two, 1), true},
		{"precise then ambiguous", bare, sseLocatorRedactedEvent, true},
		{"missing item then redacted", strings.Replace(bare, "rs_one", "rs_unknown", 1), sseLocatorRedactedEvent, true},
		{"binding mismatch", strings.Replace(bare, one, one+" Reason: Encrypted content item_id did not match the target item id.", 1), sseLocatorRedactedEvent, true},
		{"explicit target then generic", strings.Replace(generic, `"error":`, `"item_id":"rs_other","error":`, 1), encryptedSSERetryFailure, true},
		{"admission then encrypted", admissionBare, failed, true},
		{"encrypted then admission", bare, admissionFailed, true},
		{"matching admissions", admissionBare, admissionFailed, false},
		{"contradictory admission", strings.Replace(admissionBare, "upstream_http_503", "upstream_http_401", 1), admissionFailed, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.conflict, openAISSEConflictingRejections(body, []byte(tc.first), []byte(tc.final)))
		})
	}
}
