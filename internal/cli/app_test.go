package cli

import (
	"errors"
	"strings"
	"testing"
)

// appIn is a run with its config directory at dir, that environment,
// and no keychain.
func appIn(dir string, values map[string]string) *app {
	return &app{env: withDefaults(Env{
		ConfigDir: dir,
		Getenv:    func(name string) string { return values[name] },
	})}
}

// The Vora in use: --url, VORA_URL, the last login, the default.
func TestResolveURL(t *testing.T) {
	const last = "https://vora.example"
	t.Run("the default", func(t *testing.T) {
		s, err := appIn(t.TempDir(), nil).resolve()
		if err != nil || s.url != DefaultURL {
			t.Fatalf("url = %q, %v; want %q", s.url, err, DefaultURL)
		}
	})
	t.Run("the last login", func(t *testing.T) {
		a := appIn(t.TempDir(), nil)
		cfg, _, _ := a.config()
		cfg.URL = last
		if err := cfg.Save(a.configPath()); err != nil {
			t.Fatal(err)
		}
		if s, err := a.resolve(); err != nil || s.url != last {
			t.Fatalf("url = %q, %v", s.url, err)
		}
	})
	t.Run("VORA_URL, trimmed, keeps only the origin", func(t *testing.T) {
		s, err := appIn(t.TempDir(), map[string]string{"VORA_URL": " http://localhost:4000/any/path "}).resolve()
		if err != nil || s.url != "http://localhost:4000" {
			t.Fatalf("url = %q, %v", s.url, err)
		}
	})
	t.Run("--url wins", func(t *testing.T) {
		a := appIn(t.TempDir(), map[string]string{"VORA_URL": last})
		a.flags.url = "https://flag.example"
		if s, err := a.resolve(); err != nil || s.url != "https://flag.example" {
			t.Fatalf("url = %q, %v", s.url, err)
		}
	})
	t.Run("a bad URL is a usage error", func(t *testing.T) {
		a := appIn(t.TempDir(), nil)
		a.flags.url = "ftp://x"
		_, err := a.resolve()
		var ue usageError
		if !errors.As(err, &ue) || !strings.Contains(err.Error(), `invalid Vora URL "ftp://x": expected something like https://app.vora.chrom.ar`) {
			t.Fatalf("err = %v", err)
		}
	})
}

// The token: VORA_TOKEN (trimmed) wins over the stored one; none means
// not signed in.
func TestResolveToken(t *testing.T) {
	t.Run("not signed in", func(t *testing.T) {
		_, _, err := appIn(t.TempDir(), nil).client()
		var ns notSignedIn
		if !errors.As(err, &ns) || exitCode(err) != ExitAuth {
			t.Fatalf("err = %v", err)
		}
		if want := "not signed in to " + DefaultURL + "."; err.Error() != want {
			t.Errorf("err = %q, want %q", err.Error(), want)
		}
	})
	dir := t.TempDir()
	_, store, err := appIn(dir, nil).config()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Set(DefaultURL, "vorap_test_stored"); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		env     map[string]string
		token   string
		fromEnv bool
	}{
		"the stored one":              {nil, "vorap_test_stored", false},
		"VORA_TOKEN, trimmed, wins":   {map[string]string{"VORA_TOKEN": " vorap_test_env "}, "vorap_test_env", true}, //nolint:gosec // A fake token.
		"only spaces counts as unset": {map[string]string{"VORA_TOKEN": "   "}, "vorap_test_stored", false},
	} {
		t.Run(name, func(t *testing.T) {
			s, err := appIn(dir, tc.env).resolve()
			if err != nil || s.token.Reveal() != tc.token || s.fromEnv != tc.fromEnv {
				t.Fatalf("session = %+v, %v; want token %q, fromEnv %v", s, err, tc.token, tc.fromEnv)
			}
		})
	}
}

// --lang, then VORA_LANG: en or es.
func TestResolveLanguage(t *testing.T) {
	for name, tc := range map[string]struct {
		flag, env, want string
	}{
		"nothing":     {"", "", ""},
		"VORA_LANG":   {"", "es", "es"},
		"--lang wins": {"en", "es", "en"},
		"trimmed":     {" en ", "", "en"},
	} {
		t.Run(name, func(t *testing.T) {
			a := appIn(t.TempDir(), map[string]string{"VORA_TOKEN": "vorap_test", "VORA_LANG": tc.env})
			a.flags.lang = tc.flag
			s, err := a.resolve()
			if err != nil || s.lang != tc.want {
				t.Fatalf("lang = %q, %v; want %q", s.lang, err, tc.want)
			}
		})
	}
	a := appIn(t.TempDir(), map[string]string{"VORA_TOKEN": "vorap_test"})
	a.flags.lang = "fr"
	_, err := a.resolve()
	var ue usageError
	if !errors.As(err, &ue) || err.Error() != `unknown language "fr": use en or es` {
		t.Errorf("err = %v", err)
	}
}
