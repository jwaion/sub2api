package admin

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type anthropicDrainSettingRepo struct {
	settingHandlerRepoStub
	err error
}

func (r *anthropicDrainSettingRepo) GetValue(_ context.Context, key string) (string, error) {
	if r.err != nil {
		return "", r.err
	}
	val, ok := r.values[key]
	if !ok {
		return "", service.ErrSettingNotFound
	}
	return val, nil
}

func (r *anthropicDrainSettingRepo) Set(ctx context.Context, key, value string) error {
	if r.err != nil {
		return r.err
	}
	return r.SetMultiple(ctx, map[string]string{key: value})
}

func (r *anthropicDrainSettingRepo) Delete(_ context.Context, key string) error {
	if r.err != nil {
		return r.err
	}
	delete(r.values, key)
	return nil
}

func (r *anthropicDrainSettingRepo) request(method, body string) *httptest.ResponseRecorder {
	cfg := &config.Config{}
	cfg.Gateway.AnthropicDisconnectDrainTimeoutSeconds = 540
	cfg.Gateway.AnthropicDisconnectDrainAccountIDs = []int64{19}
	// A fresh service per request verifies that saves outlive the per-node cache.
	h := NewSettingHandler(service.NewSettingService(r, cfg), nil, nil, nil, nil, nil, nil)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(method, "/api/v1/admin/settings/anthropic-disconnect-drain", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	if method == http.MethodGet {
		h.GetAnthropicDisconnectDrainSettings(c)
	} else {
		h.UpdateAnthropicDisconnectDrainSettings(c)
	}
	return rec
}

func TestAnthropicDisconnectDrainAdminSaveAndReset(t *testing.T) {
	repo := &anthropicDrainSettingRepo{}
	const fallback = `{"enabled":false,"timeout_seconds":540,"account_ids":[19],"overridden":false}`
	check := func(method, body, want string) {
		t.Helper()
		rec := repo.request(method, body)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		require.JSONEq(t, want, gjson.GetBytes(rec.Body.Bytes(), "data").Raw)
	}
	check(http.MethodGet, "", fallback)
	for _, tc := range []struct{ body, want string }{
		{`{"enabled":true,"timeout_seconds":900,"account_ids":[5,9]}`, `{"enabled":true,"timeout_seconds":900,"account_ids":[5,9],"overridden":true}`},
		{`{"enabled":true,"timeout_seconds":1800,"account_ids":[5,9]}`, `{"enabled":true,"timeout_seconds":1800,"account_ids":[5,9],"overridden":true}`},
		{`{"enabled":true,"timeout_seconds":1,"account_ids":[]}`, `{"enabled":true,"timeout_seconds":1,"account_ids":[],"overridden":true}`},
		{`{"enabled":false,"timeout_seconds":180,"account_ids":[9]}`, `{"enabled":false,"timeout_seconds":180,"account_ids":[9],"overridden":true}`},
		{`{"reset":true}`, fallback},
	} {
		check(http.MethodPut, tc.body, tc.want)
		check(http.MethodGet, "", tc.want)
	}
}

func TestAnthropicDisconnectDrainAdminInvalidUpdatePreservesScope(t *testing.T) {
	repo := &anthropicDrainSettingRepo{}
	const canary = `{"enabled":true,"timeout_seconds":180,"account_ids":[11]}`
	rec := repo.request(http.MethodPut, canary)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	saved := rec.Body.String()
	for _, body := range []string{
		"", "null", "[]", "{}", canary + "{}",
		`{"reset":false}`, `{"reset":true,"enabled":null}`, `{"reset":true,"reset":true}`,
		`{"enabled":true,"timeout_seconds":180}`,
		`{"enabled":true,"timeout_seconds":180,"account_ids":null}`,
		`{"enabled":true,"timeout_seconds":180,"account_ids":[11],"account_ids":[]}`,
		`{"enabled":true,"timeout_seconds":180,"account_ids":[],"reset":true}`,
		`{"enabled":true,"timeout_seconds":180,"account_ids":[],"typo":true}`,
		`{"enabled":null,"timeout_seconds":180,"account_ids":[]}`,
		`{"timeout_seconds":180,"account_ids":[]}`,
		`{"enabled":false,"account_ids":[]}`,
		`{"enabled":false,"timeout_seconds":0,"account_ids":[]}`,
		`{"enabled":true,"timeout_seconds":1801,"account_ids":[1]}`,
		`{"enabled":true,"timeout_seconds":1.5,"account_ids":[]}`,
		`{"enabled":true,"timeout_seconds":180,"account_ids":[0]}`,
		`{"enabled":true,"timeout_seconds":180,"account_ids":[1,-3]}`,
		`{"enabled":true,"timeout_seconds":180,"account_ids":[null]}`,
		`{"enabled":true,"timeout_seconds":180,"account_ids":["7"]}`,
	} {
		rec := repo.request(http.MethodPut, body)
		require.Equal(t, http.StatusBadRequest, rec.Code, body)
		require.JSONEq(t, saved, repo.request(http.MethodGet, "").Body.String(), body)
	}
}

func TestAnthropicDisconnectDrainAdminStorageFailure(t *testing.T) {
	repo := &anthropicDrainSettingRepo{err: errors.New("test store unavailable")}
	require.Equal(t, http.StatusInternalServerError, repo.request(http.MethodGet, "").Code)
	require.Equal(t, http.StatusInternalServerError, repo.request(http.MethodPut, `{"enabled":true,"timeout_seconds":180,"account_ids":[]}`).Code)
	require.Equal(t, http.StatusInternalServerError, repo.request(http.MethodPut, `{"reset":true}`).Code)
}
