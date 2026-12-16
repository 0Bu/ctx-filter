package filter

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/0Bu/ctx-filter/v3/internal/data"
)

var (
	reWhitespace         = regexp.MustCompile(`\s+`)
	httpTransport        http.RoundTripper
	defaultTransportOnce sync.Once
	defaultTransport     http.RoundTripper
)

// loadPEMRootCAs loads standard PEM root certificates directly in pure Go so macOS
// sandboxed invocations do not fail on Security.framework / trustd Mach IPC (OSStatus -26276).
func loadPEMRootCAs() *x509.CertPool {
	var candidates []string
	if custom := strings.TrimSpace(os.Getenv("SSL_CERT_FILE")); custom != "" {
		candidates = append(candidates, custom)
	}
	candidates = append(candidates,
		"/etc/ssl/cert.pem",
		"/opt/homebrew/etc/ca-certificates/cert.pem",
		"/etc/ssl/certs/ca-certificates.crt",
	)
	for _, p := range candidates {
		pemData, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		pool := x509.NewCertPool()
		if pool.AppendCertsFromPEM(pemData) {
			return pool
		}
	}
	return nil
}

func getDefaultHTTPTransport() http.RoundTripper {
	defaultTransportOnce.Do(func() {
		base, ok := http.DefaultTransport.(*http.Transport)
		if !ok {
			defaultTransport = http.DefaultTransport
			return
		}
		tr := base.Clone()
		if pool := loadPEMRootCAs(); pool != nil {
			tr.TLSClientConfig = &tls.Config{
				MinVersion: tls.VersionTLS12,
				RootCAs:    pool,
			}
		}
		defaultTransport = tr
	})
	return defaultTransport
}

func newHTTPClient(timeout time.Duration) *http.Client {
	tr := httpTransport
	if tr == nil {
		tr = getDefaultHTTPTransport()
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: tr,
	}
}

// BackendHTTPError carries the HTTP status code and response body for quota/cooldown classification.
type BackendHTTPError struct {
	StatusCode  int
	ErrBody     string
	RetryAfterS *float64
}

func (e *BackendHTTPError) Error() string {
	compact := RedactSecrets(strings.TrimSpace(reWhitespace.ReplaceAllString(e.ErrBody, " ")))
	runes := []rune(compact)
	if len(runes) > 320 {
		compact = string(runes[:320])
	}
	return fmt.Sprintf("HTTP %d: %s", e.StatusCode, compact)
}

// EmptyResponseError is returned when the model returns an empty or malformed response.
type EmptyResponseError struct {
	Msg string
}

func (e *EmptyResponseError) Error() string {
	return e.Msg
}

// CallResult stores the filtered output and token/cost accounting for a single backend call.
type CallResult struct {
	Provider         string
	Content          string
	Backend          string
	Tier             string
	CmdSlug          string
	ElapsedS         float64
	RawTokens        int
	FilteredTokens   int
	PromptTokens     int
	CompletionTokens int
	ReasoningTokens  int
	CacheHitTokens   int
	CostUSD          float64
	Queried          bool
	PrestripApplied  bool
}

// ParseRetryAfter parses an HTTP Retry-After numeric header clamped to [0, 30] seconds.
func ParseRetryAfter(headers http.Header) *float64 {
	if headers == nil {
		return nil
	}
	raw := headers.Get("Retry-After")
	if raw == "" {
		return nil
	}
	val, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil || math.IsNaN(val) || math.IsInf(val, 0) || val < 0.0 {
		return nil
	}
	if val > 30.0 {
		val = 30.0
	}
	return &val
}

// IsQuotaExhaustedError detects HTTP 402 or HTTP 429 quota/balance exhaustion errors.
func IsQuotaExhaustedError(err error) (bool, string) {
	var httpErr *BackendHTTPError
	if !errors.As(err, &httpErr) {
		return false, ""
	}
	if httpErr.StatusCode == http.StatusPaymentRequired {
		return true, "http_402_insufficient_balance"
	}
	if httpErr.StatusCode == http.StatusTooManyRequests {
		bodyLow := strings.ToLower(httpErr.ErrBody)
		for _, marker := range QuotaErrorMarkers {
			if strings.Contains(bodyLow, marker) {
				return true, strings.ReplaceAll(marker, " ", "_")
			}
		}
	}
	return false, ""
}

func strPtr(s string) *string {
	v := s
	return &v
}

func openRouterHeaders() map[string]string {
	return map[string]string{
		"HTTP-Referer": OpenRouterHTTPReferer,
		"X-Title":      OpenRouterAppTitle,
	}
}

func formatBalanceUSD(v float64) string {
	return fmt.Sprintf("%.2f", v)
}

func formatUsageUSD(v float64) string {
	if v > 0 && v < 0.1 {
		return fmt.Sprintf("%.4f", v)
	}
	return fmt.Sprintf("%.2f", v)
}

func fetchOpenRouterJSON(ctx context.Context, url, key string, timeout time.Duration, dst any) (int, error) {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(cctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Accept", "application/json")
	for hk, hv := range openRouterHeaders() {
		req.Header.Set(hk, hv)
	}

	client := newHTTPClient(timeout)
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return resp.StatusCode, fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return resp.StatusCode, err
	}
	if err := json.Unmarshal(body, dst); err != nil {
		return resp.StatusCode, err
	}
	return resp.StatusCode, nil
}

// FetchOpenRouterBalanceDetailed fetches OpenRouter credits (if OPENROUTER_MANAGEMENT_KEY is set)
// or key limit/usage via GET /api/v1/key.
func FetchOpenRouterBalanceDetailed(ctx context.Context, timeout time.Duration) data.Balance {
	if timeout <= 0 {
		timeout = 4 * time.Second
	}
	nowStr := time.Now().Format("15:04:05")
	baseURL := ResolveOpenRouterBaseURL()

	if mgmtKey := GetAPIKey("OPENROUTER_MANAGEMENT_KEY"); mgmtKey != "" {
		var parsed struct {
			Data *struct {
				TotalCredits float64 `json:"total_credits"`
				TotalUsage   float64 `json:"total_usage"`
			} `json:"data"`
		}
		if _, err := fetchOpenRouterJSON(ctx, baseURL+"/credits", mgmtKey, timeout, &parsed); err != nil {
			return data.Balance{
				OK:        false,
				Mode:      "credits",
				Currency:  "USD",
				FetchedAt: strPtr(nowStr),
				Error:     strPtr(SafeErrorStr(err, mgmtKey)),
			}
		}
		if parsed.Data == nil {
			return data.Balance{
				OK:        false,
				Mode:      "credits",
				Currency:  "USD",
				FetchedAt: strPtr(nowStr),
				Error:     strPtr("Keine Credits-Daten in Antwort"),
			}
		}
		rem := parsed.Data.TotalCredits - parsed.Data.TotalUsage
		if rem < 0 {
			rem = 0
		}
		return data.Balance{
			OK:        true,
			Mode:      "credits",
			Currency:  "USD",
			Total:     strPtr(formatBalanceUSD(rem)),
			Limit:     strPtr(formatBalanceUSD(parsed.Data.TotalCredits)),
			Usage:     strPtr(formatUsageUSD(parsed.Data.TotalUsage)),
			FetchedAt: strPtr(nowStr),
			Error:     nil,
		}
	}

	key := GetAPIKey("OPENROUTER_API_KEY")
	if key == "" {
		return data.Balance{
			OK:       false,
			Currency: "USD",
			Error:    strPtr(data.Tr("Kein OPENROUTER_API_KEY gefunden", "OPENROUTER_API_KEY not found")),
		}
	}

	var parsed struct {
		Data *struct {
			Limit          *float64 `json:"limit"`
			LimitRemaining *float64 `json:"limit_remaining"`
			Usage          float64  `json:"usage"`
			UsageDaily     float64  `json:"usage_daily"`
			IsFreeTier     *bool    `json:"is_free_tier"`
		} `json:"data"`
	}
	if _, err := fetchOpenRouterJSON(ctx, baseURL+"/key", key, timeout, &parsed); err != nil {
		return data.Balance{
			OK:        false,
			Currency:  "USD",
			FetchedAt: strPtr(nowStr),
			Error:     strPtr(SafeErrorStr(err, key)),
		}
	}
	if parsed.Data == nil {
		return data.Balance{
			OK:        false,
			Currency:  "USD",
			FetchedAt: strPtr(nowStr),
			Error:     strPtr("Keine Key-Daten in Antwort"),
		}
	}

	var limitPtr *string
	if parsed.Data.Limit != nil {
		limitPtr = strPtr(formatBalanceUSD(*parsed.Data.Limit))
	}
	usagePtr := strPtr(formatUsageUSD(parsed.Data.Usage))
	usageDailyPtr := strPtr(formatUsageUSD(parsed.Data.UsageDaily))

	if parsed.Data.LimitRemaining != nil {
		rem := *parsed.Data.LimitRemaining
		if rem < 0 {
			rem = 0
		}
		return data.Balance{
			OK:         true,
			Mode:       "key_limit",
			Currency:   "USD",
			Total:      strPtr(formatBalanceUSD(rem)),
			Limit:      limitPtr,
			Usage:      usagePtr,
			UsageDaily: usageDailyPtr,
			IsFreeTier: parsed.Data.IsFreeTier,
			FetchedAt:  strPtr(nowStr),
			Error:      nil,
		}
	}

	return data.Balance{
		OK:         true,
		Mode:       "key_usage",
		Currency:   "USD",
		Total:      nil,
		Limit:      limitPtr,
		Usage:      usagePtr,
		UsageDaily: usageDailyPtr,
		IsFreeTier: parsed.Data.IsFreeTier,
		FetchedAt:  strPtr(nowStr),
		Error:      nil,
	}
}

// FetchOpenRouterBalance fetches OpenRouter balance/usage once, returning nil on error.
func FetchOpenRouterBalance(ctx context.Context, timeout time.Duration) *data.Balance {
	res := FetchOpenRouterBalanceDetailed(ctx, timeout)
	if !res.OK {
		return nil
	}
	return &res
}

type chatCompletionResponse struct {
	Model       string `json:"model"`
	Provider    string `json:"provider"`
	ServiceTier string `json:"service_tier"`
	Choices     []struct {
		FinishReason string `json:"finish_reason"`
		Message      *struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens     int      `json:"prompt_tokens"`
		CompletionTokens int      `json:"completion_tokens"`
		Cost             *float64 `json:"cost"`
		CostDetails      *struct {
			UpstreamInferenceCost *float64 `json:"upstream_inference_cost"`
		} `json:"cost_details"`
		PromptCacheHitTokens   int  `json:"prompt_cache_hit_tokens"`
		PromptCacheMissTokens  *int `json:"prompt_cache_miss_tokens"`
		CompletionTokensDetail *struct {
			ReasoningTokens int `json:"reasoning_tokens"`
		} `json:"completion_tokens_details"`
		PromptTokensDetails *struct {
			CachedTokens int `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
	} `json:"usage"`
}

func extractChoiceContent(dataResp chatCompletionResponse) (string, error) {
	if len(dataResp.Choices) == 0 {
		return "", &EmptyResponseError{Msg: data.Tr("Ungültige Modellantwort (choices fehlen)", "Invalid model response (missing choices)")}
	}
	if reason := dataResp.Choices[0].FinishReason; reason != "" && reason != "stop" {
		return "", &EmptyResponseError{Msg: data.Tr("Unvollständige Modellantwort", "Incomplete model response")}
	}
	msg := dataResp.Choices[0].Message
	if msg == nil {
		return "", &EmptyResponseError{Msg: data.Tr("Ungültige Modellantwort (message fehlen)", "Invalid model response (missing message)")}
	}
	content := strings.TrimSpace(msg.Content)
	if content == "" {
		return "", &EmptyResponseError{Msg: data.Tr("Leere Modellantwort", "Empty model response")}
	}
	return RedactSecrets(content), nil
}

func doChatCompletion(ctx context.Context, url, key string, payload []byte) (chatCompletionResponse, error) {
	return doChatCompletionWithHeaders(ctx, url, key, payload, nil)
}

func doChatCompletionWithHeaders(ctx context.Context, url, key string, payload []byte, extraHeaders map[string]string) (chatCompletionResponse, error) {
	timeout := ResolveAPITimeout(len(payload))
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(cctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return chatCompletionResponse{}, err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	for hk, hv := range extraHeaders {
		req.Header.Set(hk, hv)
	}

	client := newHTTPClient(timeout)
	resp, err := client.Do(req)
	if err != nil {
		return chatCompletionResponse{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		msg := string(errBody)
		if key != "" {
			msg = strings.ReplaceAll(msg, key, "[REDACTED]")
		}
		return chatCompletionResponse{}, &BackendHTTPError{
			StatusCode:  resp.StatusCode,
			ErrBody:     RedactSecrets(msg),
			RetryAfterS: ParseRetryAfter(resp.Header),
		}
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return chatCompletionResponse{}, err
	}
	var parsed chatCompletionResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return chatCompletionResponse{}, &EmptyResponseError{Msg: data.Tr("Ungültige Modellantwort (JSON-Fehler)", "Invalid model response (JSON error)")}
	}
	return parsed, nil
}

func shouldFallbackFromFlex(err error) bool {
	if err == nil {
		return false
	}
	if isQ, _ := IsQuotaExhaustedError(err); isQ {
		return false
	}
	var httpErr *BackendHTTPError
	if !errors.As(err, &httpErr) {
		return false
	}
	switch httpErr.StatusCode {
	case http.StatusTooManyRequests, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	case http.StatusBadRequest:
		low := strings.ToLower(httpErr.ErrBody)
		return strings.Contains(low, "service_tier") || strings.Contains(low, "flex")
	default:
		return false
	}
}

func formatOpenAITier(serviceTier, effort string) string {
	var prefix string
	switch strings.ToLower(strings.TrimSpace(serviceTier)) {
	case "flex":
		prefix = "flex"
	case "auto":
		prefix = "auto"
	case "priority":
		prefix = "prio"
	case "", "default", "scale":
		prefix = "std"
	default:
		prefix = strings.ToLower(strings.TrimSpace(serviceTier))
	}
	if effort == "" {
		return prefix
	}
	return prefix + "/" + effort
}

// CallOpenAI invokes the OpenAI chat completions endpoint.
func CallOpenAI(ctx context.Context, userContent string, systemOverheadTokens int, mode string) (CallResult, error) {
	return callOpenAIWithTier(ctx, userContent, systemOverheadTokens, mode, ResolveOpenAIServiceTier(), ResolveOpenAIFlexFallback())
}

func callOpenAIWithTier(ctx context.Context, userContent string, systemOverheadTokens int, mode, requestedTier string, allowFlexFallback bool) (CallResult, error) {
	key := GetAPIKey("OPENAI_API_KEY")
	if key == "" {
		return CallResult{}, errors.New(data.Tr("Kein OPENAI_API_KEY gefunden (Env-Var OPENAI_API_KEY prüfen)", "OPENAI_API_KEY not found (check OPENAI_API_KEY env var)"))
	}

	model := ResolveOpenAIModel()
	baseURL := ResolveOpenAIBaseURL()
	effort := ResolveOpenAIEffort(mode)
	if requestedTier == "" {
		requestedTier = ResolveOpenAIServiceTier()
	}
	sanitized := RedactSecrets(userContent)
	sysPrompt := ActiveSystemPrompt()

	body := map[string]any{
		"model": model,
		"messages": []map[string]string{
			{"role": "system", "content": sysPrompt},
			{"role": "user", "content": sanitized},
		},
	}
	if effort != "" {
		body["reasoning_effort"] = effort
	}
	if effort == "none" {
		body["temperature"] = 0.1
	}
	if requestedTier != "default" {
		body["service_tier"] = requestedTier
	}

	payload, err := marshalJSONNoEscapeHTML(body)
	if err != nil {
		return CallResult{}, err
	}

	effectiveTier := requestedTier
	t0 := time.Now()
	parsed, err := doChatCompletion(ctx, baseURL+"/chat/completions", key, payload)
	if err != nil && requestedTier == "flex" && allowFlexFallback && ctx.Err() == nil && shouldFallbackFromFlex(err) {
		delete(body, "service_tier")
		if stdPayload, mErr := marshalJSONNoEscapeHTML(body); mErr == nil {
			effectiveTier = "default"
			parsed, err = doChatCompletion(ctx, baseURL+"/chat/completions", key, stdPayload)
		}
	}
	if err != nil {
		return CallResult{}, err
	}
	elapsed := time.Since(t0).Seconds()

	actualTier := effectiveTier
	if respTier := strings.ToLower(strings.TrimSpace(parsed.ServiceTier)); respTier != "" {
		actualTier = respTier
	}

	content, err := extractChoiceContent(parsed)
	if err != nil {
		return CallResult{}, err
	}

	promptTokens := (len(sysPrompt) + len(sanitized)) / 4
	completionTokens := maxInt(1, len(content)/4)
	reasoningTokens := 0
	cacheHit := 0

	if parsed.Usage != nil {
		if parsed.Usage.PromptTokens > 0 {
			promptTokens = parsed.Usage.PromptTokens
		}
		if parsed.Usage.CompletionTokens > 0 {
			completionTokens = parsed.Usage.CompletionTokens
		}
		if parsed.Usage.CompletionTokensDetail != nil {
			reasoningTokens = parsed.Usage.CompletionTokensDetail.ReasoningTokens
		}
		if parsed.Usage.PromptTokensDetails != nil {
			cacheHit = parsed.Usage.PromptTokensDetails.CachedTokens
		}
	}

	cacheMiss := maxInt(0, promptTokens-cacheHit)
	rawTokens := maxInt(1, promptTokens-systemOverheadTokens)
	visibleCompletion := completionTokens - reasoningTokens
	filteredTokens := visibleCompletion
	if filteredTokens <= 0 {
		filteredTokens = maxInt(1, len(content)/4)
	}
	rateMult := 1.0
	if actualTier == "flex" {
		rateMult = OpenAIFlexMultiplier
	}
	costUSD := rateMult * (float64(cacheMiss)*OpenAIInputPerM +
		float64(cacheHit)*OpenAICachedPerM +
		float64(completionTokens)*OpenAIOutPerM) / 1_000_000.0

	return CallResult{
		Provider:         "openai",
		Content:          content,
		Backend:          model,
		Tier:             formatOpenAITier(actualTier, effort),
		ElapsedS:         elapsed,
		RawTokens:        rawTokens,
		FilteredTokens:   filteredTokens,
		PromptTokens:     promptTokens,
		CompletionTokens: completionTokens,
		ReasoningTokens:  reasoningTokens,
		CacheHitTokens:   cacheHit,
		CostUSD:          costUSD,
	}, nil
}

func isOpenRouterReasoningBadRequest(err error) bool {
	if err == nil {
		return false
	}
	var httpErr *BackendHTTPError
	if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusBadRequest {
		return false
	}
	return strings.Contains(strings.ToLower(httpErr.ErrBody), "reasoning")
}

// CallOpenRouter invokes the OpenRouter chat completions endpoint.
func CallOpenRouter(ctx context.Context, userContent string, systemOverheadTokens int, mode string) (CallResult, error) {
	key := GetAPIKey("OPENROUTER_API_KEY")
	if key == "" {
		return CallResult{}, errors.New(data.Tr("Kein OPENROUTER_API_KEY gefunden (Env-Var OPENROUTER_API_KEY prüfen)", "OPENROUTER_API_KEY not found (check OPENROUTER_API_KEY env var)"))
	}

	model := ResolveOpenRouterModel()
	fallbackModels := ResolveOpenRouterFallbackModels()
	baseURL := ResolveOpenRouterBaseURL()
	effort, explicitEffort := ResolveOpenRouterReasoning(mode)
	provCfg := ResolveOpenRouterProviderConfig()
	sanitized := RedactSecrets(userContent)
	sysPrompt := ActiveSystemPrompt()

	body := map[string]any{
		"model": model,
		"messages": []map[string]string{
			{"role": "system", "content": sysPrompt},
			{"role": "user", "content": sanitized},
		},
	}
	if len(fallbackModels) > 0 {
		models := make([]string, 0, 1+len(fallbackModels))
		seen := map[string]bool{model: true}
		models = append(models, model)
		for _, fb := range fallbackModels {
			if fb == "" || seen[fb] {
				continue
			}
			seen[fb] = true
			models = append(models, fb)
		}
		if len(models) > 1 {
			body["models"] = models
		}
	}
	if effort == "" || effort == "none" {
		body["temperature"] = 0.1
	}
	if effort != "" {
		body["reasoning"] = map[string]string{"effort": effort}
	}
	if len(provCfg) > 0 {
		body["provider"] = provCfg
	}

	payload, err := marshalJSONNoEscapeHTML(body)
	if err != nil {
		return CallResult{}, err
	}

	headers := openRouterHeaders()
	effectiveEffort := effort
	t0 := time.Now()
	parsed, err := doChatCompletionWithHeaders(ctx, baseURL+"/chat/completions", key, payload, headers)
	if err != nil && !explicitEffort && effort != "" && ctx.Err() == nil && isOpenRouterReasoningBadRequest(err) {
		delete(body, "reasoning")
		if retryPayload, mErr := marshalJSONNoEscapeHTML(body); mErr == nil {
			effectiveEffort = ""
			parsed, err = doChatCompletionWithHeaders(ctx, baseURL+"/chat/completions", key, retryPayload, headers)
		}
	}
	if err != nil {
		return CallResult{}, err
	}
	elapsed := time.Since(t0).Seconds()

	content, err := extractChoiceContent(parsed)
	if err != nil {
		return CallResult{}, err
	}

	promptTokens := (len(sysPrompt) + len(sanitized)) / 4
	completionTokens := maxInt(1, len(content)/4)
	reasoningTokens := 0
	cacheHit := 0

	if parsed.Usage != nil {
		if parsed.Usage.PromptTokens > 0 {
			promptTokens = parsed.Usage.PromptTokens
		}
		if parsed.Usage.CompletionTokens > 0 {
			completionTokens = parsed.Usage.CompletionTokens
		}
		if parsed.Usage.CompletionTokensDetail != nil {
			reasoningTokens = parsed.Usage.CompletionTokensDetail.ReasoningTokens
		}
		if parsed.Usage.PromptTokensDetails != nil && parsed.Usage.PromptTokensDetails.CachedTokens > 0 {
			cacheHit = parsed.Usage.PromptTokensDetails.CachedTokens
		} else if parsed.Usage.PromptCacheHitTokens > 0 {
			cacheHit = parsed.Usage.PromptCacheHitTokens
		}
	}

	rawTokens := maxInt(1, promptTokens-systemOverheadTokens)
	visibleCompletion := completionTokens - reasoningTokens
	filteredTokens := visibleCompletion
	if filteredTokens <= 0 {
		filteredTokens = maxInt(1, len(content)/4)
	}

	costUSD := 0.0
	if parsed.Usage != nil {
		if parsed.Usage.Cost != nil {
			costUSD = *parsed.Usage.Cost
		} else if parsed.Usage.CostDetails != nil && parsed.Usage.CostDetails.UpstreamInferenceCost != nil {
			costUSD = *parsed.Usage.CostDetails.UpstreamInferenceCost
		}
	}
	if costUSD < 0 || math.IsNaN(costUSD) || math.IsInf(costUSD, 0) {
		costUSD = 0.0
	}

	resolvedModel := strings.TrimSpace(parsed.Model)
	if resolvedModel == "" {
		resolvedModel = model
	}
	upstreamProv := strings.TrimSpace(parsed.Provider)
	if upstreamProv == "" {
		upstreamProv = "openrouter"
	}
	tier := upstreamProv
	if effectiveEffort != "" {
		tier += "/" + effectiveEffort
	}

	return CallResult{
		Provider:         "openrouter",
		Content:          content,
		Backend:          resolvedModel,
		Tier:             tier,
		ElapsedS:         elapsed,
		RawTokens:        rawTokens,
		FilteredTokens:   filteredTokens,
		PromptTokens:     promptTokens,
		CompletionTokens: completionTokens,
		ReasoningTokens:  reasoningTokens,
		CacheHitTokens:   cacheHit,
		CostUSD:          costUSD,
	}, nil
}

// CallBackend dispatches to OpenAI (default/flex/luna) or OpenRouter.
func CallBackend(ctx context.Context, backend, userContent string, overhead int, mode string) (CallResult, error) {
	switch backend {
	case "openai":
		return CallOpenAI(ctx, userContent, overhead, mode)
	case "flex", "openai-flex":
		return callOpenAIWithTier(ctx, userContent, overhead, mode, "flex", ResolveOpenAIFlexFallback())
	case "luna", "openai-std":
		return callOpenAIWithTier(ctx, userContent, overhead, mode, "default", false)
	case "openrouter", "or":
		return CallOpenRouter(ctx, userContent, overhead, mode)
	default:
		return CallResult{}, fmt.Errorf("Unbekanntes Backend: %s", backend)
	}
}

type backendAttempt struct {
	provider    string
	serviceTier string
	label       string
}

func openAIAttempt(tier string) backendAttempt {
	t := strings.ToLower(strings.TrimSpace(tier))
	var label string
	switch t {
	case "flex":
		label = "openai (flex)"
	case "", "default", "standard", "flat", "off", "none":
		t = "default"
		label = "openai (std)"
	case "auto":
		label = "openai (auto)"
	case "priority":
		label = "openai (prio)"
	default:
		label = "openai (" + t + ")"
	}
	return backendAttempt{
		provider:    "openai",
		serviceTier: t,
		label:       label,
	}
}

func buildAttempts(backend string, allowFallback bool) []backendAttempt {
	reqTier := ResolveOpenAIServiceTier()
	flexFB := ResolveOpenAIFlexFallback()
	orAtt := backendAttempt{provider: "openrouter", label: "openrouter"}

	switch backend {
	case "flex", "openai-flex":
		if !allowFallback {
			return []backendAttempt{openAIAttempt("flex")}
		}
		if flexFB {
			return []backendAttempt{openAIAttempt("flex"), openAIAttempt("default"), orAtt}
		}
		return []backendAttempt{openAIAttempt("flex"), orAtt}
	case "luna", "openai-std":
		if allowFallback {
			return []backendAttempt{openAIAttempt("default"), orAtt}
		}
		return []backendAttempt{openAIAttempt("default")}
	case "openai":
		if !allowFallback {
			return []backendAttempt{openAIAttempt(reqTier)}
		}
		if reqTier == "flex" {
			if flexFB {
				return []backendAttempt{openAIAttempt("flex"), openAIAttempt("default"), orAtt}
			}
			return []backendAttempt{openAIAttempt("flex"), orAtt}
		}
		return []backendAttempt{openAIAttempt(reqTier), orAtt}
	case "openrouter", "or":
		if !allowFallback {
			return []backendAttempt{orAtt}
		}
		if reqTier == "flex" && flexFB {
			return []backendAttempt{orAtt, openAIAttempt("flex"), openAIAttempt("default")}
		}
		return []backendAttempt{orAtt, openAIAttempt(reqTier)}
	default:
		return []backendAttempt{openAIAttempt(reqTier)}
	}
}

func shouldSkipSameProviderFallback(err error) bool {
	if err == nil {
		return false
	}
	if isQ, _ := IsQuotaExhaustedError(err); isQ {
		return true
	}
	var httpErr *BackendHTTPError
	if errors.As(err, &httpErr) {
		switch httpErr.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			return true
		case http.StatusBadRequest:
			low := strings.ToLower(httpErr.ErrBody)
			return !(strings.Contains(low, "service_tier") || strings.Contains(low, "flex"))
		}
	}
	return false
}

func describeBackendErr(provider string, err error) string {
	if isQ, qReason := IsQuotaExhaustedError(err); isQ {
		return RedactSecrets(data.Trf("%s Quota/Budget erschöpft (%s — %v)", "%s quota/budget exhausted (%s — %v)", provider, qReason, err))
	}
	extra := ""
	var httpErr *BackendHTTPError
	if errors.As(err, &httpErr) && httpErr.RetryAfterS != nil {
		extra = fmt.Sprintf(" (Retry-After: %gs)", *httpErr.RetryAfterS)
	}
	return RedactSecrets(fmt.Sprintf("%s %T: %v%s", provider, err, err, extra))
}

func emitTotalFilterFailure(stderr io.Writer, reason string) {
	fmt.Fprintf(
		stderr,
		data.Tr(
			"[ctx] FILTER NICHT VERFÜGBAR (API Fehler): %s. Für lokale Auszüge --local-only verwenden.\n",
			"[ctx] FILTER UNAVAILABLE (API error): %s. Use --local-only for local excerpts.\n",
		),
		reason,
	)
}

func backendHasKey(provider string) bool {
	switch provider {
	case "openai":
		return GetAPIKey("OPENAI_API_KEY") != ""
	case "openrouter":
		return GetAPIKey("OPENROUTER_API_KEY") != ""
	default:
		return false
	}
}

func callAttemptWithHeartbeat(
	ctx context.Context,
	att backendAttempt,
	userContent string,
	overhead int,
	mode string,
	hbInterval time.Duration,
	stderr io.Writer,
) (CallResult, error) {
	invoke := func() (CallResult, error) {
		if att.provider == "openai" {
			return callOpenAIWithTier(ctx, userContent, overhead, mode, att.serviceTier, false)
		}
		return CallOpenRouter(ctx, userContent, overhead, mode)
	}
	if hbInterval <= 0 || stderr == nil {
		return invoke()
	}
	t0 := time.Now()
	stopHB := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		ticker := time.NewTicker(hbInterval)
		defer ticker.Stop()
		for {
			select {
			case <-stopHB:
				return
			case <-ticker.C:
				fmt.Fprintf(stderr, data.Tr("[ctx] aktiv: warte auf %s-Antwort (%ds)…\n", "[ctx] active: waiting for %s response (%ds)…\n"), att.label, int(time.Since(t0).Seconds()))
			}
		}
	}()
	res, err := invoke()
	close(stopHB)
	wg.Wait()
	return res, err
}

// InvokeWithFallback tries configured attempts (e.g. openai flex -> openai std), respecting quota cooldowns.
func InvokeWithFallback(
	ctx context.Context,
	backend string,
	allowFallback bool,
	userContent string,
	overhead int,
	mode string,
	stderr io.Writer,
) (*CallResult, string) {
	attempts := buildAttempts(backend, allowFallback)

	uniqueProviders := make([]string, 0, 2)
	seenProv := map[string]bool{}
	for _, att := range attempts {
		if !seenProv[att.provider] {
			seenProv[att.provider] = true
			uniqueProviders = append(uniqueProviders, att.provider)
		}
	}

	permanentErr := map[string]string{}
	cooldowns := map[string]*QuotaCooldown{}
	cooledCount := 0
	for _, p := range uniqueProviders {
		cd := GetQuotaCooldown(p)
		cooldowns[p] = cd
		if cd != nil {
			cooledCount++
			rem := FormatCooldownRemaining(cd.RemainingS)
			permanentErr[p] = data.Trf("%s im Quota-Cooldown (noch %s)", "%s in quota cooldown (%s remaining)", p, rem)
		}
	}

	if cooledCount == len(uniqueProviders) {
		var reason string
		if len(uniqueProviders) == 2 {
			p0, p1 := uniqueProviders[0], uniqueProviders[1]
			reason = data.Trf(
				"Beide Backends im Quota-/Budget-Cooldown (%s: noch %s, %s: noch %s)",
				"Both backends in quota/budget cooldown (%s: %s remaining, %s: %s remaining)",
				p0, FormatCooldownRemaining(cooldowns[p0].RemainingS),
				p1, FormatCooldownRemaining(cooldowns[p1].RemainingS),
			)
		} else if len(uniqueProviders) == 1 {
			p0 := uniqueProviders[0]
			reason = data.Trf(
				"Backend im Quota-/Budget-Cooldown (%s: noch %s)",
				"Backend in quota/budget cooldown (%s: %s remaining)",
				p0, FormatCooldownRemaining(cooldowns[p0].RemainingS),
			)
		} else {
			reason = data.Tr("Kein Backend konfiguriert", "No backend configured")
		}
		emitTotalFilterFailure(stderr, reason)
		return nil, reason
	}

	hbInterval := ResolveHeartbeatInterval()
	approxPayloadLen := len(ActiveSystemPrompt()) + len(userContent)
	skipSameProvider := map[string]bool{}
	reportedProviders := map[string]bool{}
	errMsgs := make([]string, 0, len(attempts))

	findNextEligible := func(afterIdx int) *backendAttempt {
		for j := afterIdx + 1; j < len(attempts); j++ {
			cand := attempts[j]
			if _, cooled := permanentErr[cand.provider]; cooled {
				continue
			}
			if skipSameProvider[cand.provider] {
				continue
			}
			return &attempts[j]
		}
		return nil
	}

	for idx, att := range attempts {
		if msg, cooled := permanentErr[att.provider]; cooled {
			if !reportedProviders[att.provider] {
				reportedProviders[att.provider] = true
				if len(errMsgs) == 0 {
					errMsgs = append(errMsgs, msg)
				} else {
					errMsgs = append(errMsgs, "Fallback "+msg)
				}
			}
			continue
		}
		if skipSameProvider[att.provider] {
			continue
		}

		nextEligible := findNextEligible(idx)
		hasReadyFallback := nextEligible != nil && backendHasKey(nextEligible.provider)

		attemptCtx := ctx
		var cancelAttempt context.CancelFunc
		if hasReadyFallback && !HasExplicitAPITimeoutEnv() {
			attemptCtx, cancelAttempt = context.WithTimeout(ctx, ResolvePrimaryWithFallbackTimeout(approxPayloadLen))
		}
		res, err := callAttemptWithHeartbeat(attemptCtx, att, userContent, overhead, mode, hbInterval, stderr)
		if cancelAttempt != nil {
			cancelAttempt()
		}
		if err == nil {
			ClearQuotaCooldown(att.provider)
			ClearUnfixableRepairCache()
			return &res, ""
		}
		if ctx.Err() != nil {
			desc := describeBackendErr(att.label, err)
			errMsgs = append(errMsgs, desc)
			break
		}

		isQ, qReason := IsQuotaExhaustedError(err)
		errTag := RedactSecrets(fmt.Sprintf("%T: %v", err, err))
		var kindNote string
		if isQ {
			RecordQuotaCooldown(att.provider, qReason)
			permanentErr[att.provider] = describeBackendErr(att.label, err)
			kindNote = data.Trf("Quota/Budget erschöpft (%s)", "quota/budget exhausted (%s)", errTag)
		} else {
			kindNote = data.Trf("Fehler (%s)", "error (%s)", errTag)
			if !backendHasKey(att.provider) || shouldSkipSameProviderFallback(err) {
				skipSameProvider[att.provider] = true
			}
		}

		reportedProviders[att.provider] = true
		desc := describeBackendErr(att.label, err)
		if len(errMsgs) == 0 {
			errMsgs = append(errMsgs, desc)
		} else {
			errMsgs = append(errMsgs, "Fallback "+desc)
		}

		nextEligible = findNextEligible(idx)
		nextNote := data.Tr("fehlgeschlagen (kein Retry)", "failed (no retry)")
		if nextEligible != nil {
			nextNote = data.Tr("Fallback auf ", "falling back to ") + nextEligible.label
		}
		fmt.Fprintf(stderr, "[ctx] %s %s → %s\n", att.label, kindNote, nextNote)
	}

	for _, p := range uniqueProviders {
		if msg, cooled := permanentErr[p]; cooled && !reportedProviders[p] {
			reportedProviders[p] = true
			if len(errMsgs) == 0 {
				errMsgs = append(errMsgs, msg)
			} else {
				errMsgs = append(errMsgs, "Fallback "+msg)
			}
		}
	}

	reason := strings.Join(errMsgs, "; ")
	if reason == "" {
		reason = backend + data.Tr(" nicht verfügbar", " unavailable")
	}
	if !allowFallback {
		reason += data.Tr(" [kein Fallback aktiv]", " [fallback disabled]")
	}
	emitTotalFilterFailure(stderr, reason)
	return nil, reason
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
