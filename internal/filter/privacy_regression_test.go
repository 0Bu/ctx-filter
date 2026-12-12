package filter

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCredentialSourcesKeepProvidersSeparate(t *testing.T) {
	setupIsolatedFilterEnv(t)
	// Simulate shell startup noise without using a login profile or real credentials.
	dir := t.TempDir()
	script := "#!/bin/sh\necho 'shell welcome'\nexport OPENAI_API_KEY=first OPENROUTER_API_KEY=second OPENROUTER_MANAGEMENT_KEY=third\nexec /bin/sh -c \"$2\"\n"
	if err := os.WriteFile(filepath.Join(dir, "zsh"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	disableLoginEnvFallback = false
	got := loadLoginEnvKeys()
	if got["OPENAI_API_KEY"] != "first" || got["OPENROUTER_API_KEY"] != "second" || got["OPENROUTER_MANAGEMENT_KEY"] != "third" {
		t.Error("login output mixed up provider credentials")
	}
	if err := os.WriteFile(CredsPath(), []byte("SAMPLE_EMPTY:\nSAMPLE_OTHER: value\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if GetAPIKey("SAMPLE_EMPTY") != "" {
		t.Error("empty value consumed the next field")
	}
}

func TestRedactionAtPersistenceBoundaries(t *testing.T) {
	setupIsolatedFilterEnv(t)
	token := "sk-" + strings.Repeat("dummy", 6)
	url := "HTTPS://user:" + "hidden" + "@example.test/"
	for _, args := range [][]string{{"check", token}, {"check " + token}, {"check", url}, {"check", "bEaReR " + strings.Repeat("dummy", 6)}} {
		slug := BuildTeeSlug(args)
		if strings.Contains(slug, "dummy") || strings.Contains(slug, "hidden") {
			t.Errorf("unsafe command slug %q", slug)
		}
	}
	for _, separator := range []string{" ", "\t", "\n", "\r\n"} {
		red := RedactSecrets("bearer" + separator + strings.Repeat("dummy", 6) + "== " + url)
		if strings.Contains(red, "dummy") || strings.Contains(red, "hidden") || strings.Contains(red, "==") {
			t.Errorf("incomplete redaction with separator %q", separator)
		}
	}
	key := strings.Repeat("a", 64)
	StoreResponseCache(key, CacheEntry{Content: "reply " + token})
	raw, err := os.ReadFile(filepath.Join(CandidateCacheDirs()[0].Dir, key+".json"))
	if err != nil || bytes.Contains(raw, []byte("dummy")) {
		t.Errorf("unsafe or missing cache entry: %v", err)
	}
	hit, ok := LookupResponseCache(key, time.Minute)
	if !ok || !strings.Contains(hit.Content, "REDACTED") {
		t.Error("expected a redacted cache hit")
	}

	prev := httpTransport
	t.Cleanup(func() { httpTransport = prev })
	httpTransport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return makeJSONResponse(401, "invalid key: synthetic-short-key"), nil
	})
	if _, err := doChatCompletion(context.Background(), "https://api.test", "synthetic-short-key", nil); err == nil || strings.Contains(err.Error(), "synthetic-short-key") {
		t.Error("backend error echoed the configured key")
	}
}

func TestLogCacheKeepsQueryAndRedactsBeforeTrimming(t *testing.T) {
	setupIsolatedFilterEnv(t)
	t.Setenv("OPENAI_API_KEY", "mock-key")
	prev := httpTransport
	t.Cleanup(func() { httpTransport = prev })
	calls := 0
	httpTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		var payload struct{ Messages []struct{ Content string } }
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			return nil, err
		}
		if strings.Contains(payload.Messages[1].Content, "dummy") {
			t.Error("unmasked fragment in trimmed input")
		}
		return makeJSONResponse(200, `{"choices":[{"message":{"content":"ok"}}]}`), nil
	})
	input := "sk-" + strings.Repeat("dummy", 6) + " " + strings.Repeat("z", MaxInputBytes-21)
	for _, q := range []string{"find pid=11", "find pid=22", "find pid=11"} {
		var out, stderr bytes.Buffer
		if code := RunCLI([]string{"ctx", "log", "-q", q}, strings.NewReader(input), false, &out, false, &stderr, nil); code != 0 {
			t.Fatal(stderr.String())
		}
	}
	if calls != 2 {
		t.Errorf("want two distinct requests, got %d", calls)
	}
}

func TestArchivesIgnoreNonRegularEntries(t *testing.T) {
	setupIsolatedFilterEnv(t)
	for _, dir := range []string{CandidateTeeDirs()[0].Dir, CandidateCacheDirs()[0].Dir} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(t.TempDir(), "target")
		payload, _ := json.Marshal(CacheEntry{CreatedAtUnix: time.Now().Unix(), Content: "external"})
		if err := os.WriteFile(target, payload, 0600); err != nil {
			t.Fatal(err)
		}
		for _, ext := range []string{".log", ".json"} {
			if err := os.Symlink(target, filepath.Join(dir, "link"+ext)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if len(ListTeeFiles(1)) != 0 || len(listRecentTeeFiles(1)) != 0 {
		t.Error("linked log appeared in archive")
	}
	if _, ok := LookupResponseCache("link", time.Minute); ok {
		t.Error("linked response used")
	}
}

func TestInputFilesFailClosed(t *testing.T) {
	setupIsolatedFilterEnv(t)
	for _, name := range []string{".envrc", ".netrc", ".zprofile", ".git-credentials"} {
		if !IsSensitivePath(name) {
			t.Errorf("%s is unprotected", name)
		}
	}
	dir := t.TempDir()
	source := filepath.Join(dir, "source.go")
	if err := os.WriteFile(source, []byte("func Visible() {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := BuildReadPayload([]string{source, "missing.go"}, MaxInputBytes); err == nil {
		t.Error("missing file became a question")
	}
	if err := os.Symlink(source, filepath.Join(dir, "duplicate.go")); err != nil {
		t.Fatal(err)
	}
	var out, stderr bytes.Buffer
	if RunMapMode([]string{dir}, &out, &stderr) != 0 || strings.Count(out.String(), "Visible") != 1 {
		t.Errorf("map followed link: %s", out.String())
	}
	out.Reset()
	if RunMapMode([]string{dir, "--max-lines", "1"}, &out, &stderr) != 0 || strings.Count(out.String(), "\n") > 1 {
		t.Errorf("map exceeded line limit: %s", out.String())
	}
	binary := filepath.Join(dir, "binary.log")
	if err := os.WriteFile(binary, append(bytes.Repeat([]byte("a"), 5000), 0), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tail := range []bool{false, true} {
		if _, _, err := readFilterFile(binary, MaxInputBytes, tail); err == nil {
			t.Errorf("missed binary file (tail=%v)", tail)
		}
	}
}

func TestLargePipedLogSurvivesBackendFailure(t *testing.T) {
	setupIsolatedFilterEnv(t)
	var out, stderr bytes.Buffer
	input := strings.Repeat("x", TeeMinArchiveBytes) + "\nlast detail\n"
	if code := RunCLI([]string{"ctx", "log"}, strings.NewReader(input), false, &out, false, &stderr, nil); code == 0 {
		t.Fatal("expected filter failure")
	}
	files := ListTeeFiles(1)
	if len(files) != 1 || !strings.Contains(out.String()+stderr.String(), files[0].Path) {
		t.Fatal("missing raw log or archive hint")
	}
}

func TestStateFilesRejectSpecialEntries(t *testing.T) {
	setupIsolatedFilterEnv(t)
	path := StatsPathFor("openai")
	if !appendPrimaryStats("openai", RawEntry{Mode: "read"}) {
		t.Fatal("write failed")
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("new stats file should be private")
	}
	if err := os.Symlink(path, StatsPathFor("local")); err != nil {
		t.Fatal(err)
	}
	if appendPrimaryStats("local", RawEntry{Mode: "map"}) || len(LoadStatsFile(StatsPathFor("local"), "local")) != 0 {
		t.Fatal("stats followed symlink")
	}
}
