package cli

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/chrom-ar/vora-cli/internal/channel/channeltest"
)

func TestConfirm(t *testing.T) {
	for in, want := range map[string]bool{"y\n": true, "YES\n": true, " yes \n": true, "\n": false, "n\n": false, "": false, "yep\n": false} {
		var out bytes.Buffer
		if got := confirm(strings.NewReader(in), &out, "Delete webhook 7f0b1c2d (Triage agent)?"); got != want {
			t.Errorf("confirm(%q) = %v", in, got)
		}
		if out.String() != "Delete webhook 7f0b1c2d (Triage agent)? [y/N] " {
			t.Errorf("asked %q", out.String())
		}
	}
}

// In a terminal, delete asks; only a yes sends the DELETE.
func TestDeleteAsks(t *testing.T) {
	const id = "7f0b1c2d-dddd-4ddd-8ddd-dddddddddddd"
	path := "/api/v1/orgs/acme/workspaces/produccion/webhooks/" + id
	for answer, deleted := range map[string]bool{"n\n": false, "y\n": true} {
		v := newLiveVora(t, channeltest.Options{})
		v.queued = map[string][]string{
			"GET " + path:    {`{"id":"` + id + `","name":"Triage agent","url":"https://agent.example.com/vora","events":["scan.finished"],"created_at":"2026-12-05T12:00:00Z"}`},
			"DELETE " + path: {``},
		}
		var stdout, stderr bytes.Buffer
		env := Env{
			Stdout: &stdout, Stderr: &stderr, Stdin: strings.NewReader(answer), StdinIsTerminal: true,
			ConfigDir: t.TempDir(), Location: time.UTC, HTTPClient: &http.Client{},
			Getenv: func(name string) string {
				return map[string]string{"VORA_TOKEN": "vorap_test", "VORA_ORG": "acme", "VORA_WORKSPACE": "produccion"}[name]
			},
		}
		code := Run(context.Background(), []string{"webhooks", "delete", id, "--url", v.URL}, env)
		v.mu.Lock()
		sent := v.reads["DELETE "+path] > 0
		v.mu.Unlock()
		if code != 0 || sent != deleted {
			t.Errorf("answer %q: exit %d, deleted %v; stderr %q", answer, code, sent, stderr.String())
		}
		if !strings.Contains(stderr.String(), "Delete webhook 7f0b1c2d (Triage agent)? [y/N]") {
			t.Errorf("answer %q: stderr %q", answer, stderr.String())
		}
		if !deleted && !strings.Contains(stderr.String(), "Not deleted.") {
			t.Errorf("stderr %q", stderr.String())
		}
	}
}

// A delivery prefix is looked for page by page, and the search stops at
// the page that has it.
func TestDeliveryPrefixStopsAtItsPage(t *testing.T) {
	const id = "7f0b1c2d-dddd-4ddd-8ddd-dddddddddddd"
	path := "/api/v1/orgs/acme/workspaces/produccion/webhooks/" + id
	const found = "9a8b7c6d-ffff-4fff-8fff-ffffffffffff"
	v := newLiveVora(t, channeltest.Options{})
	v.queued = map[string][]string{
		"GET " + path + "/deliveries": {
			`{"data":[{"id":"11111111-ffff-4fff-8fff-ffffffffffff","event":"scan.finished","status":"delivered"}],"next_cursor":"c2"}`,
			`{"data":[{"id":"` + found + `","event":"scan.failed","status":"failed"}],"next_cursor":"c3"}`,
			`{"data":[],"next_cursor":null}`,
		},
		"POST " + path + "/deliveries/" + found + "/redeliver": {``},
	}
	f := startVora(t, v, instant, time.Now, "webhooks", "redeliver", id, "9a8b7c6d")
	if code := f.exit(); code != 0 {
		t.Fatalf("exit %d: %s", code, f.stderr.String())
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if n := v.reads["GET "+path+"/deliveries"]; n != 2 {
		t.Errorf("deliveries read %d times, want 2", n)
	}
	if v.reads["POST "+path+"/deliveries/"+found+"/redeliver"] != 1 {
		t.Error("not redelivered")
	}
}
