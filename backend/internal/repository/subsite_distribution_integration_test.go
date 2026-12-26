//go:build integration

package repository

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestSubsiteDistributionReauthorizationAndPricing(t *testing.T) {
	ctx := t.Context()
	db, _ := newBillingAuditDatabase(t)
	_, err := db.ExecContext(ctx, `
 INSERT INTO settings(key,value) VALUES ('subsites_enabled','true') ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value;
 INSERT INTO users(id,email,password_hash) VALUES (7891,'owner1@fixture.invalid','fixture'),(7892,'owner2@fixture.invalid','fixture');
 INSERT INTO subsites(id,owner_user_id,status,site_name) VALUES(7891,7891,'active','first'),(7892,7892,'active','second');
 INSERT INTO users(id,email,password_hash,subsite_id) VALUES (7893,'first@fixture.invalid','fixture',7891),(7894,'second@fixture.invalid','fixture',7892);
 INSERT INTO groups(id,name,rate_multiplier) VALUES(7891,'distribution fixture',1);
 INSERT INTO subsite_groups(subsite_id,group_id,enabled,purchase_multiplier,sell_multiplier)
 VALUES (7891,7891,true,0.6,0.9),(7892,7891,true,0.8,1.5);`)
	require.NoError(t, err)
	r := &subsiteRepository{db: db}
	svc := service.NewSubsiteService(r, nil)
	terms := &userGroupRateRepository{db: db}
	noTerms := func(uid int64) {
		t.Helper()
		snapshot, err := terms.GetAgentBillingTerms(ctx, uid, 7891)
		require.ErrorIs(t, err, service.ErrSubsiteForbidden)
		require.Nil(t, snapshot)
	}
	authorize := func(site, count int64) {
		t.Helper()
		n, err := svc.AuthorizeGroups(ctx, site, false, []int64{7891})
		require.NoError(t, err)
		require.Equal(t, count, n)
	}
	noTerms(7893)
	authorize(7891, 0)
	require.NoError(t, r.SetDistributionGroup(ctx, 7891, true, nil))
	noTerms(7893)
	noTerms(7894)
	authorize(7891, 1)
	authorize(7891, 0)
	noTerms(7894)
	verify := func(site, uid int64, buy, sell float64) {
		t.Helper()
		snapshot, err := terms.GetAgentBillingTerms(ctx, uid, 7891)
		require.NoError(t, err)
		require.NotNil(t, snapshot)
		require.Equal(t, buy, snapshot.PurchaseMultiplier)
		require.Equal(t, sell, snapshot.SellMultiplier)
		rows, err := svc.OwnerGroups(ctx, site, site)
		require.NoError(t, err)
		require.Len(t, rows, 1)
		require.Equal(t, buy, rows[0].Floor)
		require.Equal(t, sell, rows[0].EffectiveSellMultiplier)
	}
	verify(7891, 7893, 1, 1)
	rows, err := svc.OwnerGroups(ctx, 7891, 7892)
	require.NoError(t, err)
	require.Empty(t, rows)
	authorize(7892, 1)
	verify(7892, 7894, 1, 1.5)
	floor := .6
	require.NoError(t, r.SetDistributionGroup(ctx, 7891, true, &floor))
	verify(7891, 7893, .6, .9)
	verify(7892, 7894, .6, 1.5)
	markup := .25
	require.NoError(t, svc.SetOwnerOverride(ctx, 7892, 7892, 7891, service.SubsiteOwnerOverride{MarkupOverride: &markup}))
	verify(7892, 7894, .6, .75)
	authorize(7892, 0)
	verify(7892, 7894, .6, .75)
	require.NoError(t, r.SetDistributionGroup(ctx, 7891, false, nil))
	noTerms(7893)
	noTerms(7894)
}
