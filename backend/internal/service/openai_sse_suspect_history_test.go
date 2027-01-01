package service

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestOpenAISSERecoverySuspectHistory(t *testing.T) {
	const prefix = `{"model":"gpt-5.1","instructions":"Guide","metadata":{"n":9007199254740993},"input":[`
	const old = `{"role":"system","content":"rule"},{"role":"user","content":"old task"},{"type":"reasoning","id":"rs_one","encrypted_content":"cipher-one","summary":[{"type":"summary_text","text":"still relevant"}]},{"type":"message","status":"completed","role":"assistant","content":[{"type":"output_text","text":"reply","annotations":[]}]},{"role":"user","content":"second task"},{"type":"reasoning","encrypted_content":"cipher-two","summary":[]},`
	const task = `{"role":"user","content":[{"type":"input_text","text":"repeat"}]}`
	const follow = `,{"role":"user","content":"continue"},{"type":"input_text","text":"one more"}`
	const request = prefix + old + task + `]}`
	const next = prefix + old + task + follow + `]}`
	fingerprint, n := openAISSESuspectRecordFingerprint([]byte(request))
	require.Regexp(t, "^[a-f0-9]{64}$", fingerprint)
	require.Equal(t, 2, n)
	shortened, n := openAISSESuspectRecordFingerprint([]byte(next))
	require.Empty(t, shortened, "never record an ambiguous prefix of a multi-message turn")
	require.Zero(t, n)
	for _, body := range []string{
		request, next,
		strings.Replace(request, `"role":"user","content":"old task"`, `"content":"old task", "role": "user"`, 1),
	} {
		got, count := openAISSESuspectFingerprint([]byte(body))
		require.Equal(t, fingerprint, got)
		require.Equal(t, 2, count)
	}
	for _, changed := range []string{
		strings.Replace(request, "old task", "different task", 1),
		strings.Replace(request, "repeat", "replace", 1),
		strings.Replace(request, "still relevant", "changed summary", 1),
		strings.Replace(request, "reply", "other reply", 1),
		strings.Replace(request, "rs_one", "rs_two", 1),
		strings.Replace(request, "cipher-one", "replaced", 1),
		strings.Replace(request, "9007199254740993", "9007199254740992", 1),
		strings.Replace(request, "Guide", "Other", 1),
		prefix + old + task + `,{"type":"reasoning","encrypted_content":"new"},` + task + `]}`,
		prefix + old + task + `,{"role":"assistant","content":"new"},` + task + `]}`,
	} {
		got, _ := openAISSESuspectFingerprint([]byte(changed))
		require.NotEqual(t, fingerprint, got, changed)
	}

	input := []byte(next)
	clean, count, err := stripOpenAISSESuspectHistory(input, false)
	require.NoError(t, err)
	require.Equal(t, 2, count)
	require.Equal(t, next, string(input))
	want := strings.Replace(next, `"encrypted_content":"cipher-one",`, "", 1)
	want = strings.Replace(want, `"encrypted_content":"cipher-two",`, "", 1)
	require.JSONEq(t, want, string(clean))
	require.Equal(t, "9007199254740993", gjson.GetBytes(clean, "metadata.n").Raw)
	again, count, err := stripOpenAISSESuspectHistory(clean, false)
	require.NoError(t, err)
	require.Zero(t, count)
	require.Equal(t, clean, again)
}

func TestOpenAISSERecoverySuspectUnsafeHistory(t *testing.T) {
	const one = `{"type":"reasoning","id":"rs_one","encrypted_content":"cipher"}`
	const user = `{"role":"user","content":"task"}`
	const tools = `{"type":"function_call","call_id":"fc_1","arguments":"{}"},{"type":"function_call_output","call_id":"fc_1","output":"result"}`
	body := func(items string) string { return `{"input":[` + items + `]}` }
	for name, request := range map[string]string{
		"no candidate":             body(user),
		"missing user":             body(one),
		"assistant only":           body(one + `,{"role":"assistant","content":"answer"}`),
		"active assistant":         body(one + "," + user + `,{"role":"assistant","content":"answer"}`),
		"current reasoning":        body(one + "," + user + `,{"type":"reasoning","encrypted_content":"new"}`),
		"plain reasoning":          body(one + `,{"type":"reasoning","summary":[]},` + user),
		"blank ciphertext":         body(strings.Replace(one, "cipher", " ", 1) + "," + user),
		"duplicate ciphertext":     body(one + "," + strings.Replace(one, "rs_one", "rs_other", 1) + "," + user),
		"duplicate id":             body(one + "," + strings.Replace(one, "cipher", "other", 1) + "," + user),
		"duplicate json key":       body(one + `,{"role":"assistant","role":"user","content":"task"}`),
		"empty task":               body(one + `,{"role":"user","content":[]}`),
		"output part as task":      body(one + `,{"role":"user","content":[{"type":"output_text","text":"answer"}]}`),
		"masked tool result":       body(one + `,{"role":"user","phase":{"type":"tool_search_output"},"content":"ok"}`),
		"malformed task":           body(one + `,{"type":null,"role":"user","content":"task"}`),
		"malformed id":             body(strings.Replace(one, "rs_one", " ", 1) + "," + user),
		"empty appended task":      body(one + "," + user + `,{"type":"input_text","text":"  "}`),
		"incomplete old reasoning": body(strings.Replace(one, `"type":`, `"status":"in_progress","type":`, 1) + "," + user),
		"incomplete user":          body(one + `,{"role":"user","status":"incomplete","content":"task"}`),
		"mixed task":               body(one + `,{"role":"user","content":[{"type":"input_text","text":"ok"},{"type":"input_image","image_url":"fixture"}]}`),
		"mixed old message":        body(one + `,{"role":"assistant","content":[{"type":"output_text","text":"ok"},{"type":"opaque"}]},` + user),
		"unknown summary part":     body(strings.Replace(one, `"type":`, `"summary":[{"type":"opaque"}],"type":`, 1) + "," + user),
		"nested pointer":           body(one + `,{"role":"user","content":[{"type":"input_text","text":"ok","item_id":"x"}]}`),
		"nested ciphertext":        body(one + `,{"role":"user","content":[{"type":"input_text","text":"ok","encrypted_content":"x"}]}`),
		"completed tools":          body(one + "," + tools + "," + user),
		"current tool output":      body(one + "," + user + `,{"type":"function_call_output","call_id":"fc","output":"result"}`),
		"embedded tools":           body(one + `,{"role":"assistant","content":"ok","tool_calls":[]},` + user),
		"agent":                    body(one + `,{"type":"agent_message","content":"readable"},` + user),
		"agent task":               body(one + "," + user + `,{"type":"agent_message","encrypted_content":"opaque"}`),
		"compaction":               body(one + `,{"type":"compaction","summary":"old"},` + user),
		"item reference":           body(one + `,{"type":"item_reference","id":"item_a"},` + user),
		"response pointer":         `{"previous_response_id":"resp_1","input":[` + one + "," + user + `]}`,
		"conversation":             `{"conversation":{"id":"conv_1"},"input":[` + one + "," + user + `]}`,
		"thread pointer":           `{"thread_id":"th_1","input":[` + one + "," + user + `]}`,
	} {
		t.Run(name, func(t *testing.T) {
			raw := []byte(request)
			got, n := openAISSESuspectFingerprint(raw)
			require.Empty(t, got)
			require.Zero(t, n)
			got, n = openAISSESuspectRecordFingerprint(raw)
			require.Empty(t, got)
			require.Zero(t, n)
			clean, count, err := stripOpenAISSESuspectHistory(raw, false)
			require.NoError(t, err)
			require.Zero(t, count)
			require.Equal(t, request, string(clean))
			digest, share, reason := locateOpenAISSERejectionWithPolicy(raw, []byte(sseLocatorRedactedEvent), true)
			require.Empty(t, digest)
			require.False(t, share)
			require.NotContains(t, reason, "redacted_")
			require.NotEqual(t, "ambiguous_history", reason)
		})
	}
}
