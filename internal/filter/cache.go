package filter

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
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
	RawTokens      int    `json:"raw_tokens"`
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

// ComputeResponseCacheKey computes a deterministic SHA-256 key over mode, canonical provider, routing tag, model, effort, prompt, and input.
func ComputeResponseCacheKey(mode, provider, routingTag, model, effort, sanitizedUserContent string) string {
	sum := sha256.Sum256([]byte(
		"v2\x00" + mode + "\x00" + provider + "\x00" + routingTag + "\x00" + model + "\x00" + effort + "\x00" + ActiveSystemPrompt() + "\x00" + sanitizedUserContent,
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
		if !isOwnedSafeDir(cand.Dir, cand.IsTmp) {
			continue
		}
		p := filepath.Join(cand.Dir, key+".json")
		raw, err := readRegularFile(p, 8<<20)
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
		entry.Content = RedactSecrets(entry.Content)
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
	entry.Content = RedactSecrets(entry.Content)
	raw, err := json.Marshal(entry)
	if err != nil {
		return
	}
	for _, cand := range CandidateCacheDirs() {
		if !EnsurePrivateDir(cand.Dir, cand.IsTmp) {
			continue
		}
		target := filepath.Join(cand.Dir, key+".json")
		if err := writePrivateFileAtomic(target, raw); err != nil {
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
		if err != nil || !info.Mode().IsRegular() {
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
