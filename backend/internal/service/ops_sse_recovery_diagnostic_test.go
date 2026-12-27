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
	events := sseDiagnosticEvents(t, c)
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
		Kind: "private-kind", Decision: "remembered", Reason: "private-reason", Event: "private-event",
		FirstEvent: "response.output_text.delta.private-id", CommitEvent: "response.private-item.delta", CommitReason: "private-commit",
		Locator: "rs_private-item", RecordReason: "private-record", Outcome: "private-result",
		HeartbeatCount: -1, OutputBytes: -2, FilteredItems: -3, Attempts: -4,
	}
	setOpenAISSERecoveryDiagnostic(c, untrusted)
	appendOpsUpstreamError(c, OpsUpstreamErrorEvent{UpstreamStatusCode: 400})
	events := sseDiagnosticEvents(t, c)
	require.Len(t, events, 1)
	event := events[0]
	require.Equal(t, &OpenAISSERecoveryDiagnostic{
		Decision: "remembered", Reason: "unknown", FirstEvent: "unknown", CommitEvent: "unknown", RecordReason: "unknown",
	}, event.SSERecovery)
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

func TestOpsSSERecoveryFinalOutcomePerRequest(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	first := OpenAISSERecoveryDiagnostic{
		Kind: "admission", Decision: "failover_admission", Reason: "admission_unavailable",
		FirstEvent: "comment", Event: "error", HeartbeatCount: 3, HeartbeatOnly: true,
		HeadersCommitted: true, CommitReason: "heartbeat", RetryScheduled: true,
	}
	second := OpenAISSERecoveryDiagnostic{
		Kind: "encrypted", Decision: "skipped", Reason: "shared_budget", Event: "response.failed",
		FirstEvent: "response.created", CommitEvent: "response.reasoning_summary_text.delta", OutputBytes: 117, OutputStarted: true,
		CommitReason: "reasoning", Locator: "redacted_single", RecordReason: "suspect_recorded",
		NextTurnRecorded: true,
	}
	appendOpsUpstreamError(c, OpsUpstreamErrorEvent{AccountID: 1, UpstreamStatusCode: 200, SSERecovery: &first})
	appendOpsUpstreamError(c, OpsUpstreamErrorEvent{AccountID: 2, UpstreamStatusCode: 200, SSERecovery: &second})
	MarkOpsStreamFailure(c, "upstream_error", "stream_failed", "stream failed", 502)
	before := sseDiagnosticEvents(t, c)
	streamBefore, ok := GetOpsStreamError(c)
	require.True(t, ok)
	finishOpenAISSERecoveryDiagnostics(c, "private-outcome", 8)
	finishOpenAISSERecoveryDiagnostics(c, "failed", 2)
	appendOpsUpstreamError(c, OpsUpstreamErrorEvent{UpstreamStatusCode: 503})
	// Another stage must not retroactively claim success for this failure.
	finishOpenAISSERecoveryDiagnostics(c, "recovered", 3)
	after := sseDiagnosticEvents(t, c)
	require.Len(t, after, 3)
	require.Nil(t, after[2].SSERecovery)
	streamAfter, ok := GetOpsStreamError(c)
	require.True(t, ok)
	require.Len(t, streamAfter.UpstreamErrors, 2)
	for i, want := range []OpenAISSERecoveryDiagnostic{first, second} {
		require.Equal(t, &want, before[i].SSERecovery)
		require.Equal(t, &want, streamBefore.UpstreamErrors[i].SSERecovery)
		want.Outcome, want.Attempts = "failed", 2
		require.Equal(t, &want, after[i].SSERecovery)
		require.Equal(t, &want, streamAfter.UpstreamErrors[i].SSERecovery)
		require.NotSame(t, after[i].SSERecovery, streamAfter.UpstreamErrors[i].SSERecovery)
	}

	entry := &OpsInsertErrorLogInput{UpstreamErrors: after}
	require.NoError(t, sanitizeOpsUpstreamErrors(entry))
	require.NotNil(t, entry.UpstreamErrorsJSON)
	for _, field := range []string{
		`"kind":"admission"`, `"first_event":"comment"`, `"heartbeat_count":3`, `"output_bytes":0`,
		`"first_event":"response.created"`, `"commit_event":"response.reasoning_summary_text.delta"`,
		`"headers_committed":true`, `"commit_reason":"reasoning"`, `"locator":"redacted_single"`,
		`"record_reason":"suspect_recorded"`, `"outcome":"failed"`, `"attempts":2`,
	} {
		require.Contains(t, *entry.UpstreamErrorsJSON, field)
	}
	stored, err := ParseOpsUpstreamErrors(*entry.UpstreamErrorsJSON)
	require.NoError(t, err)
	require.Len(t, stored, 3)
	require.Equal(t, after[0].SSERecovery, stored[0].SSERecovery)
	require.Equal(t, after[1].SSERecovery, stored[1].SSERecovery)
}

func TestOpsSSERecoveryFinalizationDoesNotCrossContexts(t *testing.T) {
	initial := &OpenAISSERecoveryDiagnostic{
		Kind: "encrypted", Decision: "retry_redacted", Reason: "redacted_rejection",
		FirstEvent: "ping", CommitReason: "none", RetryScheduled: true,
	}
	a, _ := gin.CreateTestContext(httptest.NewRecorder())
	b, _ := gin.CreateTestContext(httptest.NewRecorder())
	for _, c := range []*gin.Context{a, b} {
		setOpenAISSERecoveryDiagnostic(c, initial)
		appendOpsUpstreamError(c, OpsUpstreamErrorEvent{UpstreamStatusCode: 200})
		setOpenAISSERecoveryDiagnostic(c, nil)
	}
	finishOpenAISSERecoveryDiagnostics(a, "recovered", 2)
	finalA := sseDiagnosticEvents(t, a)[0].SSERecovery
	require.Equal(t, "retry_redacted", finalA.Decision)
	require.Equal(t, "recovered", finalA.Outcome)
	require.Equal(t, 2, finalA.Attempts)
	require.Equal(t, initial, sseDiagnosticEvents(t, b)[0].SSERecovery)
	finishOpenAISSERecoveryDiagnostics(b, "skipped", -1)
	finalB := sseDiagnosticEvents(t, b)[0].SSERecovery
	require.Equal(t, "skipped", finalB.Outcome)
	require.Zero(t, finalB.Attempts)
	require.Empty(t, initial.Outcome)
}

func TestOpsSSERecoveryNonStreamingAdmissionAndDuplicateRecord(t *testing.T) {
	for _, want := range []OpenAISSERecoveryDiagnostic{
		{Kind: "admission", Decision: "retry_admission", Event: "http", Reason: "admission_unavailable", RecordReason: "not_applicable"},
		{Kind: "admission", Decision: "skipped", Event: "error", Reason: "output_started", FirstEvent: "ping",
			CommitEvent: "response.output_text.delta", CommitReason: "text", OutputStarted: true, NextTurnRecorded: true, RecordReason: "recorded"},
		{Kind: "encrypted", Decision: "filtered_suspect", Reason: "suspect_history", RecordReason: "suspect_consumed"},
		{Kind: "encrypted", Decision: "skipped", Reason: "tool_result", Locator: "item_id", RecordReason: "not_recorded"},
	} {
		require.Equal(t, &want, sanitizeOpenAISSERecoveryDiagnostic(&want))
	}
}

func sseDiagnosticEvents(t *testing.T, c *gin.Context) []*OpsUpstreamErrorEvent {
	t.Helper()
	events, ok := c.MustGet(OpsUpstreamErrorsKey).([]*OpsUpstreamErrorEvent)
	require.True(t, ok)
	require.NotEmpty(t, events)
	return events
}
