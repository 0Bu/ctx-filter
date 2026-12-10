package filter

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// CacheEntry stores a cached response for identical prefilter inputs.
type CacheEntry struct {
	CreatedAtUnix  int64  `json:"created_at_unix"`
	Mode           string `json:"mode"`
	Provider       string `json:"provider"`
	Backend        string `json:"backend"`
	Content        string `json:"content"`
	FilteredTokens int    `json:"filtered_tokens"`
}

// IsCacheableMode reports whether responses for the given CLI mode may be served from cache.
func IsCacheableMode(mode string) bool {
	switch mode {
	case "run", "read", "diff", "hygiene", "log", "commit":
		return true
	default:
		return false
	}
}

var (
	reEphemeralTempSeg = regexp.MustCompile(`((?:\.\.|/private)?(?:/tmp|/var/folders/[A-Za-z0-9_]+/[A-Za-z0-9_]+/T)/)([A-Za-z0-9._-]+)`)
	reCacheDuration    = regexp.MustCompile(`\b\d+(?:\.\d+)?\s*(?:ms|µs|us|ns|sec)\b|\b\d+\.\d+s\b|\(\d+s\)`)
	reCachePID         = regexp.MustCompile(`(?i)\bpid\s*[:=]\s*\d+\b|\[pid\s+\d+\]`)
)

func classifyRandomTempSuffix(suf string) (hasLower, hasUpper, hasDigit, hasUnderscore, allHex bool) {
	allHex = len(suf) > 0
	for i := 0; i < len(suf); i++ {
		c := suf[i]
		isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
		if !isHex {
			allHex = false
		}
		switch {
		case c >= 'a' && c <= 'z':
			hasLower = true
		case c >= 'A' && c <= 'Z':
			hasUpper = true
		case c >= '0' && c <= '9':
			hasDigit = true
		case c == '_':
			hasUnderscore = true
		}
	}
	return hasLower, hasUpper, hasDigit, hasUnderscore, allHex
}

// NormalizeCacheKeyContent replaces ephemeral mktemp/tempfile path segments so identical passing runs hit cache.
func NormalizeCacheKeyContent(content string) string {
	return reEphemeralTempSeg.ReplaceAllStringFunc(content, func(m string) string {
		sub := reEphemeralTempSeg.FindStringSubmatch(m)
		if len(sub) != 3 {
			return m
		}
		prefix, seg := sub[1], sub[2]

		if strings.HasPrefix(seg, "tmp") {
			suf := seg[3:]
			if len(suf) >= 6 && len(suf) <= 16 {
				hasLower, hasUpper, hasDigit, hasUnderscore, _ := classifyRandomTempSuffix(suf)
				if hasDigit || hasUnderscore || (hasLower && hasUpper) {
					return prefix + "tmp<TMP>"
				}
			}
		}

		if dotIdx := strings.LastIndexByte(seg, '.'); dotIdx > 0 {
			suf := seg[dotIdx+1:]
			if len(suf) >= 6 && len(suf) <= 12 {
				hasLower, hasUpper, hasDigit, hasUnderscore, _ := classifyRandomTempSuffix(suf)
				if (hasLower && hasUpper) || hasUnderscore || (hasDigit && len(suf) >= 8) {
					return prefix + seg[:dotIdx+1] + "<TMP>"
				}
			}
		}

		if dashIdx := strings.LastIndexByte(seg, '-'); dashIdx > 0 {
			suf := seg[dashIdx+1:]
			hasLower, hasUpper, hasDigit, hasUnderscore, allHex := classifyRandomTempSuffix(suf)
			if (allHex && len(suf) >= 16 && len(suf) <= 36) ||
				(len(suf) >= 8 && len(suf) <= 16 && (hasDigit || hasUnderscore || (hasLower && hasUpper))) {
				return prefix + seg[:dashIdx+1] + "<TMP>"
			}
		}

		return m
	})
}

// NormalizeCacheKeyVolatile normalizes timestamps, durations, PIDs, and optionally ephemeral temp paths
// so consecutive identical runs/logs hit the local response cache.
func NormalizeCacheKeyVolatile(content string, normalizeTempPaths bool) string {
	s := content
	if normalizeTempPaths {
		s = NormalizeCacheKeyContent(s)
	}
	s = reNormISO.ReplaceAllString(s, "<TS>")
	s = reNormTime.ReplaceAllString(s, "<TS>")
	s = reCacheDuration.ReplaceAllString(s, "<DUR>")
	s = reCachePID.ReplaceAllString(s, "pid=<PID>")
	return s
}

// ComputeResponseCacheKey computes a deterministic SHA-256 key over mode, canonical provider, routing tag, model, effort, prompt, and input.
func ComputeResponseCacheKey(mode, provider, routingTag, model, effort, sanitizedUserContent string) string {
	sum := sha256.Sum256([]byte(
		"v1\x00" + mode + "\x00" + provider + "\x00" + routingTag + "\x00" + model + "\x00" + effort + "\x00" + SystemPrompt + "\x00" + sanitizedUserContent,
	))
	return hex.EncodeToString(sum[:])
}

// responseCacheKeyForRoute includes the settings for every provider in the fallback route.
func responseCacheKeyForRoute(mode, backend string, allowFallback bool, sanitizedInput string) string {
	openAIModel := ResolveOpenAIModel()
	openAIEffort := ResolveOpenAIEffort(mode)
	openAIRoute := ResolveOpenAIBaseURL()
	routerModel := ResolveOpenRouterModel()
	routerEffort, explicit := ResolveOpenRouterReasoning(mode)
	routerRoute := strings.Join([]string{
		ResolveOpenRouterBaseURL(), OpenRouterRoutingCacheTag(), strconv.FormatBool(explicit),
	}, "\x00")
	if backend == "openrouter" || backend == "or" {
		if allowFallback {
			routerRoute += "\x00openai\x00" + openAIRoute + "\x00" + openAIModel + "\x00" + openAIEffort
		}
		return ComputeResponseCacheKey(mode, "openrouter", routerRoute, routerModel, routerEffort, sanitizedInput)
	}
	if allowFallback {
		openAIRoute += "\x00openrouter\x00" + routerRoute + "\x00" + routerModel + "\x00" + routerEffort
	}
	return ComputeResponseCacheKey(mode, "openai", openAIRoute, openAIModel, openAIEffort, sanitizedInput)
}

// LookupResponseCache looks up a valid, non-expired cache entry by key across candidate cache dirs.
func LookupResponseCache(key string, ttl time.Duration) (*CacheEntry, bool) {
	if key == "" || ttl <= 0 {
		return nil, false
	}
	now := time.Now()
	for _, cand := range CandidateCacheDirs() {
		if cand.IsTmp && !isOwnedSafeDir(cand.Dir, true) {
			continue
		}
		p := filepath.Join(cand.Dir, key+".json")
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var entry CacheEntry
		if err := json.Unmarshal(raw, &entry); err != nil {
			_ = os.Remove(p)
			continue
		}
		if strings.TrimSpace(entry.Content) == "" || entry.CreatedAtUnix <= 0 {
			_ = os.Remove(p)
			continue
		}
		age := now.Sub(time.Unix(entry.CreatedAtUnix, 0))
		if age > ttl {
			_ = os.Remove(p)
			continue
		}
		return &entry, true
	}
	return nil, false
}

// StoreResponseCache writes a response cache entry atomically to the first writable cache dir and prunes old entries.
func StoreResponseCache(key string, entry CacheEntry) {
	if key == "" || strings.TrimSpace(entry.Content) == "" {
		return
	}
	if entry.CreatedAtUnix <= 0 {
		entry.CreatedAtUnix = time.Now().Unix()
	}
	raw, err := json.Marshal(entry)
	if err != nil {
		return
	}
	pid := os.Getpid()
	for _, cand := range CandidateCacheDirs() {
		if !EnsurePrivateDir(cand.Dir, cand.IsTmp) {
			continue
		}
		target := filepath.Join(cand.Dir, key+".json")
		tmp := filepath.Join(cand.Dir, fmt.Sprintf("%s.tmp.%d.%s", key, pid, randomHex(3)))
		if err := os.WriteFile(tmp, raw, 0o600); err != nil {
			_ = os.Remove(tmp)
			continue
		}
		if err := os.Rename(tmp, target); err != nil {
			_ = os.Remove(tmp)
			continue
		}
		pruneCacheDir(cand.Dir, MaxCacheEntries)
		return
	}
}

func pruneCacheDir(dir string, maxEntries int) {
	if maxEntries <= 0 {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type cacheFile struct {
		path    string
		modTime time.Time
	}
	var files []cacheFile
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		name := ent.Name()
		if !strings.HasSuffix(name, ".json") {
			continue
		}
		info, err := ent.Info()
		if err != nil {
			continue
		}
		files = append(files, cacheFile{
			path:    filepath.Join(dir, name),
			modTime: info.ModTime(),
		})
	}
	if len(files) <= maxEntries {
		return
	}
	sort.Slice(files, func(i, j int) bool {
		return files[i].modTime.After(files[j].modTime)
	})
	for _, f := range files[maxEntries:] {
		_ = os.Remove(f.path)
	}
}
