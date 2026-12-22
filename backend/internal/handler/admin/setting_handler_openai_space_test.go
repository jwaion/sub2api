//go:build unit

package admin

import (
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

func TestOpenAISpaceDomainsAdmin(t *testing.T) {
	repo := &anthropicDrainSettingRepo{}
	request := func(method, body string, status int) string {
		t.Helper()
		h := NewSettingHandler(service.NewSettingService(repo, &config.Config{}), nil, nil, nil, nil, nil, nil)
		r := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(r)
		c.Request = httptest.NewRequest(method, "/api/v1/admin/settings/openai-space-domains", strings.NewReader(body))
		if method == "GET" {
			h.GetOpenAISpaceDomains(c)
		} else {
			h.UpdateOpenAISpaceDomains(c)
		}
		require.Equal(t, status, r.Code, r.Body.String())
		return gjson.GetBytes(r.Body.Bytes(), "data.domains").Raw
	}
	require.JSONEq(t, "[]", request("GET", "", 200))
	require.JSONEq(t, `["api.example","b.example"]`, request("PUT", `{"domains":["API.Example ","b.example"]}`, 200))
	for _, body := range []string{"", "null", "{}", `{"domains":null}`, `{"domains":[],"domains":[]}`, `{"domains":[]}{}`, `{"domains":[],"x":1}`, `{"domains":["x.example","X.example"]}`, `{"domains":["*.example"]}`, `{"domains":["bad.example:444"]}`, `{"domains":["https://one.example/path"]}`, `{"domains":["api.example?x=y"]}`, `{"domains":["127.0.0.1"]}`, `{"domains":["-x.example"]}`, `{"domains":[""]}`} {
		request("PUT", body, http.StatusBadRequest)
	}
	repo.err = errors.New("offline")
	request("PUT", `{"domains":[]}`, 500)
	repo.err = nil
	require.JSONEq(t, `["api.example","b.example"]`, request("GET", "", 200))
	request("PUT", `{"domains":[]}`, 200)
	require.JSONEq(t, "[]", request("GET", "", 200))
}
