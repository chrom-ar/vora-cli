package follow_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chrom-ar/vora-cli/internal/api"
	"github.com/chrom-ar/vora-cli/internal/channel"
	"github.com/chrom-ar/vora-cli/internal/channel/channeltest"
	"github.com/chrom-ar/vora-cli/internal/follow"
)

const previewTopic = "rule_preview:acme/produccion/5e1a2b3c-cccc-4ccc-8ccc-cccccccccccc"

// previewREST answers GET …/rules/:id/preview.
type previewREST struct {
	mu    sync.Mutex
	p     api.RulePreview
	reads int
	err   error // answered from the second read on
}

func (r *previewREST) read(ctx context.Context) (*api.RulePreview, []byte, error) {
	p, err := r.get(ctx)
	if err != nil {
		return nil, nil, err
	}
	raw, err := json.Marshal(p)
	return p, raw, err
}

func (r *previewREST) get(context.Context) (*api.RulePreview, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reads++
	if r.err != nil && r.reads > 1 {
		return nil, r.err
	}
	p := r.p
	return &p, nil
}

func (r *previewREST) set(p api.RulePreview) {
	r.mu.Lock()
	r.p = p
	r.mu.Unlock()
}

type previewRun struct {
	done  chan struct{}
	p     *api.RulePreview
	raw   []byte
	err   error
	mu    sync.Mutex
	told  []api.RulePreview
	dials int
}

func startPreview(t *testing.T, srv *channeltest.Server, r *previewREST) *previewRun {
	t.Helper()
	return startPreviewAt(t, srv.URL, r)
}

func startPreviewAt(t *testing.T, url string, r *previewREST) *previewRun {
	t.Helper()
	out := &previewRun{done: make(chan struct{})}
	tr := &http.Transport{}
	t.Cleanup(tr.CloseIdleConnections)
	go func() {
		defer close(out.done)
		out.p, out.raw, out.err = follow.Preview(t.Context(), follow.PreviewOptions{
			Read: r.read,
			Dial: func(ctx context.Context, onPush func(channel.Push)) (*channel.Conn, error) {
				out.mu.Lock()
				out.dials++
				out.mu.Unlock()
				return channel.Dial(ctx, channel.Options{URL: url, Token: token, HTTPClient: &http.Client{Transport: tr}, OnPush: onPush})
			},
			URL:   url,
			Topic: previewTopic,
			Preview: func(p api.RulePreview) {
				out.mu.Lock()
				out.told = append(out.told, p)
				out.mu.Unlock()
			},
			Sleep: noSleep,
		})
	}()
	return out
}

func (r *previewRun) result(t *testing.T) (*api.RulePreview, error) {
	t.Helper()
	p, _, err := r.result3(t)
	return p, err
}

func (r *previewRun) result3(t *testing.T) (*api.RulePreview, []byte, error) {
	t.Helper()
	select {
	case <-r.done:
		return r.p, r.raw, r.err
	case <-time.After(wait):
		t.Fatal("Preview didn't return")
	}
	return nil, nil, nil
}

// A running preview is told as it goes, and returned as it ended.
func TestPreviewFollowsToTheEnd(t *testing.T) {
	noLeaks(t)
	srv := channeltest.New(t, channeltest.Options{})
	r := &previewREST{p: api.RulePreview{State: "running", Current: true}}
	run := startPreview(t, srv, r)
	ctx, cancel := context.WithTimeout(t.Context(), wait)
	defer cancel()
	if err := srv.WaitJoins(ctx, 1); err != nil {
		t.Fatal(err)
	}
	r.waitReads(t, 2)
	if err := srv.Push("preview", map[string]any{"state": "running", "current": true, "evaluated": 2}); err != nil {
		t.Fatal(err)
	}
	done := api.RulePreview{State: "done", Current: true, Evaluated: 4, Resolves: 1}
	r.set(done)
	if err := srv.Push("ended", map[string]any{"preview": done}); err != nil {
		t.Fatal(err)
	}
	p, err := run.result(t)
	if err != nil || p.State != "done" || p.Resolves != 1 {
		t.Fatalf("Preview = %+v, %v", p, err)
	}
	if frames := srv.Frames(); frames[0].Topic != previewTopic {
		t.Errorf("joined %q", frames[0].Topic)
	}
	run.mu.Lock()
	defer run.mu.Unlock()
	if len(run.told) < 2 || run.told[0].Evaluated != 0 || run.told[1].Evaluated != 2 {
		t.Errorf("told %+v", run.told)
	}
}

// A preview already over is returned without a socket.
func TestPreviewAlreadyOver(t *testing.T) {
	srv := channeltest.New(t, channeltest.Options{})
	run := startPreview(t, srv, &previewREST{p: api.RulePreview{State: "failed", Current: true}})
	if p, err := run.result(t); err != nil || p.State != "failed" || srv.Joins() != 0 {
		t.Fatalf("Preview = %+v, %v; joins %d", p, err, srv.Joins())
	}
}

// Lost access ends the wait with an AccessLostError.
func TestPreviewAccessLost(t *testing.T) {
	srv := channeltest.New(t, channeltest.Options{})
	rest := &previewREST{p: api.RulePreview{State: "running", Current: true}}
	run := startPreview(t, srv, rest)
	ctx, cancel := context.WithTimeout(t.Context(), wait)
	defer cancel()
	if err := srv.WaitJoins(ctx, 1); err != nil {
		t.Fatal(err)
	}
	rest.waitReads(t, 2)
	if err := srv.Push("access_lost", map[string]any{"error": map[string]any{"code": "unauthorized"}}); err != nil {
		t.Fatal(err)
	}
	var lost *follow.AccessLostError
	if _, err := run.result(t); !errors.As(err, &lost) || !errors.Is(err, channel.ErrRevoked) {
		t.Fatalf("err = %v", err)
	}
}

// waitReads waits until REST was read n times: once before joining, and
// once joined, when pushes are sure to reach the follower.
func (r *previewREST) waitReads(t *testing.T, n int) {
	t.Helper()
	deadline := time.Now().Add(wait)
	for {
		r.mu.Lock()
		got := r.reads
		r.mu.Unlock()
		if got >= n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("REST read %d times, want %d", got, n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// A finished preview of an earlier wording isn't the end: the new
// wording's run is going, and the wait goes on until it ends.
func TestPreviewWaitsForTheNewWording(t *testing.T) {
	noLeaks(t)
	srv := channeltest.New(t, channeltest.Options{})
	r := &previewREST{p: api.RulePreview{State: "done", Current: false, Resolves: 3}}
	run := startPreview(t, srv, r)
	ctx, cancel := context.WithTimeout(t.Context(), wait)
	defer cancel()
	if err := srv.WaitJoins(ctx, 1); err != nil {
		t.Fatalf("never joined: %v", err)
	}
	r.waitReads(t, 2)
	done := api.RulePreview{State: "done", Current: true, Resolves: 1}
	r.set(done)
	if err := srv.Push("ended", map[string]any{"preview": done}); err != nil {
		t.Fatal(err)
	}
	if p, err := run.result(t); err != nil || !p.Current || p.Resolves != 1 {
		t.Fatalf("Preview = %+v, %v", p, err)
	}
}

// A refused connect asks REST, as Run does: a revoked token ends the wait
// at once instead of after every try.
func TestPreviewRefusedAsksREST(t *testing.T) {
	noLeaks(t)
	srv := channeltest.New(t, channeltest.Options{Token: "vorap_someone_else"}) //nolint:gosec // A fake token.
	r := &previewREST{p: api.RulePreview{State: "running", Current: true},
		err: &api.Error{Status: http.StatusUnauthorized, Code: "unauthorized", Message: "revoked"}}
	run := startPreview(t, srv, r)
	_, err := run.result(t)
	var e *api.Error
	if !errors.As(err, &e) || e.Status != http.StatusUnauthorized {
		t.Fatalf("err = %v", err)
	}
	run.mu.Lock()
	defer run.mu.Unlock()
	if run.dials != 1 {
		t.Errorf("dialed %d times, want 1", run.dials)
	}
}

// A dropped socket is joined again, and the preview read again.
func TestPreviewRejoinsAfterADrop(t *testing.T) {
	noLeaks(t)
	srv := channeltest.New(t, channeltest.Options{})
	r := &previewREST{p: api.RulePreview{State: "running", Current: true}}
	run := startPreview(t, srv, r)
	ctx, cancel := context.WithTimeout(t.Context(), wait)
	defer cancel()
	if err := srv.WaitJoins(ctx, 1); err != nil {
		t.Fatal(err)
	}
	r.waitReads(t, 2)
	srv.Drop()
	if err := srv.WaitJoins(ctx, 2); err != nil {
		t.Fatalf("never joined again: %v", err)
	}
	r.waitReads(t, 3)
	done := api.RulePreview{State: "done", Current: true, Resolves: 1}
	r.set(done)
	if err := srv.Push("ended", map[string]any{"preview": done}); err != nil {
		t.Fatal(err)
	}
	if p, err := run.result(t); err != nil || p.State != "done" {
		t.Fatalf("Preview = %+v, %v", p, err)
	}
}

// When REST still reads running after ended, the pushed preview is the
// answer: Vora said it ended.
func TestPreviewEndedTrustsThePush(t *testing.T) {
	noLeaks(t)
	srv := channeltest.New(t, channeltest.Options{})
	r := &previewREST{p: api.RulePreview{State: "running", Current: true}}
	run := startPreview(t, srv, r)
	ctx, cancel := context.WithTimeout(t.Context(), wait)
	defer cancel()
	if err := srv.WaitJoins(ctx, 1); err != nil {
		t.Fatal(err)
	}
	r.waitReads(t, 2)
	done := api.RulePreview{State: "done", Current: true, Resolves: 2}
	if err := srv.Push("ended", map[string]any{"preview": done}); err != nil {
		t.Fatal(err)
	}
	p, raw, err := run.result3(t)
	if err != nil || p.State != "done" || p.Resolves != 2 || !strings.Contains(string(raw), `"resolves":2`) {
		t.Fatalf("Preview = %+v, %s, %v", p, raw, err)
	}
}

// A push older than what was told (fewer judged, same run) isn't told.
func TestPreviewSkipsStalePushes(t *testing.T) {
	noLeaks(t)
	srv := channeltest.New(t, channeltest.Options{})
	r := &previewREST{p: api.RulePreview{State: "running", Current: true, Evaluated: 3}}
	run := startPreview(t, srv, r)
	ctx, cancel := context.WithTimeout(t.Context(), wait)
	defer cancel()
	if err := srv.WaitJoins(ctx, 1); err != nil {
		t.Fatal(err)
	}
	r.waitReads(t, 2)
	if err := srv.Push("preview", map[string]any{"state": "running", "current": true, "evaluated": 2}); err != nil {
		t.Fatal(err)
	}
	done := api.RulePreview{State: "done", Current: true, Evaluated: 4}
	r.set(done)
	if err := srv.Push("ended", map[string]any{"preview": done}); err != nil {
		t.Fatal(err)
	}
	if _, err := run.result(t); err != nil {
		t.Fatal(err)
	}
	run.mu.Lock()
	defer run.mu.Unlock()
	for _, p := range run.told {
		if p.Evaluated == 2 {
			t.Errorf("told a stale push: %+v", run.told)
		}
	}
}

// Lost access during a preview names the rule, not a scan.
func TestAccessLostNamesTheRule(t *testing.T) {
	e := &follow.AccessLostError{Code: "not_found", Subject: "rule"}
	if got := e.Error(); got != "Vora closed the stream: the rule is out of this token's reach" {
		t.Errorf("Error() = %q", got)
	}
}

// A failed preview reads current false (current means results to act
// on): it is over, and needs no socket.
func TestPreviewFailedIsSettled(t *testing.T) {
	srv := channeltest.New(t, channeltest.Options{})
	run := startPreview(t, srv, &previewREST{p: api.RulePreview{State: "failed", Current: false}})
	if p, err := run.result(t); err != nil || p.State != "failed" || srv.Joins() != 0 {
		t.Fatalf("Preview = %+v, %v; joins %d", p, err, srv.Joins())
	}
}

// A rule activated or retired mid-run leaves its preview running for
// good: when the socket refuses, REST asks the rule, and a rule no longer
// proposed ends the wait.
func TestPreviewStopsWhenNoLongerProposed(t *testing.T) {
	noLeaks(t)
	srv := channeltest.New(t, channeltest.Options{Token: "vorap_someone_else"}) //nolint:gosec // A fake token.
	r := &previewREST{p: api.RulePreview{State: "running", Current: false}}
	done := make(chan struct{})
	var p *api.RulePreview
	var err error
	go func() {
		defer close(done)
		p, _, err = follow.Preview(t.Context(), follow.PreviewOptions{
			Read:     r.read,
			Proposed: func(context.Context) (bool, error) { return false, nil },
			Dial: func(ctx context.Context, onPush func(channel.Push)) (*channel.Conn, error) {
				return channel.Dial(ctx, channel.Options{URL: srv.URL, Token: token, OnPush: onPush})
			},
			URL: srv.URL, Topic: previewTopic, Sleep: noSleep,
		})
	}()
	select {
	case <-done:
	case <-time.After(wait):
		t.Fatal("Preview didn't return")
	}
	if err != nil || p.State != "running" {
		t.Fatalf("Preview = %+v, %v", p, err)
	}
}
