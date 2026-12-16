package data

// Snapshot mirrors the JSON output of `ctx stats --json`.
type Snapshot struct {
	SchemaVersion           int             `json:"schema_version"`
	GeneratedAt             string          `json:"generated_at"`
	GeneratedLocal          string          `json:"generated_local"`
	Date                    string          `json:"date"`
	FrontierPricePerM       float64         `json:"frontier_price_per_m"`
	SavingsEstimated        bool            `json:"savings_estimated"`
	DefaultBackend          string          `json:"default_backend"`
	FallbackEnabled         bool            `json:"fallback_enabled"`
	Badges                  Badges          `json:"badges"`
	Totals                  TotalsSection   `json:"totals"`
	Today                   TodaySection    `json:"today"`
	Last7d                  TotalsSection   `json:"last_7d,omitempty"`
	LocalBreakdown          LocalBreakdown  `json:"local_breakdown"`
	Providers               Providers       `json:"providers"`
	Spool                   SpoolInfo       `json:"spool"`
	Modes                   []ModeStat      `json:"modes"`
	Workspaces              []WorkspaceStat `json:"workspaces"`
	RecentIncludePassDirect bool            `json:"recent_include_pass_direct"`
	RecentHiddenPassDirect  int             `json:"recent_hidden_pass_direct"`
	RecentTotalMatching     int             `json:"recent_total_matching"`
	RecentLimit             int             `json:"recent_limit"`
	Recent                  []CallEntry     `json:"recent"`
}

type Badges struct {
	OpenAI      string `json:"openai"`
	OpenAIModel string `json:"openai_model,omitempty"`
	OpenRouter  string `json:"openrouter"`
	Local       string `json:"local"`
}

type Aggregate struct {
	Calls          int     `json:"calls"`
	RawSum         int64   `json:"raw_sum"`
	FilteredSum    int64   `json:"filtered_sum"`
	PrestripSum    int64   `json:"prestrip_sum"`
	SavedDirect    int64   `json:"saved_direct"`
	PctDirect      float64 `json:"pct_direct"`
	Saved5x        int64   `json:"saved_5x"`
	CostSum        float64 `json:"cost_sum"`
	ElapsedSum     float64 `json:"elapsed_sum"`
	AvgElapsedS    float64 `json:"avg_elapsed_s"`
	FrontierDirect float64 `json:"frontier_direct"`
	Frontier5x     float64 `json:"frontier_5x"`
	NetDirect      float64 `json:"net_direct"`
	Net5x          float64 `json:"net_5x"`
}

type TotalsSection struct {
	All        Aggregate `json:"all"`
	OpenAI     Aggregate `json:"openai"`
	OpenRouter Aggregate `json:"openrouter"`
	DeepSeek   Aggregate `json:"deepseek,omitempty"`
	Local      Aggregate `json:"local"`
}

type TodaySection struct {
	Date       string    `json:"date"`
	All        Aggregate `json:"all"`
	OpenAI     Aggregate `json:"openai"`
	OpenRouter Aggregate `json:"openrouter"`
	DeepSeek   Aggregate `json:"deepseek,omitempty"`
	Local      Aggregate `json:"local"`
}

type LocalBreakdown struct {
	Map                 int   `json:"map"`
	PassStrip           int   `json:"pass_strip"`
	PassDirect          int   `json:"pass_direct"`
	CacheHit            int   `json:"cache_hit"`
	LegacyLocal         int   `json:"legacy_local"`
	LocalSavedTokens    int64 `json:"local_saved_tokens"`
	PrestripTotalTokens int64 `json:"prestrip_total_tokens"`
	PrestripTodayTokens int64 `json:"prestrip_today_tokens"`
}

type Providers struct {
	OpenAI     ProviderStatus `json:"openai"`
	OpenRouter ProviderStatus `json:"openrouter"`
}

type ProviderStatus struct {
	KeyOK          bool      `json:"key_ok"`
	Cooldown       *Cooldown `json:"cooldown"`
	Balance        *Balance  `json:"balance"`
	FrontierDirect float64   `json:"frontier_direct"`
	Frontier5x     float64   `json:"frontier_5x"`
}

type Cooldown struct {
	Provider       string  `json:"provider"`
	Until          float64 `json:"until"`
	RemainingS     float64 `json:"remaining_s"`
	RemainingLabel string  `json:"remaining_label"`
	Reason         string  `json:"reason"`
}

type Balance struct {
	OK         bool    `json:"ok"`
	Mode       string  `json:"mode,omitempty"`
	Currency   string  `json:"currency"`
	Total      *string `json:"total"`
	Limit      *string `json:"limit,omitempty"`
	Usage      *string `json:"usage,omitempty"`
	UsageDaily *string `json:"usage_daily,omitempty"`
	IsFreeTier *bool   `json:"is_free_tier,omitempty"`
	ToppedUp   *string `json:"topped_up,omitempty"`
	Granted    *string `json:"granted,omitempty"`
	FetchedAt  *string `json:"fetched_at"`
	Error      *string `json:"error"`
}

type BalanceOnlyResponse struct {
	GeneratedAt    string  `json:"generated_at"`
	GeneratedLocal string  `json:"generated_local"`
	Balance        Balance `json:"balance"`
}

type SpoolInfo struct {
	Pending    int            `json:"pending"`
	ByProvider map[string]int `json:"by_provider"`
}

type ModeStat struct {
	Mode       string `json:"mode"`
	Total      int    `json:"total"`
	OpenAI     int    `json:"openai"`
	OpenRouter int    `json:"openrouter"`
	DeepSeek   int    `json:"deepseek,omitempty"`
	Local      int    `json:"local"`
}

type WorkspaceStat struct {
	Name        string  `json:"name"`
	Calls       int     `json:"calls"`
	TodayCalls  int     `json:"today_calls"`
	RawSum      int64   `json:"raw_sum"`
	FilteredSum int64   `json:"filtered_sum"`
	SavedDirect int64   `json:"saved_direct"`
	PctDirect   float64 `json:"pct_direct"`
	CostSum     float64 `json:"cost_sum"`
	NetDirect   float64 `json:"net_direct"`
	Net5x       float64 `json:"net_5x"`
	OpenAI      int     `json:"openai"`
	OpenRouter  int     `json:"openrouter"`
	DeepSeek    int     `json:"deepseek,omitempty"`
	Local       int     `json:"local"`
}

type CallEntry struct {
	TS                  string  `json:"ts"`
	TSShort             string  `json:"ts_short"`
	Date                string  `json:"date"`
	Provider            string  `json:"provider"`
	Backend             string  `json:"backend"`
	Mode                string  `json:"mode"`
	CmdSlug             string  `json:"cmd_slug,omitempty"`
	CWD                 string  `json:"cwd"`
	Workspace           string  `json:"workspace"`
	RawTokens           int64   `json:"raw_tokens"`
	FilteredTokens      int64   `json:"filtered_tokens"`
	SavedTokens         int64   `json:"saved_tokens"`
	SavedPct            float64 `json:"saved_pct"`
	PrestripSavedTokens int64   `json:"prestrip_saved_tokens"`
	PromptTokens        int64   `json:"prompt_tokens,omitempty"`
	CompletionTokens    int64   `json:"completion_tokens,omitempty"`
	ReasoningTokens     int64   `json:"reasoning_tokens,omitempty"`
	CacheHitTokens      int64   `json:"cache_hit_tokens,omitempty"`
	ElapsedS            float64 `json:"elapsed_s"`
	Tier                string  `json:"tier"`
	CostUSD             float64 `json:"cost_usd"`
	FromSpool           bool    `json:"from_spool"`
}

// RepairLockStatus mirrors the JSON output of `ctx repair-lock status`.
type RepairLockStatus struct {
	StateDir             string        `json:"state_dir"`
	ActiveLock           *RepairLock   `json:"active_lock"`
	LastResult           *RepairResult `json:"last_result"`
	UnfixableCacheActive bool          `json:"unfixable_cache_active"`
}

type RepairLock struct {
	Token      string  `json:"token"`
	Owner      string  `json:"owner"`
	Reason     string  `json:"reason"`
	StartedAt  float64 `json:"started_at"`
	StartedISO string  `json:"started_iso"`
	ExpiresAt  float64 `json:"expires_at"`
	TTLS       float64 `json:"ttl_s"`
}

type RepairResult struct {
	Status      string   `json:"status"`
	Summary     string   `json:"summary"`
	Owner       string   `json:"owner"`
	Token       string   `json:"token"`
	Reason      string   `json:"reason"`
	StartedAt   *float64 `json:"started_at"`
	FinishedAt  float64  `json:"finished_at"`
	FinishedISO string   `json:"finished_iso"`
}

type DrainResult struct {
	OK           bool    `json:"ok"`
	Drained      int     `json:"drained"`
	SpoolPending int     `json:"spool_pending"`
	Error        *string `json:"error"`
}

type ClearCooldownResult struct {
	OK        bool                 `json:"ok"`
	Cleared   string               `json:"cleared"`
	Cooldowns map[string]*Cooldown `json:"cooldowns"`
	Error     *string              `json:"error"`
}

type ClearCacheResult struct {
	State string `json:"state"`
}

// AgentUsagePattern counts occurrences of a sanitized pattern category.
type AgentUsagePattern struct {
	Pattern string `json:"pattern"`
	Count   int    `json:"count"`
}

// AgentUsageAudit summarizes 24h agent compliance with AGENTS.md filter rules.
type AgentUsageAudit struct {
	Readable                   bool                `json:"readable"`
	UnreadablePath             string              `json:"unreadable_path,omitempty"`
	WindowHours                int                 `json:"window_hours"`
	SessionsScanned            int                 `json:"sessions_scanned"`
	SessionsUsingFilter        int                 `json:"sessions_using_filter"`
	TotalRunCommands           int                 `json:"total_run_commands"`
	FilterInvocations          int                 `json:"filter_invocations"`
	FilterByMode               map[string]int      `json:"filter_by_mode"`
	FlexInvocations            int                 `json:"flex_invocations"`
	LegacyNameCalls            int                 `json:"legacy_name_calls"`
	LegacyPatterns             []AgentUsagePattern `json:"legacy_patterns"`
	RedundantBackendFlags      int                 `json:"redundant_backend_flags"`
	UnwrappedHeavyCommands     int                 `json:"unwrapped_heavy_commands"`
	UnwrappedHeavyPatterns     []AgentUsagePattern `json:"unwrapped_heavy_patterns"`
	HookGuardViolations        int                 `json:"hook_guard_violations"`
	TotalReadFileCalls         int                 `json:"total_read_file_calls"`
	LargeReadFileCalls         int                 `json:"large_read_file_calls"`
	LargeReadCategories        []AgentUsagePattern `json:"large_read_categories"`
	TeeEmitted                 int                 `json:"tee_emitted"`
	TeeOpenedByAgent           int                 `json:"tee_opened_by_agent"`
	TeeIgnoredReruns           int                 `json:"tee_ignored_reruns"`
	SubagentInvocations        int                 `json:"subagent_invocations"`
	ResearchNonFlashSub        int                 `json:"research_non_flash_subagents"`
	ResearchNonFlashCategories []AgentUsagePattern `json:"research_non_flash_categories"`
	FilterFailureEvents        int                 `json:"filter_failure_events"`
	RepairLockCalls            int                 `json:"repair_lock_calls"`
	CoachingSignals            []string            `json:"coaching_signals"`
}

// AuditDayStat holds aggregated metrics for a single calendar date.
type AuditDayStat struct {
	Date                string  `json:"date"`
	Calls               int     `json:"calls"`
	CloudCalls          int     `json:"cloud_calls"`
	LocalCalls          int     `json:"local_calls"`
	PassDirectCalls     int     `json:"pass_direct_calls"`
	CacheHits           int     `json:"cache_hits"`
	PassStrip           int     `json:"pass_strip"`
	RawTokens           int64   `json:"raw_tokens"`
	FilteredTokens      int64   `json:"filtered_tokens"`
	SavedTokens         int64   `json:"saved_tokens"`
	SavedPct            float64 `json:"saved_pct"`
	PrestripSavedTokens int64   `json:"prestrip_saved_tokens"`
	CostUSD             float64 `json:"cost_usd"`
	AvgElapsedS         float64 `json:"avg_elapsed_s"`
	P90ElapsedS         float64 `json:"p90_elapsed_s"`
}

// AuditSlugStat holds aggregated cost/token/latency stats grouped by command slug or mode.
type AuditSlugStat struct {
	Key                 string  `json:"key"`
	Mode                string  `json:"mode"`
	CmdSlug             string  `json:"cmd_slug,omitempty"`
	Calls               int     `json:"calls"`
	CloudCalls          int     `json:"cloud_calls"`
	CacheHits           int     `json:"cache_hits"`
	PassStrip           int     `json:"pass_strip"`
	RawTokens           int64   `json:"raw_tokens"`
	FilteredTokens      int64   `json:"filtered_tokens"`
	SavedPct            float64 `json:"saved_pct"`
	PrestripSavedTokens int64   `json:"prestrip_saved_tokens"`
	CostUSD             float64 `json:"cost_usd"`
	AvgElapsedS         float64 `json:"avg_elapsed_s"`
	P90ElapsedS         float64 `json:"p90_elapsed_s"`
}

// AuditOutlier describes a single anomalous cloud call in the audit window.
type AuditOutlier struct {
	TS                 string  `json:"ts"`
	Workspace          string  `json:"workspace"`
	Provider           string  `json:"provider"`
	Backend            string  `json:"backend"`
	Tier               string  `json:"tier"`
	Mode               string  `json:"mode"`
	CmdSlug            string  `json:"cmd_slug,omitempty"`
	RawTokens          int64   `json:"raw_tokens"`
	PostPrestripTokens int64   `json:"post_prestrip_tokens"`
	FilteredTokens     int64   `json:"filtered_tokens"`
	SavedPct           float64 `json:"saved_pct"`
	ElapsedS           float64 `json:"elapsed_s"`
	CostUSD            float64 `json:"cost_usd"`
	PayloadScope       string  `json:"payload_scope,omitempty"`
}

// AuditTeeFile describes an archived raw-log file in a candidate tee directory.
type AuditTeeFile struct {
	Path      string `json:"path"`
	Name      string `json:"name"`
	SizeBytes int64  `json:"size_bytes"`
	ModTime   string `json:"mod_time"`
}

// AuditSummary holds rolled-up KPIs across a time window.
type AuditSummary struct {
	Calls                 int     `json:"calls"`
	NonPassDirectCalls    int     `json:"non_pass_direct_calls"`
	CloudCalls            int     `json:"cloud_calls"`
	OpenAICalls           int     `json:"openai_calls"`
	OpenRouterCalls       int     `json:"openrouter_calls"`
	DeepSeekCalls         int     `json:"deepseek_calls,omitempty"`
	LocalCalls            int     `json:"local_calls"`
	PassDirectCalls       int     `json:"pass_direct_calls"`
	CacheHits             int     `json:"cache_hits"`
	PassStrip             int     `json:"pass_strip"`
	CacheHitPct           float64 `json:"cache_hit_pct"`
	PassStripPct          float64 `json:"pass_strip_pct"`
	RawTokens             int64   `json:"raw_tokens"`
	FilteredTokens        int64   `json:"filtered_tokens"`
	SavedTokens           int64   `json:"saved_tokens"`
	SavedPct              float64 `json:"saved_pct"`
	PrestripSavedTokens   int64   `json:"prestrip_saved_tokens"`
	CostUSD               float64 `json:"cost_usd"`
	AvgElapsedS           float64 `json:"avg_elapsed_s"`
	P90ElapsedS           float64 `json:"p90_elapsed_s"`
	CloudAvgElapsedS      float64 `json:"cloud_avg_elapsed_s"`
	CloudP90ElapsedS      float64 `json:"cloud_p90_elapsed_s"`
	OpenAIAvgElapsedS     float64 `json:"openai_avg_elapsed_s"`
	OpenAIP90ElapsedS     float64 `json:"openai_p90_elapsed_s"`
	OpenAIStdCalls        int     `json:"openai_std_calls,omitempty"`
	OpenAIStdAvgElapsedS  float64 `json:"openai_std_avg_elapsed_s,omitempty"`
	OpenAIStdP90ElapsedS  float64 `json:"openai_std_p90_elapsed_s,omitempty"`
	OpenAIFlexCalls       int     `json:"openai_flex_calls,omitempty"`
	OpenAIFlexAvgElapsedS float64 `json:"openai_flex_avg_elapsed_s,omitempty"`
	OpenAIFlexP90ElapsedS float64 `json:"openai_flex_p90_elapsed_s,omitempty"`
}

// AuditAnomalies lists anomalies detected in the rolling 24h window.
type AuditAnomalies struct {
	LargePayloads      []AuditOutlier `json:"large_payloads"`
	LargeUnprestripped []AuditOutlier `json:"large_unprestripped"`
	LowSavings         []AuditOutlier `json:"low_savings"`
	SlowCalls          []AuditOutlier `json:"slow_calls"`
	DuplicateSuspects  int            `json:"duplicate_suspects"`
}

// AuditReport is the read-only audit payload produced by `ctx stats --audit`.
type AuditReport struct {
	SchemaVersion   int                  `json:"schema_version"`
	GeneratedAt     string               `json:"generated_at"`
	GeneratedLocal  string               `json:"generated_local"`
	WindowDays      int                  `json:"window_days"`
	FromDate        string               `json:"from_date"`
	ToDate          string               `json:"to_date"`
	DefaultBackend  string               `json:"default_backend"`
	OpenAIBadge     string               `json:"openai_badge"`
	StatsReadable   bool                 `json:"stats_readable"`
	UnreadablePaths []string             `json:"unreadable_paths"`
	Last24h         AuditSummary         `json:"last_24h"`
	WindowTotal     AuditSummary         `json:"window_total"`
	Daily           []AuditDayStat       `json:"daily"`
	TopByCost       []AuditSlugStat      `json:"top_by_cost"`
	Anomalies24h    AuditAnomalies       `json:"anomalies_24h"`
	AgentUsage      AgentUsageAudit      `json:"agent_usage"`
	TeeFiles        []AuditTeeFile       `json:"tee_files"`
	Spool           SpoolInfo            `json:"spool"`
	Cooldowns       map[string]*Cooldown `json:"cooldowns"`
}
