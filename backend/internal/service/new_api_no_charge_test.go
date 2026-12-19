package service

import (
	"encoding/json"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestNewAPINoChargeProof(t *testing.T) {
	const (
		requestID = "2026010203040512345678901234567AbCdEfGh"
		model     = "[Vertex AI Express]gemini-4-argon"
		path      = "/v1/responses"
	)
	started := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	ended := started.Add(319 * time.Second)
	type row = map[string]any
	other := func(fields row) string {
		metadata := row{"billing_source": "wallet", "request_path": path, "frt": -1000}
		maps.Copy(metadata, fields)
		b, err := json.Marshal(metadata)
		require.NoError(t, err)
		return string(b)
	}
	receipt := func(fields row) row {
		r := row{
			"request_id": requestID, "model_name": model, "type": 2, "is_stream": true,
			"created_at": ended.Unix(), "use_time": 319, "quota": 0,
			"prompt_tokens": 0, "completion_tokens": 0, "other": other(nil),
			"content": "Upstream returned no usage, so nothing was charged (possibly an upstream timeout)",
		}
		maps.Copy(r, fields)
		return r
	}
	valid := receipt(nil)
	unrelated := receipt(row{"request_id": requestID + "x", "quota": 22500})
	charged := receipt(row{"quota": 22500})
	for _, tc := range []struct {
		name string
		logs []row
		want string
	}{
		{"unique matching receipt", []row{unrelated, valid}, "reported_zero"},
		{"empty history", []row{}, "unknown"},
		{"different ID with same time and model", []row{receipt(row{"request_id": requestID + "x"})}, "unknown"},
		{"duplicate ID", []row{valid, valid}, "unknown"},
		{"later charge", []row{valid, charged}, "charged"},
		{"earlier charge", []row{charged, valid}, "charged"},
		{"charged", []row{charged}, "charged"},
		{"charge after duplicate zeros", []row{valid, valid, charged}, "charged"},
		{"charge without optional detail", []row{{"request_id": requestID, "type": 2, "quota": 2}}, "charged"},
		{"error log is not a debit", []row{receipt(row{"type": 5, "quota": 22500})}, "unknown"},
		{"error log only", []row{receipt(row{"type": 5})}, "unknown"},
		{"different model", []row{receipt(row{"model_name": "gemini-helium"})}, "unknown"},
		{"different path", []row{receipt(row{"other": other(row{"request_path": "/v1/chat/completions"})})}, "unknown"},
		{"different funding source", []row{receipt(row{"other": other(row{"billing_source": "subscription"})})}, "unknown"},
		{"normal stream", []row{receipt(row{"other": other(row{"stream_status": row{"status": "normal"}})})}, "unknown"},
		{"stream error", []row{receipt(row{"other": other(row{"stream_status": row{"status": "error"}})})}, "reported_zero"},
		{"first response observed", []row{receipt(row{"other": other(row{"frt": 100})})}, "unknown"},
		{"invalid metadata", []row{receipt(row{"other": "{"})}, "unknown"},
		{"non-stream", []row{receipt(row{"is_stream": false})}, "unknown"},
		{"different end", []row{receipt(row{"created_at": ended.Unix() + 120})}, "unknown"},
		{"different start", []row{receipt(row{"use_time": 120})}, "unknown"},
		{"nonzero input", []row{receipt(row{"prompt_tokens": 1})}, "unknown"},
		{"nonzero output", []row{receipt(row{"completion_tokens": 1})}, "unknown"},
		{"null quota", []row{receipt(row{"quota": nil})}, "unknown"},
		{"string quota", []row{receipt(row{"quota": "0"})}, "unknown"},
		{"unconfirmed zero", []row{receipt(row{"content": "upstream timeout"})}, "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body, err := json.Marshal(row{"success": true, "data": tc.logs})
			require.NoError(t, err)
			require.Equal(t, tc.want, newAPIReceiptStatus(body, requestID, model, path, started, ended, true))
		})
	}
	for _, key := range []string{"request_id", "is_stream", "model_name", "type", "quota", "prompt_tokens", "completion_tokens", "other", "content", "created_at", "use_time"} {
		t.Run("missing "+key, func(t *testing.T) {
			r := receipt(nil)
			delete(r, key)
			body, err := json.Marshal(row{"success": true, "data": []row{r}})
			require.NoError(t, err)
			require.Equal(t, "unknown", newAPIReceiptStatus(body, requestID, model, path, started, ended, true))
		})
	}
	body, err := json.Marshal(row{"success": false, "data": []row{valid}})
	require.NoError(t, err)
	require.Equal(t, "unknown", newAPIReceiptStatus(body, requestID, model, path, started, ended, true))
	require.Equal(t, "unknown", newAPIReceiptStatus([]byte("{"), requestID, model, path, started, ended, true))

	t.Run("stream and non-stream paths", func(t *testing.T) {
		for _, endpoint := range []string{"/v1/messages", "/v1/chat/completions", "/v1beta/models/gemini-3.8-flash:streamGenerateContent"} {
			for _, tc := range []struct {
				stream bool
				meta   row
				want   string
			}{
				{true, row{"frt": -1000}, "reported_zero"},
				{true, row{}, "unknown"},
				{false, row{}, "reported_zero"},
				{false, row{"frt": -1000}, "reported_zero"},
				{false, row{"frt": 1}, "unknown"},
			} {
				tc.meta["billing_source"], tc.meta["request_path"] = "wallet", endpoint
				meta, err := json.Marshal(tc.meta)
				require.NoError(t, err)
				r := receipt(row{"other": string(meta), "is_stream": tc.stream})
				page, err := json.Marshal(row{"success": true, "data": []row{r}})
				require.NoError(t, err)
				require.Equal(t, tc.want, newAPIReceiptStatus(page, requestID, model, endpoint, started, ended, tc.stream))
				require.Equal(t, "unknown", newAPIReceiptStatus(page, requestID, model, endpoint, started, ended, !tc.stream))
				delete(r, "is_stream")
				page, err = json.Marshal(row{"success": true, "data": []row{r}})
				require.NoError(t, err)
				require.Equal(t, "unknown", newAPIReceiptStatus(page, requestID, model, endpoint, started, ended, false))
			}
		}
	})
}

func TestNewAPIReceiptStatusDuplicateKeys(t *testing.T) {
	const raw = `{"success":true,"data":[{"request_id":"id","type":2,"model_name":"model","is_stream":true,"created_at":2000,"use_time":3,"prompt_tokens":0,"completion_tokens":0,"quota":0,"content":"` + newAPINoChargeMessage + `","other":"{\"billing_source\":\"wallet\",\"frt\":-1000,\"request_path\":\"/v1/messages\"}"}]}`
	for _, tc := range []struct{ key, replace, want string }{
		{`"success":true`, `"success":false,"success":true`, "unknown"},
		{`"prompt_tokens":0`, `"prompt_tokens":0,"prompt_tokens":1`, "unknown"},
		{`"quota":0`, `"quota":0,"quota":0`, "unknown"},
		{`"quota":0`, `"quota":0,"quota":200`, "charged"},
		{`"quota":0`, `"qu\u006fta":200,"quota":0`, "charged"},
		{`\"frt\":-1000`, `\"frt\":-1000,\"frt\":1`, "unknown"},
	} {
		body := strings.Replace(raw, tc.key, tc.replace, 1)
		require.NotEqual(t, raw, body)
		require.True(t, json.Valid([]byte(body)))
		require.Equal(t, tc.want, newAPIReceiptStatus([]byte(body), "id", "model", "/v1/messages", time.Unix(1997, 0), time.Unix(2000, 0), true))
	}
}
