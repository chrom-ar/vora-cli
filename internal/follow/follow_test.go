package follow_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chrom-ar/vora-cli/internal/api"
	"github.com/chrom-ar/vora-cli/internal/channel"
	"github.com/chrom-ar/vora-cli/internal/channel/channeltest"
	"github.com/chrom-ar/vora-cli/internal/follow"
)

const (
	token  = "vorap_follow_test" //nolint:gosec // A fake token.
	scanID = "0f81d935-f69b-47e2-9da3-2e5f54f5e7f0"
	topic  = "scan:acme/produccion/" + scanID
	wait   = 5 * time.Second
)

func finding(id, status string) api.Finding { return api.Finding{ID: id, Status: status} }

func findingPush(id, status string) map[string]any { return map[string]any{"id": id, "status": status} }

// rest is a fake REST API: the scan, and its findings.
type rest struct {
	mu          sync.Mutex
	scan        api.Scan
	scanErr     error
	findings    []api.Finding
	findingsErr []error // answered first, in order
}

func (r *rest) Scan(context.Context) (*api.Scan, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.scanErr != nil {
		return nil, r.scanErr
	}
	s := r.scan
	return &s, nil
}

func (r *rest) Findings(ctx context.Context) ([]api.Finding, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(r.findingsErr) > 0 {
		err := r.findingsErr[0]
		r.findingsErr = r.findingsErr[1:]
		return nil, err
	}
	return slices.Clone(r.findings), nil
}

// set changes what REST answers from now on.
func (r *rest) set(status, scanError string, fs ...api.Finding) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.scan.Status, r.scan.Error, r.findings = status, scanError, fs
}

func running(fs ...api.Finding) *rest {
	return &rest{scan: api.Scan{ID: scanID, Status: "in_progress"}, findings: fs}
}

// run is one Run in the background, with what it reported.
type run struct {
	t      *testing.T
	cancel context.CancelFunc
	done   chan struct{}
	scan   *api.Scan
	err    error

	mu       sync.Mutex
	scans    []string
	findings []string // id:status
	retries  []time.Duration
	restWait []time.Duration
	dials    int
}

func (r *run) Findings() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.findings)
}

func (r *run) result() (*api.Scan, error) {
	r.t.Helper()
	select {
	case <-r.done:
		return r.scan, r.err
	case <-time.After(wait):
		r.t.Fatal("Run didn't return")
		return nil, nil
	}
}

func noLeaks(t *testing.T) {
	t.Helper()
	before := runtime.NumGoroutine()
	t.Cleanup(func() {
		deadline := time.Now().Add(wait)
		for runtime.NumGoroutine() > before {
			if time.Now().After(deadline) {
				buf := make([]byte, 1<<20)
				t.Errorf("%d goroutines left behind:\n%s", runtime.NumGoroutine()-before, buf[:runtime.Stack(buf, true)])
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	})
}

func noSleep(ctx context.Context, _ time.Duration) error { return ctx.Err() }

func start(t *testing.T, url string, r *rest, change func(*follow.Options)) *run {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	out := &run{t: t, cancel: cancel, done: make(chan struct{})}
	tr := &http.Transport{}
	t.Cleanup(tr.CloseIdleConnections)
	o := follow.Options{
		REST: r,
		Dial: func(ctx context.Context, onPush func(channel.Push)) (*channel.Conn, error) {
			out.mu.Lock()
			out.dials++
			out.mu.Unlock()
			return channel.Dial(ctx, channel.Options{
				URL: url, Token: token, HTTPClient: &http.Client{Transport: tr},
				ConnectTimeout: wait, JoinTimeout: wait, OnPush: onPush,
			})
		},
		URL:   url,
		Topic: topic,
		Scan: func(s api.Scan) {
			out.mu.Lock()
			defer out.mu.Unlock()
			out.scans = append(out.scans, s.Status)
		},
		Finding: func(f api.Finding) {
			out.mu.Lock()
			defer out.mu.Unlock()
			out.findings = append(out.findings, f.ID+":"+f.Status)
		},
		Reconnecting: func(in time.Duration, _ error) {
			out.mu.Lock()
			defer out.mu.Unlock()
			out.retries = append(out.retries, in)
		},
		RetryingREST: func(in time.Duration, _ error) {
			out.mu.Lock()
			defer out.mu.Unlock()
			out.restWait = append(out.restWait, in)
		},
		Sleep: noSleep,
	}
	if change != nil {
		change(&o)
	}
	go func() {
		defer close(out.done)
		out.scan, out.err = follow.Run(ctx, o)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-out.done:
		case <-time.After(wait):
			t.Error("Run didn't return after cancel")
		}
	})
	return out
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(wait)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func waitJoins(t *testing.T, srv *channeltest.Server, n int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), wait)
	defer cancel()
	if err := srv.WaitJoins(ctx, n); err != nil {
		t.Fatal(err)
	}
}

func push(t *testing.T, srv *channeltest.Server, event string, payload any) {
	t.Helper()
	if err := srv.Push(event, payload); err != nil {
		t.Fatal(err)
	}
}

func ended(status string) map[string]any {
	return map[string]any{"scan": map[string]any{"id": scanID, "status": status}}
}

// The findings over REST, then live ones, each once, until ended.
func TestBacklogThenLiveUntilEnded(t *testing.T) {
	noLeaks(t)
	srv := channeltest.New(t, channeltest.Options{Token: token})
	r := running(finding("a", "open"), finding("b", "open"))
	out := start(t, srv.URL, r, nil)
	waitJoins(t, srv, 1)
	eventually(t, "the backlog", func() bool { return len(out.Findings()) == 2 })
	push(t, srv, "scan", map[string]any{"id": scanID, "status": "in_progress"})
	push(t, srv, "finding", findingPush("c", "open"))
	eventually(t, "the pushed finding", func() bool { return len(out.Findings()) == 3 })
	r.set("scanned", "", finding("a", "open"), finding("b", "open"), finding("c", "open"))
	push(t, srv, "ended", ended("scanned"))
	scan, err := out.result()
	if err != nil || scan == nil || scan.Status != "scanned" {
		t.Fatalf("Run = %+v, %v", scan, err)
	}
	if got := out.Findings(); !slices.Equal(got, []string{"a:open", "b:open", "c:open"}) {
		t.Errorf("findings = %v", got)
	}
	if !slices.Equal(out.scans, []string{"in_progress", "in_progress", "scanned"}) {
		t.Errorf("scans = %v", out.scans)
	}
	if got := srv.Frames(); len(got) == 0 || got[0].Topic != topic {
		t.Errorf("joined %v", got)
	}
}

// A scan already over: its findings, and no socket at all.
func TestEndedScanNeedsNoSocket(t *testing.T) {
	noLeaks(t)
	r := &rest{scan: api.Scan{ID: scanID, Status: "failed", Error: "The clone timed out."}, findings: []api.Finding{finding("a", "open")}}
	out := start(t, "http://127.0.0.1:1", r, nil)
	scan, err := out.result()
	if err != nil || scan.Status != "failed" || !slices.Equal(out.Findings(), []string{"a:open"}) {
		t.Fatalf("Run = %+v, %v; findings %v", scan, err, out.Findings())
	}
	if out.dials != 0 {
		t.Errorf("dialed %d times, want none", out.dials)
	}
}

// A finding the gap fill read and the socket pushed is told once.
func TestFindingPrintedOnce(t *testing.T) {
	noLeaks(t)
	srv := channeltest.New(t, channeltest.Options{Token: token})
	r := running(finding("a", "open"))
	out := start(t, srv.URL, r, nil)
	waitJoins(t, srv, 1)
	push(t, srv, "finding", findingPush("a", "open"))
	r.set("scanned", "", finding("a", "open"))
	push(t, srv, "ended", ended("scanned"))
	if _, err := out.result(); err != nil {
		t.Fatal(err)
	}
	if got := out.Findings(); !slices.Equal(got, []string{"a:open"}) {
		t.Errorf("findings = %v", got)
	}
}

// A finding whose status changes is told again.
func TestChangedFindingToldAgain(t *testing.T) {
	noLeaks(t)
	srv := channeltest.New(t, channeltest.Options{Token: token})
	r := running()
	out := start(t, srv.URL, r, nil)
	waitJoins(t, srv, 1)
	push(t, srv, "finding", findingPush("a", "open"))
	push(t, srv, "finding", findingPush("a", "dismissed"))
	eventually(t, "both pushes", func() bool { return len(out.Findings()) == 2 })
	r.set("scanned", "", finding("a", "dismissed"))
	push(t, srv, "ended", ended("scanned"))
	if _, err := out.result(); err != nil {
		t.Fatal(err)
	}
	if got := out.Findings(); !slices.Equal(got, []string{"a:open", "a:dismissed"}) {
		t.Errorf("findings = %v", got)
	}
}

// At the end, REST has the last word: what it adds is told, and the
// scan returned is REST's.
func TestEndedCatchesUpOverREST(t *testing.T) {
	noLeaks(t)
	srv := channeltest.New(t, channeltest.Options{Token: token})
	r := running()
	out := start(t, srv.URL, r, nil)
	waitJoins(t, srv, 1)
	r.set("failed", "The clone timed out.", finding("d", "open"))
	push(t, srv, "ended", ended("failed"))
	scan, err := out.result()
	if err != nil || scan.Status != "failed" || scan.Error != "The clone timed out." {
		t.Fatalf("Run = %+v, %v", scan, err)
	}
	if got := out.Findings(); !slices.Equal(got, []string{"d:open"}) {
		t.Errorf("findings = %v", got)
	}
}

// A dropped socket reconnects and fills the gap.
func TestDropReconnectsAndFillsTheGap(t *testing.T) {
	noLeaks(t)
	srv := channeltest.New(t, channeltest.Options{Token: token})
	r := running(finding("a", "open"))
	out := start(t, srv.URL, r, nil)
	waitJoins(t, srv, 1)
	r.set("in_progress", "", finding("a", "open"), finding("b", "open"))
	srv.Drop()
	waitJoins(t, srv, 2)
	eventually(t, "the gap fill", func() bool { return len(out.Findings()) == 2 })
	r.set("scanned", "", finding("a", "open"), finding("b", "open"))
	push(t, srv, "ended", ended("scanned"))
	if _, err := out.result(); err != nil {
		t.Fatal(err)
	}
	if got := out.Findings(); !slices.Equal(got, []string{"a:open", "b:open"}) {
		t.Errorf("findings = %v", got)
	}
	if len(out.retries) != 1 || out.retries[0] != time.Second {
		t.Errorf("retries = %v", out.retries)
	}
}

// Losing access ends it, matching what each code means.
func TestAccessLostEnds(t *testing.T) {
	for code, want := range map[string]error{"unauthorized": channel.ErrRevoked, "token_expired": channel.ErrRevoked, "not_found": api.ErrNotFound, "forbidden": api.ErrForbidden} {
		t.Run(code, func(t *testing.T) {
			noLeaks(t)
			srv := channeltest.New(t, channeltest.Options{Token: token})
			out := start(t, srv.URL, running(), nil)
			waitJoins(t, srv, 1)
			push(t, srv, "access_lost", map[string]any{"error": map[string]any{"code": code}})
			_, err := out.result()
			var lost *follow.AccessLostError
			if !errors.Is(err, want) || !errors.As(err, &lost) || lost.Code != code {
				t.Errorf("err = %v, want %v", err, want)
			}
		})
	}
}

// A refused join ends it with the server's error.
func TestJoinRefusedEnds(t *testing.T) {
	noLeaks(t)
	srv := channeltest.New(t, channeltest.Options{Token: token, Join: func(string, json.RawMessage) channeltest.Reply {
		return channeltest.Reply{Status: "error", Response: map[string]any{"error": map[string]any{"code": "not_found", "message": "Gone."}}}
	}})
	out := start(t, srv.URL, running(), nil)
	var je *channel.JoinError
	if _, err := out.result(); !errors.As(err, &je) || je.Code != "not_found" {
		t.Fatalf("err = %v", err)
	}
}

// A socket that never opens is given up after five tries.
func TestGivesUpWhenTheStreamNeverOpens(t *testing.T) {
	noLeaks(t)
	srv := channeltest.New(t, channeltest.Options{})
	srv.Close()
	out := start(t, srv.URL, running(), nil)
	if _, err := out.result(); !errors.Is(err, follow.ErrNeverOpened) {
		t.Fatalf("err = %v", err)
	}
	if want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second}; !slices.Equal(out.retries, want) {
		t.Errorf("retries = %v, want %v", out.retries, want)
	}
}

// A refused upgrade asks REST at once whether the token still works:
// a revoked one ends it, with no retry announced.
func TestRefusedConnectionProbesREST(t *testing.T) {
	noLeaks(t)
	srv := channeltest.New(t, channeltest.Options{Token: "another"})
	r := running()
	out := start(t, srv.URL, r, func(o *follow.Options) {
		dial := o.Dial
		o.Dial = func(ctx context.Context, onPush func(channel.Push)) (*channel.Conn, error) {
			r.mu.Lock()
			r.scanErr = &api.Error{Status: http.StatusUnauthorized, Code: "unauthorized", Message: "revoked"}
			r.mu.Unlock()
			return dial(ctx, onPush)
		}
	})
	if _, err := out.result(); !errors.Is(err, api.ErrUnauthorized) {
		t.Fatalf("err = %v", err)
	}
	if out.dials != 1 || len(out.retries) != 0 {
		t.Errorf("dials %d, retries %v; want one dial and no retry", out.dials, out.retries)
	}
}

// Passing REST failures retry; others end it.
func TestRESTErrors(t *testing.T) {
	noLeaks(t)
	srv := channeltest.New(t, channeltest.Options{Token: token})
	r := running()
	r.findingsErr = []error{&api.Error{Status: http.StatusBadGateway, Code: "http_error"}}
	out := start(t, srv.URL, r, nil)
	waitJoins(t, srv, 1)
	r.set("scanned", "")
	push(t, srv, "ended", ended("scanned"))
	if _, err := out.result(); err != nil {
		t.Fatalf("err = %v", err)
	}
	if len(out.restWait) != 1 || len(out.retries) != 0 {
		t.Errorf("REST waits %v, socket retries %v: a REST retry isn't a dropped stream", out.restWait, out.retries)
	}

	r = running()
	r.findingsErr = []error{&api.Error{Status: http.StatusNotFound, Code: "not_found"}}
	out = start(t, srv.URL, r, nil)
	if _, err := out.result(); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}

// Ctrl-C stops it at once, from a backoff too.
func TestStopDuringBackoff(t *testing.T) {
	noLeaks(t)
	srv := channeltest.New(t, channeltest.Options{})
	srv.Close()
	out := start(t, srv.URL, running(), func(o *follow.Options) {
		o.Sleep = func(ctx context.Context, _ time.Duration) error { <-ctx.Done(); return ctx.Err() }
	})
	time.Sleep(50 * time.Millisecond)
	out.cancel()
	if _, err := out.result(); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
}

// A socket that opened once, then can't be reached again, ends when REST
// says the scan is over.
func TestUnreachableSocketEndsWhenTheScanDoes(t *testing.T) {
	noLeaks(t)
	srv := channeltest.New(t, channeltest.Options{Token: token})
	r := running()
	out := start(t, srv.URL, r, nil)
	waitJoins(t, srv, 1)
	r.set("scanned", "", finding("a", "open"))
	srv.Close()
	scan, err := out.result()
	if err != nil || scan.Status != "scanned" {
		t.Fatalf("Run = %+v, %v", scan, err)
	}
	if got := out.Findings(); !slices.Equal(got, []string{"a:open"}) {
		t.Errorf("findings = %v", got)
	}
}

// A push older than what REST said is stale: it isn't told.
func TestStalePushIgnored(t *testing.T) {
	noLeaks(t)
	srv := channeltest.New(t, channeltest.Options{Token: token})
	dismissed := api.Finding{ID: "a", Status: "dismissed", InsertedAt: "2026-12-05T12:00:00Z", StatusChangedAt: "2026-12-05T12:01:00Z"}
	r := running(dismissed)
	out := start(t, srv.URL, r, nil)
	waitJoins(t, srv, 1)
	eventually(t, "the backlog", func() bool { return len(out.Findings()) == 1 })
	push(t, srv, "finding", map[string]any{"id": "a", "status": "open", "inserted_at": "2026-12-05T12:00:00Z"})
	r.set("scanned", "", dismissed)
	push(t, srv, "ended", ended("scanned"))
	if _, err := out.result(); err != nil {
		t.Fatal(err)
	}
	if got := out.Findings(); !slices.Equal(got, []string{"a:dismissed"}) {
		t.Errorf("findings = %v", got)
	}
}

// A Vora whose REST keeps failing is given up, not waited on forever.
func TestGivesUpOnADownVora(t *testing.T) {
	noLeaks(t)
	r := running()
	r.scanErr = &api.Error{Status: http.StatusBadGateway, Code: "http_error"}
	out := start(t, "http://127.0.0.1:1", r, nil)
	if _, err := out.result(); !errors.Is(err, r.scanErr) {
		t.Fatalf("err = %v", err)
	}
	if len(out.restWait) != 4 || len(out.retries) != 0 {
		t.Errorf("REST waits %v, socket retries %v; want 4 and none", out.restWait, out.retries)
	}
}

// An ended push without its scan, while REST still says running, is an
// error that says so.
func TestEndedWithoutAScan(t *testing.T) {
	noLeaks(t)
	srv := channeltest.New(t, channeltest.Options{Token: token})
	out := start(t, srv.URL, running(), nil)
	waitJoins(t, srv, 1)
	push(t, srv, "ended", map[string]any{})
	_, err := out.result()
	if err == nil || !strings.Contains(err.Error(), "isn't over") {
		t.Fatalf("err = %v", err)
	}
}
