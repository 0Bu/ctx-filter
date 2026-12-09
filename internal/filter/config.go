package filter

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	Version        = "2.5.0"
	DefaultBackend = "openai"

	DefaultQuotaCooldownS  = 1800.0
	DefaultCacheTTLS       = 1200.0
	MaxCacheEntries        = 128
	DefaultTeeMaxFiles     = 20
	DefaultTeeMaxFileBytes = 2 * 1024 * 1024
	TeeMinArchiveBytes     = 16_384

	FrontierInputPricePerM = 3.00

	OpenAIInputPerM          = 0.10
	OpenAICachedPerM         = 0.01
	OpenAIOutPerM            = 0.50
	OpenAIFlexMultiplier     = 0.5
	DefaultOpenAIServiceTier = "default"

	DeepSeekMissPerM = 0.30
	DeepSeekHitPerM  = 0.006
	DeepSeekOutPerM  = 1.20

	RunPassthroughMaxLines = 120
	RunPassthroughMaxBytes = 6000
	MaxInputBytes          = 450_000

	DefaultAPITimeoutS                     = 90.0
	LargePayloadAPITimeoutS                = 120.0
	DefaultPrimaryWithFallbackTimeoutS     = 60.0
	LargePayloadPrimaryWithFallbackTimeoutS = 90.0
	LargePayloadThresholdBytes             = 65_536
	DefaultRunTimeoutS                     = 900.0
	DefaultHeartbeatIntervalS              = 20.0

	SystemPrompt = `Du bist ein präziser, technischer Vorfilter-Assistent für KI-Coding-Agenten.
Deine Aufgabe ist es, große Logs, Compiler-Ausgaben, Git-Diffs und Entwürfe maximal kompakt zu verdichten, um Kontext-Tokens zu sparen.
Regeln:
- Keine Höflichkeitsfloskeln, keine Einleitung, kein Fazit.
- Nenne bei Logs/Builds exakt: Fehlertyp, Datei:Zeile, Ursache und relevanten Log-Ausschnitt (max. 15-25 Zeilen gesamt).
- Nenne bei Diffs nur die semantischen Änderungen pro Datei und offensichtliche Risiken.
- Antworte technisch präzise auf Deutsch (Code/Fehlermeldungen im Original belassen).`

	UsageText = `Usage: ai-filter [--version] [--backend openai|flex|luna|deepseek] [--no-fallback] [tui|watch [--all] [--interval D] [--limit N] [--no-balance] | stats [--audit [--days N]] [--json [--balance-only] [--limit N]] [--all] [--no-balance] [--no-color|--color] [--drain-spool] [--clear-cooldown [openai|deepseek|all]] [--reset [deepseek|openai|local|all]] | map [<pfad>...] [--max-lines N] | run <cmd...> | read [-q "Frage"] <datei...> | hygiene | log [-q "Frage"] [<datei...>] | diff | commit | ask]` + "\n" +
		`Standard-Backend: openai (gpt-6-luna Standard / Luna) mit automatischem Fallback auf deepseek (deepseek-flash); --backend flex bzw. AI_OPENAI_SERVICE_TIER=flex aktiviert den 50 % Flex-Tarif (Fallback: Luna Standard).`
)

var (
	StatsProviders = []string{"openai", "deepseek", "local"}

	QuotaErrorMarkers = []string{
		"insufficient_quota",
		"credit_balance_exhausted",
		"insufficient_balance",
		"billing_hard_limit_reached",
		"exceeded your current quota",
		"insufficient balance",
		"account balance is insufficient",
	}

	DefaultOpenAIReasoning = map[string]string{
		"run":     "none",
		"log":     "none",
		"diff":    "none",
		"commit":  "none",
		"read":    "none",
		"hygiene": "low",
		"ask":     "low",
	}

	rePrivateKey = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z0-9 ]*PRIVATE KEY-----`)
	reOpenAIKey  = regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{20,}\b`)
	reGitHubTok  = regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9_]{20,}\b`)
	reGitHubPAT  = regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{20,}\b`)
	reGoogleKey  = regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{25,}\b`)
	reAWSKey     = regexp.MustCompile(`\b(AKIA|ASIA)[0-9A-Z]{16}\b`)
	reSlackTok   = regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{10,}\b`)
	reJWT        = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{3,}\b`)
	reURLCreds   = regexp.MustCompile(`(https?://[^:\s/@]+:)[^@\s/]+(@)`)
	reBearer     = regexp.MustCompile(`\bBearer\s+[A-Za-z0-9._-]{20,}\b`)

	reHookGuarded = regexp.MustCompile(
		`(?:^|[\s/])(?:espsecure(?:\.py)?|python3?\s+-m\s+espsecure)\b` +
			`|\bgh\s+(?:\S+\s+)*pr\s+(?:merge|create)\b` +
			`|\bgit\s+(?:\S+\s+)*push\b`,
	)

	loginEnvMu    sync.Mutex
	loginEnvCache map[string]string
	// disableLoginEnvFallback can be set in tests to avoid spawning zsh.
	disableLoginEnvFallback bool
)

// StateDirCandidate represents a candidate state or spool directory.
type StateDirCandidate struct {
	Dir   string
	IsTmp bool
}

// HomeDir returns the user's home directory, honoring $HOME first.
func HomeDir() string {
	if h := strings.TrimSpace(os.Getenv("HOME")); h != "" {
		return h
	}
	return RealPWHome()
}

// RealPWHome returns the OS user's home directory independent of $HOME.
func RealPWHome() string {
	if u, err := user.Current(); err == nil && strings.TrimSpace(u.HomeDir) != "" {
		return u.HomeDir
	}
	if h := strings.TrimSpace(os.Getenv("HOME")); h != "" {
		return h
	}
	return "/"
}

// ExpandHome expands a leading ~ or ~/ using HomeDir().
func ExpandHome(raw string) string {
	if raw == "" {
		return ""
	}
	if raw == "~" {
		return HomeDir()
	}
	if strings.HasPrefix(raw, "~/") {
		return filepath.Join(HomeDir(), raw[2:])
	}
	return raw
}

func getEnvDual(primary, legacy string) string {
	if v := strings.TrimSpace(os.Getenv(primary)); v != "" {
		return v
	}
	return strings.TrimSpace(os.Getenv(legacy))
}

// ConfigRootDir returns the root directory for ai-filter configuration and primary stats.
func ConfigRootDir() string {
	if override := getEnvDual("AI_FILTER_CONFIG_DIR", "AGY_FILTER_CONFIG_DIR"); override != "" {
		return ExpandHome(override)
	}
	return filepath.Join(HomeDir(), ".gemini", "config")
}

// CredsPath returns the path to the YAML credentials fallback file.
func CredsPath() string {
	if override := getEnvDual("AI_FILTER_CREDS_PATH", "AGY_FILTER_CREDS_PATH"); override != "" {
		return ExpandHome(override)
	}
	return filepath.Join(HomeDir(), ".dsh", ".credentials.yaml")
}

// StatsPathFor returns the primary JSONL path for the given provider.
func StatsPathFor(provider string) string {
	root := ConfigRootDir()
	switch provider {
	case "openai":
		return filepath.Join(root, "agy-openai", "stats.jsonl")
	case "local":
		return filepath.Join(root, "agy-filter", "local_stats.jsonl")
	default:
		return filepath.Join(root, "agy-deepseek", "stats.jsonl")
	}
}

// CandidateStateDirs returns ordered state directories (primary + tmp fallback).
func CandidateStateDirs() []StateDirCandidate {
	if override := getEnvDual("AI_FILTER_STATE_DIR", "AGY_FILTER_STATE_DIR"); override != "" {
		return []StateDirCandidate{{Dir: ExpandHome(override), IsTmp: false}}
	}
	home := HomeDir()
	primaryState := filepath.Join(home, ".local", "state", "agy-filter")
	uid := os.Getuid()
	cfgOverride := getEnvDual("AI_FILTER_CONFIG_DIR", "AGY_FILTER_CONFIG_DIR")
	var tmpState string
	if filepath.Clean(home) == filepath.Clean(RealPWHome()) && cfgOverride == "" {
		tmpState = "/tmp/agy-filter-state-" + strconv.Itoa(uid)
	} else {
		sum := sha256.Sum256([]byte(home + ":" + ConfigRootDir()))
		tag := hex.EncodeToString(sum[:])[:12]
		tmpState = "/tmp/agy-filter-state-" + strconv.Itoa(uid) + "-" + tag
	}
	return []StateDirCandidate{
		{Dir: primaryState, IsTmp: false},
		{Dir: tmpState, IsTmp: true},
	}
}

// CandidateSpoolDirs returns ordered spool directories.
func CandidateSpoolDirs() []StateDirCandidate {
	if override := getEnvDual("AI_FILTER_SPOOL_DIR", "AGY_FILTER_SPOOL_DIR"); override != "" {
		return []StateDirCandidate{{Dir: ExpandHome(override), IsTmp: false}}
	}
	cands := CandidateStateDirs()
	out := make([]StateDirCandidate, 0, len(cands))
	for _, c := range cands {
		out = append(out, StateDirCandidate{
			Dir:   filepath.Join(c.Dir, "spool"),
			IsTmp: c.IsTmp,
		})
	}
	return out
}

// CandidateCacheDirs returns ordered local response cache directories.
func CandidateCacheDirs() []StateDirCandidate {
	cands := CandidateStateDirs()
	out := make([]StateDirCandidate, 0, len(cands))
	for _, c := range cands {
		out = append(out, StateDirCandidate{
			Dir:   filepath.Join(c.Dir, "cache"),
			IsTmp: c.IsTmp,
		})
	}
	return out
}

// CandidateTeeDirs returns ordered raw-log tee archive directories.
func CandidateTeeDirs() []StateDirCandidate {
	cands := CandidateStateDirs()
	out := make([]StateDirCandidate, 0, len(cands))
	for _, c := range cands {
		out = append(out, StateDirCandidate{
			Dir:   filepath.Join(c.Dir, "tee"),
			IsTmp: c.IsTmp,
		})
	}
	return out
}

// RepairDir returns the cross-session repair lock directory.
func RepairDir() string {
	if override := getEnvDual("AI_FILTER_REPAIR_DIR", "AGY_FILTER_REPAIR_DIR"); override != "" {
		abs, err := filepath.Abs(ExpandHome(override))
		if err == nil {
			return abs
		}
		return ExpandHome(override)
	}
	return "/tmp/agy-filter-repair-" + strconv.Itoa(os.Getuid())
}

// EnsurePrivateDir ensures dir exists with 0700 permissions and isn't a symlink or foreign-owned.
func EnsurePrivateDir(path string, checkOwner bool) bool {
	if err := os.MkdirAll(path, 0o700); err != nil {
		return false
	}
	st, err := os.Lstat(path)
	if err != nil || !st.IsDir() || (st.Mode()&os.ModeSymlink) != 0 {
		return false
	}
	if checkOwner {
		if sys, ok := st.Sys().(*syscall.Stat_t); ok {
			if int(sys.Uid) != os.Getuid() {
				return false
			}
		}
	}
	if st.Mode().Perm() != 0o700 {
		_ = os.Chmod(path, 0o700)
	}
	return true
}

// isOwnedSafeDir verifies an existing directory is a real directory owned by the current user when checkOwner is true.
func isOwnedSafeDir(path string, checkOwner bool) bool {
	st, err := os.Lstat(path)
	if err != nil || !st.IsDir() || (st.Mode()&os.ModeSymlink) != 0 {
		return false
	}
	if checkOwner {
		if sys, ok := st.Sys().(*syscall.Stat_t); ok {
			if int(sys.Uid) != os.Getuid() {
				return false
			}
		}
	}
	return true
}

// SafeGetcwd returns the current working directory or "/".
func SafeGetcwd() string {
	cwd, err := os.Getwd()
	if err != nil || cwd == "" {
		return "/"
	}
	return cwd
}

// InferCWD resolves the workspace directory from getcwd or hint file paths (walking up for .git).
func InferCWD(hintPaths []string) string {
	cwd := SafeGetcwd()
	if cwd != "" && cwd != "/" {
		return cwd
	}
	for _, rawP := range hintPaths {
		if rawP == "" || strings.HasPrefix(rawP, "-") {
			continue
		}
		ap, err := filepath.Abs(rawP)
		if err != nil {
			ap = rawP
		}
		cur := filepath.Dir(ap)
		if info, err := os.Stat(ap); err == nil && info.IsDir() {
			cur = ap
		}
		probe := cur
		for probe != "" && probe != "/" {
			if _, err := os.Stat(filepath.Join(probe, ".git")); err == nil {
				return probe
			}
			parent := filepath.Dir(probe)
			if parent == probe {
				break
			}
			probe = parent
		}
		if cur != "" && cur != "/" {
			return cur
		}
	}
	if cwd == "" {
		return "/"
	}
	return cwd
}

// RedactSecrets masks obvious API keys, tokens, JWTs, URL credentials, and PEM keys before cloud upload.
func RedactSecrets(text string) string {
	text = rePrivateKey.ReplaceAllString(text, "[REDACTED_PRIVATE_KEY]")
	text = reOpenAIKey.ReplaceAllString(text, "sk-[REDACTED]")
	text = reGitHubTok.ReplaceAllString(text, "ghp_[REDACTED]")
	text = reGitHubPAT.ReplaceAllString(text, "github_pat_[REDACTED]")
	text = reGoogleKey.ReplaceAllString(text, "AIza[REDACTED]")
	text = reAWSKey.ReplaceAllString(text, "${1}[REDACTED]")
	text = reSlackTok.ReplaceAllString(text, "xox-[REDACTED]")
	text = reJWT.ReplaceAllString(text, "[REDACTED_JWT]")
	text = reURLCreds.ReplaceAllString(text, "${1}[REDACTED]${2}")
	text = reBearer.ReplaceAllString(text, "Bearer [REDACTED]")
	return text
}

func loadLoginEnvKeys() map[string]string {
	loginEnvMu.Lock()
	defer loginEnvMu.Unlock()
	if loginEnvCache != nil {
		return loginEnvCache
	}
	loginEnvCache = map[string]string{}
	if disableLoginEnvFallback {
		return loginEnvCache
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(
		ctx,
		"zsh",
		"-lc",
		`printf "%s\n%s" "${OPENAI_API_KEY:-}" "${DEEPSEEK_API_KEY:-}"`,
	)
	out, err := cmd.Output()
	if err != nil {
		return loginEnvCache
	}
	lines := strings.Split(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n")
	if len(lines) >= 1 && strings.TrimSpace(lines[0]) != "" {
		loginEnvCache["OPENAI_API_KEY"] = strings.TrimSpace(lines[0])
	}
	if len(lines) >= 2 && strings.TrimSpace(lines[1]) != "" {
		loginEnvCache["DEEPSEEK_API_KEY"] = strings.TrimSpace(lines[1])
	}
	return loginEnvCache
}

// ResetLoginEnvCache clears the cached login-shell environment keys (primarily for tests).
func ResetLoginEnvCache() {
	loginEnvMu.Lock()
	defer loginEnvMu.Unlock()
	loginEnvCache = nil
}

// GetAPIKey resolves an API key from os.LookupEnv, login shell (~/.zprofile), or ~/.dsh/.credentials.yaml.
func GetAPIKey(envName string) string {
	if val, ok := os.LookupEnv(envName); ok {
		return strings.TrimSpace(val)
	}
	if val := loadLoginEnvKeys()[envName]; val != "" {
		return val
	}
	cpath := CredsPath()
	data, err := os.ReadFile(cpath)
	if err != nil {
		return ""
	}
	pat := regexp.MustCompile(`(?m)^\s*` + regexp.QuoteMeta(envName) + `:\s*["']?([^\s"']+)`)
	if m := pat.FindStringSubmatch(string(data)); len(m) >= 2 {
		return strings.TrimSpace(m[1])
	}
	return ""
}

// IsDeepSeekPeak returns true during DeepSeek Peak hours: Mon-Fri 01:00-04:00 and 06:00-10:00 UTC.
func IsDeepSeekPeak(utcTime time.Time) bool {
	utcTime = utcTime.UTC()
	wd := utcTime.Weekday()
	if wd == time.Saturday || wd == time.Sunday {
		return false
	}
	hr := utcTime.Hour()
	return (hr >= 1 && hr < 4) || (hr >= 6 && hr < 10)
}

// HasExplicitAPITimeoutEnv reports whether AI_FILTER_TIMEOUT_S or AGY_FILTER_TIMEOUT_S sets a positive timeout.
func HasExplicitAPITimeoutEnv() bool {
	if raw := getEnvDual("AI_FILTER_TIMEOUT_S", "AGY_FILTER_TIMEOUT_S"); raw != "" {
		if v, err := strconv.ParseFloat(raw, 64); err == nil && v > 0 {
			return true
		}
	}
	return false
}

// ResolveAPITimeout returns the HTTP timeout for a payload of payloadBytes.
func ResolveAPITimeout(payloadBytes int) time.Duration {
	if raw := getEnvDual("AI_FILTER_TIMEOUT_S", "AGY_FILTER_TIMEOUT_S"); raw != "" {
		if v, err := strconv.ParseFloat(raw, 64); err == nil && v > 0 {
			return time.Duration(v * float64(time.Second))
		}
	}
	if payloadBytes >= LargePayloadThresholdBytes {
		return time.Duration(LargePayloadAPITimeoutS * float64(time.Second))
	}
	return time.Duration(DefaultAPITimeoutS * float64(time.Second))
}

// ResolvePrimaryWithFallbackTimeout returns the primary API attempt timeout when fallback is active.
func ResolvePrimaryWithFallbackTimeout(payloadBytes int) time.Duration {
	if HasExplicitAPITimeoutEnv() {
		return ResolveAPITimeout(payloadBytes)
	}
	if payloadBytes >= LargePayloadThresholdBytes {
		return time.Duration(LargePayloadPrimaryWithFallbackTimeoutS * float64(time.Second))
	}
	return time.Duration(DefaultPrimaryWithFallbackTimeoutS * float64(time.Second))
}

// ResolveRunTimeout returns the hard command timeout for `run` mode (0 disables).
func ResolveRunTimeout() time.Duration {
	if raw := getEnvDual("AI_FILTER_CMD_TIMEOUT_S", "AGY_FILTER_CMD_TIMEOUT_S"); raw != "" {
		if v, err := strconv.ParseFloat(raw, 64); err == nil {
			if v <= 0 {
				return 0
			}
			return time.Duration(v * float64(time.Second))
		}
	}
	return time.Duration(DefaultRunTimeoutS * float64(time.Second))
}

// ResolveHeartbeatInterval returns the stderr progress heartbeat interval (0 disables).
func ResolveHeartbeatInterval() time.Duration {
	if raw := getEnvDual("AI_FILTER_HEARTBEAT_S", "AGY_FILTER_HEARTBEAT_S"); raw != "" {
		if v, err := strconv.ParseFloat(raw, 64); err == nil {
			if v <= 0 {
				return 0
			}
			return time.Duration(v * float64(time.Second))
		}
	}
	return time.Duration(DefaultHeartbeatIntervalS * float64(time.Second))
}

// QuotaCooldownTTL returns the configured quota cooldown duration in seconds.
func QuotaCooldownTTL() float64 {
	raw := getEnvDual("AI_FILTER_QUOTA_COOLDOWN_S", "AGY_FILTER_QUOTA_COOLDOWN_S")
	if raw == "" {
		return DefaultQuotaCooldownS
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return DefaultQuotaCooldownS
	}
	if v < 0 {
		return 0
	}
	return v
}

// ResolveOpenAIEffort resolves the reasoning_effort for OpenAI given the filter mode.
func ResolveOpenAIEffort(mode string) string {
	if envVal := strings.ToLower(getEnvDual("AI_OPENAI_REASONING", "AGY_OPENAI_REASONING")); envVal != "" {
		return envVal
	}
	if eff, ok := DefaultOpenAIReasoning[mode]; ok {
		return eff
	}
	return "low"
}

// ResolveOpenAIServiceTier resolves the OpenAI service_tier setting ("flex", "default", "auto", "priority").
func ResolveOpenAIServiceTier() string {
	raw := strings.ToLower(getEnvDual("AI_OPENAI_SERVICE_TIER", "AGY_OPENAI_SERVICE_TIER"))
	switch raw {
	case "":
		return DefaultOpenAIServiceTier
	case "flex":
		return "flex"
	case "default", "standard", "flat", "off", "none":
		return "default"
	case "auto":
		return "auto"
	case "priority":
		return "priority"
	default:
		return DefaultOpenAIServiceTier
	}
}

// ResolveOpenAIFlexFallback reports whether automatic fallback from flex to default tier is enabled.
func ResolveOpenAIFlexFallback() bool {
	val := strings.ToLower(strings.TrimSpace(getEnvDual("AI_OPENAI_FLEX_FALLBACK", "AGY_OPENAI_FLEX_FALLBACK")))
	switch val {
	case "0", "false", "off", "no":
		return false
	default:
		return true
	}
}

// OpenAIBadgeLabel returns the display badge label for the active OpenAI service tier.
func OpenAIBadgeLabel() string {
	switch ResolveOpenAIServiceTier() {
	case "flex":
		return "FLEX (50%)"
	case "default":
		return "FLAT"
	case "auto":
		return "AUTO"
	case "priority":
		return "PRIORITY"
	default:
		return "FLAT"
	}
}

// ResolveOpenAIModel returns the configured OpenAI model name.
func ResolveOpenAIModel() string {
	if m := getEnvDual("AI_OPENAI_MODEL", "AGY_OPENAI_MODEL"); m != "" {
		return m
	}
	return "gpt-6-luna"
}

// ResolveDeepSeekModel returns the configured DeepSeek model name.
func ResolveDeepSeekModel() string {
	if m := getEnvDual("AI_DEEPSEEK_MODEL", "AGY_DEEPSEEK_MODEL"); m != "" {
		return m
	}
	return "deepseek-flash"
}

// ResolveCacheEnabled reports whether the local SHA-256 response cache is enabled.
func ResolveCacheEnabled() bool {
	val := strings.ToLower(strings.TrimSpace(getEnvDual("AI_FILTER_CACHE", "AGY_FILTER_CACHE")))
	switch val {
	case "0", "false", "off", "no":
		return false
	default:
		return true
	}
}

// ResolveCacheTTL returns the TTL for local response cache entries (0 disables).
func ResolveCacheTTL() time.Duration {
	if raw := getEnvDual("AI_FILTER_CACHE_TTL_S", "AGY_FILTER_CACHE_TTL_S"); raw != "" {
		if v, err := strconv.ParseFloat(raw, 64); err == nil {
			if v <= 0 {
				return 0
			}
			return time.Duration(v * float64(time.Second))
		}
	}
	return time.Duration(DefaultCacheTTLS * float64(time.Second))
}

// ResolveTeeEnabled reports whether raw-log tee archiving is enabled.
func ResolveTeeEnabled() bool {
	val := strings.ToLower(strings.TrimSpace(getEnvDual("AI_FILTER_TEE", "AGY_FILTER_TEE")))
	switch val {
	case "0", "false", "off", "no":
		return false
	default:
		return true
	}
}

// ResolveTeeMaxFiles returns the ringbuffer limit for tee raw-log files (<= 0 disables).
func ResolveTeeMaxFiles() int {
	if raw := strings.TrimSpace(getEnvDual("AI_FILTER_TEE_MAX_FILES", "AGY_FILTER_TEE_MAX_FILES")); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil {
			return v
		}
	}
	return DefaultTeeMaxFiles
}

// SafeErrorStr sanitizes an error message by redacting known secrets and truncating to 240 runes.
func SafeErrorStr(err error, secret string) string {
	if err == nil {
		return ""
	}
	msg := RedactSecrets(err.Error())
	if secret != "" {
		msg = strings.ReplaceAll(msg, secret, "[REDACTED]")
	}
	runes := []rune(msg)
	if len(runes) > 240 {
		return string(runes[:240])
	}
	return msg
}

// IsSensitivePath returns true for files that must never be read or uploaded to cloud backends.
func IsSensitivePath(path string) bool {
	name := strings.ToLower(filepath.Base(path))
	for _, ext := range []string{".pem", ".key", ".p12", ".pfx", ".kdbx", ".env"} {
		if strings.HasSuffix(name, ext) {
			return true
		}
	}
	if strings.HasPrefix(name, ".env.") || strings.Contains(name, "credentials") || name == "sdkconfig.local" {
		return true
	}
	for _, pref := range []string{"id_rsa", "id_ed25519", "id_ecdsa", "wake-capture-"} {
		if strings.HasPrefix(name, pref) {
			return true
		}
	}
	if strings.Contains(name, "nvs") && strings.HasSuffix(name, ".bin") {
		return true
	}
	return false
}

// IsHookGuardedCommand checks whether a `run` command must be executed unwrapped for repo hooks.
func IsHookGuardedCommand(rest []string) bool {
	return reHookGuarded.MatchString(strings.Join(rest, " "))
}
