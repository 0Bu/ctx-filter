package filter

import (
	"context"
	"time"

	"github.com/0Bu/ctx-filter/v3/internal/data"
)

// DirectClient implements data.Client directly in-process for stats, cooldowns, and repair-lock.
type DirectClient struct{ localOnly bool }

// NewDirectClient returns an in-process data.Client backed by internal/filter.
func NewDirectClient(localOnly bool) *DirectClient {
	return &DirectClient{localOnly: localOnly}
}

func (c *DirectClient) FetchStats(ctx context.Context, includePassDirect bool, limit int) (data.Snapshot, error) {
	if limit < 0 {
		limit = 0
	}
	return buildStatsSnapshot(ctx, false, includePassDirect, limit, c.localOnly), nil
}

func (c *DirectClient) FetchAudit(_ context.Context, days int) (data.AuditReport, error) {
	if days <= 0 {
		days = 7
	}
	return buildAuditReport(days, c.localOnly), nil
}

func (c *DirectClient) FetchBalance(ctx context.Context) (data.Balance, error) {
	if c.localOnly {
		return data.Balance{}, nil
	}
	return FetchOpenRouterBalanceDetailed(ctx, 8*time.Second), nil
}

func (c *DirectClient) FetchRepairLock(_ context.Context) (data.RepairLockStatus, error) {
	return GetRepairLockStatus(DefaultRepairUnfixableTTLS)
}

func (c *DirectClient) DrainSpool(ctx context.Context) (data.DrainResult, error) {
	return DrainSpoolReport(), nil
}

func (c *DirectClient) ClearCooldown(ctx context.Context, target string) (data.ClearCooldownResult, error) {
	res, _ := ClearCooldownReport(target)
	return res, nil
}

func (c *DirectClient) ClearRepairCache(_ context.Context) (data.ClearCacheResult, error) {
	return ClearRepairLockCacheReport()
}
