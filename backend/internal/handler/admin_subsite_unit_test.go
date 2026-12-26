//go:build unit

package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type adminSubsiteRepoStub struct {
	service.SubsiteRepository
	all      bool
	groupIDs []int64
}

func (repo *adminSubsiteRepoStub) Get(context.Context, int64) (*service.Subsite, error) {
	return &service.Subsite{Status: "active"}, nil
}

func (repo *adminSubsiteRepoStub) AuthorizeGroups(_ context.Context, _ int64, all bool, groupIDs []int64) (int64, error) {
	repo.all, repo.groupIDs = all, groupIDs
	return 2, nil
}

func TestAdminSubsiteAuthorizeGroups(t *testing.T) {
	repo := &adminSubsiteRepoStub{}
	admin := NewAdminSubsiteHandler(service.NewSubsiteService(repo, nil))
	router := gin.New()
	router.PUT("/subsites/:id/groups", admin.AuthorizeGroups)
	put := func(body string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodPut, "/subsites/7/groups", strings.NewReader(body)))
		return response
	}
	for _, body := range []string{
		`{}`, `{"group_ids":[]}`, `{"group_ids":[0]}`, `{"all":true,"group_ids":[1]}`,
		`{"all":true,"purchase_multiplier":1}`, `{"group_ids":[1],"sell_multiplier":2}`, `{"all":true}{}`,
	} {
		require.Equal(t, http.StatusBadRequest, put(body).Code, body)
	}
	require.False(t, repo.all)
	require.Nil(t, repo.groupIDs)
	response := put(`{"all":true}`)
	require.Equal(t, http.StatusOK, response.Code)
	require.Contains(t, response.Body.String(), `"added":2`)
	require.True(t, repo.all)
	require.Equal(t, http.StatusOK, put(`{"group_ids":[1,2]}`).Code)
	require.False(t, repo.all)
	require.Equal(t, []int64{1, 2}, repo.groupIDs)
}

type distributionStoreStub struct {
	service.SubsiteRepository
	saved []service.SubsiteDistributionGroup
}

func (repo *distributionStoreStub) DistributionGroups(context.Context) ([]service.SubsiteDistributionGroup, error) {
	return repo.saved, nil
}

func (repo *distributionStoreStub) SetDistributionGroup(_ context.Context, id int64, enabled bool, minimum *float64) error {
	repo.saved = append(repo.saved, service.SubsiteDistributionGroup{ID: id, Enabled: enabled, Minimum: minimum})
	return nil
}

func TestAdminSubsiteDistribution(t *testing.T) {
	repo := &distributionStoreStub{}
	admin := NewAdminSubsiteHandler(service.NewSubsiteService(repo, nil))
	router := gin.New()
	const path = "/subsites/distribution"
	router.PUT(path, admin.Distribution)
	router.GET(path, admin.Distribution)
	call := func(method, body string) *httptest.ResponseRecorder {
		resp := httptest.NewRecorder()
		router.ServeHTTP(resp, httptest.NewRequest(method, path, strings.NewReader(body)))
		return resp
	}
	for _, body := range []string{
		`{}`, `{"group_id":1,"minimum":null}`, `{"group_id":1,"enabled":true}`,
		`{"group_id":0,"enabled":true,"minimum":null}`, `{"group_id":1,"enabled":true,"minimum":-1}`,
		`{"group_id":1,"enabled":true,"minimum":101}`, `{"group_id":1,"enabled":true,"minimum":null,"sell_multiplier":2}`,
		`{"group_id":1,"enabled":true,"minimum":1}{}`,
	} {
		require.Equal(t, http.StatusBadRequest, call(http.MethodPut, body).Code, body)
	}
	require.Empty(t, repo.saved)
	require.Equal(t, http.StatusOK, call(http.MethodPut, `{"group_id":1,"enabled":true,"minimum":0.75}`).Code)
	require.Len(t, repo.saved, 1)
	require.True(t, repo.saved[0].Enabled)
	require.NotNil(t, repo.saved[0].Minimum)
	require.Equal(t, .75, *repo.saved[0].Minimum)
	resp := call(http.MethodGet, "")
	require.Equal(t, http.StatusOK, resp.Code)
	require.Contains(t, resp.Body.String(), `"minimum":0.75`)
	require.Equal(t, http.StatusOK, call(http.MethodPut, `{"group_id":1,"enabled":false,"minimum":null}`).Code)
	require.Len(t, repo.saved, 2)
	require.False(t, repo.saved[1].Enabled)
	require.Nil(t, repo.saved[1].Minimum)
}
