package service

import "context"

type SubsiteDistributionGroup struct {
	ID      int64    `json:"id"`
	Name    string   `json:"name"`
	Rate    float64  `json:"rate_multiplier"`
	Enabled bool     `json:"enabled"`
	Minimum *float64 `json:"minimum"`
}

type SubsiteDistributionStore interface {
	DistributionGroups(context.Context) ([]SubsiteDistributionGroup, error)
	SetDistributionGroup(context.Context, int64, bool, *float64) error
}
