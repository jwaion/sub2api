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
	updated, count, err := stripOpenAIInvalidEncryptedContentRaw(body, eligible)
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
