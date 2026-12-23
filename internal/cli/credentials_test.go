package cli

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/chrom-ar/vora-cli/internal/channel/channeltest"
)

// In a terminal, accept names the service, address and header, without the
// server's control characters; only a yes sends the POST.
func TestAcceptAsks(t *testing.T) {
	const id = "2e3f4a5b-9999-4999-8999-999999999999"
	base := "/api/v1/orgs/acme/workspaces/produccion/credential-proposals"
	for answer, accepted := range map[string]bool{"n\n": false, "\n": false, "y\n": true} {
		v := newLiveVora(t, channeltest.Options{})
		v.queued = map[string][]string{
			"GET " + base:                         {`{"data":[{"id":"` + id + `","finding_id":"3f1c9a52-6b7e-4d21-9c0a-52e4b6a8d0f1","kind":"custom","name":"Led\u001b[2Jger\u202ely","domain":"api.ledgerly.example","url":"https://api.ledgerly.example/v1/me","header":"x-api-key","state":"pending"}]}`},
			"POST " + base + "/" + id + "/accept": {`{"id":"CredHostAcme","kind":"custom","url":"https://api.ledgerly.example/v1/me"}`},
		}
		var stdout, stderr bytes.Buffer
		env := Env{
			Stdout: &stdout, Stderr: &stderr, Stdin: strings.NewReader(answer), StdinIsTerminal: true,
			ConfigDir: t.TempDir(), Location: time.UTC, HTTPClient: &http.Client{},
			Getenv: func(name string) string {
				return map[string]string{"VORA_TOKEN": "vorap_test", "VORA_ORG": "acme", "VORA_WORKSPACE": "produccion"}[name]
			},
		}
		code := Run(context.Background(), []string{"credentials", "accept", "2e3f4a5b", "--domain", "api.ledgerly.example", "--url", v.URL}, env)
		v.mu.Lock()
		sent := v.reads["POST "+base+"/"+id+"/accept"] > 0
		v.mu.Unlock()
		if code != 0 || sent != accepted {
			t.Errorf("answer %q: exit %d, accepted %v; stderr %q", answer, code, sent, stderr.String())
		}
		if !strings.Contains(stderr.String(), "to\n  https://api.ledgerly.example/v1/me, in the header x-api-key\n") || !strings.Contains(stderr.String(), "Accept? [y/N]") || strings.ContainsAny(stderr.String(), "\x1b\u202e") {
			t.Errorf("asked %q", stderr.String())
		}
		if !accepted && !strings.Contains(stderr.String(), "Not accepted.") {
			t.Errorf("stderr %q", stderr.String())
		}
	}
}

// The answer to accept can be lost after Vora took it: it isn't said to
// have failed.
func TestAcceptLostAnswer(t *testing.T) {
	const id = "2e3f4a5b-9999-4999-8999-999999999999"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			panic(http.ErrAbortHandler)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[{"id":"`+id+`","kind":"custom","name":"L","domain":"x.test","url":"https://x.test/me","state":"pending"}]}`)
	}))
	defer srv.Close()
	var stdout, stderr bytes.Buffer
	env := Env{
		Stdout: &stdout, Stderr: &stderr, Stdin: strings.NewReader(""), ConfigDir: t.TempDir(), Location: time.UTC, HTTPClient: &http.Client{},
		Getenv: func(name string) string {
			return map[string]string{"VORA_TOKEN": "vorap_test", "VORA_ORG": "acme", "VORA_WORKSPACE": "produccion"}[name]
		},
	}
	code := Run(context.Background(), []string{"credentials", "accept", id, "--domain", "X.test", "--yes", "--url", srv.URL}, env)
	if code != ExitError || !strings.Contains(stderr.String(), "Vora may have accepted it: check vora credentials") {
		t.Errorf("exit %d, stderr %q", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "https://x.test/me, in the header authorization") {
		t.Errorf("stderr %q", stderr.String())
	}
}
