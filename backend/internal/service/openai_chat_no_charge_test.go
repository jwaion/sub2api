package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// Exercise the same observer that wraps production HTTPUpstream responses.
type zeroUsageUpstream struct{ *httpUpstreamRecorder }

func (u zeroUsageUpstream) Do(req *http.Request, proxy string, accountID int64, n int) (*http.Response, error) {
	observe := ObservePerRequestUpstream(req, accountID)
	resp, err := u.httpUpstreamRecorder.Do(req, proxy, accountID, n)
	if observe != nil {
		observe(resp)
	}
	return resp, err
}

func TestNewAPIChatFailedPerRequestSettlement(t *testing.T) {
	const model = "[Vertex AI Express]gemini-4-argon"
	const id = "2026010203040512345678901234567AbCdEfGh"
	const done = "data: [DONE]\n\n"
	const partial = "data: {\"type\":\"response.output_text.delta\",\"delta\":\"hello\"}\n\n"
	const completed = "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"output\":[]}}\n\n"
	for _, tc := range []struct {
		name, stream     string
		quota            int
		wantCheck, waive bool
	}{
		{"confirmed", done, 0, true, true},
		{"billing command", done, 0, true, true},
		{"unconfirmed site", done, 0, true, false},
		{"different site", done, 0, true, false},
		{"lookup failed", done, 0, true, false},
		{"no matching receipt", done, 0, true, false},
		{"retry", done, 0, false, false},
		{"different account key", done, 0, false, false},
		{"no response id", done, 0, false, false},
		{"ambiguous response id", done, 0, false, false},
		{"cache read", done, 0, false, false},
		{"unknown frame", "data: {\"type\":\"vendor.event\"}\n\n" + done, 0, false, false},
		{"charged", done, 22500, true, false},
		{"partial", partial + done, 0, false, false},
		{"success", completed + done, 0, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logs := &openAIRecordUsageLogRepoStub{inserted: true}
			users := &openAIRecordUsageUserRepoStub{}
			svc := newOpenAIRecordUsageServiceForTest(logs, users, &openAIRecordUsageSubRepoStub{}, nil)
			svc.resolver = NewModelPricingResolver(nil, svc.billingService)
			switch tc.name {
			case "unconfirmed site":
			case "different site":
				svc.cfg.Billing.NewAPIFinalReceiptSites = []string{"https://other.example"}
			default:
				svc.cfg.Billing.NewAPIFinalReceiptSites = []string{"https://upstream.example"}
			}
			billing := &openAIRecordUsageBillingRepoStub{}
			if tc.name == "billing command" {
				svc.usageBillingRepo = billing
			}
			price := 0.0675
			group := &Group{ID: 8, Platform: PlatformOpenAI, Hydrated: true, Status: StatusActive, RateMultiplier: 1,
				ModelPricing: []ChannelModelPricing{{Models: []string{model}, BillingMode: BillingModePerRequest, PerRequestPrice: &price}}}
			key := &APIKey{ID: 2, GroupID: &group.ID, Group: group}
			account := structuredInputRetryTestAccount()
			account.Credentials["base_url"] = "https://upstream.example"
			headers := http.Header{"Content-Type": {"text/event-stream"}, "X-Oneapi-Request-Id": {id}, "X-New-Api-Version": {"v1"}}
			if tc.name == "no response id" {
				headers.Del("X-Oneapi-Request-Id")
			}
			if tc.name == "ambiguous response id" {
				headers.Add("X-Oneapi-Request-Id", id)
			}
			proof := fmt.Sprintf(`{"success":true,"data":[{"request_id":%q,"type":2,"is_stream":true,"model_name":%q,"created_at":%d,"use_time":0,"quota":%d,"prompt_tokens":0,"completion_tokens":0,"content":%q,"other":"{\"billing_source\":\"wallet\",\"frt\":-1000,\"request_path\":\"/v1/responses\"}"}]}`, id, model, time.Now().Unix(), tc.quota, newAPINoChargeMessage)
			status := http.StatusOK
			if tc.name == "lookup failed" {
				status = http.StatusTooManyRequests
			}
			if tc.name == "no matching receipt" {
				proof = strings.ReplaceAll(proof, id, id+"y")
			}
			upstream := &httpUpstreamRecorder{responses: []*http.Response{
				{StatusCode: 200, Header: headers, Body: io.NopCloser(strings.NewReader(tc.stream))},
				{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(proof))},
			}}
			svc.httpUpstream = upstream
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			body := fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"hi"}],"stream":true}`, model)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
			ctx := WithPerRequestObservation(context.Background())
			c.Request = c.Request.WithContext(ctx)
			forward := &OpenAIGatewayService{cfg: structuredInputRetryTestConfig(), httpUpstream: zeroUsageUpstream{upstream}}
			result, err := forward.ForwardAsChatCompletions(ctx, c, account, []byte(body), "", "")
			if tc.name == "success" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, "missing terminal event")
			}
			require.NotNil(t, result)
			if tc.name == "different account key" {
				account.Credentials["api_key"] = "sk-other"
			}
			if tc.name == "cache read" {
				result.Usage.CacheReadInputTokens = 42
			}
			require.NoError(t, svc.RecordUsage(CopyPerRequestObservation(ctx, context.Background()), &OpenAIRecordUsageInput{
				Result: result, User: &User{ID: 11}, APIKey: key, Account: account, ChatRetried: tc.name == "retry",
				InboundEndpoint: "/v1/chat/completions", UpstreamEndpoint: "/v1/responses",
			}))
			require.Equal(t, 1, logs.calls)
			require.Equal(t, "per_request", *logs.lastLog.BillingMode)
			audit := logs.lastLog.ProcurementCostSnapshot.PerRequestZeroUsage
			if tc.name == "billing command" {
				require.Equal(t, 1, billing.calls)
				require.Zero(t, billing.lastCmd.BalanceCost)
				require.Zero(t, billing.lastCmd.AccountQuotaCost)
				require.Zero(t, billing.lastCmd.APIKeyQuotaCost)
				require.Zero(t, billing.lastCmd.PlatformQuotaCost)
				require.Zero(t, *billing.lastCmd.QuotedActualCost)
			}
			if tc.name == "unconfirmed site" || tc.name == "different site" {
				require.NotNil(t, audit)
				require.Equal(t, "reported_zero_pending", audit.Decision)
			}
			if tc.waive {
				require.NotNil(t, audit)
				require.Equal(t, id, audit.RequestID)
				require.Equal(t, "verified_no_charge", audit.Decision)
				require.Zero(t, users.deductCalls)
				require.Zero(t, logs.lastLog.ActualCost)
				require.Zero(t, logs.lastLog.TotalCost)
				require.NotNil(t, logs.lastLog.AccountStatsCost)
				require.Zero(t, *logs.lastLog.AccountStatsCost)
				require.True(t, logs.lastLog.SLAExcluded)
			} else {
				require.Equal(t, 1, users.deductCalls)
				require.InDelta(t, price, logs.lastLog.ActualCost, 1e-9)
			}
			if tc.wantCheck {
				require.Len(t, upstream.requests, 2)
				req := upstream.lastReq
				require.Equal(t, http.MethodGet, req.Method)
				require.Equal(t, "https://upstream.example/api/log/token", req.URL.String())
				require.Equal(t, "Bearer sk-test", req.Header.Get("Authorization"))
				require.True(t, HTTPUpstreamRedirectsDisabled(req.Context()))
				require.True(t, HTTPUpstreamPublicHostsOnly(req.Context()))
			} else {
				require.Len(t, upstream.requests, 1)
			}
		})
	}
}
