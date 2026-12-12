package data

import "testing"

func mapEnv(vals map[string]string) func(string) string {
	return func(k string) string {
		return vals[k]
	}
}

func TestDetectLangPrecedence(t *testing.T) {
	darwinDE := func() Lang { return LangDE }
	darwinEN := func() Lang { return LangEN }

	cases := []struct {
		name   string
		env    map[string]string
		darwin func() Lang
		want   Lang
	}{
		{
			name:   "override de wins over en LC_ALL",
			env:    map[string]string{"CTX_FILTER_LANG": "de", "LC_ALL": "en_US.UTF-8"},
			darwin: darwinEN,
			want:   LangDE,
		},
		{
			name:   "override de_AT",
			env:    map[string]string{"CTX_FILTER_LANG": "de_AT"},
			darwin: darwinEN,
			want:   LangDE,
		},
		{
			name:   "override german",
			env:    map[string]string{"CTX_FILTER_LANG": "German"},
			darwin: darwinEN,
			want:   LangDE,
		},
		{
			name:   "override en wins over de LC_ALL",
			env:    map[string]string{"CTX_FILTER_LANG": "en", "LC_ALL": "de_DE.UTF-8"},
			darwin: darwinDE,
			want:   LangEN,
		},
		{
			name:   "override unknown explicit value defaults to en",
			env:    map[string]string{"CTX_FILTER_LANG": "fr", "LC_ALL": "de_DE.UTF-8"},
			darwin: darwinDE,
			want:   LangEN,
		},
		{
			name:   "override auto falls through to env",
			env:    map[string]string{"CTX_FILTER_LANG": "auto", "LANG": "de_DE.UTF-8"},
			darwin: darwinEN,
			want:   LangDE,
		},
		{
			name:   "LC_ALL overrides LC_MESSAGES and LANG",
			env:    map[string]string{"LC_ALL": "en_GB.UTF-8", "LC_MESSAGES": "de_DE.UTF-8", "LANG": "de_DE.UTF-8"},
			darwin: darwinDE,
			want:   LangEN,
		},
		{
			name:   "LC_MESSAGES overrides LANGUAGE and LANG",
			env:    map[string]string{"LC_MESSAGES": "de_AT.UTF-8", "LANGUAGE": "en_US", "LANG": "en_US.UTF-8"},
			darwin: darwinEN,
			want:   LangDE,
		},
		{
			name:   "LANGUAGE list skips empty and bare UTF-8",
			env:    map[string]string{"LANGUAGE": ":UTF-8:de_CH:en_US", "LANG": "en_US.UTF-8"},
			darwin: darwinEN,
			want:   LangDE,
		},
		{
			name:   "LANGUAGE fr first yields en",
			env:    map[string]string{"LANGUAGE": "fr_FR:de_DE"},
			darwin: darwinDE,
			want:   LangEN,
		},
		{
			name:   "LANG de-CH with modifier",
			env:    map[string]string{"LANG": "de-CH@euro"},
			darwin: darwinEN,
			want:   LangDE,
		},
		{
			name:   "LANG C.UTF-8 yields en without calling darwin fallback",
			env:    map[string]string{"LANG": "C.UTF-8"},
			darwin: darwinDE,
			want:   LangEN,
		},
		{
			name:   "LANG POSIX yields en",
			env:    map[string]string{"LANG": "POSIX"},
			darwin: darwinDE,
			want:   LangEN,
		},
		{
			name:   "bare UTF-8 falls through to darwin fallback DE",
			env:    map[string]string{"LANG": "UTF-8", "LC_ALL": "utf8"},
			darwin: darwinDE,
			want:   LangDE,
		},
		{
			name:   "empty env uses darwin fallback DE",
			env:    map[string]string{},
			darwin: darwinDE,
			want:   LangDE,
		},
		{
			name:   "empty env without darwin fallback yields en",
			env:    map[string]string{},
			darwin: nil,
			want:   LangEN,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := DetectLang(mapEnv(tc.env), tc.darwin); got != tc.want {
				t.Fatalf("DetectLang(%v) = %q, want %q", tc.env, got, tc.want)
			}
		})
	}
}

func TestTrAndTrf(t *testing.T) {
	t.Setenv("CTX_FILTER_LANG", "de")
	if !IsGerman() {
		t.Fatalf("expected IsGerman() == true")
	}
	if got := Tr("Hallo", "Hello"); got != "Hallo" {
		t.Fatalf("Tr(de) = %q, want Hallo", got)
	}
	if got := Trf("%d Zeilen", "%d lines", 5); got != "5 Zeilen" {
		t.Fatalf("Trf(de) = %q, want 5 Zeilen", got)
	}

	t.Setenv("CTX_FILTER_LANG", "en")
	if IsGerman() {
		t.Fatalf("expected IsGerman() == false")
	}
	if got := Tr("Hallo", "Hello"); got != "Hello" {
		t.Fatalf("Tr(en) = %q, want Hello", got)
	}
	if got := Trf("%d Zeilen", "%d lines", 5); got != "5 lines" {
		t.Fatalf("Trf(en) = %q, want 5 lines", got)
	}
}
