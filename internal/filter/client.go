package filter

import (
	"context"
	"time"

	"ai-filter/internal/data"
)

// DirectClient implements data.Client in-process for stats/maintenance while
// keeping agy-filter-repair-lock as the authoritative external lock coordinator.
type DirectClient struct {
	lockClient *data.ExecClient
}

// NewDirectClient returns an in-process data.Client backed by internal/filter
// and the external agy-filter-repair-lock CLI.
func NewDirectClient(repairLockBin string) *DirectClient {
	return &DirectClient{
		lockClient: data.NewExecClient("", repairLockBin),
	}
}

func (c *DirectClient) FetchStats(ctx context.Context, includePassDirect bool, limit int) (data.Snapshot, error) {
	if limit < 0 {
		limit = 0
	}
	return BuildStatsSnapshot(ctx, false, includePassDirect, limit), nil
}

func (c *DirectClient) FetchBalance(ctx context.Context) (data.Balance, error) {
	return FetchDeepSeekBalanceDetailed(ctx, 8*time.Second), nil
}

func (c *DirectClient) FetchRepairLock(ctx context.Context) (data.RepairLockStatus, error) {
	return c.lockClient.FetchRepairLock(ctx)
}

func (c *DirectClient) DrainSpool(ctx context.Context) (data.DrainResult, error) {
	return DrainSpoolReport(), nil
}

func (c *DirectClient) ClearCooldown(ctx context.Context, target string) (data.ClearCooldownResult, error) {
	res, _ := ClearCooldownReport(target)
	return res, nil
}

func (c *DirectClient) ClearRepairCache(ctx context.Context) (data.ClearCacheResult, error) {
	return c.lockClient.ClearRepairCache(ctx)
}
