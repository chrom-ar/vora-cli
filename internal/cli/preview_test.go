package cli

import (
	"strings"
	"testing"
	"time"

	"github.com/chrom-ar/vora-cli/internal/api"
	"github.com/chrom-ar/vora-cli/internal/channel/channeltest"
)

// rules preview --wait follows the preview on the socket: its progress
// on stderr, the summary on stdout once Vora says it ended.
func TestRulesPreviewWait(t *testing.T) {
	const id = "5e1a2b3c-cccc-4ccc-8ccc-cccccccccccc"
	path := "GET /api/v1/orgs/acme/workspaces/produccion/rules/" + id + "/preview"
	running := `{"state":"running","current":true,"evaluated":0,"private_skipped":0,"resolves":0,"near_misses":0,"finished_at":null}`
	done := `{"state":"done","current":true,"evaluated":4,"private_skipped":0,"resolves":1,"near_misses":0,"finished_at":"2026-12-05T12:00:00Z"}`
	v := newLiveVora(t, channeltest.Options{})
	v.queued = map[string][]string{path: {running, running, done}}
	f := startVora(t, v, instant, time.Now, "rules", "preview", id, "--wait")
	joined(t, v)
	waitReads(t, v, path, 2)
	pushRaw(t, v, "preview", `{"state":"running","current":true,"evaluated":2,"private_skipped":0,"resolves":0,"near_misses":0,"finished_at":null}`)
	pushRaw(t, v, "ended", `{"preview":`+done+`}`)
	if code := f.exit(); code != ExitOK {
		t.Fatalf("exit = %d; stderr: %s", code, f.stderr.String())
	}
	if got := f.stdout.String(); got != "Preview of rule 5e1a2b3c: would resolve 1, nearly covers 0 (4 judged, 0 private skipped).\n" {
		t.Errorf("stdout = %q", got)
	}
	if !strings.Contains(f.stderr.String(), "Preview of rule 5e1a2b3c: running (2 judged so far).") {
		t.Errorf("stderr = %q", f.stderr.String())
	}
	if frames := v.Frames(); len(frames) == 0 || frames[0].Topic != "rule_preview:acme/produccion/"+id {
		t.Errorf("frames = %+v", frames)
	}
}

// waitReads waits until vora has made the request key n times.
func waitReads(t *testing.T, v *liveVora, key string, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		v.mu.Lock()
		got := v.reads[key]
		v.mu.Unlock()
		if got >= n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s read %d times, want %d", key, got, n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// A running preview isn't current yet: that's no earlier wording. Only
// counts from an earlier wording say so.
func TestPreviewLine(t *testing.T) {
	const id = "5e1a2b3c-cccc-4ccc-8ccc-cccccccccccc"
	for want, p := range map[string]api.RulePreview{
		"Preview of rule 5e1a2b3c: failed.":                    {State: "failed"},
		"Preview of rule 5e1a2b3c: running (0 judged so far).": {State: "running"},
		"Preview of rule 5e1a2b3c: would resolve 1, nearly covers 0 (4 judged, 0 private skipped), for an earlier wording; a new run is going.": {State: "done", Evaluated: 4, Resolves: 1},
		"Preview of rule 5e1a2b3c: would resolve 1, nearly covers 0 (4 judged, 0 private skipped).":                                             {State: "done", Current: true, Evaluated: 4, Resolves: 1},
	} {
		if got := previewLine(id, &p); got != want {
			t.Errorf("previewLine(%+v) =\n %q\nwant\n %q", p, got, want)
		}
	}
}

// create --preview --wait --json prints the rule, then the preview, each
// one JSON document a line, as scans start --follow --json does.
func TestRulesCreatePreviewWaitJSON(t *testing.T) {
	const id = "5e1a2b3c-cccc-4ccc-8ccc-cccccccccccc"
	path := "GET /api/v1/orgs/acme/workspaces/produccion/rules/" + id + "/preview"
	done := `{"state":"done","current":true,"evaluated":4,"private_skipped":0,"resolves":1,"near_misses":0,"finished_at":"2026-12-05T12:00:00Z"}`
	v := newLiveVora(t, channeltest.Options{})
	v.queued = map[string][]string{
		"POST /api/v1/orgs/acme/workspaces/produccion/rules": {`{"id":"` + id + `","kind":"prose","status":"proposed","statement":"x","preview":{"state":"running","current":false}}`},
		path: {done},
	}
	f := startVora(t, v, instant, time.Now, "rules", "create", "prose", "x", "--preview", "--wait", "--json")
	if code := f.exit(); code != ExitOK {
		t.Fatalf("exit = %d; stderr: %s", code, f.stderr.String())
	}
	lines := strings.Split(strings.TrimSuffix(f.stdout.String(), "\n"), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], `{"id":"`+id) || lines[1] != done {
		t.Errorf("stdout = %q", f.stdout.String())
	}
	if strings.Contains(f.stderr.String(), "vora rules preview") {
		t.Errorf("stderr hints at waiting while it waits: %q", f.stderr.String())
	}
}

// create --preview --wait says the rule is proposed and waits, without
// telling the person to run the wait it is doing.
func TestRulesCreatePreviewWait(t *testing.T) {
	const id = "5e1a2b3c-cccc-4ccc-8ccc-cccccccccccc"
	done := `{"state":"done","current":true,"evaluated":4,"private_skipped":0,"resolves":1,"near_misses":0,"finished_at":"2026-12-05T12:00:00Z"}`
	v := newLiveVora(t, channeltest.Options{})
	v.queued = map[string][]string{
		"POST /api/v1/orgs/acme/workspaces/produccion/rules":                   {`{"id":"` + id + `","kind":"prose","status":"proposed","statement":"x","preview":{"state":"running","current":false}}`},
		"GET /api/v1/orgs/acme/workspaces/produccion/rules/" + id + "/preview": {done},
	}
	f := startVora(t, v, instant, time.Now, "rules", "create", "prose", "x", "--preview", "--wait")
	if code := f.exit(); code != ExitOK {
		t.Fatalf("exit = %d; stderr: %s", code, f.stderr.String())
	}
	if got := f.stdout.String(); !strings.HasPrefix(got, "Rule 5e1a2b3c proposed; its preview is running.\n") || strings.Contains(got, "--wait") {
		t.Errorf("stdout = %q", got)
	}
}

// rules show's Preview line: only a done run can be of an earlier
// wording; a failed one always reads current false.
func TestPreviewText(t *testing.T) {
	for want, p := range map[string]api.PreviewState{
		"failed":                        {State: "failed"},
		"running":                       {State: "running"},
		"done":                          {State: "done", Current: true},
		"done (for an earlier wording)": {State: "done"},
	} {
		if got := previewText(&p); got != want {
			t.Errorf("previewText(%+v) = %q, want %q", p, got, want)
		}
	}
}
