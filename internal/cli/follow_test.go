package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chrom-ar/vora-cli/internal/api"
	"github.com/chrom-ar/vora-cli/internal/channel/channeltest"
)

const followedID = "0f81d935-f69b-47e2-9da3-2e5f54f5e7f0"

const openFinding = `{"id":"3f1c9a52-6b7e-4d21-9c0a-52e4b6a8d0f1","scan_id":"` + followedID + `","severity":"high","status":"open","title":"User input reaches a shell","file_path":"lib/app/shell.ex","line_start":12,"line_end":14,"inserted_at":"2026-12-05T12:00:00Z","repository":{"id":"RepApi7Kq2Xp","full_name":"acme/api"}}`

const dismissedFinding = `{"id":"bf080ece-0000-4000-8000-000000000000","scan_id":"` + followedID + `","severity":"high","status":"dismissed","status_reason_code":"false_positive","title":"Old key in a test","file_path":"lib/auth.ex","line_start":14,"inserted_at":"2026-12-05T11:00:00Z","status_changed_at":"2026-12-05T12:01:00Z","repository":{"id":"RepApi7Kq2Xp","full_name":"acme/api"}}`

// liveVora is a fake Vora on one origin: the followed scan and its
// findings over REST, which a test changes as it goes, and its socket.
type liveVora struct {
	*channeltest.Server
	mu        sync.Mutex
	status    string
	scanError string
	findings  []string
	revoked   bool
	expired   bool // Every REST answer is 401 token_expired.

	findingsReads int
	// revokeAfter, when set, revokes the token once the scan has been
	// read that many times.
	revokeAfter int
	scanReads   int
	// fixed is the answers to /findings/<id>/fixed, in turn; the last
	// one repeats.
	fixed      []string
	fixedReads int
	// queued is answers by "METHOD path", in turn; the last repeats.
	queued map[string][]string
	reads  map[string]int
}

func newLiveVora(t *testing.T, socket channeltest.Options, findings ...string) *liveVora {
	v := &liveVora{status: "in_progress", findings: findings}
	socket.REST = http.HandlerFunc(v.serveREST)
	v.Server = channeltest.New(t, socket)
	return v
}

func (v *liveVora) set(status, scanError string, findings ...string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.status, v.scanError, v.findings = status, scanError, findings
}

func (v *liveVora) serveREST(w http.ResponseWriter, r *http.Request) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.revoked {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":{"code":"unauthorized","message":"The token was revoked."}}`)
		return
	}
	if v.expired {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":{"code":"token_expired","message":"This token has expired. Make a new one, or run vora login again."}}`)
		return
	}
	if answers := v.queued[r.Method+" "+r.URL.Path]; len(answers) > 0 {
		if v.reads == nil {
			v.reads = map[string]int{}
		}
		key := r.Method + " " + r.URL.Path
		answer := answers[min(v.reads[key], len(answers)-1)]
		v.reads[key]++
		if strings.HasPrefix(answer, `{"error"`) {
			w.WriteHeader(http.StatusConflict)
		} else if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusAccepted)
		}
		_, _ = io.WriteString(w, answer)
		return
	}
	switch r.URL.Path {
	case "/api/v1/orgs/acme/workspaces/produccion/scans/" + followedID:
		v.scanReads++
		if v.revokeAfter > 0 && v.scanReads > v.revokeAfter {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"error":{"code":"unauthorized","message":"The token was revoked."}}`)
			return
		}
		errText, _ := json.Marshal(v.scanError)
		fmt.Fprintf(w, `{"id":%q,"status":%q,"error":%s,"ref":"master","repository":{"id":"RepApi7Kq2Xp","full_name":"acme/api"},"findings_count":%d,"by_severity":{"high":%d,"medium":0,"low":0,"info":0}}`,
			followedID, v.status, errText, len(v.findings), len(v.findings))
	case "/api/v1/orgs/acme/workspaces/produccion/findings/" + fixedID + "/fixed":
		_, _ = io.WriteString(w, v.fixed[min(v.fixedReads, len(v.fixed)-1)])
		v.fixedReads++
	case "/api/v1/orgs/acme/workspaces/produccion/findings":
		v.findingsReads++
		fmt.Fprintf(w, `{"data":[%s],"next_cursor":null}`, strings.Join(v.findings, ","))
	default:
		http.NotFound(w, r)
	}
}

// following is one vora run in the background.
type following struct {
	t              *testing.T
	stdout, stderr bytes.Buffer
	code           chan int
}

func startFollow(t *testing.T, v *liveVora, sleep func(context.Context, time.Duration) error, args ...string) *following {
	t.Helper()
	return startVora(t, v, sleep, time.Now, append([]string{"scans", "follow", followedID}, args...)...)
}

// startVora runs vora with args against v in the background.
func startVora(t *testing.T, v *liveVora, sleep func(context.Context, time.Duration) error, now func() time.Time, args ...string) *following {
	t.Helper()
	f := &following{t: t, code: make(chan int, 1)}
	env := Env{
		Stdout: &f.stdout, Stderr: &f.stderr, ConfigDir: t.TempDir(), Location: time.UTC,
		Getenv: func(name string) string {
			return map[string]string{"VORA_TOKEN": "vorap_test", "VORA_ORG": "acme", "VORA_WORKSPACE": "produccion"}[name]
		},
		HTTPClient: &http.Client{},
		Sleep:      sleep,
		Now:        now,
	}
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	go func() {
		f.code <- Run(ctx, append(args, "--url", v.URL), env)
	}()
	return f
}

func (f *following) exit() int {
	f.t.Helper()
	select {
	case c := <-f.code:
		return c
	case <-time.After(5 * time.Second):
		f.t.Fatal("vora didn't end")
		return -1
	}
}

func joined(t *testing.T, v *liveVora) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := v.WaitJoins(ctx, 1); err != nil {
		t.Fatal(err)
	}
}

func pushRaw(t *testing.T, v *liveVora, event, payload string) {
	t.Helper()
	if err := v.Push(event, json.RawMessage(payload)); err != nil {
		t.Fatal(err)
	}
}

func instant(ctx context.Context, _ time.Duration) error { return ctx.Err() }

// Live: the backlog, a finding pushed, then the end.
func TestFollowLive(t *testing.T) {
	v := newLiveVora(t, channeltest.Options{}, openFinding)
	f := startFollow(t, v, instant)
	joined(t, v)
	v.set("scanned", "", openFinding, dismissedFinding)
	pushRaw(t, v, "finding", dismissedFinding)
	pushRaw(t, v, "ended", `{"scan":{"id":"`+followedID+`","status":"scanned"}}`)
	if code := f.exit(); code != ExitOK {
		t.Fatalf("exit = %d; stderr: %s", code, f.stderr.String())
	}
	want := "12:00:00  high  User input reaches a shell (3f1c9a52) lib/app/shell.ex:12\n" +
		"12:01:00  high  Old key in a test (bf080ece) lib/auth.ex:14 — dismissed (false_positive)\n" +
		"Scan 0f81d935 of acme/api on master finished: scanned, 2 findings; to decide: 2 high, 0 medium, 0 low, 0 info.\n"
	if f.stdout.String() != want {
		t.Errorf("stdout =\n%s\nwant\n%s", f.stdout.String(), want)
	}
	if !strings.Contains(f.stderr.String(), "Scan 0f81d935: in_progress.\n") || !strings.Contains(f.stderr.String(), "Scan 0f81d935: scanned.\n") {
		t.Errorf("stderr = %q", f.stderr.String())
	}
}

// --json: every line on stdout is one event.
func TestFollowJSONLines(t *testing.T) {
	v := newLiveVora(t, channeltest.Options{}, openFinding)
	f := startFollow(t, v, instant, "--json")
	joined(t, v)
	v.set("scanned", "", openFinding, dismissedFinding)
	pushRaw(t, v, "finding", dismissedFinding)
	pushRaw(t, v, "ended", `{"scan":{"id":"`+followedID+`","status":"scanned"}}`)
	if code := f.exit(); code != ExitOK {
		t.Fatalf("exit = %d; stderr: %s", code, f.stderr.String())
	}
	var events []string
	for _, line := range strings.Split(strings.TrimSuffix(f.stdout.String(), "\n"), "\n") {
		var e struct {
			Event string          `json:"event"`
			Data  json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal([]byte(line), &e); err != nil || len(e.Data) == 0 {
			t.Fatalf("not an event line: %q (%v)", line, err)
		}
		events = append(events, e.Event)
	}
	if got := strings.Join(events, ","); got != "scan,finding,finding,scan,ended" {
		t.Errorf("events = %s", got)
	}
}

// A revoked token: the socket refuses, REST says 401, exit 3 at once,
// with no retry announced.
func TestFollowRevoked(t *testing.T) {
	v := newLiveVora(t, channeltest.Options{Token: "another"})
	v.revokeAfter = 1
	sleeps := 0
	f := startFollow(t, v, func(ctx context.Context, _ time.Duration) error {
		sleeps++
		return ctx.Err()
	})
	if code := f.exit(); code != ExitAuth {
		t.Fatalf("exit = %d; stderr: %s", code, f.stderr.String())
	}
	if !strings.Contains(f.stderr.String(), "run: vora login") || strings.Contains(f.stderr.String(), "trying again") || sleeps != 0 {
		t.Errorf("sleeps %d; stderr = %q", sleeps, f.stderr.String())
	}
}

// A status is said once, however often Vora pushes it.
func TestStatusSaidOnChange(t *testing.T) {
	v := newLiveVora(t, channeltest.Options{})
	f := startFollow(t, v, instant)
	joined(t, v)
	pushRaw(t, v, "scan", `{"id":"`+followedID+`","status":"in_progress"}`)
	pushRaw(t, v, "scan", `{"id":"`+followedID+`","status":"in_progress"}`)
	v.set("scanned", "")
	pushRaw(t, v, "ended", `{"scan":{"id":"`+followedID+`","status":"scanned"}}`)
	if code := f.exit(); code != ExitOK {
		t.Fatalf("exit = %d; stderr: %s", code, f.stderr.String())
	}
	if n := strings.Count(f.stderr.String(), "Scan 0f81d935: in_progress."); n != 1 {
		t.Errorf("said %d times; stderr = %q", n, f.stderr.String())
	}
}

// Vora's text is made safe in a finding's line and in the end.
func TestFollowTextIsMadeSafe(t *testing.T) {
	v := newLiveVora(t, channeltest.Options{})
	f := startFollow(t, v, instant)
	joined(t, v)
	hostile := strings.Replace(openFinding, "User input reaches a shell", `Boom\u001b[2J`, 1)
	v.set("failed", "Ring\a", hostile)
	pushRaw(t, v, "finding", hostile)
	pushRaw(t, v, "ended", `{"scan":{"id":"`+followedID+`","status":"failed"}}`)
	if code := f.exit(); code != ExitScan {
		t.Fatalf("exit = %d; stderr: %s", code, f.stderr.String())
	}
	out := f.stdout.String() + f.stderr.String()
	if strings.ContainsAny(out, "\x1b\a") {
		t.Errorf("a raw control character was printed: %q", out)
	}
	if !strings.Contains(f.stdout.String(), "Boom�[2J") || !strings.Contains(f.stdout.String(), "failed: Ring�.") {
		t.Errorf("stdout = %q", f.stdout.String())
	}
}

// Progress by batches is said when the numbers change, not each push.
func TestFollowBatches(t *testing.T) {
	v := newLiveVora(t, channeltest.Options{})
	f := startFollow(t, v, instant)
	joined(t, v)
	for _, done := range []int{1, 1, 2} {
		pushRaw(t, v, "scan", fmt.Sprintf(`{"id":%q,"status":"in_progress","full":true,"batches":{"total":17,"done":%d,"failed":1}}`, followedID, done))
	}
	pushRaw(t, v, "scan", `{"id":"`+followedID+`","status":"in_progress","batches":null}`)
	v.set("scanned", "")
	pushRaw(t, v, "ended", `{"scan":{"id":"`+followedID+`","status":"scanned"}}`)
	if code := f.exit(); code != ExitOK || strings.Contains(f.stderr.String(), ": .") {
		t.Fatalf("exit = %d; stderr: %s", code, f.stderr.String())
	}
	for _, line := range []string{"batches 1 of 17 done, 1 failed.\n", "batches 2 of 17 done, 1 failed.\n"} {
		if n := strings.Count(f.stderr.String(), line); n != 1 {
			t.Errorf("%q said %d times; stderr = %q", line, n, f.stderr.String())
		}
	}
}

// Vora said the scan ended but keeps answering that it runs: what it
// reviewed isn't known, so --fail-on can't pass.
func TestUnconfirmedEndIsNotAPass(t *testing.T) {
	for want, args := range map[int][]string{ExitOK: nil, ExitScan: {"--fail-on", "high"}} {
		v := newLiveVora(t, channeltest.Options{})
		f := startFollow(t, v, instant, args...)
		joined(t, v)
		pushRaw(t, v, "ended", `{"scan":{"id":"`+followedID+`","status":"scanned"}}`)
		if code := f.exit(); code != want {
			t.Fatalf("exit = %d, want %d; stderr: %s", code, want, f.stderr.String())
		}
		if !strings.Contains(f.stderr.String(), "warning: the scan ended, but Vora still answers that it is running") {
			t.Errorf("stderr = %q", f.stderr.String())
		}
	}
}

// Vora may take a moment to answer that the scan ended.
func TestLateEndIsReadAgain(t *testing.T) {
	v := newLiveVora(t, channeltest.Options{})
	reads := 0
	f := startFollow(t, v, func(ctx context.Context, _ time.Duration) error {
		if reads++; reads == 2 {
			v.set("scanned", "")
		}
		return ctx.Err()
	}, "--fail-on", "high")
	joined(t, v)
	pushRaw(t, v, "ended", `{"scan":{"id":"`+followedID+`","status":"scanned"}}`)
	if code := f.exit(); code != ExitOK || strings.Contains(f.stderr.String(), "warning") {
		t.Fatalf("exit = %d; stderr: %s", code, f.stderr.String())
	}
}

// An end vora doesn't know is never a pass.
func TestUnknownEndIsNotAPass(t *testing.T) {
	v := newLiveVora(t, channeltest.Options{})
	f := startFollow(t, v, instant, "--fail-on", "high")
	joined(t, v)
	pushRaw(t, v, "ended", `{"scan":{"id":"`+followedID+`","status":"cancelled"}}`)
	if code := f.exit(); code != ExitScan {
		t.Fatalf("exit = %d; stdout: %s; stderr: %s", code, f.stdout.String(), f.stderr.String())
	}
}

// A scan kept apart says so as it ends, as start and show do.
func TestEndLineSaysKeptApart(t *testing.T) {
	s := &api.Scan{ID: followedID, Status: "scanned", Ref: "master", Scope: "commit:ffff"}
	s.Repository.FullName = "acme/tienda"
	if got, want := endLine(s), "Scan 0f81d935 of acme/tienda on master (kept apart: commit:ffff) finished: scanned, 0 findings."; got != want {
		t.Errorf("endLine = %q, want %q", got, want)
	}
}

// A follow that outlives its token says it expired, not that it was
// revoked, whether the stream says so or, on an older Vora, only
// "unauthorized", when vora asks /me.
func TestFollowTokenExpired(t *testing.T) {
	for _, code := range []string{"unauthorized", "token_expired"} {
		t.Run(code, func(t *testing.T) {
			v := newLiveVora(t, channeltest.Options{})
			f := startFollow(t, v, instant, "--json")
			joined(t, v)
			filled(t, v)
			v.mu.Lock()
			v.expired = true
			v.mu.Unlock()
			pushRaw(t, v, "access_lost", `{"error":{"code":"`+code+`"}}`)
			if code := f.exit(); code != ExitAuth {
				t.Fatalf("exit = %d; stderr: %s", code, f.stderr.String())
			}
			if !strings.Contains(f.stderr.String(), `"code":"token_expired"`) || !strings.Contains(f.stderr.String(), "This token has expired") {
				t.Errorf("stderr = %q", f.stderr.String())
			}
		})
	}
}

// filled waits until vora has read the scan's findings both times:
// before joining the stream, and once joined.
func filled(t *testing.T, v *liveVora) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		v.mu.Lock()
		n := v.findingsReads
		v.mu.Unlock()
		if n >= 2 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("vora didn't read the findings")
		}
		time.Sleep(5 * time.Millisecond)
	}
}
