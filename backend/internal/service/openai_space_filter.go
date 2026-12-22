package service

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const spaceMessagePrefix = "msg_gateway_space_"

// Keep transport framing separate. Never re-encode tool arguments, model text,
// response IDs or usage. A filter belongs to one upstream response, not a key.
type spaceFrame struct{ head, data, tail []byte }
type spaceFilter struct {
	pending            []spaceFrame
	pendingBytes       int
	removedSequences   int64
	tentative, removed string
	sawSpace, ordinary bool
	ready              []spaceFrame
}

func spaceAssistant(item gjson.Result) bool {
	return item.Get("type").String() == "message" && item.Get("role").String() == "assistant" &&
		strings.HasPrefix(item.Get("id").String(), spaceMessagePrefix)
}

func completeSpaceItem(item gjson.Result) bool {
	if !spaceAssistant(item) {
		return false
	}
	if status := item.Get("status"); status.Exists() && status.String() != "completed" {
		return false
	}
	content := item.Get("content")
	return content.IsArray() && content.Get("#").Int() == 1 && content.Get("0.type").String() == "output_text" && content.Get("0.text").String() == " "
}

func (f *spaceFilter) resolve(drop bool) {
	if drop {
		f.removed = f.tentative
		for _, frame := range f.pending {
			if gjson.GetBytes(frame.data, "sequence_number").Type == gjson.Number {
				f.removedSequences++
			}
		}
	} else {
		f.ready = append(f.ready, f.pending...)
		f.ordinary = true
	}
	f.pending = nil
	f.tentative = ""
	f.pendingBytes = 0
}

// A matching prefix alone is not proof. Hold only the short first-item
// prelude. Any conflicting text, second part or other output releases it intact.
func (f *spaceFilter) stage(frame spaceFrame, event gjson.Result, kind string) bool {
	if f.tentative == "" {
		return false
	}
	if event.Get("output_index").Raw != "0" || event.Get("item_id").String() != f.tentative {
		return false
	}
	if i := event.Get("content_index"); i.Exists() && i.Raw != "0" {
		return false
	}
	switch kind {
	case "response.output_text.delta":
		if f.sawSpace || event.Get("delta").String() != " " {
			return false
		}
		f.sawSpace = true
	case "response.output_text.done":
		if event.Get("text").String() != " " {
			return false
		}
	case "response.content_part.added", "response.content_part.done":
		text := event.Get("part.text").String()
		if event.Get("part.type").String() != "output_text" || (text != "" && text != " ") {
			return false
		}
	default:
		return false
	}
	return f.hold(frame)
}

func (f *spaceFilter) hold(frame spaceFrame) bool {
	f.pendingBytes += len(frame.head) + len(frame.data) + len(frame.tail)
	if len(f.pending) >= 16 || f.pendingBytes > 64<<10 {
		return false
	}
	f.pending = append(f.pending, frame)
	return true
}

func (f *spaceFilter) push(frame spaceFrame) {
	b := frame.data
	if f.ordinary || len(b) == 0 {
		f.ready = append(f.ready, frame)
		return
	}
	event := gjson.ParseBytes(b)
	kind := event.Get("type").String()
	idx := event.Get("output_index")
	item := event.Get("item")
	path := "response.output"
	if kind == "" || kind == "response" {
		path = "output"
	}
	first := event.Get(path + ".0")
	if f.removed == "" {
		if f.tentative == "" && kind == "response.output_item.added" && idx.Raw == "0" && spaceAssistant(item) &&
			(!item.Get("content").Exists() || item.Get("content").IsArray() && item.Get("content.#").Int() == 0 || completeSpaceItem(item)) {
			f.tentative = item.Get("id").String()
			if f.hold(frame) {
				return
			}
		}
		if f.stage(frame, event, kind) {
			return
		}
		terminal := kind == "response.output_item.done" && idx.Raw == "0"
		probe := first
		if terminal {
			probe = item
		}
		if completeSpaceItem(probe) && (f.tentative == "" || probe.Get("id").String() == f.tentative) && json.Valid(b) {
			f.tentative = probe.Get("id").String()
			f.resolve(true)
			if terminal {
				if event.Get("sequence_number").Type == gjson.Number {
					f.removedSequences++
				}
				return
			}
		} else if f.tentative != "" {
			switch {
			case kind == "error" || kind == "response.failed" || kind == "response.incomplete" || bytes.Equal(b, []byte("[DONE]")):
				// No complete message was produced. Do not turn an upstream failure
				// into a visible committed response by publishing tentative frames.
				if first.Exists() {
					f.resolve(false)
				} else {
					f.resolve(true)
				}
			case kind == "ping" || kind == "keepalive" || (kind == "response.in_progress" && !first.Exists()):
				f.ready = append(f.ready, frame)
				return
			default:
				f.resolve(false)
			}
		} else if idx.Exists() || first.Exists() {
			f.ordinary = true
		}
	}
	if f.removed != "" {
		if !openAIStreamEventTypeIsTerminal(kind) && kind != "error" && (event.Get("item_id").String() == f.removed || item.Get("id").String() == f.removed) {
			if event.Get("sequence_number").Type == gjson.Number {
				f.removedSequences++
			}
			return
		}
		if first.Get("id").String() == f.removed && completeSpaceItem(first) {
			if next, err := sjson.DeleteBytes(b, path+".0"); err == nil {
				b = next
			}
		}
		if idx.Type == gjson.Number && idx.Int() > 0 && idx.Float() == float64(idx.Int()) {
			if next, err := sjson.SetBytes(b, "output_index", idx.Int()-1); err == nil {
				b = next
			}
		}
		// Retain any gaps in the upstream numbering, subtracting only
		// events actually removed, not keepalives or other metadata.
		if n := event.Get("sequence_number"); f.removedSequences > 0 && n.Type == gjson.Number && n.Int() >= f.removedSequences {
			if next, err := sjson.SetBytes(b, "sequence_number", n.Int()-f.removedSequences); err == nil {
				b = next
			}
		}
		frame.data = b
	}
	f.ready = append(f.ready, frame)
}

func (f *spaceFilter) pop() spaceFrame {
	frame := f.ready[0]
	f.ready[0] = spaceFrame{}
	f.ready = f.ready[1:]
	return frame
}

func (s *OpenAIGatewayService) spaceFilterForSocket(ctx context.Context, a *Account, raw string) *spaceFilter {
	u, err := url.Parse(raw)
	if err != nil || !s.filterSpaceFor(ctx, a, u) {
		return nil
	}
	return &spaceFilter{}
}

func (f *spaceFilter) readMessage(read func() ([]byte, error)) ([]byte, error) {
	if f == nil {
		return read()
	}
	for len(f.ready) == 0 {
		data, err := read()
		if err != nil {
			return data, err
		}
		f.push(spaceFrame{data: data})
	}
	return f.pop().data, nil
}

type spaceBody struct {
	io.Closer
	source             *bufio.Reader
	filter             spaceFilter
	out                bytes.Buffer
	limit              int64
	maxLine            int
	checked, skipBlank bool
	err                error
}

func (s *OpenAIGatewayService) filterSpaceResponse(req *http.Request, a *Account, r *http.Response) {
	if r == nil || r.Body == nil || r.StatusCode < 200 || r.StatusCode >= 300 || req == nil || req.Method != http.MethodPost {
		return
	}
	dest := req.URL
	if r.Request != nil && r.Request.URL != nil {
		dest = r.Request.URL
	}
	if !s.filterSpaceFor(req.Context(), a, dest) {
		return
	}
	lineLimit := defaultMaxLineSize
	if s.cfg != nil && s.cfg.Gateway.MaxLineSize > 0 {
		lineLimit = s.cfg.Gateway.MaxLineSize
	}
	r.Body = &spaceBody{maxLine: lineLimit, Closer: r.Body, source: bufio.NewReader(r.Body), limit: resolveUpstreamResponseReadLimit(s.cfg)}
	r.ContentLength = -1
	r.Header.Del("Content-Length")
}

// Pull one data line at a time. No pump goroutine, read deadline change or
// eager body read. Comments and heartbeat frames remain observable.
func (r *spaceBody) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for r.out.Len() == 0 {
		if len(r.filter.ready) > 0 {
			frame := r.filter.pop()
			_, _ = r.out.Write(frame.head)
			_, _ = r.out.Write(frame.data)
			_, _ = r.out.Write(frame.tail)
			continue
		}
		if r.err != nil {
			return 0, r.err
		}
		if !r.checked {
			b, err := r.source.Peek(1)
			if err != nil {
				return 0, err
			}
			r.checked = true
			if b[0] == ' ' || b[0] == '\t' || b[0] == '\n' || b[0] == '\r' {
				// Do not turn a whitespace heartbeat into a blocking whole-stream read.
				r.checked = false
				p[0] = b[0]
				_, err = r.source.Discard(1)
				return 1, err
			}
			if b[0] == '{' || b[0] == '[' {
				data, err := io.ReadAll(io.LimitReader(r.source, r.limit+1))
				if int64(len(data)) > r.limit {
					r.filter.ordinary = true
					_, _ = r.out.Write(data)
					r.err = err
					continue
				}
				if err == nil {
					err = io.EOF
				}
				r.err = err
				if json.Valid(data) {
					r.filter.push(spaceFrame{data: data})
				} else {
					_, _ = r.out.Write(data)
				}
				continue
			}
		}
		if r.filter.ordinary {
			return r.source.Read(p)
		}
		r.readEvent()
	}
	return r.out.Read(p)
}

func (r *spaceBody) readEvent() {
	var header []byte
	for {
		var line []byte
		var err error
		for {
			var chunk []byte
			chunk, err = r.source.ReadSlice('\n')
			line = append(line, chunk...)
			if len(line) > r.maxLine {
				// Pass oversized input to the existing scanner and its size checks.
				r.filter.resolve(false)
				r.filter.ready = append(r.filter.ready, spaceFrame{head: header, data: line})
				if err != bufio.ErrBufferFull {
					r.err = err
				}
				return
			}
			if err != bufio.ErrBufferFull {
				break
			}
		}
		r.err = err
		trimmed := bytes.TrimSpace(line)
		if r.skipBlank && len(trimmed) == 0 {
			if n := len(r.filter.pending); n > 0 {
				prev := &r.filter.pending[n-1]
				prev.tail = append(prev.tail, line...)
			}
			r.skipBlank = false
			return
		}
		r.skipBlank = false
		if bytes.HasPrefix(trimmed, []byte("data:")) {
			data := bytes.TrimSpace(trimmed[5:])
			off := bytes.Index(line, []byte("data:")) + 5
			if len(data) > 0 {
				off += bytes.Index(line[off:], data)
			}
			r.filter.push(spaceFrame{head: append(header, line[:off]...), data: data, tail: line[off+len(data):]})
			r.skipBlank = len(r.filter.ready) == 0
			return
		}
		if err != nil || len(trimmed) == 0 || trimmed[0] == ':' || len(header)+len(line) > 64<<10 {
			_, _ = r.out.Write(header)
			_, _ = r.out.Write(line)
			return
		}
		header = append(header, line...)
	}
}
