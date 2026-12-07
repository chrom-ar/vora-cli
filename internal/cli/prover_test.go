package cli

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/chrom-ar/vora-cli/internal/channel/channeltest"
)

const proverPath = "/api/v1/orgs/acme/workspaces/produccion/findings/" + fixedID + "/prover"

// proverAnswer is GET /findings/<id>/prover with the latest attempt's
// number and status, and its conclusion.
func proverAnswer(number int, status, conclusion string) string {
	return fmt.Sprintf(`{"finding":{"id":%q,"title":"User input reaches a shell","finding_url":"http://vora.test/findings/%s"},"latest_attempt":{"id":"9d0e1f2a-8888-4888-8888-888888888888","attempt_number":%d,"status":%q,"conclusion":%q,"manual_conclusion":null,"prover_run_id":"9d0e1f2a-7777-4777-8777-777777777777","finding_id":%q,"duration_ms":null}}`,
		fixedID, fixedID, number, status, conclusion, fixedID)
}

// --wait re-reads the attempt every 10 s until it concludes.
func TestProofWaits(t *testing.T) {
	v := newLiveVora(t, channeltest.Options{})
	v.queued = map[string][]string{"GET " + proverPath: {
		proverAnswer(1, "queued", "unknown"), proverAnswer(1, "running", "unknown"), proverAnswer(1, "success", "refuted"),
	}}
	var sl sleeps
	f := startVora(t, v, sl.sleep, time.Now, "findings", "proof", fixedID, "--wait")
	if code := f.exit(); code != 0 {
		t.Fatalf("exit %d; stderr: %s", code, f.stderr.String())
	}
	if len(sl.took) != 2 || sl.took[0] != 10*time.Second {
		t.Errorf("sleeps = %v", sl.took)
	}
	if got := f.stdout.String(); strings.Count(got, "attempt 1: refuted (success).") != 1 || strings.Contains(got, "running") {
		t.Errorf("stdout = %q", got)
	}
}

// The wait ends at --timeout with the last answer.
func TestProofWaitTimesOut(t *testing.T) {
	v := newLiveVora(t, channeltest.Options{})
	v.queued = map[string][]string{"GET " + proverPath: {proverAnswer(2, "running", "unknown")}}
	at := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	now := func() time.Time { at = at.Add(11 * time.Minute); return at }
	f := startVora(t, v, instant, now, "findings", "proof", fixedID, "--wait")
	if code := f.exit(); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(f.stderr.String(), "error: attempt 2 of 3f1c9a52 still running after 30m") {
		t.Errorf("stderr = %q", f.stderr.String())
	}
}

// prove --wait waits for the attempt it started, past an older one that
// has ended; --json prints the last answer once.
func TestProveWaitsForItsOwnAttempt(t *testing.T) {
	v := newLiveVora(t, channeltest.Options{})
	v.queued = map[string][]string{
		"POST " + proverPath: {fmt.Sprintf(`{"finding_id":%q,"attempt_number":2,"finding_url":"http://vora.test/findings/%s"}`, fixedID, fixedID)},
		"GET " + proverPath:  {proverAnswer(1, "success", "proved"), proverAnswer(2, "running", "unknown"), proverAnswer(2, "success", "refuted")},
	}
	var sl sleeps
	f := startVora(t, v, sl.sleep, time.Now, "findings", "prove", fixedID, "--wait", "--json")
	if code := f.exit(); code != 0 {
		t.Fatalf("exit %d; stderr: %s", code, f.stderr.String())
	}
	if len(sl.took) != 2 {
		t.Errorf("sleeps = %v", sl.took)
	}
	out := f.stdout.String()
	if strings.Count(out, `"latest_attempt"`) != 1 || !strings.Contains(out, `"conclusion": "refuted"`) || strings.Contains(out, `"attempt_number": 2,
  "finding_url"`) {
		t.Errorf("stdout = %q", out)
	}
}

// The prover's wait never runs past --timeout, and says what the
// attempt still is.
func TestProofWaitStopsAtTheDeadline(t *testing.T) {
	v := newLiveVora(t, channeltest.Options{})
	v.queued = map[string][]string{"GET " + proverPath: {proverAnswer(2, "queued", "unknown")}}
	start := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	times := []time.Time{start, start.Add(30*time.Minute - 3*time.Second), start.Add(31 * time.Minute)}
	calls := 0
	now := func() time.Time { t := times[min(calls, len(times)-1)]; calls++; return t }
	var sl sleeps
	f := startVora(t, v, sl.sleep, now, "findings", "proof", fixedID, "--wait")
	if code := f.exit(); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if len(sl.took) != 1 || sl.took[0] != 3*time.Second {
		t.Errorf("sleeps = %v", sl.took)
	}
	if !strings.Contains(f.stderr.String(), "attempt 2 of 3f1c9a52 still queued after 30m") {
		t.Errorf("stderr = %q", f.stderr.String())
	}
}

// Until the prover's queue takes it, Vora shows no attempt: after our
// own start, that is "queued", not "never proved".
func TestProveWaitWhileQueued(t *testing.T) {
	v := newLiveVora(t, channeltest.Options{})
	v.queued = map[string][]string{
		"POST " + proverPath: {fmt.Sprintf(`{"finding_id":%q,"attempt_number":1,"finding_url":"http://vora.test/findings/%s"}`, fixedID, fixedID)},
		"GET " + proverPath:  {fmt.Sprintf(`{"finding":{"id":%q,"title":"User input reaches a shell"},"latest_attempt":null}`, fixedID)},
	}
	at := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	now := func() time.Time { at = at.Add(11 * time.Minute); return at }
	f := startVora(t, v, instant, now, "findings", "prove", fixedID, "--wait")
	if code := f.exit(); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(f.stdout.String(), "3f1c9a52 attempt 1: queued.") || strings.Contains(f.stdout.String(), "never been proved") {
		t.Errorf("stdout = %q", f.stdout.String())
	}
	if !strings.Contains(f.stderr.String(), "attempt 1 of 3f1c9a52 still queued after 30m") {
		t.Errorf("stderr = %q", f.stderr.String())
	}
}

// Vora names the attempt waiting in the queue: proof says it's queued,
// and --wait waits for it.
func TestProofSeesTheQueuedAttempt(t *testing.T) {
	queued := fmt.Sprintf(`{"finding":{"id":%q,"title":"User input reaches a shell"},"latest_attempt":null,"queued_attempt":1}`, fixedID)
	v := newLiveVora(t, channeltest.Options{})
	v.queued = map[string][]string{"GET " + proverPath: {queued}}
	f := startVora(t, v, instant, time.Now, "findings", "proof", fixedID)
	if code := f.exit(); code != 1 || !strings.Contains(f.stdout.String(), "3f1c9a52 attempt 1: queued.") {
		t.Errorf("exit %d, stdout = %q", code, f.stdout.String())
	}
	v = newLiveVora(t, channeltest.Options{})
	v.queued = map[string][]string{"GET " + proverPath: {queued, proverAnswer(1, "running", ""), proverAnswer(1, "success", "proved")}}
	var sl sleeps
	f = startVora(t, v, sl.sleep, time.Now, "findings", "proof", fixedID, "--wait")
	if code := f.exit(); code != 0 || len(sl.took) != 2 || !strings.Contains(f.stdout.String(), "attempt 1: proved") {
		t.Errorf("exit %d, sleeps %v, stdout = %q", code, sl.took, f.stdout.String())
	}
}
