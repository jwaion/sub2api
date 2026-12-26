package service

import (
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestOpsSSERecoverySnapshotPerAttempt(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	d := &OpenAISSERecoveryDiagnostic{
		Decision: "retry_precise", Reason: "matched_item", Event: "response.failed",
		HeartbeatOnly: true, RetryScheduled: true, NextTurnRecorded: true, FilteredItems: 1,
	}
	want := *d
	setOpenAISSERecoveryDiagnostic(c, d)
	d.Decision = "skipped"
	appendOpsUpstreamError(c, OpsUpstreamErrorEvent{Kind: "retry", UpstreamStatusCode: 200})

	override := &OpenAISSERecoveryDiagnostic{Decision: "failed", Reason: "retry_exhausted", Event: "error"}
	appendOpsUpstreamError(c, OpsUpstreamErrorEvent{Kind: "http_error", UpstreamStatusCode: 400, SSERecovery: override})
	override.Reason = "private-override"
	setOpenAISSERecoveryDiagnostic(c, nil)
	appendOpsUpstreamError(c, OpsUpstreamErrorEvent{UpstreamStatusCode: 503})
	events, ok := c.MustGet(OpsUpstreamErrorsKey).([]*OpsUpstreamErrorEvent)
	require.True(t, ok)
	require.Len(t, events, 3)
	require.Equal(t, &want, events[0].SSERecovery)
	require.Equal(t, "retry_exhausted", events[1].SSERecovery.Reason)
	require.Nil(t, events[2].SSERecovery)

	entry := &OpsInsertErrorLogInput{UpstreamErrors: events}
	require.NoError(t, sanitizeOpsUpstreamErrors(entry))
	require.NotNil(t, entry.UpstreamErrorsJSON)
	require.Contains(t, *entry.UpstreamErrorsJSON, `"next_turn_recorded":true`)
	require.NotContains(t, *entry.UpstreamErrorsJSON, "private-override")
	stored, err := ParseOpsUpstreamErrors(*entry.UpstreamErrorsJSON)
	require.NoError(t, err)
	require.Len(t, stored, 3)
	require.Equal(t, &want, stored[0].SSERecovery)
	require.Equal(t, "failed", stored[1].SSERecovery.Decision)
	require.Nil(t, stored[2].SSERecovery)
}

func TestOpsSSERecoveryUntrustedFields(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	untrusted := &OpenAISSERecoveryDiagnostic{
		Decision: "remembered", Reason: "private-reason", Event: "private-event", FilteredItems: -1,
	}
	setOpenAISSERecoveryDiagnostic(c, untrusted)
	appendOpsUpstreamError(c, OpsUpstreamErrorEvent{UpstreamStatusCode: 400})
	events, ok := c.MustGet(OpsUpstreamErrorsKey).([]*OpsUpstreamErrorEvent)
	require.True(t, ok)
	require.Len(t, events, 1)
	event := events[0]
	require.Equal(t, &OpenAISSERecoveryDiagnostic{Decision: "remembered", Reason: "unknown"}, event.SSERecovery)
	require.Equal(t, "private-reason", untrusted.Reason)

	// Direct enqueue bypasses the normal append path. It still needs the allowlist.
	entry := &OpsInsertErrorLogInput{UpstreamErrors: []*OpsUpstreamErrorEvent{
		{UpstreamStatusCode: 400, SSERecovery: untrusted},
		{UpstreamStatusCode: 400, SSERecovery: &OpenAISSERecoveryDiagnostic{Decision: "private-decision"}},
	}}
	require.NoError(t, sanitizeOpsUpstreamErrors(entry))
	require.NotNil(t, entry.UpstreamErrorsJSON)
	require.NotContains(t, *entry.UpstreamErrorsJSON, "private-")
	stored, err := ParseOpsUpstreamErrors(*entry.UpstreamErrorsJSON)
	require.NoError(t, err)
	require.Len(t, stored, 2)
	require.Equal(t, event.SSERecovery, stored[0].SSERecovery)
	require.Nil(t, stored[1].SSERecovery)
}
