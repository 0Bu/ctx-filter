package filter

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/0Bu/ctx-filter/v3/internal/data"
)

// QuotaCooldown represents an active provider quota cooldown stored on disk.
type QuotaCooldown struct {
	Provider   string  `json:"provider"`
	TS         float64 `json:"ts,omitempty"`
	Until      float64 `json:"until"`
	RemainingS float64 `json:"-"`
	Reason     string  `json:"reason"`
}

// FormatCooldownRemaining formats remaining cooldown seconds like Python ("15m", "42s").
func FormatCooldownRemaining(remS float64) string {
	if remS >= 60.0 {
		return fmt.Sprintf("%dm", int(math.Ceil(remS/60.0)))
	}
	secs := int(math.Ceil(remS))
	if secs < 1 {
		secs = 1
	}
	return fmt.Sprintf("%ds", secs)
}

// ToDataCooldown converts an internal QuotaCooldown into a snapshot Cooldown.
func ToDataCooldown(provider string, cd *QuotaCooldown) *data.Cooldown {
	if cd == nil {
		return nil
	}
	return &data.Cooldown{
		Provider:       provider,
		Until:          cd.Until,
		RemainingS:     math.Round(cd.RemainingS*10) / 10,
		RemainingLabel: FormatCooldownRemaining(cd.RemainingS),
		Reason:         cd.Reason,
	}
}

func randomHex(nBytes int) string {
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(buf)
}

// RecordQuotaCooldown atomically records a provider quota cooldown into the first writable state dir.
func RecordQuotaCooldown(provider, reason string) {
	ttl := QuotaCooldownTTL()
	if ttl <= 0.0 {
		return
	}
	now := float64(time.Now().UnixNano()) / 1e9
	payload, err := json.Marshal(struct {
		Provider string  `json:"provider"`
		TS       float64 `json:"ts"`
		Until    float64 `json:"until"`
		Reason   string  `json:"reason"`
	}{
		Provider: provider,
		TS:       math.Round(now*1000) / 1000,
		Until:    math.Round((now+ttl)*1000) / 1000,
		Reason:   RedactSecrets(reason),
	})
	if err != nil {
		return
	}

	for _, cand := range CandidateStateDirs() {
		if !EnsurePrivateDir(cand.Dir, cand.IsTmp) {
			continue
		}
		target := filepath.Join(cand.Dir, "cooldown_"+provider+".json")
		if writePrivateFileAtomic(target, payload) == nil {
			return
		}
	}
}

// ClearQuotaCooldown removes cooldown files for provider from all candidate state dirs.
func ClearQuotaCooldown(provider string) error {
	var failures error
	for _, cand := range CandidateStateDirs() {
		path := filepath.Join(cand.Dir, "cooldown_"+provider+".json")
		if err := removeStateFile(path, cand.IsTmp); err != nil && !errors.Is(err, os.ErrNotExist) {
			failures = errors.Join(failures, err)
		}
	}
	return failures
}

// GetQuotaCooldown returns the active cooldown with the latest expiry for provider, or nil.
func GetQuotaCooldown(provider string) *QuotaCooldown {
	if QuotaCooldownTTL() <= 0.0 {
		return nil
	}
	now := float64(time.Now().UnixNano()) / 1e9
	var best *QuotaCooldown
	for _, cand := range CandidateStateDirs() {
		if !isOwnedSafeDir(cand.Dir, cand.IsTmp) {
			continue
		}
		p := filepath.Join(cand.Dir, "cooldown_"+provider+".json")
		raw, err := readRegularFile(p, 1<<20)
		if err != nil {
			continue
		}
		var rec QuotaCooldown
		if err := json.Unmarshal(raw, &rec); err != nil {
			continue
		}
		if rec.Until <= now {
			continue
		}
		remS := rec.Until - now
		if best == nil || rec.Until > best.Until {
			reason := rec.Reason
			if reason == "" {
				reason = "quota"
			}
			best = &QuotaCooldown{
				Provider:   provider,
				Until:      rec.Until,
				RemainingS: remS,
				Reason:     reason,
			}
		}
	}
	return best
}

// ClearUnfixableRepairCache clears the negative cache without disturbing a successful result.
func ClearUnfixableRepairCache() {
	// Successful backend calls should not create repair state.
	dir := RepairDir()
	if !isOwnedSafeDir(dir, true) {
		return
	}
	if info, err := os.Lstat(filepath.Join(dir, "last_result.json")); err != nil || !info.Mode().IsRegular() {
		return
	}
	_, _ = ClearRepairLockCacheReport()
}
