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

// atTerminal runs vora in a terminal where answer is typed.
func atTerminal(t *testing.T, v *liveVora, answer string, args ...string) (code int, stderr string) {
	t.Helper()
	var out, errs bytes.Buffer
	env := Env{
		Stdout: &out, Stderr: &errs, Stdin: strings.NewReader(answer), StdinIsTerminal: true,
		ConfigDir: t.TempDir(), Location: time.UTC, HTTPClient: &http.Client{},
		Getenv: func(name string) string {
			return map[string]string{"VORA_TOKEN": "vorap_test", "VORA_ORG": "acme", "VORA_WORKSPACE": "produccion"}[name]
		},
	}
	code = Run(context.Background(), append(args, "--url", v.URL), env)
	return code, errs.String()
}

func (v *liveVora) wasSent(route string) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.reads[route] > 0
}

const tenantPath = "/api/v1/orgs/acme/workspaces/produccion"

// approve names the pull request, its text made safe, and only a yes
// sends it.
func TestApproveAsks(t *testing.T) {
	scan := tenantPath + "/scans/" + followedID
	for answer, approved := range map[string]bool{"n\n": false, "": false, "y\n": true} {
		v := newLiveVora(t, channeltest.Options{})
		v.queued = map[string][]string{
			"GET " + scan:               {`{"id":"` + followedID + `","status":"skipped","needs_approval":true,"repository":{"full_name":"acme/api"},"pull_request":{"number":167,"title":"Fix\u001b[2J a \u202etypo"}}`},
			"POST " + scan + "/approve": {`{"id":"78c3f3b8-da06-42c6-a2d5-261909f9bbb7","status":"in_progress","repository":{"full_name":"acme/api"},"pull_request":{"number":167,"title":"x"}}`},
		}
		code, stderr := atTerminal(t, v, answer, "scans", "approve", followedID)
		if sent := v.wasSent("POST " + scan + "/approve"); code != 0 || sent != approved {
			t.Errorf("answer %q: exit %d, approved %v; stderr %q", answer, code, sent, stderr)
		}
		if !strings.Contains(stderr, "#167 of acme/api, from outside the project: Fix�[2J a �typo\n") || !strings.Contains(stderr, "its later pushes too. Approve? [y/N]") {
			t.Errorf("asked %q", stderr)
		}
		if !approved && !strings.Contains(stderr, "Not approved.") {
			t.Errorf("stderr %q", stderr)
		}
	}
}

// A scan that isn't waiting is refused before any question.
func TestApproveNotWaiting(t *testing.T) {
	v := newLiveVora(t, channeltest.Options{})
	code, stderr := atTerminal(t, v, "y\n", "scans", "approve", followedID)
	if code != ExitError || strings.Contains(stderr, "[y/N]") || !strings.Contains(stderr, "isn't waiting for approval") {
		t.Errorf("exit %d; stderr %q", code, stderr)
	}
}

// A scan its pull request moved on from may still be approved: Vora says.
func TestApproveAnOlderScan(t *testing.T) {
	scan := tenantPath + "/scans/" + followedID
	v := newLiveVora(t, channeltest.Options{})
	v.queued = map[string][]string{
		"GET " + scan:               {`{"id":"` + followedID + `","status":"skipped","needs_approval":false,"repository":{"full_name":"acme/api"},"pull_request":{"number":167,"title":"x"}}`},
		"POST " + scan + "/approve": {`{"error":{"code":"not_waiting","message":"That scan isn't waiting for approval."}}`},
	}
	code, stderr := atTerminal(t, v, "y\n", "scans", "approve", followedID)
	if code != ExitError || !v.wasSent("POST "+scan+"/approve") || !strings.Contains(stderr, "[y/N]") {
		t.Errorf("exit %d; stderr %q", code, stderr)
	}
}

// inherit doesn't ask when outsiders already don't wait there.
func TestInheritAlreadyOffDoesNotAsk(t *testing.T) {
	repo := tenantPath + "/repositories/RepApi7Kq2Xp/outsiders"
	v := newLiveVora(t, channeltest.Options{})
	v.queued = map[string][]string{
		"GET " + tenantPath + "/outsiders": {`{"ask":false}`},
		"GET " + repo:                      {`{"ask":false,"effective":false}`},
		"PUT " + repo:                      {`{"ask":null,"effective":false}`},
	}
	code, stderr := atTerminal(t, v, "", "settings", "edit", "--ask-outsiders", "inherit", "--repo", "RepApi7Kq2Xp")
	if code != 0 || !v.wasSent("PUT "+repo) || strings.Contains(stderr, "[y/N]") {
		t.Errorf("exit %d; stderr %q", code, stderr)
	}
}

// Letting outsiders' pull requests through asks, for the workspace and for a
// repository that would inherit it.
func TestAskOutsidersOffAsks(t *testing.T) {
	repo := tenantPath + "/repositories/RepApi7Kq2Xp/outsiders"
	for name, args := range map[string][]string{
		"PUT " + tenantPath + "/outsiders": {"settings", "edit", "--ask-outsiders", "off"},
		"PUT " + repo:                      {"settings", "edit", "--ask-outsiders", "inherit", "--repo", "RepApi7Kq2Xp"},
		"PUT " + repo + " ":                {"settings", "edit", "--ask-outsiders", "off", "--repo", "RepApi7Kq2Xp"},
	} {
		name = strings.TrimSpace(name)
		for answer, changed := range map[string]bool{"n\n": false, "y\n": true} {
			v := newLiveVora(t, channeltest.Options{})
			v.queued = map[string][]string{
				"GET " + tenantPath + "/outsiders": {`{"ask":false}`},
				"PUT " + tenantPath + "/outsiders": {`{"ask":false}`},
				"GET " + repo:                      {`{"ask":true,"effective":true}`},
				"PUT " + repo:                      {`{"ask":null,"effective":false}`},
			}
			code, stderr := atTerminal(t, v, answer, args...)
			if code != 0 || v.wasSent(name) != changed || !strings.Contains(stderr, "will be scanned now") {
				t.Errorf("%s, answer %q: exit %d, sent %v; stderr %q", name, answer, code, v.wasSent(name), stderr)
			}
		}
	}
}

// The estimate's repository is named safely.
func TestEstimateNameIsMadeSafe(t *testing.T) {
	v := newLiveVora(t, channeltest.Options{})
	v.queued = map[string][]string{
		"GET " + tenantPath + "/repositories":                       {`{"data":[{"id":"RepApi7Kq2Xp","full_name":"acme/a\u001b[2J"}],"next_cursor":null}`},
		"GET " + tenantPath + "/repositories/RepApi7Kq2Xp/estimate": {`{"status":"ready","head_sha":"5e6f\u001b","files":1,"batches":1,"cost_usd":1,"seconds":1}`},
	}
	f := startVora(t, v, instant, time.Now, "scans", "estimate", "acme/a\x1b[2J")
	if code := f.exit(); code != 0 || strings.Contains(f.stdout.String(), "\x1b") || !strings.Contains(f.stdout.String(), "acme/a�[2J") {
		t.Errorf("exit %d; stdout %q; stderr %q", code, f.stdout.String(), f.stderr.String())
	}
}

func TestRemoveDomainAsks(t *testing.T) {
	const domains = "/api/v1/orgs/acme/domains"
	for answer, removed := range map[string]bool{"n\n": false, "y\n": true} {
		v := newLiveVora(t, channeltest.Options{})
		v.queued = map[string][]string{
			"GET " + domains:              {`{"data":[{"id":"Dom1","name":"example.com","verified_at":"2026-12-05T12:00:00Z"}]}`},
			"DELETE " + domains + "/Dom1": {`{}`},
		}
		code, stderr := atTerminal(t, v, answer, "orgs", "domains", "remove", "example.com")
		if code != 0 || v.wasSent("DELETE "+domains+"/Dom1") != removed || !strings.Contains(stderr, "Remove example.com?") {
			t.Errorf("answer %q: exit %d; stderr %q", answer, code, stderr)
		}
	}
}
