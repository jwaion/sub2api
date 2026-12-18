//go:build unit

package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const drainStart = "data: " + meterMessageStart + "\n\n"
const drainFinal = "event: message_delta\n" + `data: {"type":"message_delta","delta":{"stop_reason":"max_tokens"},"usage":{"output_tokens":128000}}` + "\n\n"

type drainTestStream struct {
	disconnect context.CancelFunc
	d          *anthropicDrain
	rec        *httptest.ResponseRecorder
	upstream   *io.PipeWriter
	finished   chan struct{}
	err        error
	r          *streamingResult
}

func startDrainTest(t *testing.T, budget, idle, heartbeat int, fail string) *drainTestStream {
	t.Helper()
	s := newForwardPartialUsageServiceForTest(nil)
	s.cfg.Gateway.StreamDataIntervalTimeout = idle
	s.cfg.Gateway.StreamKeepaliveInterval = heartbeat
	s.cfg.Gateway.AnthropicDisconnectDrainEnabled = true
	s.cfg.Gateway.AnthropicDisconnectDrainTimeoutSeconds = budget
	account := &Account{ID: 7, Type: AccountTypeAPIKey, Platform: PlatformAnthropic}
	client, disconnect := context.WithCancel(t.Context())
	d := s.newAnthropicDrain(client, client, account.ID, s.AnthropicStreamDrainTimeout(t.Context(), account, "claude-fable-5-2"))
	ctx := context.WithValue(client, anthropicDrainKey{}, d)
	rec := httptest.NewRecorder()
	var writer http.ResponseWriter = rec
	if fail == "flush" {
		writer = &claudeFlushFailure{rec}
	}
	c, _ := gin.CreateTestContext(writer)
	if fail == "write" {
		c.Writer = &failWriteResponseWriter{c.Writer}
	}
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil).WithContext(client)
	pr, pw := io.Pipe()
	st := &drainTestStream{disconnect: disconnect, d: d, rec: rec, upstream: pw, finished: make(chan struct{})}
	go func() {
		defer close(st.finished)
		defer d.close()
		st.r, st.err = s.handleStreamingResponse(ctx, &http.Response{Body: pr, Header: http.Header{}}, c, account, time.Now(), "claude-fable-5-2", "claude-fable-5-2", false)
	}()
	return st
}

func (st *drainTestStream) send(t *testing.T, frame string) {
	t.Helper()
	_, err := io.WriteString(st.upstream, frame)
	require.NoError(t, err)
	synctest.Wait()
}

func (st *drainTestStream) finish(t *testing.T) *AnthropicStreamAudit {
	t.Helper()
	<-st.finished
	defer st.disconnect()
	require.Error(t, st.err)
	var retry *UpstreamFailoverError
	require.False(t, errors.As(st.err, &retry))
	require.NotNil(t, st.r)
	require.NotNil(t, st.r.audit)
	_, err := st.upstream.Write([]byte("closed"))
	require.Error(t, err)
	return st.r.audit
}

// The delays are hypotheses from the reconciliation, not assertions that a
// supplier's record timestamp equals the arrival of its terminal SSE frame.
func TestAnthropicDisconnectHistoricalWindows(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, wait := range []int{180, 600, 900, 1800} {
		for _, cut := range []int{125, 180} {
			for _, late := range []int{6, 139, 465, 485, 970, 1799, 1801} {
				t.Run(fmt.Sprintf("budget_%d/cut_%d/delay_%d", wait, cut, late), func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) {
						st := startDrainTest(t, wait, 180, 10, "")
						st.send(t, drainStart)
						time.Sleep(100 * time.Second)
						st.send(t, ": upstream ping\n\n")
						time.Sleep(time.Duration(cut-100) * time.Second)
						synctest.Wait()
						require.NoError(t, st.d.upstream.Err(), "no drain timer on connected stream")
						delivered := st.rec.Body.String()
						st.disconnect()
						synctest.Wait()
						time.Sleep(time.Duration(late) * time.Second)
						if late < wait {
							st.send(t, drainFinal)
						}
						a := st.finish(t)
						require.Equal(t, delivered, st.rec.Body.String(), "no keepalive during drain")
						require.Equal(t, 1, a.BeforeDisconnect.Usage.OutputTokens)
						require.Equal(t, 85240, st.r.usage.CacheReadInputTokens)
						require.Nil(t, st.r.firstTokenMs)
						require.Equal(t, late >= wait, a.NeedsReview)
						require.Equal(t, int64(min(wait, late)*1000), a.DrainMS)
						if late < wait {
							require.Equal(t, "recovered", a.Status)
							require.True(t, a.Observed.Final)
							require.Equal(t, 128000, a.Observed.Usage.OutputTokens)
							require.Equal(t, a.Observed.Usage, *st.r.usage)
						} else {
							require.Equal(t, "timeout", a.Status)
							require.False(t, a.Observed.Final)
							require.Equal(t, 1, a.Observed.Usage.OutputTokens)
							require.Equal(t, a.BeforeDisconnect.Usage, *st.r.usage)
						}
					})
				})
			}
		}
	}
}

func TestAnthropicDisconnectFixedBudgetWithPing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := startDrainTest(t, 5, 0, 1, "")
		st.send(t, drainStart)
		time.Sleep(15 * time.Second)
		require.NoError(t, st.d.upstream.Err())
		st.disconnect()
		synctest.Wait()
		for range 49 {
			time.Sleep(100 * time.Millisecond)
			st.send(t, "event: ping\ndata: {\"type\":\"ping\"}\n\n")
		}
		a := st.finish(t)
		require.Equal(t, "timeout", a.Status)
		require.Equal(t, int64(5000), a.DrainMS)
	})
}

func TestAnthropicDisconnectDeliveryFailures(t *testing.T) {
	for _, mode := range []string{"write", "flush", "heartbeat_write", "heartbeat_flush"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				st := startDrainTest(t, 5, 0, 1, strings.TrimPrefix(mode, "heartbeat_"))
				if !strings.HasPrefix(mode, "heartbeat") {
					st.send(t, drainStart)
				}
				<-st.d.disconnected
				synctest.Wait()
				delivered := st.rec.Body.String()
				if strings.HasPrefix(mode, "heartbeat") {
					st.send(t, drainStart)
				}
				time.Sleep(2 * time.Second)
				st.send(t, drainFinal)
				a := st.finish(t)
				require.Equal(t, mode+"_error", a.DisconnectReason)
				require.Equal(t, "recovered", a.Status)
				require.Equal(t, 128000, a.Observed.Usage.OutputTokens)
				require.Equal(t, delivered, st.rec.Body.String())
				require.Equal(t, a.Observed.Usage, *st.r.usage)
				require.False(t, st.r.unavailable())
				require.False(t, a.NeedsReview)
			})
		})
	}
}

func TestAnthropicDisconnectUpstreamOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name, frames, end string
		output            int
		final             bool
	}{
		{"early_eof", "", "upstream_eof", 1, false},
		{"only_stop", "data: {\"type\":\"message_stop\"}\n\n", "message_stop", 1, false},
		{"cumulative_partial", "data: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":321}}\n\n", "upstream_eof", 321, false},
		{"error", "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\"}}\n\n", "upstream_error", 1, false},
		{"malformed", "event: message_delta\ndata: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":\"bad\"}}\n\n", "protocol_error", 1, false},
		{"zero", "data: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":0}}\n\ndata: {\"type\":\"message_stop\"}\n\n", "final_usage", 0, true},
		{"broken_pipe", "", "upstream_read_error", 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				st := startDrainTest(t, 10, 0, 0, "")
				st.send(t, drainStart)
				st.disconnect()
				synctest.Wait()
				if tc.frames != "" {
					st.send(t, tc.frames)
				}
				if tc.name == "broken_pipe" {
					_ = st.upstream.CloseWithError(io.ErrUnexpectedEOF)
				} else {
					_ = st.upstream.Close()
				}
				a := st.finish(t)
				require.Equal(t, tc.end, a.EndReason)
				require.Equal(t, tc.output, a.Observed.Usage.OutputTokens)
				require.Equal(t, tc.final, a.Observed.Final)
				require.Equal(t, !tc.final, a.NeedsReview)
				if tc.final {
					require.Equal(t, tc.output, st.r.usage.OutputTokens)
				} else {
					require.Equal(t, 1, st.r.usage.OutputTokens)
				}
			})
		})
	}
}

func TestAnthropicDisconnectSparseTerminalZero(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := startDrainTest(t, 10, 0, 0, "")
		st.send(t, drainStart+"data: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":13}}\n\n")
		st.disconnect()
		synctest.Wait()
		st.send(t, "data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":0}}\n\ndata: {\"type\":\"message_stop\"}\n\n")
		a := st.finish(t)
		require.Equal(t, 13, a.BeforeDisconnect.Usage.OutputTokens)
		require.Equal(t, 13, a.Observed.Usage.OutputTokens)
		require.Equal(t, 13, st.r.usage.OutputTokens)
		require.True(t, a.Observed.Final)
	})
}

func TestAnthropicDisconnectSelectsOneCumulativeSnapshot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := startDrainTest(t, 610, 0, 0, "")
		st.send(t, drainStart+"data: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":45}}\n\n")
		st.disconnect()
		synctest.Wait()
		// An explicit final correction can be lower and can also change other counters.
		st.send(t, `data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"input_tokens":7,"output_tokens":30,"cache_read_input_tokens":85241}}`+"\n\n")
		a := st.finish(t)
		require.Equal(t, 45, a.BeforeDisconnect.Usage.OutputTokens)
		require.Equal(t, 2, a.BeforeDisconnect.Usage.InputTokens)
		require.Equal(t, 30, st.r.usage.OutputTokens)
		require.Equal(t, 7, st.r.usage.InputTokens)
		require.Equal(t, 85241, st.r.usage.CacheReadInputTokens)
		require.Equal(t, 50, st.r.usage.CacheCreationInputTokens)
		require.Equal(t, a.Observed.Usage, *st.r.usage)
		require.False(t, st.r.unavailable())
		require.False(t, a.NeedsReview)
	})
}

func TestAnthropicDisconnectNoInitialEvidence(t *testing.T) {
	for _, complete := range []bool{false, true} {
		t.Run(fmt.Sprintf("final=%t", complete), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				st := startDrainTest(t, 10, 0, 0, "")
				st.disconnect()
				synctest.Wait()
				st.send(t, drainStart)
				if complete {
					st.send(t, drainFinal)
				} else {
					st.send(t, "data: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":45}}\n\n")
					require.NoError(t, st.upstream.Close())
				}
				a := st.finish(t)
				require.False(t, a.BeforeDisconnect.Any)
				require.Equal(t, complete, a.Observed.Final)
				require.Equal(t, !complete, a.NeedsReview)
				require.Equal(t, !complete, st.r.unavailable())
				if complete {
					require.Equal(t, 128000, st.r.usage.OutputTokens)
				} else {
					require.Equal(t, 45, a.Observed.Usage.OutputTokens)
					require.Zero(t, *st.r.usage)
				}
			})
		})
	}
}

func TestAnthropicDisconnectPreservesIdleError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := startDrainTest(t, 600, 2, 0, "write")
		a := st.finish(t)
		require.Equal(t, "upstream_idle_timeout", a.EndReason)
		require.ErrorContains(t, st.err, "stream data interval timeout")
		require.Zero(t, a.DrainMS)
	})
}

func TestAnthropicDisconnectConcurrentFinal(t *testing.T) {
	gin.SetMode(gin.TestMode)
	synctest.Test(t, func(t *testing.T) {
		streams := make([]*drainTestStream, 16)
		for i := range streams {
			streams[i] = startDrainTest(t, 5, 0, 0, "")
			streams[i].send(t, drainStart+"event: message_delta\n")
		}
		var wg sync.WaitGroup
		for _, st := range streams {
			wg.Add(2)
			go func() { defer wg.Done(); st.disconnect() }()
			go func() {
				defer wg.Done()
				_, _ = io.WriteString(st.upstream, strings.TrimPrefix(drainFinal, "event: message_delta\n"))
			}()
		}
		wg.Wait()
		for _, st := range streams {
			a := st.finish(t)
			require.True(t, a.Observed.Final)
			require.Equal(t, 128000, a.Observed.Usage.OutputTokens)
			require.Equal(t, 128000, st.r.usage.OutputTokens)
			require.False(t, a.NeedsReview)
		}
		require.Empty(t, anthropicDrainCapacity)
	})
}

func TestAnthropicDisconnectToolRecoveryHandoff(t *testing.T) {
	for _, fault := range []string{"context", "write", "flush"} {
		t.Run(fault, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := newForwardPartialUsageServiceForTest(nil)
				account := claudeTextRecoveryTestAccount()
				client, cancel := context.WithCancel(t.Context())
				defer cancel()
				d := s.newAnthropicDrain(client, client, account.ID, 180*time.Second)
				defer d.close()
				ctx := context.WithValue(client, anthropicDrainKey{}, d)
				writer := &recoverySignalWriter{ResponseRecorder: httptest.NewRecorder(), ping: make(chan struct{}), fault: fault}
				c, _ := gin.CreateTestContext(writer)
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil).WithContext(client)
				r, w := io.Pipe()
				defer w.Close()
				go func() {
					_, _ = io.WriteString(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_hold\",\"type\":\"message\",\"role\":\"assistant\",\"content\":[],\"usage\":{\"input_tokens\":11,\"output_tokens\":1}}}\n\n")
					time.Sleep(2 * time.Second)
					if fault == "context" {
						cancel()
					}
					<-d.disconnected
					_, _ = io.WriteString(w, drainFinal)
				}()
				resp := &http.Response{StatusCode: 200, Body: r}
				attempts := 0
				resp, _, err := prepareClaudeToolRecoveryWithLimits(ctx, c, account, []byte(recoveryTestWire), resp, func(context.Context) (*http.Response, error) { attempts++; return nil, errors.New("unexpected retry") }, time.Minute, time.Second)
				require.NoError(t, err)
				result, err := s.handleStreamingResponse(ctx, resp, c, account, time.Now(), "claude-opus-5-5", "claude-opus-5-5", false)
				require.Error(t, err)
				require.Zero(t, attempts)
				require.NotNil(t, result.audit)
				require.Equal(t, 1, result.audit.BeforeDisconnect.Usage.OutputTokens)
				require.Equal(t, 128000, result.usage.OutputTokens)
				require.False(t, result.audit.NeedsReview)
				require.Equal(t, 128000, result.audit.Observed.Usage.OutputTokens)
				require.NotContains(t, writer.Body.String(), "message_start")
			})
		})
	}
}

func TestAnthropicDisconnectScopeAndIdentifiers(t *testing.T) {
	s := newForwardPartialUsageServiceForTest(nil)
	s.cfg.Gateway.AnthropicDisconnectDrainEnabled = true
	s.cfg.Gateway.AnthropicDisconnectDrainTimeoutSeconds = 180
	a := &Account{ID: 1, Platform: PlatformAnthropic, Type: AccountTypeAPIKey, Extra: map[string]any{}}
	require.Equal(t, 180*time.Second, s.AnthropicStreamDrainTimeout(t.Context(), a, "claude-opus-5-5"))
	require.Zero(t, s.AnthropicStreamDrainTimeout(t.Context(), a, "deepseek-chat"))
	require.Zero(t, s.AnthropicStreamDrainTimeout(t.Context(), newAnthropicOAuthAccountForPartialUsageTest(), "claude-opus-5-5"))
	a.Extra["anthropic_passthrough"] = true
	require.Zero(t, s.AnthropicStreamDrainTimeout(t.Context(), a, "claude-opus-5-5"))
	h := http.Header{}
	for _, key := range []string{"X-Api-Key", "Set-Cookie", "Authorization", "Cookie"} {
		a.Extra[AccountExtraUpstreamRequestIDHeader] = key
		h.Set(key, "secret")
		require.Empty(t, streamAuditIDs(a, h).UpstreamUsageID)
	}
}

func TestAnthropicDisconnectBeforeHeaders(t *testing.T) {
	for _, status := range []int{200, 503, 0} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			started := make(chan struct{})
			proceed := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				close(started)
				select {
				case <-r.Context().Done():
					return
				case <-proceed:
				}
				if status == 0 {
					<-r.Context().Done()
					return
				}
				w.WriteHeader(status)
				if status == 200 {
					_, _ = io.WriteString(w, drainStart+drainFinal)
				}
			}))
			defer srv.Close()
			defer srv.CloseClientConnections()
			req, err := http.NewRequest("POST", srv.URL, nil)
			require.NoError(t, err)
			transport := &claudeCancelHTTPUpstream{endpoint: req.URL}
			s := newForwardPartialUsageServiceForTest(nil)
			s.httpUpstream = transport
			s.cfg.Gateway.AnthropicDisconnectDrainEnabled = true
			s.cfg.Gateway.AnthropicDisconnectDrainTimeoutSeconds = 1
			a := newAnthropicAPIKeyAccountForTest()
			a.Extra = nil
			a.Credentials["base_url"] = ""
			client, cancel := context.WithCancel(t.Context())
			defer cancel()
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil).WithContext(client)
			parsed, err := ParseGatewayRequest(NewRequestBodyRef([]byte(`{"model":"claude-sonnet-4-5","stream":true,"max_tokens":128000,"messages":[{"role":"user","content":"test"}]}`)), PlatformAnthropic)
			require.NoError(t, err)
			go func() {
				select {
				case <-started:
					cancel()
					close(proceed)
				case <-client.Done():
				}
			}()
			result, err := s.Forward(client, c, a, parsed)
			require.Error(t, err)
			var retry *UpstreamFailoverError
			require.False(t, errors.As(err, &retry))
			require.EqualValues(t, 1, transport.calls.Load())
			require.NotNil(t, result)
			require.True(t, result.ClientDisconnect)
			require.Equal(t, status != 200, result.UsageUnavailable)
			require.Empty(t, rec.Body.String())
			require.NotNil(t, result.AnthropicStream)
			require.Equal(t, status != 200, result.AnthropicStream.NeedsReview)
			switch status {
			case 200:
				require.Equal(t, 128000, result.AnthropicStream.Observed.Usage.OutputTokens)
				require.Equal(t, result.AnthropicStream.Observed.Usage, result.Usage)
			case 0:
				require.Equal(t, "timeout", result.AnthropicStream.Status)
			}
		})
	}
}

func TestAnthropicDisconnectDrainFrameLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := startDrainTest(t, 600, 0, 0, "")
		st.send(t, drainStart)
		st.disconnect()
		<-st.d.disconnected
		_, _ = io.WriteString(st.upstream, "data: "+strings.Repeat("x", anthropicPayloadObservationLimit+1))
		a := st.finish(t)
		require.Equal(t, "frame_limit", a.EndReason)
		require.Equal(t, 1, st.r.usage.OutputTokens)
		require.True(t, a.NeedsReview)
	})
}

func TestAnthropicDisconnectAcceptedWithoutFrames(t *testing.T) {
	for _, cause := range []error{nil, io.ErrUnexpectedEOF} {
		synctest.Test(t, func(t *testing.T) {
			st := startDrainTest(t, 180, 0, 0, "")
			_ = st.upstream.CloseWithError(cause)
			a := st.finish(t)
			require.True(t, st.r.unavailable())
			require.True(t, a.NeedsReview)
			require.Equal(t, "interrupted", a.Status)
			require.Nil(t, a.BeforeDisconnect)
		})
	}
}

func TestAnthropicDisconnectConnectedMetering(t *testing.T) {
	const content = "data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"ok\"}}\n\n"
	const stop = "data: {\"type\":\"message_stop\"}\n\n"
	const zero = "data: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":0}}\n\n"
	const invalid = "data: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":-5}}\n\n"
	for _, tc := range []struct {
		name, tail    string
		count         int
		final, failed bool
	}{
		{"explicit_zero", zero + stop, 0, true, false},
		{"placeholder_zero", "data: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":13}}\n\n" + zero + stop, 13, true, false},
		{"initial_only", stop, 1, false, false},
		{"missing_stop", drainFinal, 128000, true, true},
		{"invalid", invalid + stop, 1, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newForwardPartialUsageServiceForTest(nil)
			a := newAnthropicAPIKeyAccountForTest()
			a.Extra = nil
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
			resp := &http.Response{Header: http.Header{}, Body: io.NopCloser(strings.NewReader(drainStart + content + tc.tail))}
			result, err := s.handleStreamingResponse(c.Request.Context(), resp, c, a, time.Now(), "claude-opus-5-5", "claude-opus-5-5", false)
			require.Equal(t, tc.failed, err != nil)
			require.Equal(t, tc.count, result.usage.OutputTokens)
			if tc.failed || !tc.final {
				require.NotNil(t, result.audit)
				require.Equal(t, tc.final, result.audit.Observed.Final)
				require.Equal(t, !tc.final, result.audit.NeedsReview)
			} else {
				require.Nil(t, result.audit)
			}
		})
	}
}

func TestAnthropicDisconnectFirstTokenRequiresContent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := startDrainTest(t, 5, 0, 0, "")
		synctest.Wait()
		time.Sleep(100 * time.Millisecond)
		st.send(t, drainStart)
		time.Sleep(300 * time.Millisecond)
		st.send(t, "data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"ok\"}}\n\n")
		st.disconnect()
		synctest.Wait()
		st.send(t, drainFinal)
		audit := st.finish(t)
		require.Equal(t, "recovered", audit.Status)
		require.NotNil(t, st.r.firstTokenMs)
		require.Equal(t, 400, *st.r.firstTokenMs)
		require.Equal(t, 128000, st.r.usage.OutputTokens)
	})
}

func TestAnthropicDisconnectCompaction(t *testing.T) {
	const frame = `data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"input_tokens":317,"output_tokens":61,"iterations":[{"type":"compaction","input_tokens":112255,"output_tokens":240},{"type":"message","input_tokens":317,"output_tokens":61}]}}` + "\n\n"
	for _, tc := range []struct {
		name, final string
		want        int
	}{
		{"recovered", frame, 301},
		{"invalid", strings.Replace(frame, `"output_tokens":240`, `"output_tokens":-1`, 1), 1},
		{"ambiguous", strings.Replace(frame, `"output_tokens":240`, `"output_tokens":240,"output_tokens":80`, 1), 1},
		{"incomplete", strings.Replace(frame, `"stop_reason":"end_turn"`, `"stop_reason":null`, 1), 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				st := startDrainTest(t, 5, 0, 0, "")
				st.send(t, drainStart)
				st.disconnect()
				synctest.Wait()
				st.send(t, tc.final)
				a := st.finish(t)
				require.Equal(t, 1, a.BeforeDisconnect.Usage.OutputTokens)
				totals := st.r.usage.compactionBillingTotals()
				require.Equal(t, tc.want, totals.OutputTokens)
				if tc.want == 1 {
					require.True(t, a.NeedsReview)
					require.Equal(t, "timeout", a.Status)
					require.Equal(t, 85240, totals.CacheReadTokens)
					return
				}
				require.Equal(t, "recovered", a.Status)
				require.Equal(t, 301, a.Observed.Usage.OutputTokens)
				require.Equal(t, UsageTokens{InputTokens: 112572, OutputTokens: 301}, totals)
				require.Len(t, st.r.usage.compactionBillingSteps(), 2)
			})
		})
	}
}
