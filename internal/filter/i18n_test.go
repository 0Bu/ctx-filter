package filter

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/0Bu/ctx-filter/v3/internal/data"
)

func TestMain(m *testing.M) {
	_ = os.Setenv("CTX_FILTER_LANG", "en")
	data.ResetLocaleCache()
	os.Exit(m.Run())
}

func withLang(t *testing.T, lang string) {
	t.Helper()
	prev, had := os.LookupEnv("CTX_FILTER_LANG")
	_ = os.Setenv("CTX_FILTER_LANG", lang)
	data.ResetLocaleCache()
	t.Cleanup(func() {
		if had {
			_ = os.Setenv("CTX_FILTER_LANG", prev)
		} else {
			_ = os.Unsetenv("CTX_FILTER_LANG")
		}
		data.ResetLocaleCache()
	})
}

func TestBilingualPromptsAndCacheKeySeparation(t *testing.T) {
	withLang(t, "en")
	if got := ActiveSystemPrompt(); !strings.Contains(got, "You are a precise technical pre-filter") {
		t.Fatalf("expected English system prompt, got %q", got)
	}
	if got := UsageTextForLang(); !strings.Contains(got, "Default backend:") {
		t.Fatalf("expected English usage text, got %q", got)
	}
	keyEN := ComputeResponseCacheKey("run", "openai", "gpt-6-luna", "gpt-6-luna", "none", "payload")

	withLang(t, "de")
	if got := ActiveSystemPrompt(); !strings.Contains(got, "Du bist ein präziser, technischer Vorfilter-Assistent") {
		t.Fatalf("expected German system prompt, got %q", got)
	}
	if got := UsageTextForLang(); !strings.Contains(got, "Standard-Backend:") {
		t.Fatalf("expected German usage text, got %q", got)
	}
	keyDE := ComputeResponseCacheKey("run", "openai", "gpt-6-luna", "gpt-6-luna", "none", "payload")

	if keyEN == keyDE {
		t.Fatalf("expected distinct cache keys for EN vs DE system prompt, both %q", keyEN)
	}
}

func TestBilingualPrestripAndDiff(t *testing.T) {
	var sb strings.Builder
	for i := 0; i < 60; i++ {
		sb.WriteString("[ 10%] Building C object foo.c.o\n")
	}
	sb.WriteString("error: boom\n")

	withLang(t, "en")
	resEN := PrestripBuildLog([]byte(sb.String()))
	if !strings.Contains(string(resEN), "progress/noise lines stripped locally") {
		t.Fatalf("expected English prestrip banner, got %q", string(resEN))
	}

	withLang(t, "de")
	resDE := PrestripBuildLog([]byte(sb.String()))
	if !strings.Contains(string(resDE), "Fortschritts-/Noise-Zeilen lokal entfernt") {
		t.Fatalf("expected German prestrip banner, got %q", string(resDE))
	}
}

func TestBilingualCLIAndReadGuard(t *testing.T) {
	tmp := t.TempDir()
	bigLog := filepath.Join(tmp, "build.log")
	var b strings.Builder
	for i := 1; i <= 250; i++ {
		b.WriteString("line\n")
	}
	if err := os.WriteFile(bigLog, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	args := map[string]any{"Path": bigLog}

	withLang(t, "en")
	if msg := EvaluateReadFileGuard(args, tmp, "ctx"); !strings.Contains(msg, "Do not load large log/diff/output file") {
		t.Fatalf("expected English read guard message, got %q", msg)
	}

	withLang(t, "de")
	if msg := EvaluateReadFileGuard(args, tmp, "ctx"); !strings.Contains(msg, "nicht direkt per read_file laden") {
		t.Fatalf("expected German read guard message, got %q", msg)
	}

	for _, tc := range []struct {
		lang string
		want string
	}{
		{"en", "Default backend:"},
		{"de", "Standard-Backend:"},
	} {
		withLang(t, tc.lang)
		var out, errBuf bytes.Buffer
		code := RunCLI([]string{"ctx", "--help"}, strings.NewReader(""), false, &out, false, &errBuf, nil)
		if code != 0 || !strings.Contains(out.String(), tc.want) {
			t.Fatalf("lang=%s --help code=%d out=%q want=%q", tc.lang, code, out.String(), tc.want)
		}
	}
}

func TestBilingualTeeAndRepairLockCLI(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("CTX_FILTER_STATE_DIR", tmp)
	t.Setenv("CTX_FILTER_TEE_DIR", filepath.Join(tmp, "tee"))

	for _, tc := range []struct {
		lang    string
		teeWant string
		rlWant  string
	}{
		{"en", "No archived tee logs found.", "Unknown repair-lock command"},
		{"de", "Keine archivierten Tee-Logs vorhanden.", "Unbekannter repair-lock Befehl"},
	} {
		withLang(t, tc.lang)
		var out, errBuf bytes.Buffer
		if code := RunTeeCLI([]string{"list"}, &out, &errBuf); code != 0 || !strings.Contains(out.String(), tc.teeWant) {
			t.Fatalf("lang=%s tee list code=%d out=%q want=%q", tc.lang, code, out.String(), tc.teeWant)
		}

		out.Reset()
		errBuf.Reset()
		if code := RunRepairLockCLI([]string{"badcmd"}, &out, &errBuf); code != 2 || !strings.Contains(errBuf.String(), tc.rlWant) {
			t.Fatalf("lang=%s repair-lock code=%d err=%q want=%q", tc.lang, code, errBuf.String(), tc.rlWant)
		}
	}
}

func TestBilingualStatsAndAuditText(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("CTX_FILTER_STATE_DIR", tmp)

	res := CallResult{
		Provider:       "openai",
		Backend:        "gpt-6-luna",
		ElapsedS:       1.2,
		RawTokens:      1000,
		FilteredTokens: 100,
		CostUSD:        0.001,
	}

	withLang(t, "en")
	if got := FormatFooter(res, 50); !strings.Contains(got, "Raw:") || !strings.Contains(got, "Saved:") {
		t.Fatalf("expected English footer, got %q", got)
	}
	if got := RenderStats(false, nil, false); !strings.Contains(got, "No pre-filter calls") {
		t.Fatalf("expected English empty stats, got %q", got)
	}

	withLang(t, "de")
	if got := FormatFooter(res, 50); !strings.Contains(got, "Roh:") || !strings.Contains(got, "Gespart:") {
		t.Fatalf("expected German footer, got %q", got)
	}
	if got := RenderStats(false, nil, false); !strings.Contains(got, "Noch keine Vorfilter-Aufrufe") {
		t.Fatalf("expected German empty stats, got %q", got)
	}

	rep := AuditReport{
		WindowDays:     7,
		FromDate:       "2026-12-06",
		ToDate:         "2026-12-12",
		OpenAIBadge:    "gpt-6-luna",
		GeneratedLocal: "12:00:00",
		StatsReadable:  true,
	}
	withLang(t, "en")
	if txt := FormatAuditText(rep, false); !strings.Contains(txt, "7 days:") || !strings.Contains(txt, "Anomalies (24h):") {
		t.Fatalf("expected English audit text, got %q", txt)
	}
	withLang(t, "de")
	if txt := FormatAuditText(rep, false); !strings.Contains(txt, "7 Tage:") || !strings.Contains(txt, "Anomalien (24h):") {
		t.Fatalf("expected German audit text, got %q", txt)
	}
}

func TestAgentAuditParsesBothGermanAndEnglishMarkers(t *testing.T) {
	if m := reRohLogHint.FindStringSubmatch("[Roh-Log: /tmp/de.log]"); len(m) != 2 || m[1] != "/tmp/de.log" {
		t.Fatalf("expected German tee hint match, got %v", m)
	}
	if m := reRohLogHint.FindStringSubmatch("[Raw-Log: /tmp/en.log]"); len(m) != 2 || m[1] != "/tmp/en.log" {
		t.Fatalf("expected English tee hint match, got %v", m)
	}

	for _, marker := range []string{
		"Gespart: 1,200 Tok",
		"Saved: 1,200 tok",
		"Tokens saved",
		"[Raw-Log: /tmp/ctx-filter-state-1000/tee/20261212-120000-check.log]",
	} {
		if !respHasCtxExecutionMarker(marker) {
			t.Fatalf("expected %q to count as ctx execution marker", marker)
		}
	}

	sigsDE := func() []string {
		withLang(t, "de")
		return buildCoachingSignals(AgentUsageAudit{LegacyNameCalls: 1})
	}()
	if len(sigsDE) == 0 || !strings.Contains(sigsDE[0], "Alt-Namen-Aufruf") {
		t.Fatalf("expected German coaching signal, got %v", sigsDE)
	}

	sigsEN := func() []string {
		withLang(t, "en")
		return buildCoachingSignals(AgentUsageAudit{LegacyNameCalls: 1})
	}()
	if len(sigsEN) == 0 || !strings.Contains(sigsEN[0], "legacy binary call") {
		t.Fatalf("expected English coaching signal, got %v", sigsEN)
	}
}
