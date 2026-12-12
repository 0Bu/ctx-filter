package filter

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAuditRejectsStateChanges(t *testing.T) {
	setupIsolatedFilterEnv(t)
	path := StatsPathFor("local")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, flag := range []string{"--reset", "--reset=all", "--clear-cooldown", "--clear-cooldown=openai", "--drain-spool"} {
		var stderr bytes.Buffer
		if code := RunCLI([]string{"ctx", "stats", flag, "--audit", "--json"}, nil, false, io.Discard, false, &stderr, nil); code != 2 || !strings.Contains(stderr.String(), "--audit") {
			t.Errorf("%s with audit returned %d, %q", flag, code, stderr.String())
		}
		if got, err := os.ReadFile(path); err != nil || string(got) != "{}\n" {
			t.Fatalf("stats changed with %s", flag)
		}
	}
}

func TestSensitiveFileNamesAndMap(t *testing.T) {
	for _, name := range []string{".envrc", ".ENV-prod", "local.env"} {
		if !IsSensitivePath(name) {
			t.Errorf("missed %s", name)
		}
	}
	dir := t.TempDir()
	target := filepath.Join(dir, "credentials.go")
	if err := os.WriteFile(target, []byte("func Hidden() {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(dir, "alias.go")
	if err := os.Symlink(target, alias); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{target, alias} {
		if len(ExtractSymbols(path)) != 0 {
			t.Error("mapped sensitive source")
		}
	}
}

func TestRedactionAcrossStorageBoundaries(t *testing.T) {
	_, state, _ := setupIsolatedFilterEnv(t)
	token := strings.Repeat("X", 19) + "+=="
	input := "bEaReR " + token
	if got := RedactSecrets(input); got != "Bearer [REDACTED]" {
		t.Error("incomplete bearer redaction")
	}
	if slug := BuildTeeSlug([]string{"curl", "https://u:" + token + "@example.invalid"}); strings.Contains(slug, "xxxxx") {
		t.Error("credential in command slug")
	}
	StoreResponseCache("test", CacheEntry{Content: input})
	p := filepath.Join(state, "cache", "test.json")
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte(token)) {
		t.Error("credential stored in cache")
	}
	legacy := bytes.ReplaceAll(raw, []byte("Bearer [REDACTED]"), []byte(input))
	if err := os.WriteFile(p, legacy, 0600); err != nil {
		t.Fatal(err)
	}
	if entry, ok := LookupResponseCache("test", time.Hour); !ok || entry.Content != "Bearer [REDACTED]" {
		t.Error("legacy cache response was not sanitized")
	}
}

func TestRedactSampledKeyBlocks(t *testing.T) {
	begin := "-----BEGIN " + "PRIVATE KEY-----\n"
	end := "\n-----END " + "PRIVATE KEY-----"
	for _, input := range []string{begin + "hidden", "hidden" + end, begin + "hidden" + end} {
		if strings.Contains(RedactSecrets(input), "hidden") {
			t.Error("sampled key body retained")
		}
	}
}

func TestTeeListingSkipsNonArchives(t *testing.T) {
	setupIsolatedFilterEnv(t)
	path := SaveTeeRawLog("make_credentials", []byte("signal\n"))
	if path == "" {
		t.Fatal("missing archive")
	}
	dir := filepath.Dir(path)
	alias := filepath.Join(dir, "alias.log")
	if err := os.Symlink(path, alias); err != nil {
		t.Fatal(err)
	}
	oversized := filepath.Join(dir, "oversized.log")
	if err := os.WriteFile(oversized, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(oversized, DefaultTeeMaxFileBytes+1); err != nil {
		t.Fatal(err)
	}
	if latest, err := resolveTeeTargetFile("latest"); err != nil || latest != path {
		t.Fatalf("latest = %q, err = %v", latest, err)
	}
	for _, file := range listRecentTeeFiles(10) {
		if file.Path == alias || file.Path == oversized {
			t.Errorf("audit listed %s", file.Name)
		}
	}
	for _, file := range ListTeeFiles(0) {
		if file.Path == alias || file.Path == oversized {
			t.Errorf("listed %s", file.Name)
		}
	}
}

func TestPartialKeyDoesNotConsumeQuestion(t *testing.T) {
	setupIsolatedFilterEnv(t)
	t.Setenv("OPENAI_API_KEY", "oa-test-key")
	t.Setenv("OPENAI_BASE_URL", "https://openai.test")
	prev := httpTransport
	t.Cleanup(func() { httpTransport = prev })
	var payload []byte
	httpTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		var err error
		payload, err = io.ReadAll(r.Body)
		return makeJSONResponse(http.StatusOK, `{"choices":[{"message":{"content":"ok"}}]}`), err
	})
	const question = "Which step failed?"
	input := strings.NewReader("failed\n-----BEGIN " + "PRIVATE KEY-----\nhidden-body")
	if code := RunCLI([]string{"ctx", "ask", question}, input, false, io.Discard, false, io.Discard, nil); code != 0 {
		t.Fatalf("ask exited with %d", code)
	}
	if !bytes.Contains(payload, []byte(question)) || bytes.Contains(payload, []byte("hidden-body")) {
		t.Fatal("expected the question and a masked key in the request")
	}
}
