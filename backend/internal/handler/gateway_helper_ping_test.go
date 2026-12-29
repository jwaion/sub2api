package handler

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestOpenAIQueueHeartbeatPreservesPreOutputRecovery(t *testing.T) {
	for _, slot := range []string{"user", "account"} {
		t.Run(slot, func(t *testing.T) {
			cache := &helperConcurrencyCacheStub{waitAllowed: true, userSeq: []bool{false, true}, accountSeq: []bool{false, true}}
			helper := NewConcurrencyHelper(service.NewConcurrencyService(cache), SSEPingFormatComment, 5*time.Millisecond)
			c, rec := newHelperTestContext(http.MethodPost, "/v1/responses")
			defer service.WrapOpenAIResponsesHeaderWait(c, true)()
			before := service.OpenAICompactKeepaliveAdjustedWrittenSize(c)
			var release func()
			var err error
			started := false
			if slot == "user" {
				release, err = helper.acquireUserSlotWithWaitTimeout(c, 1, 1, 0, 0, time.Second, true, &started)
			} else {
				release, err = helper.AcquireAccountSlotWithWaitTimeout(c, 1, 1, time.Second, true, &started)
			}
			require.NoError(t, err)
			defer release()
			require.True(t, started)
			require.True(t, rec.Flushed)
			require.True(t, c.Writer.Written())
			require.Contains(t, rec.Body.String(), string(SSEPingFormatComment))
			require.Equal(t, -1, before)
			require.Equal(t, before, service.OpenAICompactKeepaliveAdjustedWrittenSize(c), "queue pings are not model output")
			prefix := rec.Body.String()
			c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"type": "invalid_request_error", "code": "invalid_encrypted_content", "message": "rejected"}})
			require.Equal(t, http.StatusOK, rec.Code)
			require.Equal(t, "text/event-stream", rec.Header().Get("Content-Type"))
			require.Equal(t, 1, strings.Count(rec.Body.String(), "event: response.failed"))
			require.Contains(t, rec.Body.String(), "invalid_encrypted_content")
			require.Equal(t, rec.Body.Len()-len(prefix), service.OpenAICompactKeepaliveAdjustedWrittenSize(c))
			require.False(t, openAIForwardMayFailover(c, before, &service.UpstreamFailoverError{}))
		})
	}
}

type queueHeartbeatFailureWriter struct {
	gin.ResponseWriter
	failFlush bool
}

func (w *queueHeartbeatFailureWriter) Write(p []byte) (int, error) {
	if !w.failFlush {
		return w.ResponseWriter.Write(p[:1])
	}
	return w.ResponseWriter.Write(p)
}

func (w *queueHeartbeatFailureWriter) FlushError() error { return io.ErrClosedPipe }

func TestOpenAIQueueHeartbeatRejectsFailedDelivery(t *testing.T) {
	for _, failFlush := range []bool{false, true} {
		c, _ := newHelperTestContext(http.MethodPost, "/v1/responses")
		c.Writer = &queueHeartbeatFailureWriter{ResponseWriter: c.Writer, failFlush: failFlush}
		cleanup := service.WrapOpenAIResponsesHeaderWait(c, true)
		t.Cleanup(cleanup)
		helper := NewConcurrencyHelper(service.NewConcurrencyService(&helperConcurrencyCacheStub{}), SSEPingFormatComment, time.Millisecond)
		started := false
		release, err := helper.AcquireAccountSlotWithWaitTimeout(c, 1, 1, 150*time.Millisecond, true, &started)
		require.Nil(t, release)
		if failFlush {
			require.ErrorIs(t, err, io.ErrClosedPipe)
			require.True(t, service.OpenAIHeaderWaitDisconnected(c))
		} else {
			require.ErrorIs(t, err, io.ErrShortWrite)
		}
		require.GreaterOrEqual(t, service.OpenAICompactKeepaliveAdjustedWrittenSize(c), 0)
	}
}

func TestOpenAIQueueHeartbeatConvertedFromClaudeRejectsShortWrite(t *testing.T) {
	c, _ := newHelperTestContext(http.MethodPost, "/v1/responses")
	c.Writer = &queueHeartbeatFailureWriter{ResponseWriter: c.Writer}
	helper := NewConcurrencyHelper(service.NewConcurrencyService(&helperConcurrencyCacheStub{}), SSEPingFormatClaude, time.Millisecond)
	started := false
	release, err := helper.AcquireAccountSlotWithWaitTimeout(c, 1, 1, 150*time.Millisecond, true, &started)
	require.Nil(t, release)
	require.ErrorIs(t, err, io.ErrShortWrite)
	require.False(t, gatewayStreamHasOnlyHeartbeats(c))
}

func TestConcurrencyWaitPingInterval(t *testing.T) {
	for _, slotType := range []string{"user", "account"} {
		for _, format := range []SSEPingFormat{SSEPingFormatClaude, SSEPingFormatComment} {
			for _, interval := range []time.Duration{0, time.Millisecond} {
				t.Run(slotType+"/"+string(format)+"/"+interval.String(), func(t *testing.T) {
					cache := &helperConcurrencyCacheStub{}
					helper := NewConcurrencyHelper(service.NewConcurrencyService(cache), format, interval)
					require.Equal(t, interval, helper.pingInterval)
					recorder := httptest.NewRecorder()
					c, _ := gin.CreateTestContext(recorder)
					c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
					started := false
					_, err := helper.waitForSlotWithPingTimeout(c, slotType, 1, 1, 150*time.Millisecond, true, &started, false)
					var concurrencyErr *ConcurrencyError
					require.ErrorAs(t, err, &concurrencyErr)
					require.True(t, concurrencyErr.IsTimeout)
					if interval == 0 {
						require.False(t, started)
						require.False(t, c.Writer.Written())
						require.False(t, recorder.Flushed)
						require.Empty(t, recorder.Body.String())
						require.Empty(t, recorder.Header().Get("Content-Type"))
						c.JSON(http.StatusTooManyRequests, gin.H{"error": "busy"})
						require.Equal(t, http.StatusTooManyRequests, recorder.Code)
					} else {
						require.True(t, started)
						require.True(t, recorder.Flushed)
						require.Contains(t, recorder.Body.String(), string(format))
					}
				})
			}
		}
	}
}

func TestConcurrencyWaitWithoutPingAcquiresSlot(t *testing.T) {
	for _, slotType := range []string{"user", "account"} {
		t.Run(slotType, func(t *testing.T) {
			cache := &helperConcurrencyCacheStub{userSeq: []bool{true}, accountSeq: []bool{true}}
			helper := NewConcurrencyHelper(service.NewConcurrencyService(cache), SSEPingFormatClaude, 0)
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
			started := false
			release, err := helper.waitForSlotWithPingTimeout(c, slotType, 1, 1, time.Second, true, &started, false)
			require.NoError(t, err)
			require.NotNil(t, release)
			release()
			require.False(t, started)
			require.False(t, c.Writer.Written())
			require.Empty(t, recorder.Body.String())
		})
	}
}
