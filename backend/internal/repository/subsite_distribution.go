package repository

import (
	"context"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

var _ service.SubsiteOwnerPriceResolver = (*subsiteRepository)(nil)
var _ service.SubsiteDistributionStore = (*subsiteRepository)(nil)

// ResolveOwnerPrices quotes the public offer, without a customer-specific
// discount. OwnerGroups has already scoped the requested IDs to this owner.
func (r *subsiteRepository) ResolveOwnerPrices(ctx context.Context, siteID int64, ids []int64) (map[int64]service.SubsiteOwnerPrice, error) {
	result := make(map[int64]service.SubsiteOwnerPrice, len(ids))
	if len(ids) == 0 {
		return result, nil
	}
	tenant, err := r.Get(ctx, siteID)
	if err != nil {
		return nil, err
	}
	offers, err := r.Groups(ctx, siteID)
	if err != nil {
		return nil, err
	}
	wanted := make(map[int64]bool, len(ids))
	for _, id := range ids {
		wanted[id] = true
	}
	for _, offer := range offers {
		if !wanted[offer.GroupID] {
			continue
		}
		floor, effective, applied, err := service.ResolveSubsiteRates(ctx, tenant, offer, 0, nil)
		if err != nil {
			return nil, err
		}
		if !applied {
			continue
		}
		source := "site"
		if offer.SellMultiplier > 0 {
			source = "fixed"
		} else if offer.MarkupOverride != nil {
			source = "group"
		}
		result[offer.GroupID] = service.SubsiteOwnerPrice{Floor: floor, EffectiveSellMultiplier: effective, Source: source}
	}
	return result, nil
}

func (r *subsiteRepository) DistributionGroups(ctx context.Context) ([]service.SubsiteDistributionGroup, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id,name,rate_multiplier,subsite_distributable,subsite_min_rate_multiplier
      FROM groups WHERE deleted_at IS NULL AND status='active' AND subscription_type='standard' ORDER BY name,id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []service.SubsiteDistributionGroup{}
	for rows.Next() {
		var item service.SubsiteDistributionGroup
		if err = rows.Scan(&item.ID, &item.Name, &item.Rate, &item.Enabled, &item.Minimum); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (r *subsiteRepository) SetDistributionGroup(ctx context.Context, id int64, enabled bool, minimum *float64) error {
	res, err := r.db.ExecContext(ctx, `UPDATE groups SET subsite_distributable=$2,subsite_min_rate_multiplier=$3,updated_at=NOW()
      WHERE id=$1 AND status='active' AND deleted_at IS NULL AND subscription_type='standard'`, id, enabled, minimum)
	return subsiteAffected(res, err)
}
