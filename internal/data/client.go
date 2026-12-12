package data

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const DefaultCtxBin = "ctx"

func resolveDefaultCtxBin() string {
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		candidate := filepath.Join(home, ".local", "bin", "ctx")
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate
		}
	}
	return DefaultCtxBin
}

// Client abstracts CLI queries and safe maintenance operations for ctx-filter.
type Client interface {
	FetchStats(ctx context.Context, includePassDirect bool, limit int) (Snapshot, error)
	FetchAudit(ctx context.Context, days int) (AuditReport, error)
	FetchBalance(ctx context.Context) (Balance, error)
	FetchRepairLock(ctx context.Context) (RepairLockStatus, error)
	DrainSpool(ctx context.Context) (DrainResult, error)
	ClearCooldown(ctx context.Context, target string) (ClearCooldownResult, error)
	ClearRepairCache(ctx context.Context) (ClearCacheResult, error)
}

// ExecClient invokes ctx subprocesses.
type ExecClient struct {
	CtxBin string
}

func NewExecClient(ctxBin string) *ExecClient {
	if strings.TrimSpace(ctxBin) == "" {
		ctxBin = resolveDefaultCtxBin()
	}
	return &ExecClient{
		CtxBin: ctxBin,
	}
}

func (c *ExecClient) FetchStats(ctx context.Context, includePassDirect bool, limit int) (Snapshot, error) {
	if limit < 0 {
		limit = 0
	}
	args := []string{"stats", "--json", "--no-balance", "--limit", strconv.Itoa(limit)}
	if includePassDirect {
		args = append(args, "--all")
	}
	var snap Snapshot
	if err := c.runJSON(ctx, 5*time.Second, c.CtxBin, args, &snap); err != nil {
		return Snapshot{}, err
	}
	return snap, nil
}

func (c *ExecClient) FetchAudit(ctx context.Context, days int) (AuditReport, error) {
	if days <= 0 {
		days = 7
	}
	var rep AuditReport
	if err := c.runJSON(ctx, 8*time.Second, c.CtxBin, []string{"stats", "--audit", "--days", strconv.Itoa(days), "--json"}, &rep); err != nil {
		return AuditReport{}, err
	}
	return rep, nil
}

func (c *ExecClient) FetchBalance(ctx context.Context) (Balance, error) {
	var resp BalanceOnlyResponse
	err := c.runJSON(ctx, 8*time.Second, c.CtxBin, []string{"stats", "--json", "--balance-only"}, &resp)
	if err != nil {
		return Balance{}, err
	}
	return resp.Balance, nil
}

func (c *ExecClient) FetchRepairLock(ctx context.Context) (RepairLockStatus, error) {
	var st RepairLockStatus
	if err := c.runJSON(ctx, 5*time.Second, c.CtxBin, []string{"repair-lock", "status"}, &st); err != nil {
		return RepairLockStatus{}, err
	}
	return st, nil
}

func (c *ExecClient) DrainSpool(ctx context.Context) (DrainResult, error) {
	var res DrainResult
	err := c.runJSONAllowExitJSON(ctx, 10*time.Second, c.CtxBin, []string{"stats", "--drain-spool", "--json"}, &res)
	if err != nil {
		return res, err
	}
	return res, nil
}

func (c *ExecClient) ClearCooldown(ctx context.Context, target string) (ClearCooldownResult, error) {
	if strings.TrimSpace(target) == "" {
		target = "all"
	}
	var res ClearCooldownResult
	err := c.runJSONAllowExitJSON(ctx, 5*time.Second, c.CtxBin, []string{"stats", "--clear-cooldown", target, "--json"}, &res)
	if err != nil {
		return res, err
	}
	return res, nil
}

func (c *ExecClient) ClearRepairCache(ctx context.Context) (ClearCacheResult, error) {
	var res ClearCacheResult
	if err := c.runJSON(ctx, 5*time.Second, c.CtxBin, []string{"repair-lock", "clear-cache"}, &res); err != nil {
		return ClearCacheResult{}, err
	}
	return res, nil
}

func (c *ExecClient) runJSON(
	ctx context.Context,
	defaultTimeout time.Duration,
	bin string,
	args []string,
	dst any,
) error {
	cctx, cancel := withDefaultTimeout(ctx, defaultTimeout)
	defer cancel()

	cmd := exec.CommandContext(cctx, bin, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		errMsg := compactErrText(stderr.String(), stdout.String())
		if errMsg != "" {
			return fmt.Errorf("%s: %w (%s)", bin, err, errMsg)
		}
		return fmt.Errorf("%s: %w", bin, err)
	}
	if err := json.Unmarshal(stdout.Bytes(), dst); err != nil {
		return fmt.Errorf(Tr("%s JSON-Parse-Fehler: %w", "%s JSON parse error: %w"), bin, err)
	}
	return nil
}

func (c *ExecClient) runJSONAllowExitJSON(
	ctx context.Context,
	defaultTimeout time.Duration,
	bin string,
	args []string,
	dst any,
) error {
	cctx, cancel := withDefaultTimeout(ctx, defaultTimeout)
	defer cancel()

	cmd := exec.CommandContext(cctx, bin, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	runErr := cmd.Run()
	raw := bytes.TrimSpace(stdout.Bytes())
	if len(raw) > 0 && json.Unmarshal(raw, dst) == nil {
		return runErr
	}
	if runErr != nil {
		errMsg := compactErrText(stderr.String(), stdout.String())
		if errMsg != "" {
			return fmt.Errorf("%s: %w (%s)", bin, runErr, errMsg)
		}
		return fmt.Errorf("%s: %w", bin, runErr)
	}
	return fmt.Errorf(Tr("%s lieferte keine gültige JSON-Antwort", "%s did not return valid JSON"), bin)
}

func withDefaultTimeout(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if ctx == nil {
		return context.WithTimeout(context.Background(), d)
	}
	if _, hasDeadline := ctx.Deadline(); hasDeadline {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, d)
}

func compactErrText(stderrStr, stdoutStr string) string {
	s := strings.TrimSpace(stderrStr)
	if s == "" {
		s = strings.TrimSpace(stdoutStr)
	}
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	runes := []rune(s)
	if len(runes) > 200 {
		return string(runes[:199]) + "…"
	}
	return s
}
