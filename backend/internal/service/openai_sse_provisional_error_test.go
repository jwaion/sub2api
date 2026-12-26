//go:build unit

package service

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/require"
)

func TestOpenAISSERecoveryAPIKeyProvisionalError(t *testing.T) {
	bare := "event: error\n" + encryptedSSERetryEvent(`{"type":"error","error":{"code":"invalid_encrypted_content","message":"Encrypted reasoning rejected"}}`)
	for _, tc := range []struct {
		name, first                         string
		readError, success, retry, remember bool
	}{
		{"superseded", bare + streamLineageDoneEvent, false, true, false, false},
		{"uppercase superseded", strings.ReplaceAll(bare, "invalid_encrypted_content", "INVALID_ENCRYPTED_CONTENT") + streamLineageDoneEvent, false, true, false, false},
		{"superseded with text", bare + streamLineageDeltaEvent + streamLineageDoneEvent, false, true, false, false},
		{"metered failure", bare + sseRecoveryProviderFailure(`,"usage":{"input_tokens":7}`), false, false, false, true},
		{"confirmed failure", bare + sseRecoveryProviderFailure(""), false, true, true, true},
		{"clean EOF", bare, false, true, true, true},
		{"clean EOF after sentinel", bare + "data:[DONE]\n\n", false, true, true, true},
		{"uncertain EOF", bare, true, false, false, false},
		{"output then rejection", streamLineageDeltaEvent + bare, false, false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first := newStreamLineageSSEResponse(tc.first)
			if tc.readError {
				first.Body = io.NopCloser(io.MultiReader(first.Body, iotest.ErrReader(io.ErrUnexpectedEOF)))
			}
			u := &httpUpstreamSequenceRecorder{responses: []*http.Response{
				first, newStreamLineageSSEResponse(streamLineageDeltaEvent, streamLineageDoneEvent),
				newStreamLineageSSEResponse(streamLineageDeltaEvent, streamLineageDoneEvent),
			}}
			s := newStreamLineageHTTPService(u)
			c, rec := newStreamLineageTestContext(tc.name)
			_, err := s.Forward(context.Background(), c, newStreamLineageHTTPAccount(), []byte(streamLineageTestBody))
			calls := 1
			if tc.retry {
				calls++
			}
			require.Equal(t, calls, u.callCount)
			if tc.success {
				require.NoError(t, err)
				require.Equal(t, 1, strings.Count(rec.Body.String(), `"type":"response.completed"`))
			} else {
				require.Error(t, err)
				var failover *UpstreamFailoverError
				require.NotErrorAs(t, err, &failover)
			}
			if !tc.remember || tc.retry || strings.Contains(tc.first, "response.failed") {
				require.NotContains(t, rec.Body.String(), "event: error\n")
				require.NotContains(t, rec.Body.String(), "Encrypted reasoning rejected")
			}
			if strings.Contains(tc.first, "partial") {
				// The completed response also includes the accumulated output.
				require.Equal(t, 1, strings.Count(rec.Body.String(), `"type":"response.output_text.delta"`))
				require.Equal(t, 1, strings.Count(rec.Body.String(), `"delta":"partial"`))
			}
			c, _ = newStreamLineageTestContext(tc.name)
			_, err = s.Forward(context.Background(), c, newStreamLineageHTTPAccount(), []byte(streamLineageTestBody))
			require.NoError(t, err)
			require.Equal(t, calls+1, u.callCount)
			require.Equal(t, !tc.remember, strings.Contains(string(u.bodies[calls]), "gAAA-foreign"))
		})
	}
}

func TestOpenAISSERecoveryAPIKeyOrdinaryError(t *testing.T) {
	first := newStreamLineageSSEResponse(streamLineageDeltaEvent, "event: error\n",
		encryptedSSERetryEvent(`{"type":"error","error":{"code":"server_error","message":"upstream failure"}}`),
		streamLineageDoneEvent)
	u := &httpUpstreamSequenceRecorder{responses: []*http.Response{first}}
	s := newStreamLineageHTTPService(u)
	c, rec := newStreamLineageTestContext("ordinary-error")
	_, err := s.Forward(context.Background(), c, newStreamLineageHTTPAccount(), []byte(streamLineageTestBody))
	require.Error(t, err)
	require.Equal(t, 1, u.callCount)
	require.Equal(t, 1, strings.Count(rec.Body.String(), "event: error\n"))
	require.Contains(t, rec.Body.String(), "server_error")
	require.NotContains(t, rec.Body.String(), "response.completed")
}
