package api

import (
	"context"
	"net/http"
	"testing"
)

func TestProverRoutes(t *testing.T) {
	const ws = "/orgs/acme/workspaces/produccion"
	tr, f := tenant(t, map[string][]*answer{
		"GET " + ws + "/prover/runs":               {{status: http.StatusOK, body: body(t, "prover.runs.ok")}, {status: http.StatusOK, body: body(t, "prover.runs.ok")}},
		"GET " + ws + "/prover/runs/9d0e1f2a":      {{status: http.StatusOK, body: body(t, "prover.run.ok")}},
		"GET " + ws + "/prover/attempts/9d0e1f2a":  {{status: http.StatusOK, body: body(t, "prover.attempt.ok")}},
		"GET " + ws + "/findings/3f1c9a52/prover":  {{status: http.StatusOK, body: body(t, "findings.prover.ok")}},
		"POST " + ws + "/findings/3f1c9a52/prover": {{status: http.StatusAccepted, body: body(t, "findings.prover.start.ok")}},
	})
	ctx := context.Background()
	runs, err := tr.ProverRuns(ctx, 0)
	if err != nil || runs.Count != len(runs.Runs) || len(runs.Runs) == 0 || runs.Raw == nil {
		t.Fatalf("runs = %+v, %v", runs, err)
	}
	if _, err := tr.ProverRuns(ctx, 50); err != nil {
		t.Fatal(err)
	}
	run, err := tr.ProverRun(ctx, "9d0e1f2a")
	if err != nil || run.ID == "" || len(run.Attempts) == 0 || run.Repository.FullName != "acme/api" {
		t.Fatalf("run = %+v, %v", run, err)
	}
	at, err := tr.ProverAttempt(ctx, "9d0e1f2a")
	if err != nil || at.Finding.ID == "" || at.Conclusion != "proved" || at.AttemptNumber != 1 {
		t.Fatalf("attempt = %+v, %v", at, err)
	}
	fp, err := tr.FindingProver(ctx, "3f1c9a52")
	if err != nil || fp.LatestAttempt == nil || fp.Finding.Title == "" {
		t.Fatalf("finding prover = %+v, %v", fp, err)
	}
	st, err := tr.StartProver(ctx, "3f1c9a52")
	if err != nil || st.AttemptNumber != 2 || st.FindingID == "" || st.Raw == nil {
		t.Fatalf("start = %+v, %v", st, err)
	}
	if f.calls[0].Query != "" || f.calls[1].Query != "limit=50" {
		t.Errorf("queries = %q, %q", f.calls[0].Query, f.calls[1].Query)
	}
	if last := f.calls[len(f.calls)-1]; last.Body != "{}" {
		t.Errorf("start body = %q", last.Body)
	}
}

func TestAttemptEndedAndVerdict(t *testing.T) {
	for status, ended := range map[string]bool{"queued": false, "running": false, "success": true, "failed": true, "timeout": true} {
		if got := (ProverAttempt{Status: status}).Ended(); got != ended {
			t.Errorf("%s: Ended = %v", status, got)
		}
	}
	manual := "refuted"
	if got := (ProverAttempt{Conclusion: "proved", ManualConclusion: &manual}).Verdict(); got != "refuted" {
		t.Errorf("Verdict = %q", got)
	}
	if got := (ProverAttempt{Conclusion: "proved"}).Verdict(); got != "proved" {
		t.Errorf("Verdict = %q", got)
	}
}
