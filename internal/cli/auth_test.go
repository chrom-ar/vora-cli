package cli

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chrom-ar/vora-cli/internal/api"
	"github.com/chrom-ar/vora-cli/internal/auth"
)

// accessText: write or read-only, for an agent, narrowed to one organization.
func TestAccessText(t *testing.T) {
	for _, tt := range []struct {
		token api.TokenInfo
		want  string
	}{
		{api.TokenInfo{Access: "write"}, "write access"},
		{api.TokenInfo{Access: "read"}, "read-only access"},
		{api.TokenInfo{Access: "write", Agent: true}, "write access, for an agent"},
		{api.TokenInfo{Access: "write", Organization: "acme"}, "write access, only acme"},
		{api.TokenInfo{Access: "read", Agent: true, Organization: "acme"}, "read-only access, for an agent, only acme"},
	} {
		if got := accessText(tt.token); got != tt.want {
			t.Errorf("accessText(%+v) = %q, want %q", tt.token, got, tt.want)
		}
	}
}

// Whatever Vora sends is made safe before it reaches the terminal.
func TestServerTextIsMadeSafe(t *testing.T) {
	const me = `{"user":{"id":"UsrAda7Kq2Xp","name":"Ada\u001b[2J","last_name":"Lovelace","email":"ada@example.com"},"token":{"name":"lap\ntop","access":"write","agent":false,"organization":null},"organizations":[{"slug":"acme","name":"Ac\u001b[31mme","role":"admin","locale":"en"}]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, me) }))
	t.Cleanup(srv.Close)
	var stdout, stderr bytes.Buffer
	env := Env{
		Stdout: &stdout, Stderr: &stderr,
		Getenv: func(name string) string {
			if name == "VORA_TOKEN" {
				return "vorap_test"
			}
			return ""
		},
		HTTPClient: srv.Client(),
		ConfigDir:  t.TempDir(),
	}
	if code := Run(context.Background(), []string{"whoami", "--url", srv.URL}, env); code != ExitOK {
		t.Fatalf("exit = %d; stderr: %s", code, stderr.String())
	}
	out := stdout.String()
	for _, want := range []string{"ada@example.com (Ada�[2J Lovelace)", `Token "lap⏎top"`, "Ac�[31mme"} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout = %q, want it to contain %q", out, want)
		}
	}
	if strings.ContainsRune(out, '\x1b') || strings.Count(out, "\n") != 5 {
		t.Errorf("stdout = %q: a raw control character, or not five lines", out)
	}
}

// clientName is what the approval page shows, cut to 100 characters.
func TestClientName(t *testing.T) {
	a := &app{env: withDefaults(Env{Build: Build{Version: "dev"}})}
	a.env.Hostname = func() (string, error) { return "test-host", nil }
	if got := a.clientName(); got != "vora dev on test-host" {
		t.Errorf("clientName() = %q", got)
	}
	a.env.Hostname = func() (string, error) { return "", errors.New("no hostname") }
	if got := a.clientName(); got != "vora dev on unknown" {
		t.Errorf("without a hostname: %q", got)
	}
	a.env.Hostname = func() (string, error) { return strings.Repeat("h", 200), nil }
	if got := a.clientName(); len(got) != 100 || !strings.HasSuffix(got, "hh") {
		t.Errorf("a long one: %d characters, %q", len(got), got)
	}
}

const ada = `{"id":"UsrAda7Kq2Xp","name":"Ada","last_name":"Lovelace","email":"ada@example.com"}`

// noOrganizations answers /me for a person in no organization.
const noOrganizations = `{"user":` + ada + `,"token":{"name":"laptop","access":"write","agent":false,"organization":null},"organizations":[]}`

// fakeLogin is a Vora that approves every sign-in: tokens are handed out
// in order (the last repeats), me answers /me, other is where the
// approval page points when it isn't on this server, and revoked records
// each token whose revocation was asked.
type fakeLogin struct {
	*httptest.Server
	tokens []string
	me     string
	onMe   func(*http.Request) // Called as /me is asked, before it answers.
	// onRevoke is called as a revoke is asked, before it answers.
	onRevoke func(*http.Request)
	other    string
	mu       sync.Mutex
	revoked  []string
}

func newFakeLogin(t *testing.T, me string, tokens ...string) *fakeLogin {
	f := &fakeLogin{tokens: tokens, me: me}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/login/device":
			complete := cmp.Or(f.other, f.URL+"/users/settings/device?code=ABCD-EFGH")
			fmt.Fprintf(w, `{"device_code":"dc_test","user_code":"ABCD-EFGH","expires_in":600,"interval":5,"verification_uri":%q,"verification_uri_complete":%q}`,
				f.URL+"/users/settings/device", complete)
		case "/api/v1/login/token":
			tok := f.tokens[0]
			if len(f.tokens) > 1 {
				f.tokens = f.tokens[1:]
			}
			fmt.Fprintf(w, `{"token":%q,"user":%s}`, tok, ada)
		case "/api/v1/me":
			if f.onMe != nil {
				f.onMe(r)
			}
			_, _ = io.WriteString(w, f.me)
		case "/api/v1/me/token":
			if f.onRevoke != nil {
				f.onRevoke(r)
			}
			f.mu.Lock()
			f.revoked = append(f.revoked, r.Header.Get("Authorization"))
			f.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("fake vora: unexpected %s %s", r.Method, r.URL.Path)
			http.Error(w, "no", http.StatusNotFound)
		}
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeLogin) revocations() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.revoked)
}

// loginEnv is a run against f that keeps nothing outside a temporary
// directory and doesn't wait.
func loginEnv(t *testing.T, f *fakeLogin) Env {
	t.Helper()
	return Env{
		ConfigDir:  t.TempDir(),
		Getenv:     func(string) string { return "" },
		HTTPClient: f.Client(),
		Sleep:      func(ctx context.Context, _ time.Duration) error { return ctx.Err() },
	}
}

// A token vora can't keep mustn't stay valid on the server either.
func TestLoginRevokesATokenItCannotKeep(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no POSIX modes")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o500); err != nil { //nolint:gosec // A directory vora can't write to.
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) }) //nolint:gosec // Restores it, so the temporary directory can be removed.

	f := newFakeLogin(t, noOrganizations, "vorap_test_token")
	env := loginEnv(t, f)
	env.ConfigDir = dir
	var stdout, stderr bytes.Buffer
	env.Stdout, env.Stderr = &stdout, &stderr
	if code := Run(context.Background(), []string{"login", "--url", f.URL}, env); code != ExitError ||
		!strings.Contains(stderr.String(), "permission denied") {
		t.Fatalf("exit = %d; stderr: %s", code, stderr.String())
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want nothing", stdout.String())
	}
	if want := []string{"Bearer vorap_test_token"}; !slices.Equal(f.revocations(), want) {
		t.Errorf("revoked %q, want %q", f.revocations(), want)
	}
}

// Ctrl-C after the grant, before it is kept: the token is still revoked.
func TestLoginInterruptedRevokesTheToken(t *testing.T) {
	f := newFakeLogin(t, noOrganizations, "vorap_test_token")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.onMe = func(r *http.Request) {
		cancel()
		<-r.Context().Done() // vora gave up on /me: it never answers.
	}
	Run(ctx, []string{"login", "--url", f.URL}, loginEnv(t, f))
	if want := []string{"Bearer vorap_test_token"}; !slices.Equal(f.revocations(), want) {
		t.Errorf("revoked %q, want %q", f.revocations(), want)
	}
}

// After Ctrl-C, a Vora that doesn't answer the revoke isn't waited on for
// long.
func TestInterruptedLoginDoesNotWaitLong(t *testing.T) {
	t.Parallel()
	f := newFakeLogin(t, noOrganizations, "vorap_test_token")
	hang := make(chan struct{})
	t.Cleanup(func() { close(hang) })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.onMe = func(r *http.Request) {
		cancel()
		<-r.Context().Done()
	}
	f.onRevoke = func(r *http.Request) {
		select {
		case <-hang:
		case <-r.Context().Done():
		}
	}
	begun := time.Now()
	Run(ctx, []string{"login", "--url", f.URL}, loginEnv(t, f))
	if took := time.Since(begun); took > revokeTimeout+2*time.Second {
		t.Errorf("took %s", took)
	}
}

// A second sign-in revokes the token it replaces, and only that one.
func TestLoginRevokesTheTokenItReplaces(t *testing.T) {
	f := newFakeLogin(t, noOrganizations, "vorap_test_first", "vorap_test_second")
	env := loginEnv(t, f)
	for range 2 {
		if code := Run(context.Background(), []string{"login", "--url", f.URL}, env); code != ExitOK {
			t.Fatalf("exit = %d", code)
		}
	}
	if want := []string{"Bearer vorap_test_first"}; !slices.Equal(f.revocations(), want) {
		t.Errorf("revoked %q, want %q", f.revocations(), want)
	}
}

// login opens the approval page only when it is on the Vora being signed
// in to; anywhere else, it prints the address to open by hand. The
// device code is never printed.
func TestLoginOpensOnlyAPageOnThisVora(t *testing.T) {
	for name, tc := range map[string]struct {
		other  string
		opened bool
	}{
		"on this Vora":    {"", true},
		"on another site": {"https://evil.test/users/settings/device?code=ABCD-EFGH", false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeLogin(t, noOrganizations, "vorap_test_token")
			f.other = tc.other
			var opened []string
			var stdout, stderr bytes.Buffer
			env := loginEnv(t, f)
			env.Stdout, env.Stderr = &stdout, &stderr
			env.StdoutIsTerminal = true
			env.OpenBrowser = func(url string) error { opened = append(opened, url); return nil }
			if code := Run(context.Background(), []string{"login", "--url", f.URL}, env); code != ExitOK {
				t.Fatalf("exit = %d; stderr: %s", code, stderr.String())
			}
			page := f.URL + "/users/settings/device"
			switch {
			case tc.opened && (len(opened) != 1 || opened[0] != page+"?code=ABCD-EFGH"):
				t.Errorf("opened %q, want the approval page on this Vora, once", opened)
			case !tc.opened && len(opened) != 0:
				t.Errorf("opened %q, want nothing from another site", opened)
			}
			want := "Then open " + page + " and enter it.\n"
			if tc.opened {
				want = "Then open " + page + "?code=ABCD-EFGH (opening it for you…)\n"
			}
			if !strings.Contains(stderr.String(), want) {
				t.Errorf("stderr = %q, want it to contain %q", stderr.String(), want)
			}
			if strings.Contains(stderr.String(), "dc_test") {
				t.Errorf("the device code was printed: %q", stderr.String())
			}
		})
	}
}

// Whatever Vora sends is made safe before it reaches the terminal, on
// the line login ends with too.
func TestLoginLineIsMadeSafe(t *testing.T) {
	me := `{"user":` + ada + `,"token":{"name":"lap\u001b[2Jtop","access":"write","agent":false,"organization":"ac\u001b[31mme"},"organizations":[]}`
	f := newFakeLogin(t, me, "vorap_test_token")
	var stdout, stderr bytes.Buffer
	env := loginEnv(t, f)
	env.Stdout, env.Stderr = &stdout, &stderr
	if code := Run(context.Background(), []string{"login", "--url", f.URL}, env); code != ExitOK {
		t.Fatalf("exit = %d; stderr: %s", code, stderr.String())
	}
	want := "Signed in to " + f.URL + ` as ada@example.com (token "lap�[2Jtop", write access, only ac�[31mme).` + "\n"
	if stdout.String() != want {
		t.Errorf("stdout = %q, want %q", stdout.String(), want)
	}
	if strings.ContainsRune(stdout.String()+stderr.String(), '\x1b') {
		t.Error("a raw escape character was printed")
	}
}

// A default this token can't see any more says where it came from; an
// organization named by hand gets Vora's message alone.
func TestStaleDefaultSaysSo(t *testing.T) {
	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"from the default": {[]string{"workspaces", "list"}, "gone is the default set with vora use; if this token can't see it: vora use <org>\n"},
		"named with --org": {[]string{"workspaces", "list", "--org", "gone"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusNotFound)
				_, _ = io.WriteString(w, `{"error":{"code":"not_found","message":"That doesn't exist, or you can't see it."}}`)
			}))
			t.Cleanup(srv.Close)
			dir := t.TempDir()
			cfg, _, err := appIn(dir, nil).config()
			if err != nil {
				t.Fatal(err)
			}
			cfg.Defaults = map[string]auth.Default{srv.URL: {Org: "gone"}}
			if err := cfg.Save(filepath.Join(dir, "vora", "config.json")); err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			env := Env{
				Stdout: &stdout, Stderr: &stderr, ConfigDir: dir,
				Getenv: func(name string) string {
					if name == "VORA_TOKEN" {
						return "vorap_test"
					}
					return ""
				},
				HTTPClient: srv.Client(),
			}
			args := append(tc.args, "--url", srv.URL)
			if code := Run(context.Background(), args, env); code != ExitError {
				t.Fatalf("exit = %d; stderr: %s", code, stderr.String())
			}
			if want := "error: That doesn't exist, or you can't see it.\n" + tc.want; stderr.String() != want {
				t.Errorf("stderr = %q, want %q", stderr.String(), want)
			}
			if stdout.Len() != 0 {
				t.Errorf("stdout = %q", stdout.String())
			}
		})
	}
}
