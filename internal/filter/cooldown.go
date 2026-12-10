package filter

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/0Bu/ctx-filter/internal/data"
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
		Reason:   reason,
	})
	if err != nil {
		return
	}

	for _, cand := range CandidateStateDirs() {
		if !EnsurePrivateDir(cand.Dir, cand.IsTmp) {
			continue
		}
		target := filepath.Join(cand.Dir, "cooldown_"+provider+".json")
		tmpFile := filepath.Join(cand.Dir, fmt.Sprintf(".cooldown_%s.%d.%s.tmp", provider, os.Getpid(), randomHex(3)))
		f, err := os.OpenFile(tmpFile, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			continue
		}
		_, writeErr := f.Write(payload)
		closeErr := f.Close()
		if writeErr != nil || closeErr != nil {
			_ = os.Remove(tmpFile)
			continue
		}
		if err := os.Rename(tmpFile, target); err != nil {
			_ = os.Remove(tmpFile)
			continue
		}
		return
	}
}

// ClearQuotaCooldown removes cooldown files for provider from all candidate state dirs.
func ClearQuotaCooldown(provider string) {
	for _, cand := range CandidateStateDirs() {
		_ = os.Remove(filepath.Join(cand.Dir, "cooldown_"+provider+".json"))
	}
}

// GetQuotaCooldown returns the active cooldown with the latest expiry for provider, or nil.
func GetQuotaCooldown(provider string) *QuotaCooldown {
	if QuotaCooldownTTL() <= 0.0 {
		return nil
	}
	now := float64(time.Now().UnixNano()) / 1e9
	var best *QuotaCooldown
	for _, cand := range CandidateStateDirs() {
		if cand.IsTmp && !isOwnedSafeDir(cand.Dir, true) {
			continue
		}
		p := filepath.Join(cand.Dir, "cooldown_"+provider+".json")
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var rec QuotaCooldown
		if err := json.Unmarshal(raw, &rec); err != nil {
			continue
		}
		if rec.Until <= now {
			_ = os.Remove(p)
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

// ClearUnfixableRepairCache clears any cached "unfixable" result under RepairDir() mutex lock.
func ClearUnfixableRepairCache() {
	repairDir := RepairDir()
	if !isOwnedSafeDir(repairDir, true) {
		return
	}
	resPath := filepath.Join(repairDir, "last_result.json")
	stRes, err := os.Lstat(resPath)
	if err != nil || !stRes.Mode().IsRegular() {
		return
	}
	if sys, ok := stRes.Sys().(*syscall.Stat_t); ok && int(sys.Uid) != os.Getuid() {
		return
	}

	mutexPath := filepath.Join(repairDir, "mutex.lock")
	fd, err := syscall.Open(mutexPath, syscall.O_CREAT|syscall.O_RDWR|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return
	}
	defer func() { _ = syscall.Close(fd) }()

	var stM syscall.Stat_t
	if err := syscall.Fstat(fd, &stM); err != nil {
		return
	}
	if (stM.Mode&syscall.S_IFMT) != syscall.S_IFREG || int(stM.Uid) != os.Getuid() {
		return
	}
	if err := syscall.Flock(fd, syscall.LOCK_EX); err != nil {
		return
	}
	defer func() { _ = syscall.Flock(fd, syscall.LOCK_UN) }()

	stRes2, err := os.Lstat(resPath)
	if err != nil || !stRes2.Mode().IsRegular() {
		return
	}
	if sys, ok := stRes2.Sys().(*syscall.Stat_t); ok && int(sys.Uid) != os.Getuid() {
		return
	}
	raw, err := os.ReadFile(resPath)
	if err != nil {
		return
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return
	}
	if status, _ := payload["status"].(string); status == "unfixable" {
		_ = os.Remove(resPath)
	}
}
