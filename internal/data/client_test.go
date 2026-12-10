package data

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestSnapshotAndMaintenanceJSONParsing(t *testing.T) {
	rawSnap := `{
		"schema_version": 1,
		"generated_at": "2026-11-25T15:00:00Z",
		"generated_local": "16:00:00",
		"date": "2026-11-25",
		"frontier_price_per_m": 3.0,
		"default_backend": "openrouter",
		"fallback_enabled": true,
		"badges": {"openai": "FLAT", "openrouter": "deepseek-v4.1-flash-1017", "local": "0-API"},
		"totals": {
			"all": {"calls": 3, "raw_sum": 10000, "filtered_sum": 1000, "prestrip_sum": 200, "saved_direct": 9000, "pct_direct": 90.0, "saved_5x": 45000, "cost_sum": 0.01, "elapsed_sum": 3.0, "avg_elapsed_s": 1.0, "frontier_direct": 0.027, "frontier_5x": 0.135, "net_direct": 0.017, "net_5x": 0.125},
			"openai": {"calls": 1},
			"openrouter": {"calls": 1},
			"local": {"calls": 1}
		},
		"today": {
			"date": "2026-11-25",
			"all": {"calls": 3, "saved_direct": 9000, "pct_direct": 90.0, "cost_sum": 0.01, "net_5x": 0.125},
			"openai": {"calls": 1},
			"openrouter": {"calls": 1},
			"local": {"calls": 1}
		},
		"local_breakdown": {"map": 0, "pass_strip": 0, "pass_direct": 1, "cache_hit": 2, "legacy_local": 0, "local_saved_tokens": 0, "prestrip_total_tokens": 200, "prestrip_today_tokens": 200},
		"providers": {
			"openai": {"key_ok": true, "cooldown": null, "frontier_direct": 0.01, "frontier_5x": 0.05},
			"openrouter": {"key_ok": true, "cooldown": {"provider": "openrouter", "until": 9999999999.0, "remaining_s": 1200.0, "remaining_label": "20m", "reason": "http_402"}, "balance": null, "frontier_direct": 0.02, "frontier_5x": 0.1}
		},
		"spool": {"pending": 1, "by_provider": {"openrouter": 1, "openai": 0, "local": 0}},
		"modes": [{"mode": "run", "total": 2, "openai": 0, "openrouter": 1, "local": 1}],
		"workspaces": [{"name": "ws-a", "calls": 3, "today_calls": 3, "raw_sum": 10000, "filtered_sum": 1000, "saved_direct": 9000, "pct_direct": 90.0, "cost_sum": 0.01, "net_5x": 0.125, "openai": 1, "openrouter": 1, "local": 1}],
		"recent_include_pass_direct": false,
		"recent_hidden_pass_direct": 1,
		"recent_total_matching": 2,
		"recent_limit": 500,
		"recent": [{"ts": "2026-11-25T16:00:00+01:00", "ts_short": "11-25 16:00:00", "date": "2026-11-25", "provider": "openrouter", "backend": "deepseek/deepseek-v4.1-flash-1017", "mode": "run", "cmd_slug": "go_test", "cwd": "/tmp/ws-a", "workspace": "ws-a", "raw_tokens": 5000, "filtered_tokens": 500, "saved_tokens": 4500, "saved_pct": 90.0, "prestrip_saved_tokens": 200, "prompt_tokens": 4000, "completion_tokens": 500, "reasoning_tokens": 100, "cache_hit_tokens": 250, "elapsed_s": 1.5, "tier": "DeepInfra/none", "cost_usd": 0.005, "from_spool": true}]
	}`

	var snap Snapshot
	if err := json.Unmarshal([]byte(rawSnap), &snap); err != nil {
		t.Fatalf("unmarshal full snapshot failed: %v", err)
	}
	if snap.Totals.All.Calls != 3 || snap.Spool.Pending != 1 || len(snap.Recent) != 1 || !snap.Recent[0].FromSpool {
		t.Fatalf("unexpected parsed snapshot: %+v", snap)
	}
	if snap.LocalBreakdown.CacheHit != 2 || snap.Recent[0].CmdSlug != "go_test" || snap.Recent[0].PromptTokens != 4000 || snap.Recent[0].CacheHitTokens != 250 {
		t.Fatalf("expected extended breakdown/call fields parsed, got lb=%+v recent=%+v", snap.LocalBreakdown, snap.Recent[0])
	}
	if snap.Providers.OpenRouter.Cooldown == nil || snap.Providers.OpenRouter.Cooldown.RemainingLabel != "20m" {
		t.Fatalf("expected cooldown parsed, got %+v", snap.Providers.OpenRouter.Cooldown)
	}

	var emptySnap Snapshot
	if err := json.Unmarshal([]byte(`{"schema_version":1,"recent":[],"workspaces":[],"modes":[]}`), &emptySnap); err != nil {
		t.Fatalf("unmarshal empty snapshot failed: %v", err)
	}
	if len(emptySnap.Recent) != 0 || emptySnap.Totals.All.Calls != 0 {
		t.Fatalf("expected empty snapshot, got %+v", emptySnap)
	}

	lockSamples := []struct {
		name   string
		raw    string
		active bool
		cache  bool
	}{
		{"free", `{"state_dir":"/tmp/x","active_lock":null,"last_result":null,"unfixable_cache_active":false}`, false, false},
		{"active", `{"state_dir":"/tmp/x","active_lock":{"token":"abc","owner":"sess1","reason":"err","started_at":1,"started_iso":"2026-11-25T16:00:00+01:00","expires_at":999,"ttl_s":600},"last_result":null,"unfixable_cache_active":false}`, true, false},
		{"cached", `{"state_dir":"/tmp/x","active_lock":null,"last_result":{"status":"unfixable","summary":"http_402","owner":"sess1","token":"abc","reason":"402","finished_at":2,"finished_iso":"2026-11-25T16:00:00+01:00"},"unfixable_cache_active":true}`, false, true},
	}
	for _, tc := range lockSamples {
		var st RepairLockStatus
		if err := json.Unmarshal([]byte(tc.raw), &st); err != nil {
			t.Fatalf("%s unmarshal failed: %v", tc.name, err)
		}
		if (st.ActiveLock != nil) != tc.active || st.UnfixableCacheActive != tc.cache {
			t.Fatalf("%s mismatch: %+v", tc.name, st)
		}
	}

	var dr DrainResult
	if err := json.Unmarshal([]byte(`{"ok":true,"drained":2,"spool_pending":0,"error":null}`), &dr); err != nil || !dr.OK || dr.Drained != 2 {
		t.Fatalf("drain parse failed: %+v %v", dr, err)
	}
	var cdr ClearCooldownResult
	if err := json.Unmarshal([]byte(`{"ok":true,"cleared":"all","cooldowns":{"openai":null,"openrouter":null}}`), &cdr); err != nil || !cdr.OK || cdr.Cleared != "all" {
		t.Fatalf("clear cooldown parse failed: %+v %v", cdr, err)
	}
}

func TestExecClientSubprocessAndErrors(t *testing.T) {
	td := t.TempDir()
	fakeFilter := filepath.Join(td, "fake-filter")

	filterScript := `#!/bin/sh
case "$*" in
  *"repair-lock status"*)
    echo '{"state_dir":"/tmp/r","active_lock":null,"last_result":null,"unfixable_cache_active":false}'
    ;;
  *"repair-lock clear-cache"*)
    echo '{"state":"cleared"}'
    ;;
  *"--balance-only"*)
    echo '{"generated_at":"2026-11-25T15:00:00Z","generated_local":"16:00:00","balance":{"ok":true,"mode":"key_limit","currency":"USD","total":"12.34","limit":"20.00","usage":"7.66","usage_daily":"0.42","fetched_at":"16:00:00","error":null}}'
    ;;
  *"--drain-spool"*)
    echo '{"ok":true,"drained":1,"spool_pending":0,"error":null}'
    ;;
  *"--clear-cooldown"*)
    echo '{"ok":true,"cleared":"all","cooldowns":{"openai":null,"openrouter":null}}'
    ;;
  *"--audit"*)
    echo '{"schema_version":1,"window_days":7,"from_date":"2026-11-19","to_date":"2026-11-25","stats_readable":true,"last_24h":{"calls":2},"window_total":{"calls":5},"daily":[{"date":"2026-11-25","calls":2,"cost_usd":0.01}],"top_by_cost":[{"key":"run:go_test","mode":"run","cmd_slug":"go_test","calls":2,"cost_usd":0.01}],"anomalies_24h":{},"agent_usage":{},"tee_files":[]}'
    ;;
  *"--json"*)
    echo '{"schema_version":1,"date":"2026-11-25","default_backend":"openrouter","recent":[],"workspaces":[],"modes":[]}'
    ;;
  *)
    echo 'invalid json'
    exit 1
    ;;
esac
`
	if err := os.WriteFile(fakeFilter, []byte(filterScript), 0o755); err != nil {
		t.Fatal(err)
	}

	c := NewExecClient(fakeFilter)
	ctx := context.Background()

	snap, err := c.FetchStats(ctx, false, 100)
	if err != nil || snap.SchemaVersion != 1 || snap.DefaultBackend != "openrouter" {
		t.Fatalf("FetchStats failed: %+v %v", snap, err)
	}
	rep, err := c.FetchAudit(ctx, 7)
	if err != nil || rep.WindowDays != 7 || len(rep.Daily) != 1 || len(rep.TopByCost) != 1 || rep.TopByCost[0].CmdSlug != "go_test" {
		t.Fatalf("FetchAudit failed: %+v %v", rep, err)
	}
	bal, err := c.FetchBalance(ctx)
	if err != nil || !bal.OK || bal.Total == nil || *bal.Total != "12.34" {
		t.Fatalf("FetchBalance failed: %+v %v", bal, err)
	}
	st, err := c.FetchRepairLock(ctx)
	if err != nil || st.StateDir != "/tmp/r" {
		t.Fatalf("FetchRepairLock failed: %+v %v", st, err)
	}
	dr, err := c.DrainSpool(ctx)
	if err != nil || !dr.OK || dr.Drained != 1 {
		t.Fatalf("DrainSpool failed: %+v %v", dr, err)
	}
	cdr, err := c.ClearCooldown(ctx, "all")
	if err != nil || !cdr.OK || cdr.Cleared != "all" {
		t.Fatalf("ClearCooldown failed: %+v %v", cdr, err)
	}
	ccr, err := c.ClearRepairCache(ctx)
	if err != nil || ccr.State != "cleared" {
		t.Fatalf("ClearRepairCache failed: %+v %v", ccr, err)
	}

	// Malformed JSON error path
	badFilter := filepath.Join(td, "bad-filter")
	if err := os.WriteFile(badFilter, []byte("#!/bin/sh\necho '{not-json'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cBad := NewExecClient(badFilter)
	if _, err := cBad.FetchStats(ctx, false, 10); err == nil {
		t.Fatalf("expected error on malformed JSON")
	}
}
