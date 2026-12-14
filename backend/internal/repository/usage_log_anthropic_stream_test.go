package repository

import (
	"context"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/stretchr/testify/require"
)

func TestUsageLogAnthropicStreamFilter(t *testing.T) {
	db, mock := newSQLMock(t)
	repo := &usageLogRepository{sql: db}
	ctx := context.Background()
	const stream = "procurement_cost_snapshot->'anthropic_stream'"
	filters := UsageLogFilters{Platform: "anthropic", AnthropicStreamStatus: "timeout"}
	where := "FROM usage_logs WHERE platform = $1 AND " + stream + "->>'status' = $2"
	mock.ExpectQuery(regexp.QuoteMeta("SELECT COUNT(*) "+where)).
		WithArgs("anthropic", "timeout").
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
	mock.ExpectQuery(regexp.QuoteMeta(where+" ORDER BY id DESC LIMIT $3 OFFSET $4")).
		WithArgs("anthropic", "timeout", 20, 0).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	_, _, err := repo.ListWithFilters(ctx, pagination.PaginationParams{Page: 1, PageSize: 20}, filters)
	require.NoError(t, err)

	filters = UsageLogFilters{AnthropicStreamStatus: "needs_review"}
	mock.ExpectQuery(regexp.QuoteMeta("FROM usage_logs WHERE " + stream + "->>'needs_review' = 'true'")).
		WillReturnRows(sqlmock.NewRows([]string{"requests"}))
	_, err = repo.GetStatsWithFilters(ctx, filters)
	require.NoError(t, err)

	start := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	end := start.Add(24 * time.Hour)
	filters.AnthropicStreamStatus = "any_disconnect"
	const disconnected = stream + "->>'disconnect_reason' <> ''"
	mock.ExpectQuery(regexp.QuoteMeta("AND "+disconnected+" GROUP BY date")).
		WithArgs(start, end).
		WillReturnRows(sqlmock.NewRows([]string{"date"}))
	_, err = repo.GetUsageTrendWithUsageFilters(ctx, start, end, "day", filters)
	require.NoError(t, err)
	mock.ExpectQuery(regexp.QuoteMeta("AND "+disconnected+" GROUP BY")).
		WithArgs(start, end).
		WillReturnRows(sqlmock.NewRows([]string{"model"}))
	_, err = repo.GetModelStatsWithUsageFiltersBySource(ctx, start, end, filters, usagestats.ModelSourceRequested)
	require.NoError(t, err)
	mock.ExpectQuery(regexp.QuoteMeta("AND ul."+disconnected+" GROUP BY ul.group_id")).
		WithArgs(start, end).
		WillReturnRows(sqlmock.NewRows([]string{"group_id"}))
	_, err = repo.GetGroupStatsWithUsageFilters(ctx, start, end, filters)
	require.NoError(t, err)
	require.NoError(t, mock.ExpectationsWereMet())
}
