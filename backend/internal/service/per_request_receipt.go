package service

import (
	"strconv"
	"time"

	"github.com/tidwall/gjson"
)

const newAPINoChargeMessage = "Upstream returned no usage, so nothing was charged (possibly an upstream timeout)"

// /api/log/token is a rolling consumption log, not a wallet ledger. A missing
// row or a type-5 error cannot establish zero cost. A positive charge on this
// request takes precedence over any conflicting zero-cost rows.
func newAPIReceiptStatus(body []byte, requestID, model, path string, started, ended time.Time, stream bool) string {
	if requestID == "" || !gjson.ValidBytes(body) {
		return "unknown"
	}
	page := gjson.ParseBytes(body)
	if !page.IsObject() || hasDuplicateJSONObjectKeys(page) || page.Get("success").Type != gjson.True {
		return "unknown"
	}
	data := page.Get("data")
	if !data.IsArray() {
		return "unknown"
	}

	var receipt gjson.Result
	matches := 0
	charged := false
	data.ForEach(func(_, row gjson.Result) bool {
		// Inspect every occurrence, including escaped or duplicated field names.
		// First/last-key-wins decoding can hide a nonzero quota or a matching ID.
		var matched, consume, positive bool
		row.ForEach(func(key, value gjson.Result) bool {
			switch key.Str {
			case "request_id":
				matched = matched || value.Str == requestID
			case "type":
				consume = consume || value.Raw == "2"
			case "quota":
				positive = positive || (value.Type == gjson.Number && value.Num > 0)
			}
			return true
		})
		if matched {
			matches++
			receipt = row
			charged = consume && positive
		}
		return !charged
	})
	if charged {
		return "charged"
	}
	if matches != 1 || model == "" || path == "" || started.IsZero() || ended.Before(started) ||
		hasDuplicateJSONObjectKeys(receipt) || receipt.Get("type").Raw != "2" ||
		receipt.Get("is_stream").Raw != strconv.FormatBool(stream) || receipt.Get("model_name").Str != model ||
		receipt.Get("content").Str != newAPINoChargeMessage || receipt.Get("quota").Raw != "0" ||
		receipt.Get("prompt_tokens").Raw != "0" || receipt.Get("completion_tokens").Raw != "0" {
		return "unknown"
	}
	// Allow clock skew and whole-second rounding, never correlate by time alone.
	created, createdErr := strconv.ParseInt(receipt.Get("created_at").Raw, 10, 64)
	duration, durationErr := strconv.ParseInt(receipt.Get("use_time").Raw, 10, 64)
	closeInTime := func(sec int64, t time.Time) bool { return sec >= t.Unix()-10 && sec <= t.Unix()+10 }
	if createdErr != nil || durationErr != nil || duration < 0 || !closeInTime(created, ended) || !closeInTime(created-duration, started) {
		return "unknown"
	}
	other := receipt.Get("other").Str
	meta := gjson.Parse(other)
	if !gjson.Valid(other) || !meta.IsObject() || hasDuplicateJSONObjectKeys(meta) ||
		meta.Get("billing_source").Str != "wallet" || meta.Get("request_path").Str != path {
		return "unknown"
	}
	if frt := meta.Get("frt"); (stream || frt.Exists()) && frt.Raw != "-1000" {
		return "unknown"
	}
	if state := meta.Get("stream_status"); state.Exists() &&
		(!state.IsObject() || hasDuplicateJSONObjectKeys(state) || state.Get("status").Str != "error") {
		return "unknown"
	}
	return "reported_zero"
}
