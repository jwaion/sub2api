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
	// Private rates apply only to customers of that site. A legacy rate
	// attached to its main-site owner cannot change public prices.
	_, err = db.ExecContext(ctx, `INSERT INTO subsite_user_group_rates(subsite_id,user_id,group_id,rate_multiplier)
	    VALUES (7891,7891,7891,0.3),(7891,7894,7891,0.4)`)
	require.NoError(t, err)
	for _, uid := range []int64{7891, 7894} {
		rate, err := r.GetUserGroupRate(ctx, 7891, uid, 7891)
		require.NoError(t, err)
		require.Nil(t, rate)
	}
	verify(7891, 7893, 1, 1)
	// The operations panel must agree with the existing grant list. Legacy
	// rows on the other site are enabled but still await explicit approval.
	_, err = db.ExecContext(ctx, `INSERT INTO groups(id,name,upstream_subsite_id,subsite_distributable)
        VALUES (7895,'private',7891,false);
        INSERT INTO subsite_groups(subsite_id,group_id,enabled,distribution_authorized)
        VALUES (7891,7895,true,true)`)
	require.NoError(t, err)
	ops, err := r.AdminOpsGroups(ctx, 7891)
	require.NoError(t, err)
	require.Len(t, ops, 2)
	require.EqualValues(t, 7891, ops[0].GroupID)
	require.False(t, ops[0].SelfOperated)
	require.Equal(t, new(1.0), ops[0].EffectiveSellMultiplier, "legacy 0.9 cannot undercut the floor")
	require.EqualValues(t, 7895, ops[1].GroupID)
	require.True(t, ops[1].SelfOperated)
	ops, err = r.AdminOpsGroups(ctx, 7892)
	require.NoError(t, err)
	require.Empty(t, ops)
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
	ops, err = r.AdminOpsGroups(ctx, 7892)
	require.NoError(t, err)
	require.Len(t, ops, 1)
	require.Equal(t, new(.75), ops[0].EffectiveSellMultiplier, "show markup even when legacy sell_multiplier is zero")
	private := .7
	require.NoError(t, r.SetUserGroupRate(ctx, 7892, 7894, 7891, &private))
	snapshot, err := terms.GetAgentBillingTerms(ctx, 7894, 7891)
	require.NoError(t, err)
	require.NotNil(t, snapshot)
	require.Equal(t, .6, snapshot.PurchaseMultiplier)
	require.Equal(t, .7, snapshot.SellMultiplier)
	existing, err := svc.OwnerGroups(ctx, 7892, 7892)
	require.NoError(t, err)
	require.Len(t, existing, 1)
	require.Equal(t, .75, existing[0].EffectiveSellMultiplier)
	require.NoError(t, r.SetUserGroupRate(ctx, 7892, 7894, 7891, nil))
	authorize(7892, 0)
	verify(7892, 7894, .6, .75)
	require.NoError(t, r.SetDistributionGroup(ctx, 7891, false, nil))
	noTerms(7893)
	noTerms(7894)
}
