package repository

import (
	"context"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

var _ service.SubsiteDistributionStore = (*subsiteRepository)(nil)

func (r *subsiteRepository) DistributionGroups(ctx context.Context) ([]service.SubsiteDistributionGroup, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id,name,rate_multiplier,subsite_distributable,subsite_min_rate_multiplier
      FROM groups WHERE deleted_at IS NULL AND status='active' AND subscription_type='standard' AND upstream_subsite_id IS NULL ORDER BY name,id`)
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
      WHERE id=$1 AND status='active' AND deleted_at IS NULL AND subscription_type='standard' AND upstream_subsite_id IS NULL`, id, enabled, minimum)
	return subsiteAffected(res, err)
}
