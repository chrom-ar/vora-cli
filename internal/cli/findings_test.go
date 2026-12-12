package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chrom-ar/vora-cli/internal/api"
)

// One severity is that one and those above; a list is exactly those.
func TestSeverityLevels(t *testing.T) {
	for in, want := range map[string][]string{
		"": nil, "high": {"high"}, "medium": {"medium", "high"}, "low": {"low", "medium", "high"},
		"info": {"info", "low", "medium", "high"}, "high,low": {"high", "low"},
	} {
		if got, err := severityLevels(in); err != nil || !slices.Equal(got, want) {
			t.Errorf("severityLevels(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	_, err := severityLevels("huge")
	var ue usageError
	if !errors.As(err, &ue) || err.Error() != `unknown severity "huge": use high, medium, low or info` {
		t.Errorf("err = %v", err)
	}
}

func TestFindingsStatus(t *testing.T) {
	for in, want := range map[string]api.Query{
		"": {"status": {"open"}}, "open": {"status": {"open"}},
		"all": {}, "actionable": {"status": {"actionable"}},
	} {
		if got, err := findingsStatus(in); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("findingsStatus(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	if _, err := findingsStatus("nope"); err == nil || err.Error() != `unknown status "nope": use open, acknowledged, conditional, needs_verification, dismissed, fixed, likely_fixed, actionable, unresolved or all` {
		t.Errorf("err = %v", err)
	}
}

// A repository is named by its full name, resolved through Vora, or by
// its id, taken as it is.
func TestRepositoryArgument(t *testing.T) {
	var asks int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asks++
		switch r.URL.Query().Get("search") {
		case "acme":
			_, _ = io.WriteString(w, `{"data":[{"id":"RepApi7Kq2Xp","full_name":"acme/api"},{"id":"RepWeb7Kq2Xq","full_name":"acme/web"}],"next_cursor":null}`)
		case "acme/api":
			_, _ = io.WriteString(w, `{"data":[{"id":"RepApi7Kq2Xp","full_name":"acme/api"},{"id":"RepWeb7Kq2Xq","full_name":"acme/web"}],"next_cursor":null}`)
		case "acme/dup":
			_, _ = io.WriteString(w, `{"data":[{"id":"RepOne7Kq2Xp","full_name":"acme/dup"},{"id":"RepTwo7Kq2Xq","full_name":"acme/dup"}],"next_cursor":null}`)
		default:
			_, _ = io.WriteString(w, `{"data":[],"next_cursor":null}`)
		}
	}))
	t.Cleanup(srv.Close)
	c, err := api.New(api.Options{URL: srv.URL, Token: "vorap_test", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	tr := c.In("acme", "produccion")
	a := &app{}
	for name, tc := range map[string]struct {
		arg    string
		wantID string
		code   int
		stderr string
	}{
		"by name":         {"acme/api", "RepApi7Kq2Xp", 0, ""},
		"by id":           {"RepWeb7Kq2Xq", "RepWeb7Kq2Xq", 0, ""},
		"none":            {"acme/nothing", "", ExitError, "no repository named \"acme/nothing\" in this workspace: run vora repos list"},
		"two of the name": {"acme/dup", "", ExitUsage, `several repositories are named "acme/dup": use an id: RepOne7Kq2Xp, RepTwo7Kq2Xq`},
	} {
		before := asks
		repo, err := a.repository(context.Background(), tr, tc.arg)
		if tc.stderr == "" {
			if err != nil || repo.ID != tc.wantID {
				t.Errorf("%s: %v, %+v", name, err, repo)
			}
		} else if err == nil || err.Error() != tc.stderr || exitCode(err) != tc.code {
			t.Errorf("%s: %v (exit %d), want %q (exit %d)", name, err, exitCode(err), tc.stderr, tc.code)
		}
		if tc.arg == "RepWeb7Kq2Xq" && asks != before {
			t.Errorf("by id: Vora was asked")
		}
	}
}

// Whatever Vora sends is made safe before it reaches the terminal: the
// title, the path and the prose.
func TestFindingTextIsMadeSafe(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"id":"3f1c9a52-6b7e-4d21-9c0a-52e4b6a8d0f1","repository":{"id":"RepApi7Kq2Xp","full_name":"acme/api"},"ref":"master","severity":"high","category":"injection","title":"Boom\u001b[2J","file_path":"a\u001b[0mb.ex","line_start":1,"line_end":2,"status":"open","inserted_at":"2026-12-05T12:00:00Z","explanation":"line\nwith\u001b","suggestion":"fix\tit","evidence":{},"remediation_tests":[],"preventive_controls":[]}`)
	}))
	t.Cleanup(srv.Close)
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"findings", "show", "3f1c9a52-6b7e-4d21-9c0a-52e4b6a8d0f1", "--url", srv.URL}, Env{
		Stdout: &stdout, Stderr: &stderr, ConfigDir: t.TempDir(), Location: time.UTC,
		Getenv: func(name string) string {
			return map[string]string{"VORA_TOKEN": "vorap_test", "VORA_ORG": "acme", "VORA_WORKSPACE": "produccion"}[name]
		},
		HTTPClient: srv.Client(),
	})
	if code != ExitOK {
		t.Fatalf("exit = %d; stderr: %s", code, stderr.String())
	}
	for _, want := range []string{"Boom�[2J", "a�[0mb.ex:1-2", "line\nwith�", "fix�it"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("stdout = %q, want it to contain %q", stdout.String(), want)
		}
	}
	if strings.ContainsRune(stdout.String(), '\x1b') || strings.ContainsRune(stdout.String(), '\t') {
		t.Errorf("a raw escape or tab was printed: %q", stdout.String())
	}
}

// An id, a reason code and a cursor come from Vora: made safe too.
func TestIDsAndCursorsAreMadeSafe(t *testing.T) {
	if got := shortID("ab\x1b[2Jcdefgh"); got != "ab�[2Jcd" {
		t.Errorf("shortID = %q", got)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"data":[],"next_cursor":"c\u001b]0;pwn\u0007"}`)
	}))
	t.Cleanup(srv.Close)
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"findings", "list", "--url", srv.URL}, Env{
		Stdout: &stdout, Stderr: &stderr, ConfigDir: t.TempDir(),
		Getenv: func(name string) string {
			return map[string]string{"VORA_TOKEN": "vorap_test", "VORA_ORG": "acme", "VORA_WORKSPACE": "produccion"}[name]
		},
		HTTPClient: srv.Client(),
	})
	if code != ExitOK || strings.ContainsAny(stderr.String(), "\x1b\x07") {
		t.Errorf("exit = %d; stderr = %q", code, stderr.String())
	}
}

// An accepted finding has a reason and no code: no empty parentheses.
func TestStatusWithoutCode(t *testing.T) {
	if got := statusText(&api.Finding{Status: "acknowledged", StatusReason: "Known and scheduled"}); got != "acknowledged: Known and scheduled" {
		t.Errorf("statusText = %q", got)
	}
	if got := statusText(&api.Finding{Status: "dismissed", StatusReason: "Sanitized", StatusReasonCode: "not_exploitable"}); got != "dismissed (not_exploitable): Sanitized" {
		t.Errorf("statusText = %q", got)
	}
}

// A finding without a line is its path alone in a table.
func TestWhereWithoutALine(t *testing.T) {
	if got := where(api.Finding{FilePath: "mix.lock"}); got != "mix.lock" {
		t.Errorf("where = %q", got)
	}
	if got := where(api.Finding{FilePath: "a.ex", LineStart: 3, LineEnd: 9}); got != "a.ex:3" {
		t.Errorf("where = %q", got)
	}
}
