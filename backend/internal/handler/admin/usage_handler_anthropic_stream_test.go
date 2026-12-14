package admin

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/stretchr/testify/require"
)

func TestAdminUsageAnthropicStreamFilter(t *testing.T) {
	previous := usageStatsCache
	usageStatsCache = newSnapshotCache(30 * time.Second)
	t.Cleanup(func() { usageStatsCache = previous })
	repo := &adminUsageRepoCapture{}
	router := newAdminUsageRequestTypeTestRouter(repo)
	for _, status := range []string{"", "needs_review", "any_disconnect", "recovered", "partial", "timeout", "interrupted", "disconnected"} {
		for _, endpoint := range []string{"/admin/usage", "/admin/usage/stats"} {
			url := endpoint + "?start_date=2026-12-13&end_date=2026-12-13&anthropic_stream_status=" + status
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, url, nil))
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			if endpoint == "/admin/usage" {
				require.Equal(t, status, repo.listFilters.AnthropicStreamStatus)
			} else {
				require.Equal(t, status, repo.statsFilters.AnthropicStreamStatus)
				require.Equal(t, "miss", rec.Header().Get("X-Usage-Stats-Cache"))
			}
		}
	}
}

func TestAdminDashboardAnthropicStreamCaches(t *testing.T) {
	resetDashboardReadCachesForTest()
	t.Cleanup(resetDashboardReadCachesForTest)
	repo := &dashboardUsageRepoCapture{}
	router := newDashboardRequestTypeTestRouter(repo)
	for _, status := range []string{"", "partial", "needs_review", "recovered"} {
		url := "/admin/dashboard/snapshot?start_date=2026-12-13&end_date=2026-12-13&include_stats=false&include_group_stats=true&anthropic_stream_status=" + status
		for _, cache := range []string{"miss", "hit"} {
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, url, nil))
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			require.Equal(t, cache, rec.Header().Get("X-Snapshot-Cache"))
			require.Equal(t, status, repo.trendFilters.AnthropicStreamStatus)
			require.Equal(t, status, repo.groupFilters.AnthropicStreamStatus)
			require.Equal(t, status, repo.modelFilters.AnthropicStreamStatus)
		}
	}
}

func TestAdminAnthropicStreamFilterRejectsRestrictedAndInvalid(t *testing.T) {
	usage := newAdminUsageRequestTypeTestRouter(&adminUsageRepoCapture{})
	dashboard := newDashboardRequestTypeTestRouter(&dashboardUsageRepoCapture{})
	for endpoint, router := range map[string]http.Handler{
		"/admin/usage": usage, "/admin/usage/stats": usage,
		"/admin/dashboard/trend": dashboard, "/admin/dashboard/models": dashboard,
		"/admin/dashboard/groups": dashboard, "/admin/dashboard/snapshot": dashboard,
	} {
		url := endpoint + "?anthropic_stream_status="
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, url+"invalid", nil))
		require.Equal(t, http.StatusBadRequest, rec.Code, endpoint)
		req := httptest.NewRequest(http.MethodGet, url+"timeout", nil)
		rec = httptest.NewRecorder()
		restricted := adminaccess.WithPrincipal(req.Context(), &adminaccess.Principal{Policy: adminaccess.Policy{GlobalPermissions: []string{"usage.read", "dashboard.read"}}})
		router.ServeHTTP(rec, req.WithContext(restricted))
		require.Equal(t, http.StatusForbidden, rec.Code, endpoint)
	}
}
