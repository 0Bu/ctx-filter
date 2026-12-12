package data

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Lang identifies a supported CLI/TUI display language.
type Lang string

const (
	LangEN Lang = "en"
	LangDE Lang = "de"
)

var (
	darwinLangMu     sync.Mutex
	darwinLangCached bool
	darwinLangValue  Lang
	reAppleLangTag   = regexp.MustCompile(`"([^"]+)"`)
)

// ResetLocaleCache clears the cached macOS AppleLanguages lookup (primarily for tests).
func ResetLocaleCache() {
	darwinLangMu.Lock()
	defer darwinLangMu.Unlock()
	darwinLangCached = false
	darwinLangValue = ""
}

func isBareEncoding(val string) bool {
	norm := strings.ToLower(strings.TrimSpace(val))
	return norm == "utf-8" || norm == "utf8"
}

func parseLocalePrimarySubtag(val string) (string, bool) {
	s := strings.TrimSpace(val)
	if s == "" || isBareEncoding(s) {
		return "", false
	}
	if idx := strings.IndexByte(s, '.'); idx >= 0 {
		s = s[:idx]
	}
	if idx := strings.IndexByte(s, '@'); idx >= 0 {
		s = s[:idx]
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return "", false
	}
	if idx := strings.IndexAny(s, "_-"); idx >= 0 {
		s = s[:idx]
	}
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return "", false
	}
	return s, true
}

func defaultDarwinFallback() Lang {
	if runtime.GOOS != "darwin" {
		return LangEN
	}
	darwinLangMu.Lock()
	if darwinLangCached {
		v := darwinLangValue
		darwinLangMu.Unlock()
		return v
	}
	darwinLangMu.Unlock()

	resolved := LangEN
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(ctx, "defaults", "read", "-g", "AppleLanguages").Output()
	if err == nil {
		if m := reAppleLangTag.FindStringSubmatch(string(out)); len(m) >= 2 {
			if sub, ok := parseLocalePrimarySubtag(m[1]); ok && sub == "de" {
				resolved = LangDE
			}
		}
	}

	darwinLangMu.Lock()
	darwinLangValue = resolved
	darwinLangCached = true
	darwinLangMu.Unlock()
	return resolved
}

// DetectLang resolves LangDE or LangEN from CTX_FILTER_LANG, POSIX locale env vars, and an optional macOS fallback.
func DetectLang(getenv func(string) string, darwinFallback func() Lang) Lang {
	if getenv == nil {
		getenv = os.Getenv
	}
	if override := strings.ToLower(strings.TrimSpace(getenv("CTX_FILTER_LANG"))); override != "" && override != "auto" {
		switch {
		case override == "de" || override == "deutsch" || override == "german" ||
			strings.HasPrefix(override, "de_") || strings.HasPrefix(override, "de-"):
			return LangDE
		case override == "en" || override == "english" || override == "englisch" ||
			override == "c" || override == "posix" ||
			strings.HasPrefix(override, "en_") || strings.HasPrefix(override, "en-"):
			return LangEN
		default:
			return LangEN
		}
	}

	for _, envName := range []string{"LC_ALL", "LC_MESSAGES", "LANGUAGE", "LANG"} {
		raw := strings.TrimSpace(getenv(envName))
		if raw == "" {
			continue
		}
		if envName == "LANGUAGE" {
			for _, part := range strings.Split(raw, ":") {
				if sub, ok := parseLocalePrimarySubtag(part); ok {
					if sub == "de" {
						return LangDE
					}
					return LangEN
				}
			}
			continue
		}
		if sub, ok := parseLocalePrimarySubtag(raw); ok {
			if sub == "de" {
				return LangDE
			}
			return LangEN
		}
	}

	if darwinFallback != nil {
		if l := darwinFallback(); l == LangDE {
			return LangDE
		}
	}
	return LangEN
}

// CurrentLang returns the active CLI/TUI language for the current process environment.
func CurrentLang() Lang {
	return DetectLang(os.Getenv, defaultDarwinFallback)
}

// IsGerman reports whether the active language is German.
func IsGerman() bool {
	return CurrentLang() == LangDE
}

// Tr returns de when CurrentLang() is German, otherwise en.
func Tr(de, en string) string {
	if IsGerman() {
		return de
	}
	return en
}

// Trf formats de or en with args according to CurrentLang().
func Trf(de, en string, args ...any) string {
	return fmt.Sprintf(Tr(de, en), args...)
}
