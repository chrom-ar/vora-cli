package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chrom-ar/vora-cli/internal/channel/channeltest"
)

const fixedID = "3f1c9a52-6b7e-4d21-9c0a-52e4b6a8d0f1"

// fixedAnswer is Vora's answer to /fixed: verdict, and the scan's
// status when there is one ("" for none).
func fixedAnswer(verdict, scanStatus string) string {
	scan := "null"
	if scanStatus != "" {
		scan = fmt.Sprintf(`{"id":%q,"status":%q,"error":null,"ref":"fix/shell","head_sha":"1a2b3c4d5e6f7a8b9c0d1e2f3a4b5c6d7e8f9a0b","scope":"branch:fix/shell","started_at":"2026-12-05T12:00:00Z","repository":{"id":"RepApi7Kq2Xp","full_name":"acme/api"}}`, followedID, scanStatus)
	}
	match := "null"
	if verdict == "present" {
		match = strings.Replace(openFinding, fixedID, "9a8b7c6d-0000-4000-8000-000000000000", 1)
	}
	return fmt.Sprintf(`{"verdict":%q,"finding":%s,"scan":%s,"match":%s}`, verdict, openFinding, scan, match)
}

// sleeps records each wait, and waits for none.
type sleeps struct {
	mu   sync.Mutex
	took []time.Duration
}

func (s *sleeps) sleep(ctx context.Context, d time.Duration) error {
	s.mu.Lock()
	s.took = append(s.took, d)
	s.mu.Unlock()
	return ctx.Err()
}

func waitFixed(t *testing.T, v *liveVora, sl func(context.Context, time.Duration) error, now func() time.Time, extra ...string) *following {
	t.Helper()
	return startVora(t, v, sl, now, append([]string{"findings", "fixed", fixedID, "--ref", "fix/shell", "--wait"}, extra...)...)
}

// A running scan is followed live; once it ends, Vora is asked again.
func TestWaitFollowsTheRunningScan(t *testing.T) {
	v := newLiveVora(t, channeltest.Options{})
	v.fixed = []string{fixedAnswer("scanning", "in_progress"), fixedAnswer("fixed", "scanned")}
	f := waitFixed(t, v, instant, time.Now)
	joined(t, v)
	v.set("scanned", "")
	pushRaw(t, v, "ended", fmt.Sprintf(`{"scan":{"id":%q,"status":"scanned","error":null}}`, followedID))
	if code := f.exit(); code != 0 {
		t.Fatalf("exit %d; stderr: %s", code, f.stderr.String())
	}
	if got := f.stdout.String(); strings.Count(got, "is fixed on fix/shell.") != 1 || strings.Contains(got, "being scanned") {
		t.Errorf("stdout = %q", got)
	}
	if !strings.Contains(f.stderr.String(), "Scan 0f81d935: in_progress.") {
		t.Errorf("stderr = %q", f.stderr.String())
	}
}

// Not scanned yet: ask again every 10 s.
func TestWaitPollsUntilScanned(t *testing.T) {
	v := newLiveVora(t, channeltest.Options{})
	v.fixed = []string{fixedAnswer("not_scanned", ""), fixedAnswer("not_scanned", ""), fixedAnswer("fixed", "scanned")}
	var sl sleeps
	f := waitFixed(t, v, sl.sleep, time.Now)
	if code := f.exit(); code != 0 {
		t.Fatalf("exit %d; stderr: %s", code, f.stderr.String())
	}
	if len(sl.took) != 2 || sl.took[0] != 10*time.Second || sl.took[1] != 10*time.Second {
		t.Errorf("sleeps = %v", sl.took)
	}
	if strings.Count(f.stderr.String(), "Waiting for fix/shell to be scanned") != 1 {
		t.Errorf("stderr = %q", f.stderr.String())
	}
}

// A followed scan that fails ends the wait: exit 1, failed.
func TestWaitEndsOnFailedScan(t *testing.T) {
	v := newLiveVora(t, channeltest.Options{})
	v.fixed = []string{fixedAnswer("scanning", "in_progress"), fixedAnswer("failed", "failed")}
	f := waitFixed(t, v, instant, time.Now, "--json")
	joined(t, v)
	v.set("failed", "The clone timed out.")
	pushRaw(t, v, "ended", fmt.Sprintf(`{"scan":{"id":%q,"status":"failed","error":"The clone timed out."}}`, followedID))
	if code := f.exit(); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(f.stderr.String(), `"code":"failed"`) || v.fixedReads != 2 {
		t.Errorf("stderr = %q, reads = %d", f.stderr.String(), v.fixedReads)
	}
}

// Each time a scan ends, Vora is asked again, until it says something
// that isn't a wait.
func TestWaitAsksAgainAfterEachScan(t *testing.T) {
	v := newLiveVora(t, channeltest.Options{})
	v.set("scanned", "")
	v.fixed = []string{fixedAnswer("scanning", "in_progress"), fixedAnswer("scanning", "in_progress"), fixedAnswer("present", "scanned")}
	f := waitFixed(t, v, instant, time.Now)
	if code := f.exit(); code != 4 {
		t.Fatalf("exit %d; stderr: %s", code, f.stderr.String())
	}
	if v.fixedReads != 3 || !strings.Contains(f.stdout.String(), "is still there on fix/shell: 9a8b7c6d lib/app/shell.ex:12.") {
		t.Errorf("reads = %d, stdout = %q", v.fixedReads, f.stdout.String())
	}
}

// The wait ends at --timeout: exit 1, timeout; under --json, stdout is
// the last answer, once.
func TestWaitTimesOut(t *testing.T) {
	for _, js := range []bool{false, true} {
		v := newLiveVora(t, channeltest.Options{})
		v.fixed = []string{fixedAnswer("not_scanned", "")}
		var mu sync.Mutex
		at := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
		now := func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			at = at.Add(11 * time.Minute)
			return at
		}
		args := []string{}
		if js {
			args = append(args, "--json")
		}
		f := waitFixed(t, v, instant, now, args...)
		if code := f.exit(); code != 1 {
			t.Fatalf("json=%v: exit %d", js, code)
		}
		if !js {
			if !strings.Contains(f.stderr.String(), "error: fix/shell still not scanned after 30m") {
				t.Errorf("stderr = %q", f.stderr.String())
			}
			continue
		}
		dec := json.NewDecoder(strings.NewReader(f.stdout.String()))
		var docs int
		for dec.More() {
			var x map[string]any
			if err := dec.Decode(&x); err != nil {
				t.Fatal(err)
			}
			docs++
		}
		if docs != 1 || !strings.Contains(f.stderr.String(), `{"error":{"code":"timeout","message":"fix/shell still not scanned after 30m"}}`) {
			t.Errorf("docs = %d, stderr = %q", docs, f.stderr.String())
		}
	}
}

// A deadline that cuts a request still ends as a timeout, not a bare
// context error; a --timeout that isn't positive is a usage error.
func TestWaitDeadlineDuringARequest(t *testing.T) {
	v := newLiveVora(t, channeltest.Options{})
	v.fixed = []string{fixedAnswer("not_scanned", "")}
	f := waitFixed(t, v, instant, time.Now, "--timeout", "1ns", "--json")
	if code := f.exit(); code != 1 || !strings.Contains(f.stderr.String(), `"code":"timeout"`) {
		t.Errorf("exit %d; stderr = %q", code, f.stderr.String())
	}
	f = waitFixed(t, v, instant, time.Now, "--timeout", "0s")
	if code := f.exit(); code != 2 || !strings.Contains(f.stderr.String(), "--timeout must be more than 0") {
		t.Errorf("exit %d; stderr = %q", code, f.stderr.String())
	}
}

// Vora still saying "scanning" about a scan that has ended (it lags) is
// asked again after a pause, not at once.
func TestWaitPausesWhenTheScanAlreadyEnded(t *testing.T) {
	v := newLiveVora(t, channeltest.Options{})
	v.set("scanned", "")
	v.fixed = []string{fixedAnswer("scanning", "in_progress"), fixedAnswer("scanning", "in_progress"), fixedAnswer("fixed", "scanned")}
	var sl sleeps
	f := waitFixed(t, v, sl.sleep, time.Now)
	if code := f.exit(); code != 0 {
		t.Fatalf("exit %d; stderr: %s", code, f.stderr.String())
	}
	if len(sl.took) != 1 || sl.took[0] != 10*time.Second || v.fixedReads != 3 {
		t.Errorf("sleeps = %v, reads = %d", sl.took, v.fixedReads)
	}
}
