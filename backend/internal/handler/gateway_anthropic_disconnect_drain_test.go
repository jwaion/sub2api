//go:build unit

package handler

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	middleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

type drainDeliveryProbe struct {
	gin.ResponseWriter
	client     context.Context
	lateWrites int
}

func (w *drainDeliveryProbe) Write(p []byte) (int, error) {
	if w.client.Err() != nil {
		w.lateWrites++
	}
	return w.ResponseWriter.Write(p)
}

func (w *drainDeliveryProbe) WriteString(s string) (int, error) {
	return w.Write([]byte(s))
}

func (w *drainDeliveryProbe) FlushError() error {
	if w.client.Err() != nil {
		w.lateWrites++
	}
	return service.FlushGatewayResponse(w.ResponseWriter)
}

type drainDepositRepo struct {
	depositHandlerRepo
	protected string
	nonmember bool
}

func (r *drainDepositRepo) BeginPersonalTransferLease(ctx context.Context, user int64, id string, origin service.PersonalLeaseOrigin) (bool, error) {
	if r.nonmember {
		if !origin.ClaudeDrainOnly {
			return false, nil
		}
		r.protected = id
		return true, nil
	}
	return r.depositHandlerRepo.BeginPersonalTransferLease(ctx, user, id, origin)
}

func (r *drainDepositRepo) ProtectClaudeDrain(_ context.Context, _ int64, id string) error {
	r.protected = id
	return nil
}

// Exercise two actual HTTP connections, the ordinary API-key scheduler, Redis
// admission and the usage worker. The provider cannot emit its final usage
// until the handler's original request context has observed the disconnect.
func TestMessagesAnthropicDisconnectDrainHTTP(t *testing.T) {
	testMessagesAnthropicDisconnectDrainHTTP(t, false, false)
}

func TestMessagesAnthropicDisconnectDrainHTTPPersonalLease(t *testing.T) {
	testMessagesAnthropicDisconnectDrainHTTP(t, true, false)
}

func TestMessagesAnthropicDisconnectDrainHTTPNonmember(t *testing.T) {
	testMessagesAnthropicDisconnectDrainHTTP(t, true, true)
}

func testMessagesAnthropicDisconnectDrainHTTP(t *testing.T, personal, nonmember bool) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name   string
		budget int
		rate   float64
	}{
		{"normal", 5, 1.3},
		{"recovered", 5, 0.9},
		{"before_headers", 5, 1.1},
		{"admin_enabled", 5, 1.3},
		{"admin_disabled", 0, 1.3},
		{"disabled", 0, 1.1},
		{"timeout", 1, 1.3},
		{"lease_lost", 10, 1.3},
		{"shutdown", 10, 1.3},
		{"unknown", 5, 1.3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const (
				accountID = 8241
				keyID     = 8242
				userID    = 8243
				initial   = "event: message_start\n" + `data: {"type":"message_start","message":{"id":"msg_test","type":"message","role":"assistant","content":[],"usage":{"input_tokens":2,"output_tokens":1,"cache_read_input_tokens":85240,"cache_creation_input_tokens":5,"cache_creation":{"ephemeral_5m_input_tokens":2,"ephemeral_1h_input_tokens":3}}}}` + "\n\n"
				partial   = "event: content_block_delta\n" + `data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"test"}}` + "\n\n" +
					"event: message_delta\n" + `data: {"type":"message_delta","usage":{"output_tokens":123}}` + "\n\n"
				final    = partial + "event: message_delta\n" + `data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":16493}}` + "\n\n"
				maxFinal = partial + "event: message_delta\n" + `data: {"type":"message_delta","delta":{"stop_reason":"max_tokens"},"usage":{"output_tokens":128000}}` + "\n\n"
				stop     = "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
			)
			clientCtx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			var posts atomic.Int32
			sendFinal := make(chan struct{})
			providerDone := make(chan struct{})
			abort := make(chan struct{})
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if posts.Add(1) != 1 {
					t.Error("accepted POST replayed")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				defer close(providerDone)
				_, _ = io.Copy(io.Discard, r.Body)
				if r.Method != http.MethodPost || r.URL.Path != "/v1/messages" || r.Header.Get("X-Api-Key") != "test-key" {
					t.Error("unexpected upstream route or authentication")
				}
				if tc.name == "before_headers" {
					// The upstream has accepted the POST but has not yet sent
					// any headers or counters when the caller closes its socket.
					cancel()
					select {
					case <-sendFinal:
					case <-r.Context().Done():
						return
					case <-abort:
						return
					}
				}
				w.Header().Set("Content-Type", "text/event-stream")
				w.Header().Set("X-Request-ID", "vendor-trace")
				w.Header().Set(service.ProviderUsageIDHeader, "upstream-usage")
				if tc.name == "unknown" {
					_, _ = io.WriteString(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"content\":[]}}\n\n")
				} else {
					_, _ = io.WriteString(w, initial)
				}
				w.(http.Flusher).Flush()
				if tc.name == "normal" {
					_, _ = io.WriteString(w, final+stop)
					return
				}
				select {
				case <-sendFinal:
					switch tc.name {
					case "unknown":
						_, _ = io.WriteString(w, stop)
						return
					case "admin_enabled":
						_, _ = io.WriteString(w, maxFinal)
					case "timeout":
						_, _ = io.WriteString(w, partial)
					default:
						_, _ = io.WriteString(w, final)
					}
					w.(http.Flusher).Flush()
					// Keep the connection open without message_stop. A confirmed
					// terminal delta must end the drain on its own.
					select {
					case <-r.Context().Done():
					case <-abort:
					}
				case <-r.Context().Done():
				case <-abort:
				}
			}))
			defer provider.Close()

			cfg := &config.Config{}
			cfg.Security.URLAllowlist.AllowPrivateHosts = true
			cfg.Security.URLAllowlist.AllowInsecureHTTP = true
			cfg.Default.RateMultiplier = 1.3
			cfg.Gateway.AnthropicDisconnectDrainEnabled = tc.budget > 0
			cfg.Gateway.AnthropicDisconnectDrainTimeoutSeconds = tc.budget
			cfg.Gateway.AnthropicDisconnectDrainAccountIDs = []int64{accountID}
			cfg.Billing.InflightReservation = config.InflightReservationConfig{Enabled: true, TTLSeconds: 60, DefaultMaxTokens: 16, MaxOutputTokens: 128000, MaxInputTokens: 1000}

			store := miniredis.RunT(t)
			rdb := redis.NewClient(&redis.Options{Addr: store.Addr()})
			t.Cleanup(func() { _ = rdb.Close() })
			slots := repository.NewConcurrencyCacheWithAPIKeyTTL(rdb, 1, 60, 3)
			concurrency := service.NewConcurrencyService(slots)
			checkSlots := func(want int) {
				t.Helper()
				user, err := slots.GetUserConcurrency(t.Context(), userID)
				require.NoError(t, err)
				require.Equal(t, want, user, "user slot")
				account, err := slots.GetAccountConcurrency(t.Context(), accountID)
				require.NoError(t, err)
				require.Equal(t, want, account, "account slot")
				keys, err := slots.(service.APIKeyConcurrencyCache).GetAPIKeyConcurrencyBatch(t.Context(), []int64{keyID})
				require.NoError(t, err)
				require.Equal(t, want, keys[keyID], "API key slot")
			}
			groupID, procurement := int64(8240), 0.8
			group := &service.Group{ID: groupID, Hydrated: true, Platform: service.PlatformAnthropic, Status: service.StatusActive, RateMultiplier: 1.3}
			account := &service.Account{
				ID: accountID, Platform: service.PlatformAnthropic, Type: service.AccountTypeAPIKey,
				Status: service.StatusActive, Schedulable: true, Concurrency: 1, RateMultiplier: &procurement,
				Credentials:   map[string]any{"api_key": "test-key", "base_url": provider.URL, "pool_mode": true, "pool_mode_retry_count": 9},
				Extra:         map[string]any{"anthropic_passthrough": false},
				AccountGroups: []service.AccountGroup{{AccountID: accountID, GroupID: groupID}},
			}
			snapshot := service.NewSchedulerSnapshotService(&fakeSchedulerCache{accounts: []*service.Account{account}}, nil, nil, nil, nil)
			usage := &openAIWSUsageHandlerUsageLogRepoStub{created: make(chan *service.UsageLog, 4)}
			ledger := &compatStreamUsageBillingRepo{}
			rates := &keyBillingUserGroupRateRepo{}
			if tc.rate != group.RateMultiplier {
				rates.rate = &tc.rate
			}
			var settings *service.SettingService
			if strings.HasPrefix(tc.name, "admin_") {
				// Invert the startup defaults. Only the saved setting can
				// enable/disable the HTTP transport and its admission hooks.
				cfg.Gateway.AnthropicDisconnectDrainEnabled = tc.budget == 0
				cfg.Gateway.AnthropicDisconnectDrainTimeoutSeconds = 180
				settings = service.NewSettingService(&contentModerationHandlerSettingRepo{}, cfg)
			}
			gw := service.NewGatewayService(nil, &fakeGroupRepo{group: group}, usage, ledger, nil, nil, rates, nil, cfg,
				snapshot, concurrency, service.NewBillingService(cfg, nil), &service.RateLimitService{}, nil, nil, repository.NewHTTPUpstream(cfg),
				&service.DeferredService{}, nil, nil, nil, nil, settings, nil, nil, nil, nil, nil, nil)
			if settings != nil {
				require.NoError(t, settings.SetAnthropicDisconnectDrainSettings(t.Context(), &service.AnthropicDisconnectDrainSettings{
					Enabled: tc.budget > 0, TimeoutSeconds: 5, AccountIDs: []int64{accountID},
				}))
			}
			balances := newHandlerInflightCache(100)
			billing := service.NewBillingCacheService(balances, nil, nil, nil, nil, nil, cfg, nil)
			t.Cleanup(billing.Stop)
			workers := service.NewUsageRecordWorkerPoolWithOptions(service.UsageRecordWorkerPoolOptions{WorkerCount: 1, QueueSize: 2})
			t.Cleanup(workers.Stop)
			h := &GatewayHandler{gatewayService: gw, billingCacheService: billing, cfg: cfg, maxAccountSwitches: 3, usageRecordWorkerPool: workers,
				concurrencyHelper: NewConcurrencyHelper(concurrency, SSEPingFormatClaude, 0)}

			disconnected := make(chan struct{})
			finished := make(chan struct{})
			shutdownCtx, shutdown := context.WithCancel(t.Context())
			defer shutdown()
			var lost bool
			var delivery drainDeliveryProbe
			teamRepo := &drainDepositRepo{nonmember: nonmember}
			keys := &service.APIKeyService{}
			if personal {
				keys.SetCollaboration(service.NewTeamService(teamRepo, nil, nil, service.NewSettingService(&depositHandlerSettings{}, nil)), nil)
			}
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				defer close(finished)
				context.AfterFunc(r.Context(), func() { close(disconnected) })
				// An unlimited HTTP API key carries no admission owner. Its
				// stats-only Redis member must also outlive the client.
				ctx, keyLimit := r.Context(), 0
				if tc.name != "timeout" && tc.name != "shutdown" {
					var release context.CancelFunc
					ctx, release = service.WithAPIKeyAdmissionOwner(ctx)
					defer release()
					keyLimit = 1
				}
				ctx = service.WithAnthropicDrainShutdown(ctx, shutdownCtx)
				ctx = context.WithValue(ctx, ctxkey.Group, group)
				ctx = context.WithValue(ctx, ctxkey.ClientRequestID, "fixture-request")
				ctx = context.WithValue(ctx, ctxkey.RequestID, "local-trace")
				c, _ := gin.CreateTestContext(w)
				delivery = drainDeliveryProbe{ResponseWriter: c.Writer, client: r.Context()}
				c.Writer = &delivery
				ctx, finish, err := keys.BeginTeamRequest(ctx, &service.APIKey{ID: keyID, UserID: userID})
				if err != nil {
					t.Error(err)
					return
				}
				defer finish()
				c.Request = r.WithContext(ctx)
				c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{ID: keyID, UserID: userID, ConcurrencyLimit: keyLimit, GroupID: &groupID, Group: group, User: &service.User{ID: userID, Balance: 100}})
				c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: userID, Concurrency: 1})
				middleware.RejectConflictingRequestFields()(c)
				h.Messages(c)
				lost = service.APIKeySlotLeaseLost(ctx)
			}))
			defer gateway.Close()
			defer close(abort)
			req, err := http.NewRequestWithContext(clientCtx, http.MethodPost, gateway.URL+"/v1/messages", strings.NewReader(`{"model":"claude-sonnet-4-5","stream":true,"max_tokens":128000,"messages":[{"role":"user","content":"fixture"}]}`))
			require.NoError(t, err)
			req.Header.Set("Content-Type", "application/json")
			res, err := gateway.Client().Do(req)
			if tc.name == "before_headers" {
				require.ErrorIs(t, err, context.Canceled)
			} else {
				require.NoError(t, err)
				defer func() { _ = res.Body.Close() }()
				reader := bufio.NewReader(res.Body)
				first, err := reader.ReadString('\n')
				require.NoError(t, err, first)
				require.Equal(t, "event: message_start\n", first)
				if tc.name == "normal" {
					body, err := io.ReadAll(reader)
					require.NoError(t, err)
					require.Contains(t, string(body), "event: message_stop")
				} else {
					cancel()
					require.NoError(t, res.Body.Close())
				}
			}
			if tc.name != "normal" {
				select {
				case <-disconnected:
				case <-time.After(2 * time.Second):
					t.Fatal("gateway did not observe the client closing its socket")
				}
				if tc.budget > 0 {
					checkSlots(1)
					require.Equal(t, 1, balances.count(), "reservation must outlive the client")
					switch tc.name {
					case "recovered", "before_headers", "admin_enabled", "unknown", "timeout":
						close(sendFinal)
					case "shutdown":
						shutdown()
					case "lease_lost":
						// Simulate revocation in Redis. The renewal worker must
						// abort the current HTTP request long before its 10s budget.
						require.True(t, store.Del("concurrency:api_key:8242"))
					}
				}
			}
			select {
			case <-finished:
			case <-time.After(3 * time.Second):
				t.Fatal("handler did not finish promptly")
			}
			select {
			case <-providerDone:
			case <-time.After(time.Second):
				t.Fatal("upstream connection remained open")
			}
			workers.Stop()
			require.EqualValues(t, 1, posts.Load())
			if personal && tc.budget > 0 {
				require.NotEmpty(t, teamRepo.protected)
			} else {
				require.Empty(t, teamRepo.protected)
			}
			require.Zero(t, delivery.lateWrites, "no body, heartbeat or error frames may be sent to the departed client")
			require.Equal(t, tc.name == "lease_lost", lost)
			checkSlots(0)
			ledger.mu.Lock()
			defer ledger.mu.Unlock()
			if tc.name == "unknown" {
				if personal {
					require.Equal(t, 1, teamRepo.review)
					require.Zero(t, teamRepo.ended)
				}
				require.Empty(t, ledger.commands)
				require.Empty(t, usage.created)
				require.Equal(t, 1, balances.count(), "unknown usage retains its reservation until expiry")
				return
			}
			if nonmember && tc.budget > 0 {
				require.Equal(t, 1, teamRepo.ended)
				require.Zero(t, teamRepo.review)
			}
			require.Zero(t, balances.count())
			require.Len(t, ledger.commands, 1)
			require.Len(t, usage.created, 1)
			cmd, row := ledger.commands[0], <-usage.created
			if personal && tc.budget > 0 {
				require.Equal(t, teamRepo.protected, cmd.FundingLeaseID)
			}
			require.Equal(t, "client:fixture-request", cmd.RequestID)
			require.Equal(t, cmd.RequestID, row.RequestID)
			require.NotNil(t, row.UpstreamRequestID)
			require.Equal(t, "upstream-usage", *row.UpstreamRequestID)
			require.NotEmpty(t, cmd.RequestFingerprint)
			require.Equal(t, 2, cmd.InputTokens)
			require.Equal(t, 85240, cmd.CacheReadTokens)
			require.Equal(t, 5, cmd.CacheCreationTokens)
			require.Equal(t, 2, row.CacheCreation5mTokens)
			require.Equal(t, 3, row.CacheCreation1hTokens)
			require.Equal(t, tc.rate, row.RateMultiplier)
			require.NotNil(t, row.AccountRateMultiplier)
			require.Equal(t, procurement, *row.AccountRateMultiplier)
			require.Positive(t, cmd.BalanceCost)
			require.Equal(t, service.QuantizeUsageBillingAmount(row.TotalCost*tc.rate), cmd.BalanceCost)
			require.Equal(t, cmd.BalanceCost, row.ActualCost)
			require.Equal(t, row.OutputTokens, cmd.OutputTokens)
			if tc.name == "normal" {
				require.Equal(t, 16493, row.OutputTokens)
				require.NotNil(t, row.FirstTokenMs)
				if row.ProcurementCostSnapshot != nil {
					require.Nil(t, row.ProcurementCostSnapshot.AnthropicStream)
				}
				return
			}
			require.Nil(t, row.FirstTokenMs)
			require.NotNil(t, row.ProcurementCostSnapshot)
			audit := row.ProcurementCostSnapshot.AnthropicStream
			require.NotNil(t, audit)
			require.NotNil(t, audit.BeforeDisconnect)
			require.NotNil(t, audit.DisconnectedAt)
			require.Equal(t, "client_context", audit.DisconnectReason)
			require.Equal(t, "vendor-trace", audit.UpstreamRequestID)
			require.Equal(t, "upstream-usage", audit.UpstreamUsageID)
			if tc.name == "before_headers" {
				require.False(t, audit.BeforeDisconnect.Any)
			} else {
				require.Equal(t, 1, audit.BeforeDisconnect.Usage.OutputTokens)
			}
			require.Equal(t, 85240, audit.Observed.Usage.CacheReadInputTokens)
			recovered := tc.name == "recovered" || tc.name == "admin_enabled" || tc.name == "before_headers"
			require.Equal(t, recovered, audit.Observed.Final)
			require.Equal(t, !recovered, audit.NeedsReview)
			if recovered {
				require.Equal(t, "recovered", audit.Status)
				require.Equal(t, "final_usage", audit.EndReason)
				expected := 16493
				if tc.name == "admin_enabled" {
					expected = 128000
				}
				require.Equal(t, expected, audit.Observed.Usage.OutputTokens)
				require.Equal(t, expected, row.OutputTokens, "charge the final cumulative count exactly once")
				require.InDelta(t, float64(expected)*15e-6, row.OutputCost, 1e-12)
				return
			}
			require.Equal(t, 1, row.OutputTokens, "without final usage, keep the confirmed pre-disconnect charge")
			if tc.name == "timeout" {
				require.Equal(t, 123, audit.Observed.Usage.OutputTokens, "unconfirmed post-disconnect usage is retained only for audit")
			} else {
				require.Equal(t, 1, audit.Observed.Usage.OutputTokens)
			}
			switch tc.name {
			case "disabled", "admin_disabled":
				require.Equal(t, "partial", audit.Status)
				require.Zero(t, audit.DrainMS)
			case "timeout":
				require.Equal(t, "timeout", audit.Status)
				require.GreaterOrEqual(t, audit.DrainMS, int64(990))
			case "lease_lost":
				require.Equal(t, "api_key_lease_lost", audit.EndReason)
			case "shutdown":
				require.Equal(t, "shutdown", audit.EndReason)
			}
		})
	}
}
