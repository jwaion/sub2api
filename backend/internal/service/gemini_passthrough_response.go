package service

import (
	"bufio"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/util/responseheaders"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// A tee delivers each upstream read before parsing it. SSE comments, unknown
// events, whitespace and incomplete final lines never go through a serializer.
type geminiPayloadWriter struct {
	dst          gin.ResponseWriter
	stream       bool
	disconnected *bool
}

func (w geminiPayloadWriter) Write(p []byte) (int, error) {
	if w.disconnected != nil && *w.disconnected {
		return len(p), nil
	}
	n, err := w.dst.Write(p)
	// A downstream failure must not truncate the upstream accounting reader.
	// Only non-streaming generation with a bounded drain supplies this flag.
	if w.disconnected != nil && (err != nil || n != len(p)) {
		*w.disconnected = true
		return len(p), nil
	}
	if w.stream && n > 0 {
		w.dst.Flush()
	}
	return n, err
}

func (s *GeminiMessagesCompatService) beginGeminiPassthrough(c *gin.Context, resp *http.Response, stream bool, disconnected *bool) io.Reader {
	if disconnected != nil && c.Request.Context().Err() != nil {
		*disconnected = true
		return resp.Body
	}
	dst := c.Writer.Header()
	responseheaders.WriteFilteredHeaders(dst, resp.Header, s.responseHeaderFilter)
	for _, value := range resp.Header.Values("Connection") {
		for _, key := range strings.Split(value, ",") {
			dst.Del(strings.TrimSpace(key))
		}
	}
	for _, key := range []string{"Authorization", "Proxy-Authorization", "X-Api-Key", "Api-Key", "X-Goog-Api-Key", "Cookie", "Set-Cookie", "Connection", "Proxy-Connection", "Keep-Alive", "Transfer-Encoding", "TE", "Trailer", "Upgrade", "Content-Length"} {
		dst.Del(key)
	}
	if encoding := resp.Header.Get("Content-Encoding"); encoding != "" {
		dst.Set("Content-Encoding", encoding)
	}
	if stream {
		dst.Set("X-Accel-Buffering", "no")
	}
	MarkResponseCommitted(c)
	c.Status(resp.StatusCode)
	c.Writer.WriteHeaderNow()
	return io.TeeReader(resp.Body, geminiPayloadWriter{dst: c.Writer, stream: stream, disconnected: disconnected})
}

// Collect only a bounded diagnostic prefix. Don't retry, remap the response
// or feed an error body containing usageMetadata to the billing path.
func (s *GeminiMessagesCompatService) relayGeminiPassthroughError(ctx context.Context, c *gin.Context, account *Account, resp *http.Response, model, requestID string) error {
	wire := s.beginGeminiPassthrough(c, resp, false, nil)
	body, err := io.ReadAll(io.LimitReader(wire, gatewayUpstreamErrorBodyReadLimit))
	if err == nil {
		_, err = io.Copy(io.Discard, wire)
	}
	s.recordGeminiNativeUpstreamError(c, account, resp.StatusCode, body, requestID)
	if resp.StatusCode >= 400 && s.rateLimitService != nil {
		policy := s.rateLimitService.CheckErrorPolicy(ctx, account, resp.StatusCode, body, model)
		if policy == ErrorPolicyNone || policy == ErrorPolicyMatched {
			s.handleGeminiUpstreamError(ctx, account, resp.StatusCode, resp.Header, body)
		}
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("Gemini passthrough upstream status %d", resp.StatusCode)
}

func (s *GeminiMessagesCompatService) relayGeminiPassthrough(c *gin.Context, resp *http.Response, start time.Time, stream bool, account *Account, requestID string, observeGrounding func([]byte)) (*geminiNativeStreamResult, error) {
	result := &geminiNativeStreamResult{}
	var counters geminiUsageCounters
	var best geminiResponseSignal
	var sawData bool
	observer := upstreamResponseModelObserverFromContext(c)
	observe := func(data []byte) {
		if len(data) == 0 || string(data) == "[DONE]" {
			return
		}
		sawData = true
		if stream && result.firstTokenMs == nil {
			ms := int(time.Since(start).Milliseconds())
			result.firstTokenMs = &ms
		}
		if usage := counters.observe(data); usage != nil {
			result.usage = usage
		}
		if observeGrounding != nil {
			observeGrounding(data)
		}
		observer.ObserveGemini(data)
		observeGeminiImageOutputs(c, data)
		if gjson.GetBytes(data, "candidates.0.finishReason").String() != "" {
			result.finished = true
		}
		if sig, ok := detectGeminiResponseSignal(data); ok && sig.Kind > best.Kind {
			best = sig
		}
	}

	var disconnected *bool
	if !stream && c.Request != nil && NonStreamDisconnectDrainFromContext(c.Request.Context()) != nil {
		disconnected = &result.clientDisconnect
	}
	err := s.relayGeminiEntity(c, resp, stream, disconnected, func(data []byte) {
		observe(data)
		if !stream && isGeminiEmptyResponseBody(data) {
			s.markGeminiEmptyResponse(c, account, false, requestID)
		}
	})
	if err == nil {
		if best.Kind != geminiSignalNone {
			s.markGeminiResponseSignal(c, account, best, stream, requestID)
		} else if stream && !sawData {
			s.markGeminiEmptyResponse(c, account, true, requestID)
		}
	}
	if err != nil && stream && geminiStreamAbortedWithBillableOutput(c, err, result.usage) {
		result.clientDisconnect = true
		return result, nil
	}
	return result, err
}

// relayGeminiEntity delivers the wire bytes and provides a bounded view for
// accounting. The observer never controls what is written to the client.
func (s *GeminiMessagesCompatService) relayGeminiEntity(c *gin.Context, resp *http.Response, stream bool, disconnected *bool, observe func([]byte)) error {
	wire := s.beginGeminiPassthrough(c, resp, stream, disconnected)
	reader := wire
	// Some suppliers send gzip even after an identity request. Decode only
	// the observation side. Deliver the full original entity even if opaque.
	switch strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Encoding"))) {
	case "", "identity":
	case "gzip":
		gz, err := gzip.NewReader(wire)
		if err != nil {
			_, err = io.Copy(io.Discard, wire)
			return err
		}
		defer func() { _ = gz.Close() }()
		reader = gz
	default:
		_, err := io.Copy(io.Discard, wire)
		return err
	}

	limit := resolveUpstreamResponseReadLimit(s.cfg)
	var err error
	if stream {
		if s.cfg != nil && s.cfg.Gateway.MaxLineSize > 0 {
			limit = int64(s.cfg.Gateway.MaxLineSize)
		}
		err = observeGeminiPassthroughSSE(reader, int(limit), observe)
	} else {
		var data []byte
		data, err = readUpstreamResponseBodyLimited(reader, limit)
		if err == nil {
			observe(data)
		}
	}
	if errors.Is(err, ErrUpstreamResponseBodyTooLarge) || errors.Is(err, bufio.ErrTooLong) ||
		errors.Is(err, errAnthropicSSEFrameTooLarge) || errors.Is(err, gzip.ErrChecksum) || errors.Is(err, gzip.ErrHeader) {
		// A parser limit is not a limit on the bytes we can deliver.
		_, err = io.Copy(io.Discard, wire)
	}
	return err
}

// Reuse the SSE framing helpers only. A complete final data field is billable
// at EOF even if the server omitted the blank line.
func observeGeminiPassthroughSSE(reader io.Reader, limit int, observe func([]byte)) error {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(nil, limit)
	scanner.Split(anthropicSSELineSplit())
	var frame anthropicSSEFrameAssembler
	// Some relays omit the blank line between complete JSON records.
	// Split only when the first data line is already a complete object.
	observeEvent := func(payload string) {
		if first, _, multiline := strings.Cut(payload, "\n"); multiline && gjson.Valid(first) && gjson.Parse(first).IsObject() {
			for line := range strings.SplitSeq(payload, "\n") {
				observe([]byte(line))
			}
			return
		}
		observe([]byte(payload))
	}
	var fallback geminiSSEFallbackBody
	sawData := false
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "data:") {
			sawData = true
		} else if !sawData {
			fallback.AddLine(line)
		}
		_, payload, ready, err := frame.line(line, limit)
		if err != nil {
			return err
		}
		if ready {
			observeEvent(payload)
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	if _, payload, ready, _ := frame.line("", limit); ready {
		observeEvent(payload)
	}
	if !sawData && !fallback.Truncated() && gjson.ValidBytes(fallback.Bytes()) {
		observe(fallback.Bytes())
	}
	return nil
}
