package service

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/tidwall/gjson"
)

const (
	openAISSEHeartbeatMaxBytes = 8 << 10
	openAISSEHeartbeatMaxLines = 16
	openAISSEInitialMaxBytes   = 64 << 10
	openAISSEInitialMaxLines   = 128
)

// Only a complete event can bypass the first-output stage. In particular a
// valid first data line may still be followed by a second, non-heartbeat line.
// lines is available verbatim during heartbeat, excluding the final blank line.
type openAISSEHeartbeatFilter struct {
	lines     []string
	size      int
	event     string
	kind      string
	multiline bool
	passed    bool
	blocked   bool
}

func (f *openAISSEHeartbeatFilter) pending() bool {
	return f.kind != "" || f.multiline || openAISSEHeartbeatKind(f.event)
}

func openAISSEHeartbeatKind(kind string) bool {
	switch kind {
	case "ping", "pong", "heartbeat", "keepalive":
		return true
	}
	return false
}

func openAISSEInitialEvent(kind string) bool {
	switch kind {
	case "response.created", "response.queued", "response.in_progress", "response.metadata":
		return true
	}
	return false
}

func (f *openAISSEHeartbeatFilter) hold(line string) bool {
	maxSize, maxLines := openAISSEHeartbeatMaxBytes, openAISSEHeartbeatMaxLines
	if f.multiline {
		maxSize, maxLines = openAISSEInitialMaxBytes, openAISSEInitialMaxLines
	}
	if len(line) >= maxSize-f.size || len(f.lines) >= maxLines {
		return false
	}
	f.lines = append(f.lines, line)
	f.size += len(line) + 1
	return true
}

func (f *openAISSEHeartbeatFilter) release(pass func(string, bool)) {
	for _, line := range f.lines {
		pass(line, false)
	}
	f.lines, f.size = nil, 0
}

func (f *openAISSEHeartbeatFilter) feed(line string, drained bool, pass func(string, bool), heartbeat func(string), unsafe func()) {
	if line == "" {
		defer func() { *f = openAISSEHeartbeatFilter{} }()
		if f.kind != "" {
			heartbeat(f.kind)
			return
		}
		if !f.multiline || !f.passInitial(pass) {
			if f.pending() {
				unsafe()
			}
			f.release(pass)
		}
		pass("", drained)
		return
	}

	// On ambiguity, close the replay gate before releasing even the header.
	// Keep passing the remainder of this frame without reconsidering it.
	reject := func() {
		if !f.blocked {
			unsafe()
		}
		f.release(pass)
		*f = openAISSEHeartbeatFilter{passed: true, blocked: true}
		pass(line, drained)
	}
	if strings.ContainsAny(line, "\r\n\x00") || !utf8.ValidString(line) {
		reject()
		return
	}
	comment := strings.HasPrefix(line, ":")
	if f.passed {
		if !comment && !f.blocked {
			reject()
			return
		}
		pass(line, drained)
		return
	}
	if comment || f.multiline {
		if (!comment && !strings.HasPrefix(line, "data:")) || !f.hold(line) {
			reject()
		}
		return
	}
	if value, ok := strings.CutPrefix(line, "event:"); ok {
		event := strings.TrimPrefix(value, " ")
		if f.event != "" || event == "" || len(line) >= openAISSEHeartbeatMaxBytes || strings.TrimSpace(event) != event ||
			(f.kind != "" && f.kind != event) {
			reject()
			return
		}
		f.event = event
		if openAISSEHeartbeatKind(event) {
			if !f.hold(line) {
				reject()
			}
			return
		}
		if !strings.HasPrefix(event, "response.") && !openAIStreamEventIsMetadata(event) && event != "error" {
			reject()
			return
		}
		// Ordinary event headers and data must still reach the upstream
		// failure, accounting and delivery handlers as soon as they arrive.
		f.release(pass)
		pass(line, drained)
		return
	}
	data, ok := extractOpenAISSEDataLine(line)
	if !ok || f.kind != "" {
		reject()
		return
	}
	t := gjson.Get(data, "type")
	kind := t.Str
	if openAISSEHeartbeatKind(f.event) || openAISSEHeartbeatKind(kind) {
		if len(line) >= openAISSEHeartbeatMaxBytes || !openAISSEHeartbeatData(data, f.event, kind) || !f.hold(line) {
			reject()
			return
		}
		f.kind = kind
		if f.kind == "" {
			f.kind = f.event
		}
		return
	}
	if strings.TrimSpace(data) != "[DONE]" {
		if !json.Valid([]byte(data)) {
			// Do not classify a fragment of an initialization document as
			// client output. No other multiline event gets this exception.
			if (f.event == "" || openAISSEInitialEvent(f.event)) && (kind == "" || openAISSEInitialEvent(kind)) &&
				(data == "" || strings.HasPrefix(data, "{")) {
				f.multiline = true
				if f.hold(line) {
					return
				}
			}
			reject()
			return
		}
		obj := gjson.Parse(data)
		if (openAIStreamEventIsMetadata(kind) || openAIStreamEventIsMetadata(f.event)) && (len(data) > openAISSEInitialMaxBytes || !openAIEncryptedJSONUnambiguous([]byte(data))) {
			reject()
			return
		}
		if !obj.IsObject() || (kind == "" && (f.event == "" || t.Exists())) || strings.TrimSpace(kind) != kind ||
			(kind != "" && f.event != "" && kind != f.event) || hasDuplicateOrExcessJSONObjectKeys(obj, 128) {
			reject()
			return
		}
	}
	f.passed = true
	f.release(pass)
	pass(line, drained)
}

func openAISSEHeartbeatData(data, event, kind string) bool {
	if (!openAISSEHeartbeatKind(event) && !openAISSEHeartbeatKind(kind)) ||
		(event != "" && kind != "" && kind != event) || !json.Valid([]byte(data)) {
		return false
	}
	obj := gjson.Parse(data)
	if !obj.IsObject() || hasDuplicateOrExcessJSONObjectKeys(obj, 3) {
		return false
	}
	valid := true
	obj.ForEach(func(key, value gjson.Result) bool {
		switch key.Str {
		case "type":
			valid = value.Type == gjson.String && value.Str == kind && openAISSEHeartbeatKind(kind)
		case "sequence_number":
			_, err := strconv.ParseUint(value.Raw, 10, 64)
			valid = value.Type == gjson.Number && err == nil
		case "timestamp":
			_, err := strconv.ParseFloat(value.Raw, 64)
			valid = value.Type == gjson.Number && len(value.Raw) <= 32 && !strings.HasPrefix(value.Raw, "-") && err == nil
		default:
			valid = false
		}
		return valid
	})
	return valid
}

// Compact only a complete, unambiguous lifecycle event. The normal handlers
// then see one JSON document, including the original response ID and meters.
func (f *openAISSEHeartbeatFilter) passInitial(pass func(string, bool)) bool {
	var joined, compact bytes.Buffer
	for _, line := range f.lines {
		if data, ok := extractOpenAISSEDataLine(line); ok {
			_, _ = joined.WriteString(data)
			_ = joined.WriteByte('\n')
		}
	}
	if json.Compact(&compact, joined.Bytes()) != nil || !openAIEncryptedJSONUnambiguous(compact.Bytes()) {
		return false
	}
	payload := compact.Bytes()
	obj := gjson.ParseBytes(payload)
	kind := f.event
	if t := obj.Get("type"); t.Exists() {
		if t.Type != gjson.String || (kind != "" && kind != t.Str) {
			return false
		}
		kind = t.Str
	}
	if !obj.IsObject() || !openAISSEInitialEvent(kind) || openAISSEExecutionRisk(payload, kind) || openAISSEReportedUsage(payload) {
		return false
	}
	written := false
	for _, line := range f.lines {
		if strings.HasPrefix(line, ":") {
			pass(line, false)
		} else if !written {
			pass("data: "+compact.String(), false)
			written = true
		}
	}
	return true
}
