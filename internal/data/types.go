package data

// Snapshot mirrors the JSON output of `agy-filter stats --json`.
type Snapshot struct {
	SchemaVersion           int             `json:"schema_version"`
	GeneratedAt             string          `json:"generated_at"`
	GeneratedLocal          string          `json:"generated_local"`
	Date                    string          `json:"date"`
	FrontierPricePerM       float64         `json:"frontier_price_per_m"`
	DefaultBackend          string          `json:"default_backend"`
	FallbackEnabled         bool            `json:"fallback_enabled"`
	Badges                  Badges          `json:"badges"`
	Totals                  TotalsSection   `json:"totals"`
	Today                   TodaySection    `json:"today"`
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
	OpenAI        string `json:"openai"`
	DeepSeekPeak  bool   `json:"deepseek_peak"`
	DeepSeekLabel string `json:"deepseek_label"`
	Local         string `json:"local"`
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
	All      Aggregate `json:"all"`
	OpenAI   Aggregate `json:"openai"`
	DeepSeek Aggregate `json:"deepseek"`
	Local    Aggregate `json:"local"`
}

type TodaySection struct {
	Date     string    `json:"date"`
	All      Aggregate `json:"all"`
	OpenAI   Aggregate `json:"openai"`
	DeepSeek Aggregate `json:"deepseek"`
	Local    Aggregate `json:"local"`
}

type LocalBreakdown struct {
	Map                 int   `json:"map"`
	PassStrip           int   `json:"pass_strip"`
	PassDirect          int   `json:"pass_direct"`
	LegacyLocal         int   `json:"legacy_local"`
	LocalSavedTokens    int64 `json:"local_saved_tokens"`
	PrestripTotalTokens int64 `json:"prestrip_total_tokens"`
	PrestripTodayTokens int64 `json:"prestrip_today_tokens"`
}

type Providers struct {
	OpenAI   ProviderStatus `json:"openai"`
	DeepSeek ProviderStatus `json:"deepseek"`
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
	OK        bool    `json:"ok"`
	Currency  string  `json:"currency"`
	Total     *string `json:"total"`
	ToppedUp  *string `json:"topped_up"`
	Granted   *string `json:"granted"`
	FetchedAt *string `json:"fetched_at"`
	Error     *string `json:"error"`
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
	Mode     string `json:"mode"`
	Total    int    `json:"total"`
	OpenAI   int    `json:"openai"`
	DeepSeek int    `json:"deepseek"`
	Local    int    `json:"local"`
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
	Net5x       float64 `json:"net_5x"`
	OpenAI      int     `json:"openai"`
	DeepSeek    int     `json:"deepseek"`
	Local       int     `json:"local"`
}

type CallEntry struct {
	TS                  string  `json:"ts"`
	TSShort             string  `json:"ts_short"`
	Date                string  `json:"date"`
	Provider            string  `json:"provider"`
	Backend             string  `json:"backend"`
	Mode                string  `json:"mode"`
	CWD                 string  `json:"cwd"`
	Workspace           string  `json:"workspace"`
	RawTokens           int64   `json:"raw_tokens"`
	FilteredTokens      int64   `json:"filtered_tokens"`
	SavedTokens         int64   `json:"saved_tokens"`
	SavedPct            float64 `json:"saved_pct"`
	PrestripSavedTokens int64   `json:"prestrip_saved_tokens"`
	ElapsedS            float64 `json:"elapsed_s"`
	Tier                string  `json:"tier"`
	CostUSD             float64 `json:"cost_usd"`
	FromSpool           bool    `json:"from_spool"`
}

// RepairLockStatus mirrors the JSON output of `agy-filter-repair-lock status`.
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
