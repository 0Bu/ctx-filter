package filter

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/0Bu/ctx-filter/v3/internal/data"
)

const (
	DefaultRepairLockTTLS      = 600.0
	DefaultRepairUnfixableTTLS = 300.0
	DefaultRepairWaitTimeoutS  = 180.0
	DefaultRepairPollIntervalS = 2.0
)

func ensureSafeRepairDir(stateDir string) error {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return fmt.Errorf(data.Tr("Repair-State-Dir nicht erreichbar (%s): %w", "Repair state dir unreachable (%s): %w"), stateDir, err)
	}
	st, err := os.Lstat(stateDir)
	if err != nil {
		return fmt.Errorf(data.Tr("Repair-State-Dir nicht erreichbar (%s): %w", "Repair state dir unreachable (%s): %w"), stateDir, err)
	}
	if !st.IsDir() || (st.Mode()&os.ModeSymlink) != 0 {
		return fmt.Errorf(data.Tr("Repair-State-Dir ist kein echtes Verzeichnis (Symlink?): %s", "Repair state dir is not a real directory (symlink?): %s"), stateDir)
	}
	if sys, ok := st.Sys().(*syscall.Stat_t); ok && int(sys.Uid) != os.Getuid() {
		return fmt.Errorf(data.Tr("Repair-State-Dir gehört nicht UID %d (gefunden: %d): %s", "Repair state dir not owned by UID %d (found: %d): %s"), os.Getuid(), sys.Uid, stateDir)
	}
	if st.Mode().Perm() != 0o700 {
		if err := os.Chmod(stateDir, 0o700); err != nil {
			return fmt.Errorf(data.Tr("Konnte Rechte 0700 für %s nicht setzen: %w", "Could not set 0700 permissions on %s: %w"), stateDir, err)
		}
	}
	return nil
}

func withRepairStateMutex(fn func(stateDir string) error) error {
	stateDir := RepairDir()
	if err := ensureSafeRepairDir(stateDir); err != nil {
		return err
	}
	mutexPath := filepath.Join(stateDir, "mutex.lock")
	fd, err := syscall.Open(mutexPath, syscall.O_CREAT|syscall.O_RDWR|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return fmt.Errorf(data.Tr("Konnte Mutex-Datei nicht öffnen (%s): %w", "Could not open mutex file (%s): %w"), mutexPath, err)
	}
	defer func() { _ = syscall.Close(fd) }()

	var st syscall.Stat_t
	if err := syscall.Fstat(fd, &st); err != nil {
		return fmt.Errorf(data.Tr("Unsichere Mutex-Datei (%s): %w", "Unsafe mutex file (%s): %w"), mutexPath, err)
	}
	if (st.Mode&syscall.S_IFMT) != syscall.S_IFREG || int(st.Uid) != os.Getuid() {
		return fmt.Errorf(data.Tr("Unsichere Mutex-Datei: %s", "Unsafe mutex file: %s"), mutexPath)
	}
	if err := syscall.Flock(fd, syscall.LOCK_EX); err != nil {
		return fmt.Errorf(data.Tr("Lock auf Mutex-Datei fehlgeschlagen (%s): %w", "Lock on mutex file failed (%s): %w"), mutexPath, err)
	}
	defer func() { _ = syscall.Flock(fd, syscall.LOCK_UN) }()

	return fn(stateDir)
}

func readRepairJSONFile[T any](path string) (*T, bool) {
	st, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false
		}
		return nil, true
	}
	if !st.Mode().IsRegular() {
		return nil, true
	}
	if sys, ok := st.Sys().(*syscall.Stat_t); ok && int(sys.Uid) != os.Getuid() {
		return nil, true
	}
	raw, err := readRegularFile(path, 1<<20)
	if err != nil {
		return nil, true
	}
	var dst T
	if err := json.Unmarshal(raw, &dst); err != nil {
		return nil, true
	}
	return &dst, true
}

func writeRepairJSONAtomic(path string, payload any) error {
	parent := filepath.Dir(path)
	raw, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmpFile, err := os.CreateTemp(parent, ".tmp-*.json")
	if err != nil {
		return err
	}
	tmpPath := tmpFile.Name()
	cleanup := func() {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
	}
	if err := tmpFile.Chmod(0o600); err != nil {
		cleanup()
		return err
	}
	if _, err := tmpFile.Write(raw); err != nil {
		cleanup()
		return err
	}
	if err := tmpFile.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func activeRepairLockOrNil(lockData *data.RepairLock, now float64) *data.RepairLock {
	if lockData == nil || lockData.ExpiresAt <= now {
		return nil
	}
	return lockData
}

func isRepairUnfixableCacheActive(resData *data.RepairResult, now, unfixableTTL float64) (bool, float64) {
	if resData == nil || resData.Status != "unfixable" || unfixableTTL <= 0 {
		return false, 0.0
	}
	age := now - resData.FinishedAt
	if age < unfixableTTL {
		rem := unfixableTTL - age
		if rem < 0 {
			rem = 0
		}
		return true, rem
	}
	return false, 0.0
}

func randomTokenHex(nBytes int) string {
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%x", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}

func nowFloatSeconds() float64 {
	return float64(time.Now().UnixNano()) / 1e9
}

// GetRepairLockStatus returns the current cross-session repair lock and negative-cache status.
func GetRepairLockStatus(unfixableTTL float64) (data.RepairLockStatus, error) {
	if unfixableTTL < 0 {
		unfixableTTL = 0
	}
	var out data.RepairLockStatus
	err := withRepairStateMutex(func(stateDir string) error {
		now := nowFloatSeconds()
		lockData, _ := readRepairJSONFile[data.RepairLock](filepath.Join(stateDir, "lock.json"))
		active := activeRepairLockOrNil(lockData, now)
		resData, _ := readRepairJSONFile[data.RepairResult](filepath.Join(stateDir, "last_result.json"))
		cached, _ := isRepairUnfixableCacheActive(resData, now, unfixableTTL)
		out = data.RepairLockStatus{
			StateDir:             stateDir,
			ActiveLock:           active,
			LastResult:           resData,
			UnfixableCacheActive: cached,
		}
		return nil
	})
	return out, err
}

// ClearRepairLockCacheReport removes only a cached unfixable result under mutex protection.
func ClearRepairLockCacheReport() (data.ClearCacheResult, error) {
	err := withRepairStateMutex(func(stateDir string) error {
		resPath := filepath.Join(stateDir, "last_result.json")
		result, exists := readRepairJSONFile[data.RepairResult](resPath)
		if !exists || (result != nil && result.Status != "unfixable") {
			return nil
		}
		if result == nil {
			return fmt.Errorf("unreadable repair result: %s", resPath)
		}
		if remErr := os.Remove(resPath); remErr != nil && !errors.Is(remErr, os.ErrNotExist) {
			return remErr
		}
		return nil
	})
	if err != nil {
		return data.ClearCacheResult{}, err
	}
	return data.ClearCacheResult{State: "cleared"}, nil
}

func emitRepairJSON(w io.Writer, payload any) {
	b, _ := json.Marshal(payload)
	fmt.Fprintln(w, string(b))
}

func parseRepairStringAndFloatFlags(args []string) (map[string]string, map[string]bool, error) {
	vals := make(map[string]string)
	bools := make(map[string]bool)
	for i := 0; i < len(args); i++ {
		tok := args[i]
		if tok == "--force" || tok == "--force-after-unfixable" {
			bools[tok] = true
			continue
		}
		if strings.HasPrefix(tok, "--") && strings.Contains(tok, "=") {
			parts := strings.SplitN(tok, "=", 2)
			vals[parts[0]] = parts[1]
			continue
		}
		if strings.HasPrefix(tok, "--") {
			if i+1 >= len(args) {
				return nil, nil, fmt.Errorf(data.Tr("Option %s erwartet einen Wert", "Option %s expects a value"), tok)
			}
			vals[tok] = args[i+1]
			i++
			continue
		}
		return nil, nil, fmt.Errorf(data.Tr("Unbekanntes Argument: %s", "Unknown argument: %s"), tok)
	}
	return vals, bools, nil
}

func parsePositiveOrZeroFloat(vals map[string]string, key string, def, minVal float64) (float64, error) {
	raw, ok := vals[key]
	if !ok || strings.TrimSpace(raw) == "" {
		return def, nil
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, fmt.Errorf(data.Tr("Ungültiger Zahlenwert für %s: %q", "Invalid numeric value for %s: %q"), key, raw)
	}
	if v < minVal {
		v = minVal
	}
	return v, nil
}

// RunRepairLockCLI implements `ctx repair-lock <acquire|heartbeat|release|wait|status|clear-cache>`.
func RunRepairLockCLI(rest []string, stdout, stderr io.Writer) int {
	if len(rest) == 0 || rest[0] == "-h" || rest[0] == "--help" || rest[0] == "help" {
		fmt.Fprintln(stdout, "Usage: ctx repair-lock <acquire|heartbeat|release|wait|status|clear-cache> [options]")
		return 0
	}
	sub := rest[0]
	vals, bools, err := parseRepairStringAndFloatFlags(rest[1:])
	if err != nil {
		fmt.Fprintf(stderr, "[ctx] repair-lock: %v\n", err)
		return 2
	}

	switch sub {
	case "acquire":
		owner := strings.TrimSpace(vals["--owner"])
		reason := RedactSecrets(strings.TrimSpace(vals["--reason"]))
		if owner == "" || reason == "" {
			fmt.Fprintln(stderr, data.Tr("[ctx] repair-lock acquire erfordert --owner und --reason", "[ctx] repair-lock acquire requires --owner and --reason"))
			return 2
		}
		ttl, err := parsePositiveOrZeroFloat(vals, "--ttl", DefaultRepairLockTTLS, 1.0)
		if err != nil {
			fmt.Fprintf(stderr, "[ctx] repair-lock: %v\n", err)
			return 2
		}
		unfixTTL, err := parsePositiveOrZeroFloat(vals, "--unfixable-ttl", DefaultRepairUnfixableTTLS, 0.0)
		if err != nil {
			fmt.Fprintf(stderr, "[ctx] repair-lock: %v\n", err)
			return 2
		}
		forceAfterUnfixable := bools["--force-after-unfixable"]
		exitCode := 0
		var ioErr error
		mutexErr := withRepairStateMutex(func(stateDir string) error {
			lockPath := filepath.Join(stateDir, "lock.json")
			resultPath := filepath.Join(stateDir, "last_result.json")
			now := nowFloatSeconds()
			lockData, lockExisted := readRepairJSONFile[data.RepairLock](lockPath)
			if active := activeRepairLockOrNil(lockData, now); active != nil {
				rem := math.Round(math.Max(0.0, active.ExpiresAt-now)*10) / 10
				emitRepairJSON(stdout, map[string]any{
					"state":       "locked",
					"lock":        active,
					"remaining_s": rem,
				})
				exitCode = 10
				return nil
			}
			if !forceAfterUnfixable {
				resData, _ := readRepairJSONFile[data.RepairResult](resultPath)
				if cached, remCache := isRepairUnfixableCacheActive(resData, now, unfixTTL); cached {
					emitRepairJSON(stdout, map[string]any{
						"state":       "cached_unfixable",
						"result":      resData,
						"remaining_s": math.Round(remCache*10) / 10,
					})
					exitCode = 11
					return nil
				}
			}
			token := randomTokenHex(12)
			expiresAt := now + ttl
			startedISO := time.Now().Format(time.RFC3339)
			newLock := data.RepairLock{
				Token:      token,
				Owner:      owner,
				Reason:     reason,
				StartedAt:  now,
				StartedISO: startedISO,
				ExpiresAt:  expiresAt,
				TTLS:       ttl,
			}
			if wErr := writeRepairJSONAtomic(lockPath, newLock); wErr != nil {
				ioErr = wErr
				return nil
			}
			emitRepairJSON(stdout, map[string]any{
				"state":          "acquired",
				"token":          token,
				"owner":          owner,
				"reason":         reason,
				"started_at":     now,
				"expires_at":     expiresAt,
				"stale_replaced": lockExisted,
			})
			exitCode = 0
			return nil
		})
		if mutexErr != nil {
			fmt.Fprintf(stderr, "[ctx] %v\n", mutexErr)
			return 2
		}
		if ioErr != nil {
			fmt.Fprintf(stderr, data.Tr("[ctx] repair-lock I/O Fehler: %v\n", "[ctx] repair-lock I/O error: %v\n"), ioErr)
			return 2
		}
		return exitCode

	case "heartbeat":
		token := vals["--token"]
		if strings.TrimSpace(token) == "" {
			fmt.Fprintln(stderr, data.Tr("[ctx] repair-lock heartbeat erfordert --token", "[ctx] repair-lock heartbeat requires --token"))
			return 2
		}
		ttl, err := parsePositiveOrZeroFloat(vals, "--ttl", DefaultRepairLockTTLS, 1.0)
		if err != nil {
			fmt.Fprintf(stderr, "[ctx] repair-lock: %v\n", err)
			return 2
		}
		exitCode := 0
		var ioErr error
		mutexErr := withRepairStateMutex(func(stateDir string) error {
			lockPath := filepath.Join(stateDir, "lock.json")
			lockData, _ := readRepairJSONFile[data.RepairLock](lockPath)
			if lockData == nil || lockData.Token == "" {
				emitRepairJSON(stdout, map[string]any{"state": "error", "error": data.Tr("Kein aktiver Lock vorhanden", "No active lock present")})
				exitCode = 1
				return nil
			}
			if subtle.ConstantTimeCompare([]byte(lockData.Token), []byte(token)) != 1 {
				emitRepairJSON(stdout, map[string]any{"state": "error", "error": data.Tr("Lock-Token stimmt nicht überein", "Lock token mismatch")})
				exitCode = 1
				return nil
			}
			expiresAt := nowFloatSeconds() + ttl
			lockData.ExpiresAt = expiresAt
			lockData.TTLS = ttl
			if wErr := writeRepairJSONAtomic(lockPath, lockData); wErr != nil {
				ioErr = wErr
				return nil
			}
			emitRepairJSON(stdout, map[string]any{"state": "extended", "token": token, "expires_at": expiresAt})
			return nil
		})
		if mutexErr != nil {
			fmt.Fprintf(stderr, "[ctx] %v\n", mutexErr)
			return 2
		}
		if ioErr != nil {
			fmt.Fprintf(stderr, data.Tr("[ctx] repair-lock I/O Fehler: %v\n", "[ctx] repair-lock I/O error: %v\n"), ioErr)
			return 2
		}
		return exitCode

	case "release":
		status := strings.TrimSpace(vals["--status"])
		if status != "fixed" && status != "unfixable" && status != "aborted" {
			fmt.Fprintln(stderr, data.Tr("[ctx] repair-lock release erfordert --status fixed|unfixable|aborted", "[ctx] repair-lock release requires --status fixed|unfixable|aborted"))
			return 2
		}
		token := vals["--token"]
		force := bools["--force"]
		if !force && strings.TrimSpace(token) == "" {
			emitRepairJSON(stdout, map[string]any{"state": "error", "error": data.Tr("--token oder --force erforderlich", "--token or --force required")})
			return 1
		}
		summary := RedactSecrets(vals["--summary"])
		exitCode := 0
		var ioErr error
		mutexErr := withRepairStateMutex(func(stateDir string) error {
			lockPath := filepath.Join(stateDir, "lock.json")
			resultPath := filepath.Join(stateDir, "last_result.json")
			lockData, lockExisted := readRepairJSONFile[data.RepairLock](lockPath)
			if !force {
				if !lockExisted || lockData == nil {
					emitRepairJSON(stdout, map[string]any{"state": "error", "error": data.Tr("Kein aktiver Lock vorhanden", "No active lock present")})
					exitCode = 1
					return nil
				}
				if subtle.ConstantTimeCompare([]byte(lockData.Token), []byte(token)) != 1 {
					emitRepairJSON(stdout, map[string]any{"state": "error", "error": data.Tr("Lock-Token stimmt nicht überein", "Lock token mismatch")})
					exitCode = 1
					return nil
				}
			}
			tokVal := token
			var owner, reason string
			var startedPtr *float64
			if lockData != nil {
				owner = lockData.Owner
				reason = lockData.Reason
				s := lockData.StartedAt
				startedPtr = &s
				if tokVal == "" {
					tokVal = lockData.Token
				}
			}
			// An aborted session must supersede any previous successful repair.
			resPayload := data.RepairResult{
				Status:      status,
				Summary:     summary,
				Owner:       owner,
				Token:       tokVal,
				Reason:      reason,
				StartedAt:   startedPtr,
				FinishedAt:  nowFloatSeconds(),
				FinishedISO: time.Now().Format(time.RFC3339),
			}
			if wErr := writeRepairJSONAtomic(resultPath, resPayload); wErr != nil {
				ioErr = wErr
				return nil
			}
			if remErr := os.Remove(lockPath); remErr != nil && !errors.Is(remErr, os.ErrNotExist) {
				ioErr = remErr
				return nil
			}
			emitRepairJSON(stdout, map[string]any{"state": "released", "status": status, "summary": summary})
			return nil
		})
		if mutexErr != nil {
			fmt.Fprintf(stderr, "[ctx] %v\n", mutexErr)
			return 2
		}
		if ioErr != nil {
			fmt.Fprintf(stderr, data.Tr("[ctx] repair-lock I/O Fehler: %v\n", "[ctx] repair-lock I/O error: %v\n"), ioErr)
			return 2
		}
		return exitCode

	case "wait":
		timeout, err := parsePositiveOrZeroFloat(vals, "--timeout", DefaultRepairWaitTimeoutS, 0.0)
		if err != nil {
			fmt.Fprintf(stderr, "[ctx] repair-lock: %v\n", err)
			return 2
		}
		poll, err := parsePositiveOrZeroFloat(vals, "--poll", DefaultRepairPollIntervalS, 0.05)
		if err != nil {
			fmt.Fprintf(stderr, "[ctx] repair-lock: %v\n", err)
			return 2
		}
		unfixTTL, err := parsePositiveOrZeroFloat(vals, "--unfixable-ttl", DefaultRepairUnfixableTTLS, 0.0)
		if err != nil {
			fmt.Fprintf(stderr, "[ctx] repair-lock: %v\n", err)
			return 2
		}
		waitStartedAt := nowFloatSeconds()
		deadline := time.Now().Add(time.Duration(timeout * float64(time.Second)))
		for {
			done := false
			exitCode := 0
			var sleepDur time.Duration
			mutexErr := withRepairStateMutex(func(stateDir string) error {
				now := nowFloatSeconds()
				lockData, _ := readRepairJSONFile[data.RepairLock](filepath.Join(stateDir, "lock.json"))
				active := activeRepairLockOrNil(lockData, now)
				if active == nil {
					resData, _ := readRepairJSONFile[data.RepairResult](filepath.Join(stateDir, "last_result.json"))
					if resData != nil && (lockData == nil || lockData.Token == resData.Token) {
						if resData.Status == "fixed" && resData.FinishedAt >= waitStartedAt-120.0 {
							emitRepairJSON(stdout, map[string]any{"state": "fixed", "result": resData})
							done = true
							exitCode = 0
							return nil
						}
						if cached, _ := isRepairUnfixableCacheActive(resData, now, unfixTTL); cached {
							emitRepairJSON(stdout, map[string]any{"state": "unfixable", "result": resData})
							done = true
							exitCode = 11
							return nil
						}
					}
					emitRepairJSON(stdout, map[string]any{"state": "no_result", "last_result": resData})
					done = true
					exitCode = 12
					return nil
				}
				rem := time.Until(deadline)
				if rem <= 0 {
					emitRepairJSON(stdout, map[string]any{"state": "timeout", "lock": active})
					done = true
					exitCode = 13
					return nil
				}
				sleepDur = time.Duration(poll * float64(time.Second))
				if rem < sleepDur {
					sleepDur = rem
				}
				if sleepDur < 50*time.Millisecond {
					sleepDur = 50 * time.Millisecond
				}
				return nil
			})
			if mutexErr != nil {
				fmt.Fprintf(stderr, "[ctx] %v\n", mutexErr)
				return 2
			}
			if done {
				return exitCode
			}
			time.Sleep(sleepDur)
		}

	case "status":
		unfixTTL, err := parsePositiveOrZeroFloat(vals, "--unfixable-ttl", DefaultRepairUnfixableTTLS, 0.0)
		if err != nil {
			fmt.Fprintf(stderr, "[ctx] repair-lock: %v\n", err)
			return 2
		}
		st, err := GetRepairLockStatus(unfixTTL)
		if err != nil {
			fmt.Fprintf(stderr, "[ctx] %v\n", err)
			return 2
		}
		emitRepairJSON(stdout, st)
		return 0

	case "clear-cache":
		res, err := ClearRepairLockCacheReport()
		if err != nil {
			fmt.Fprintf(stderr, "[ctx] %v\n", err)
			return 2
		}
		emitRepairJSON(stdout, res)
		return 0

	default:
		fmt.Fprintf(stderr, data.Tr("[ctx] Unbekannter repair-lock Befehl %q\n", "[ctx] Unknown repair-lock command %q\n"), sub)
		return 2
	}
}
